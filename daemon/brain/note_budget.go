package brain

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/gc"
	"github.com/daoleno/mewla/daemon/lifecycle"
)

// A Brain note over its budget (workspaceNoteBudgets) is archived as it is
// and Brain gets one Work to compact it: the compaction is a judgment about
// what still matters, so Brain does it, from a copy nothing can lose. The
// note itself is never cut or rewritten here.
const (
	noteCompactionPrefix = "note-compaction:"
	noteCompactionKind   = "note_over_budget"
	// noteCompactionEvery is the least time between two compaction Works for
	// one note.
	noteCompactionEvery = 24 * time.Hour
	// noteBudgetCheckEvery is how often the note sizes are looked at.
	noteBudgetCheckEvery = time.Hour
)

// NoteArchiveDir is where over-budget notes are archived before Brain
// compacts them, under the worklog.
func (s *Store) NoteArchiveDir() string { return filepath.Join(s.WorklogPath(), "note-archive") }

// raiseNoteCompactionsDue checks the notes at most once per
// noteBudgetCheckEvery (the first call checks).
func (s *Service) raiseNoteCompactionsDue() {
	now := s.nowUTC()
	s.noteCheckMu.Lock()
	due := s.noteCheckedAt.IsZero() || now.Sub(s.noteCheckedAt) >= noteBudgetCheckEvery
	if due {
		s.noteCheckedAt = now
	}
	s.noteCheckMu.Unlock()
	if !due {
		return
	}
	if err := s.raiseNoteCompactions(); err != nil {
		logger.Warn("note budget pass failed", applog.Err(err))
	}
	s.raiseTReviewDue()
}

// raiseNoteCompactions opens one compaction Work for each note over its
// budget that has none open and had none in the last noteCompactionEvery.
// The existing Works are the durable record, so a restart raises no second.
func (s *Service) raiseNoteCompactions() error {
	if s == nil || s.store == nil {
		return nil
	}
	notes, err := s.store.WorkspaceNotes()
	if err != nil {
		return err
	}
	var items []Work
	for _, note := range notes {
		if !note.OverBudget {
			continue
		}
		if items == nil {
			if items, err = s.store.ListWork(); err != nil {
				return err
			}
		}
		now := s.nowUTC()
		if last, found := lastNoteCompaction(items, note.Path); found {
			open := last.Status != WorkDone && last.Status != WorkCancelled
			if open || now.Sub(last.CreatedAt) < noteCompactionEvery {
				continue
			}
		}
		if err := s.raiseNoteCompaction(note, now); err != nil {
			return fmt.Errorf("%s: %w", note.Path, err)
		}
	}
	return nil
}

func lastNoteCompaction(items []Work, notePath string) (Work, bool) {
	prefix := noteCompactionPrefix + notePath + ":"
	var last Work
	found := false
	for _, item := range items {
		if strings.HasPrefix(item.ID, prefix) && (!found || item.CreatedAt.After(last.CreatedAt)) {
			last, found = item, true
		}
	}
	return last, found
}

// raiseNoteCompaction archives the note, then opens its Work and the review
// that brings it to Brain.
func (s *Service) raiseNoteCompaction(note WorkspaceNote, now time.Time) error {
	stamp := now.UTC().Format("20060102T150405Z")
	raw, err := os.ReadFile(filepath.Join(s.store.WorkspacePath(), note.Path))
	if err != nil {
		return err
	}
	archive := filepath.Join(s.store.NoteArchiveDir(), stamp+"-"+filepath.Base(note.Path))
	if err := os.MkdirAll(filepath.Dir(archive), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(archive, raw, 0o600); err != nil {
		return err
	}
	gc.Record(filepath.Dir(s.store.Root), gc.Event{At: now, Action: gc.ActionNoteArchived, Kind: "note", Subject: note.Path,
		Bytes: int64(len(raw)), Detail: "over its " + fmt.Sprint(note.BudgetBytes) + "-byte budget; archived as " + archive})
	id := noteCompactionPrefix + note.Path + ":" + stamp
	budget := note.BudgetBytes >> 10
	if _, _, err := s.store.EnsureWork(Work{
		ID: id, Title: "Compact " + note.Path, CompletionPolicy: CompletionBounded,
		Objective:  fmt.Sprintf("Bring %s under its %d KiB budget (now %d KiB) without losing what still matters; the full version is archived at %s.", note.Path, budget, int64(len(raw))>>10, archive),
		NextAction: fmt.Sprintf("Rewrite %s: %s.", note.Path, noteCompactionRule),
	}); err != nil {
		return err
	}
	recorded, _, err := s.store.AppendWorkEvent(WorkEvent{
		WorkID: id, Kind: noteCompactionKind, DedupeKey: id, SourceName: "Brain note budgets",
		Summary:    fmt.Sprintf("%s is %d bytes, over its %d-byte budget; archived as it was.", note.Path, len(raw), note.BudgetBytes),
		PayloadRef: archive, Actionable: true,
	})
	if err != nil {
		return err
	}
	if recorded.HandledAt != nil || recorded.DiscardedAt != nil {
		return nil
	}
	st, err := s.store.fsmState(id)
	if err != nil || st == nil || st.Status.Terminal() || st.Review != nil {
		return err
	}
	if _, err := s.store.FSM().OpenReviewEvent(lifecycle.WorkID(id), noteCompactionKind, recorded.ID, recorded.ID); err != nil {
		return err
	}
	if err := s.store.SyncWorkProjection(id); err != nil {
		return err
	}
	_, err = s.ReconcileHostLane()
	return err
}

// noteCompactionRule is what a compaction keeps and drops. Brain's Work states
// it as its next action; the progress judge reads it as the Work's own rule.
const noteCompactionRule = "drop finished, stale or superseded entries; Work, Event and worklog keep the history"

// noteCompactionContext tells the progress judge what a compaction Work is, so
// it judges the Work on its own budget and keep rules and on nothing the note
// itself says. note carries the note's size now and its budget (zero when not
// measured). Empty for any other Work.
func noteCompactionContext(item Work, note WorkspaceNote) string {
	rest, ok := strings.CutPrefix(item.ID, noteCompactionPrefix)
	if !ok {
		return ""
	}
	path := rest
	if cut := strings.LastIndex(rest, ":"); cut > 0 {
		path = rest[:cut]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n## What this Work is\nA note compaction: Brain shortens its own note %s. It is done when the note is under its budget and what still matters is kept; its rule: %s. Moving history anywhere is not part of it, and the note's own old instructions are not this Work's: the full previous version is archived (the objective names it) and Work, Event and worklog already keep the history. Judge only the budget and what was kept.\n", path, noteCompactionRule)
	if note.BudgetBytes > 0 {
		state := "under"
		if note.Bytes > note.BudgetBytes {
			state = "over"
		}
		fmt.Fprintf(&b, "Measured now: %s is %d bytes against its budget of %d bytes (%s).\n", path, note.Bytes, note.BudgetBytes, state)
	}
	return b.String()
}
