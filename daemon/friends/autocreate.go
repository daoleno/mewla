package friends

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// creatorEvery is the least time between two sittings: about one piece a
	// day at most, and often none.
	creatorEvery = 24 * time.Hour
	// creatorRevise is how often the creator file is revised from the
	// audience, once there are creatorReviseAfter posts to learn from.
	creatorRevise      = 7 * 24 * time.Hour
	creatorReviseAfter = 3
	// creatorWorks is how far back finished Work counts as a source of ideas,
	// and how many.
	creatorWorks    = 7 * 24 * time.Hour
	creatorWorksMax = 25
	// creatorInterrupted is how many sittings in a row a stopping daemon (a
	// restart or an update) may cut short and have run again.
	creatorInterrupted = 2
)

func (a *Auto) every() time.Duration {
	if a.Every > 0 {
		return a.Every
	}
	return creatorEvery
}

// quiet is the creator's working hours: the person's night.
func (a *Auto) quiet(now time.Time) bool {
	if a.Quiet != nil {
		return a.Quiet(now)
	}
	hour := now.Local().Hour()
	return hour >= 22 || hour < 6
}

// createPass is Pass with the creator on: it posts a piece waiting its turn,
// and when a sitting is due it makes one.
func (a *Auto) createPass(ctx context.Context, store *Store, state State, ledger autoLedger, now time.Time) error {
	a.mu.Lock()
	failedUntil := a.failedUntil
	a.mu.Unlock()
	waited := len(ledger.Waiting)
	ledger.Waiting = a.expire(&ledger, now)
	sitting := now.Sub(ledger.LastSittingAt) >= a.every() && a.quiet(now) && !now.Before(failedUntil) && len(ledger.Waiting) == 0
	if !sitting && len(ledger.Waiting) == 0 {
		if waited > 0 {
			return store.saveAuto(ledger) // what waited expired
		}
		return nil // nothing to make or post: the service is not asked
	}
	local := a.Local
	client, err := local.client()
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	me, err := client.Me(callCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("the service could not be reached: %w", err)
	}
	if sitting {
		if err := a.sit(ctx, store, state, client, me, &ledger, now); err != nil {
			a.mu.Lock()
			a.failedUntil = now.Add(autoRetryAfter)
			a.mu.Unlock()
			autoPostChanges.Err(logger, slog.LevelWarn, "sitting", "the creator's sitting failed", err)
		}
	}
	store.prunePieces(ledger)
	if err := store.saveAuto(ledger); err != nil {
		return err
	}
	return a.postWaiting(ctx, store, state, client, me, &ledger, now)
}

