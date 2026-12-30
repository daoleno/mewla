package watcher

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// farLedger is a Work ledger that can be out of reach, as the one on another
// computer is, or slow to answer.
type farLedger struct {
	*fakeTurnLedger
	away atomic.Bool
	// hold keeps the answers about lent Sessions waiting until it is closed.
	hold chan struct{}
}

func (l *farLedger) Turn(sessionID string) (TurnSnapshot, bool, error) {
	if l.hold != nil && (sessionID == "waiting" || sessionID == "finished") {
		<-l.hold
	}
	if l.away.Load() {
		return TurnSnapshot{}, false, errors.New("that computer is not connected")
	}
	return l.fakeTurnLedger.Turn(sessionID)
}

func (l *farLedger) PendingInputAdmissions(sessionID string) ([]InputAdmission, error) {
	if l.away.Load() {
		return nil, errors.New("that computer is not connected")
	}
	return l.fakeTurnLedger.PendingInputAdmissions(sessionID)
}

// startedDaemon is Mewla started on a computer whose Sessions are panes.
func startedDaemon(rows string, ledger TurnLedger, panes ...sessionPane) *Watcher {
	w := New(time.Second)
	backend := useFakeSessionBackend(w, newFakeSessionBackend())
	backend.panes = panes
	for _, pane := range panes {
		backend.set(pane.target, fakeOwned)
	}
	w.snapshotProcesses = func() map[int]processInfo { return nil }
	w.SetTurnLedger(ledger)
	w.KeepSessionRows(rows)
	return w
}

// row is what the app and `worker list` show of a Session and a restart could
// lose.
type row struct {
	State                                          classifier.WorkerState
	Summary, Phase, Attention, EventKind, TaskKind string
	NeedsAttention                                 bool
	Lease                                          int
	LastProgress, NextCheck                        time.Time
}

func rowOf(t *testing.T, w *Watcher, id string) row {
	t.Helper()
	worker := w.GetWorker(id)
	if worker == nil {
		t.Fatalf("no Session %s", id)
	}
	at := func(value *time.Time) time.Time {
		if value == nil {
			return time.Time{}
		}
		return value.UTC()
	}
	return row{State: worker.State, Summary: worker.BrainSummary(), Phase: worker.Phase, Attention: worker.Attention,
		EventKind: worker.EventKind, TaskKind: worker.TaskClass, NeedsAttention: worker.NeedsAttention,
		Lease: worker.LeaseSeconds, LastProgress: at(worker.LastProgressAt), NextCheck: at(worker.ExpectedNextCheckAt)}
}

// 31 Dec 2026: each release restarts Mewla on every computer, and the idle
// Workers came back with no check-in, some as "unknown".
func TestARestartGivesEachSessionItsRowBack(t *testing.T) {
	rows := filepath.Join(t.TempDir(), "session-rows.json")
	ledger := &farLedger{fakeTurnLedger: newFakeTurnLedger()}
	accepted := time.Now().UTC().Add(-time.Hour)
	ledger.turns["waiting"] = TurnSnapshot{SessionID: "waiting", TurnID: "turn:1", Status: TurnRunning, AcceptedAt: accepted, Summary: "Both drafts wait for the train"}
	ledger.turns["finished"] = TurnSnapshot{SessionID: "finished", TurnID: "turn:2", Status: TurnDone, AcceptedAt: accepted, Summary: "Merged and checked"}
	panes := []sessionPane{
		{target: "waiting", name: "claude", cwd: "/tmp", delegated: true},
		{target: "finished", name: "claude", cwd: "/tmp", delegated: true},
		{target: "own", name: "claude", cwd: "/tmp"},
		{target: "quiet", name: "zsh", cwd: "/tmp"},
	}

	first := startedDaemon(rows, ledger, panes...)
	first.poll()
	for id, progress := range map[string]classifier.WorkerProgress{
		"waiting": {Status: "running", Phase: "verifying", Attention: "none", Summary: "Both drafts wait for the train", EventKind: "progress", TaskClass: "lasting_design", LeaseSeconds: 43200},
		"own":     {Status: "blocked", Phase: "working", Attention: "user_input", Summary: "Which branch?", EventKind: "needs_judgment"},
	} {
		if _, err := first.UpdateWorkerProgress(id, progress); err != nil {
			t.Fatalf("report %s: %v", id, err)
		}
	}
	first.poll()
	ids := []string{"waiting", "finished", "own"}
	before := map[string]row{}
	for _, id := range ids {
		before[id] = rowOf(t, first, id)
	}
	if got := before["waiting"]; got.State != classifier.StateRunning || got.Lease != 43200 || got.NextCheck.IsZero() {
		t.Fatalf("before the restart = %+v", got)
	}
	if before["finished"].State != classifier.StateDone || before["own"].State != classifier.StateBlocked {
		t.Fatalf("before the restart = %+v", before)
	}
	same := func(t *testing.T, w *Watcher, when string) {
		t.Helper()
		for _, id := range ids {
			if got := rowOf(t, w, id); got != before[id] {
				t.Errorf("%s, %s:\n got %+v\nwant %+v", when, id, got, before[id])
			}
		}
	}

	t.Run("its Work kept here", func(t *testing.T) {
		restarted := startedDaemon(rows, ledger, panes...)
		restarted.poll()
		same(t, restarted, "restarted")
		restarted.poll()
		same(t, restarted, "next poll")
	})

	t.Run("the computer keeping its Work out of reach", func(t *testing.T) {
		ledger.away.Store(true)
		defer ledger.away.Store(false)
		restarted := startedDaemon(rows, ledger, panes...)
		restarted.poll()
		same(t, restarted, "restarted")
		restarted.poll()
		same(t, restarted, "next poll")
		ledger.away.Store(false)
		restarted.poll()
		same(t, restarted, "reached again")
	})

	t.Run("lent, before the first look at it ends", func(t *testing.T) {
		held := &farLedger{fakeTurnLedger: ledger.fakeTurnLedger, hold: make(chan struct{})}
		restarted := startedDaemon(rows, held, panes...)
		restarted.SetLentOwner(func(id string) (string, string) {
			if id == "waiting" || id == "finished" {
				return "brain", "rw-" + id
			}
			return "", ""
		})
		defer func() {
			close(held.hold)
			if err := restarted.WaitForLentSnapshot(context.Background(), "brain"); err != nil {
				t.Error(err)
			}
			same(t, restarted, "once looked at")
		}()
		done := make(chan struct{})
		go func() { restarted.poll(); close(done) }()
		// "own" is this computer's: the poll that lists it does not wait for
		// the lent ones.
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the poll waited for the owner")
		}
		same(t, restarted, "restarted")
	})

	t.Run("no session host at the first look", func(t *testing.T) {
		unseen := startedDaemon(rows, ledger)
		backend := useFakeSessionBackend(unseen, newFakeSessionBackend())
		backend.listErr = ErrSessionHostGone
		unseen.poll()
		restarted := startedDaemon(rows, ledger, panes...)
		restarted.poll()
		same(t, restarted, "restarted")
	})

	t.Run("a Session that is gone is forgotten", func(t *testing.T) {
		restarted := startedDaemon(rows, ledger, panes[1:]...)
		restarted.poll()
		again := startedDaemon(rows, ledger, panes...)
		again.poll()
		if got := rowOf(t, again, "waiting"); got.Lease != 0 || !got.LastProgress.IsZero() {
			t.Fatalf("a closed Session's row came back: %+v", got)
		}
	})
}
