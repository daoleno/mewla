//go:build ghosttyvt && cgo && (linux || darwin)

package watcher

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// A restart as a computer has one: a new watcher on the same session host,
// whose Sessions and their programs kept running.
func TestARestartOnTheSameSessionHostGivesEachSessionItsRowBack(t *testing.T) {
	host := startInProcessHost(t)
	rows := filepath.Join(t.TempDir(), "session-rows.json")
	ledger := &farLedger{fakeTurnLedger: newFakeTurnLedger()}
	started := func() *Watcher {
		w := hostWatcher(t, host)
		w.SetTurnLedger(ledger)
		w.KeepSessionRows(rows)
		return w
	}

	first := started()
	worker := createHostSession(t, first, backendCreateSpec{name: "Worker", command: "exec sleep 300", labels: sessionLabels{executorID: "claude", delegated: true}})
	own := createHostSession(t, first, backendCreateSpec{name: "Mine", command: "exec sleep 300"})
	ledger.turns[worker] = TurnSnapshot{SessionID: worker, TurnID: "turn:1", Status: TurnRunning, AcceptedAt: time.Now().UTC().Add(-time.Minute), Summary: "Waiting for the train"}
	first.poll()
	for id, progress := range map[string]classifier.WorkerProgress{
		worker: {Status: "running", Phase: "verifying", Attention: "none", Summary: "Waiting for the train", EventKind: "progress", LeaseSeconds: 43200},
		own:    {Status: "done", Phase: "reporting", Attention: "done", Summary: "Backed up", EventKind: "done"},
	} {
		if _, err := first.UpdateWorkerProgress(id, progress); err != nil {
			t.Fatalf("report %s: %v", id, err)
		}
	}
	first.poll()
	want := map[string]row{worker: rowOf(t, first, worker), own: rowOf(t, first, own)}
	if want[worker].Lease != 43200 || want[own].State != classifier.StateDone {
		t.Fatalf("before the restart = %+v", want)
	}

	for name, away := range map[string]bool{"Work at hand": false, "Work out of reach": true} {
		t.Run(name, func(t *testing.T) {
			ledger.away.Store(away)
			defer ledger.away.Store(false)
			restarted := started()
			for range 3 {
				restarted.poll()
			}
			for id, expected := range want {
				if got := rowOf(t, restarted, id); got != expected {
					t.Errorf("%s:\n got %+v\nwant %+v", id, got, expected)
				}
			}
		})
	}
}