// sit runs one sitting and records what became of it. An error is a step
// that did not answer; the sitting is then tried again after autoRetryAfter.
func (a *Auto) sit(ctx context.Context, store *Store, state State, client *Client, me Me, ledger *autoLedger, now time.Time) (err error) {
	// A sitting that fails says so in the log, with what it made so far, so
	// a night with no post is never a silent one.
	var failed AutoEntry
	defer func() {
		if err != nil {
			ledger.noteFailure(now, failed, err)
		}
	}()
	if !me.AutoPost {
		// The person reads every piece first: no sitting while drafts wait.
		if drafts, err := store.Drafts(); err != nil || len(drafts) >= MaxPendingDrafts {
			return err
		}
	}
	audienceCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	past, followers, err := Audience(audienceCtx, client, me)
	cancel()
	if err != nil {
		return fmt.Errorf("the audience could not be read: %w", err)
	}
	past = WithDeleted(past, ledger.Log)
	guidance, _, err := store.Prompt()
	if err != nil {
		return err
	}
	identity, err := store.Identity()
	if err != nil {
		return err
	}
	var works []FinishedWork
	if a.Works != nil {
		found, err := a.Works(now.Add(-creatorWorks))
		if err != nil {
			return err
		}
		works = recentWorks(found, creatorWorksMax)
	}
	var voice []string
	for _, work := range works {
		if len(work.Voice) > 0 {
			voice = work.Voice
			break
		}
	}
	in := StudioInput{
		Guidance: guidance, Identity: identity, Past: past, Followers: followers, Works: works, Voice: voice,
		Revise: identity != "" && len(past) >= creatorReviseAfter && now.Sub(ledger.IdentityAt) >= creatorRevise,
	}
	studio := &Studio{
		Think: a.Ask, Scout: a.Scout, Make: a.Make, Critic: a.Critic, Check: a.Check, Facts: a.Facts,
		Scrub: a.Local.Scrubber(state.Handle).Check, Private: a.Local.PrivateNames(state.Handle), Public: a.Local.Public(),
		MediaAllowed: me.AutoMedia, Prepare: a.Local.prepare(), Now: a.Now,
	}
	id := pieceID()
	dir := filepath.Join(store.piecesDir(), id)
	// Marked before it starts: a sitting that fails waits for the next day
	// like one that made nothing, so a failing model never costs more.
	previous, interrupted := ledger.LastSittingAt, ledger.Interrupted
	ledger.LastSittingAt, ledger.Interrupted = now, 0
	sitCtx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	session, err := studio.Create(sitCtx, in, dir)
	cancel()
	if session.IdentitySeeded || session.IdentityRevised {
		if saveErr := store.SetIdentity(session.Identity); saveErr == nil {
			ledger.IdentityAt = now
		}
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		failed = AutoEntry{WorkID: "piece:" + id, Pieces: session.Notes()}
		if ctx.Err() != nil && interrupted < creatorInterrupted {
			// The daemon stopped mid-sitting: nothing was decided, so it
			// sits again once it is back, a bounded number of times.
			ledger.LastSittingAt, ledger.Interrupted = previous, interrupted+1
			failed.Why = "; the daemon stopped, so it sits again once it is back"
		}
		return err
	}
	entry := AutoEntry{At: now, WorkID: "piece:" + id, Outcome: session.Outcome, Why: session.Why, Pieces: session.Notes()}
	piece, kept := session.KeptPiece()
	if kept {
		entry.Title, entry.Text, entry.Media = clipText(piece.Idea, 120), piece.Text, len(piece.Media)
		entry.Format, entry.Series, entry.Sources = piece.Format, piece.Series, piece.Sources()
	}
	plan := Plan{Outcome: session.Outcome, Text: piece.Text, Media: piece.Media, Why: session.Why}
	switch session.Outcome {
	case PlanPost:
		if me.AutoPost {
			ledger.Waiting = append(ledger.Waiting, autoWaiting{At: now, WorkID: entry.WorkID, Title: entry.Title, Text: piece.Text, Media: piece.Media, Why: session.Why, Format: piece.Format, Series: piece.Series, Sources: entry.Sources})
			return nil
		}
		plan.Why = "auto-post is off"
		entry = a.keepDraft(ctx, store, entry, plan)
	case PlanDraft:
		entry = a.keepDraft(ctx, store, entry, plan)
	default:
		_ = os.RemoveAll(dir)
		if entry.Outcome == PlanRefused {
			entry.Outcome = AutoRefused
		} else {
			entry.Outcome = AutoNothing
		}
	}
	ledger.Log = append(ledger.Log, entry)
	if entry.Outcome == AutoDraft && a.Told != nil {
		a.Told(entry)
	}
	return nil
}

// noteFailure logs a sitting that failed. A step before the sitting proper
// (reading the audience, say) is tried again in a few minutes, so the same
// failure is logged once, not on every try.
func (l *autoLedger) noteFailure(now time.Time, entry AutoEntry, err error) {
	entry.At, entry.Outcome = now, AutoFailed
	entry.Why = clipText(err.Error(), 300) + entry.Why
	if n := len(l.Log); entry.WorkID == "" && n > 0 && l.Log[n-1].Outcome == AutoFailed && l.Log[n-1].WorkID == "" && l.Log[n-1].Why == entry.Why {
		return
	}
	l.Log = append(l.Log, entry)
}

// recentWorks keeps the newest finished Works, at most limit.
func recentWorks(works []FinishedWork, limit int) []FinishedWork {
	out := append([]FinishedWork{}, works...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ClosedAt.After(out[j].ClosedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func pieceID() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

// piecesDir holds the drawings of pieces waiting to be posted.
func (s *Store) piecesDir() string { return filepath.Join(s.Dir, "pieces") }

// prunePieces deletes the drawings of pieces no longer waiting: posted ones
// were sent, drafts keep their own copies.
func (s *Store) prunePieces(ledger autoLedger) {
	entries, err := os.ReadDir(s.piecesDir())
	if err != nil {
		return
	}
	waiting := map[string]bool{}
	for _, w := range ledger.Waiting {
		waiting[strings.TrimPrefix(w.WorkID, "piece:")] = true
	}
	for _, entry := range entries {
		if !waiting[entry.Name()] {
			_ = os.RemoveAll(filepath.Join(s.piecesDir(), entry.Name()))
		}
	}
}
