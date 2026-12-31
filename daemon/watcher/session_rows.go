package watcher

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/classifier"
)

// A restart, which every update is, empties the watcher. A Session's row in
// the app and `worker list` (its state and line, the Worker's last report and
// the check-in it declared) came back only as far as the terminal and the Work
// ledger could rebuild it: an idle Worker lost its check-in, and stood as
// "unknown" while the ledger of another computer's Brain was not yet read
// (31 Dec 2026). So the rows that hold something only the watcher knows are
// written down as they change, and given back to a Session found again. A
// Session's id is never used twice, so it is the whole key.

// sessionRow is what a restart would lose of one Session.
type sessionRow struct {
	State          classifier.WorkerState `json:"state"`
	Summary        string                 `json:"summary,omitempty"`
	Note           string                 `json:"note,omitempty"`
	Phase          string                 `json:"phase,omitempty"`
	Attention      string                 `json:"attention,omitempty"`
	NeedsAttention bool                   `json:"needs_attention,omitempty"`
	TaskClass      string                 `json:"task_class,omitempty"`
	EventKind      string                 `json:"event_kind,omitempty"`
	DetailsJSON    string                 `json:"details_json,omitempty"`
	LastProgressAt *time.Time             `json:"last_progress_at,omitempty"`
	NextCheckAt    *time.Time             `json:"next_check_at,omitempty"`
	LeaseSeconds   int                    `json:"lease_seconds,omitempty"`
	RunningSince   *time.Time             `json:"running_since,omitempty"`
	// Handed is the message handed to it that has no turn of its own yet.
	Handed *handedPrompt `json:"handed,omitempty"`
}

type sessionRows struct {
	path string
	// found holds the rows read at start whose Session has not been found yet;
	// the watcher's mu guards it.
	found map[string]sessionRow
	// listed is set once the session host has listed its Sessions: only then
	// is a row whose Session is missing done with. Also under the watcher's mu.
	listed bool
	// mu orders the writes and guards written. It is taken before the
	// watcher's, never under it.
	mu      sync.Mutex
	written []byte
}

// KeepSessionRows keeps the Sessions' rows in path across restarts. Call it
// before the first poll.
func (w *Watcher) KeepSessionRows(path string) {
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("cannot read the Sessions' rows; they start empty", applog.Err(err))
	}
	found := map[string]sessionRow{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &found); err != nil {
			logger.Warn("cannot read the Sessions' rows; they start empty", applog.Err(err))
			found = map[string]sessionRow{}
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rows = &sessionRows{path: path, found: found, written: raw}
}

// restoreRowLocked gives a Session just found its row back. Callers hold mu.
func (w *Watcher) restoreRowLocked(worker *classifier.Worker) {
	if w.rows == nil {
		return
	}
	row, ok := w.rows.found[worker.ID]
	if !ok {
		return
	}
	delete(w.rows.found, worker.ID)
	worker.State, worker.Summary, worker.Note = row.State, row.Summary, row.Note
	worker.Phase, worker.Attention, worker.NeedsAttention = row.Phase, row.Attention, row.NeedsAttention
	worker.TaskClass, worker.EventKind, worker.DetailsJSON = row.TaskClass, row.EventKind, row.DetailsJSON
	worker.LastProgressAt, worker.ExpectedNextCheckAt, worker.LeaseSeconds = row.LastProgressAt, row.NextCheckAt, row.LeaseSeconds
	worker.RunningSince = row.RunningSince
	if row.Handed != nil {
		w.setHandedLocked(worker.ID, row.Handed)
	}
}

// keepRows writes the rows down when one changed. A delegated Worker's row,
// and any Session that reported progress, has something to lose; the rest is
// read off the terminal again.
func (w *Watcher) keepRows() {
	w.mu.RLock()
	rows := w.rows
	listed := rows != nil && rows.listed
	w.mu.RUnlock()
	if !listed {
		return
	}
	// Taken under the file's lock, so a later picture is never overwritten by
	// an earlier one.
	rows.mu.Lock()
	defer rows.mu.Unlock()
	kept := map[string]sessionRow{}
	w.mu.RLock()
	for id, worker := range w.workers {
		if worker.Hidden || worker.State == "" || !worker.Delegated && worker.LastProgressAt == nil {
			continue
		}
		kept[id] = sessionRow{
			State: worker.State, Summary: worker.Summary, Note: worker.Note,
			Phase: worker.Phase, Attention: worker.Attention, NeedsAttention: worker.NeedsAttention,
			TaskClass: worker.TaskClass, EventKind: worker.EventKind, DetailsJSON: worker.DetailsJSON,
			LastProgressAt: worker.LastProgressAt, NextCheckAt: worker.ExpectedNextCheckAt, LeaseSeconds: worker.LeaseSeconds,
			RunningSince: worker.RunningSince, Handed: w.handed[id],
		}
	}
	w.mu.RUnlock()
	raw, err := json.Marshal(kept)
	if err != nil || bytes.Equal(raw, rows.written) {
		return
	}
	if err := writeSessionRows(rows.path, raw); err != nil {
		logger.Warn("cannot keep the Sessions' rows", applog.Err(err))
		return
	}
	rows.written = raw
}

func writeSessionRows(path string, raw []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".session-rows-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(raw)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
