package brain

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/applog/applogtest"
	"github.com/daoleno/mewla/daemon/classifier"
)

// offlineErr is what a call to a computer that is not connected returns.
type offlineErr struct{ name string }

func (e *offlineErr) Error() string {
	return e.name + " is not connected (last heard from Jan 2 15:04)"
}
func (e *offlineErr) OfflineComputer() string { return e.name }

// Completed Sessions on a computer that cannot be asked do not fail the pass
// and do not stop the cleanup of any other Session: the wait is said once,
// the startup reconciliation completes, and the next pass asks again.
func TestCleanupWaitsForAnOfflineComputerWithoutBlockingTheRest(t *testing.T) {
	logs := applogtest.Capture(t)
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	down := &offlineErr{name: "test-laptop"}
	fw := &refusingCleanupWatcher{
		fakeWatcher: &fakeWatcher{turnStore: store, sessions: map[string]*classifier.Worker{
			"%1": {ID: "%1", Delegated: true, State: classifier.StateDone},
			"%2": {ID: "%2", Delegated: true, State: classifier.StateDone},
			"%3": {ID: "%3", Delegated: true, State: classifier.StateDone},
		}},
		refuse: map[string]error{
			"%1": fmt.Errorf("kill: %w", errors.Join(down, errors.New("session liveness probe ambiguous"))),
			"%2": down,
		},
		calls: map[string]int{},
	}
	service := newTestService(t, store, fw, nil)
	for _, id := range []string{"%1", "%2", "%3"} {
		completeWorkOn(t, store, service, fw, id)
	}
	workers := []*classifier.Worker{{ID: "%1"}, {ID: "%2"}, {ID: "%3"}}

	complete, err := service.ReconcileSignalSystemStartup(workers, 8)
	if err != nil || !complete {
		t.Fatalf("an offline computer must not fail or hold up the startup pass: complete=%v err=%v", complete, err)
	}
	if len(fw.killed) != 1 || fw.killed[0] != "%3" {
		t.Fatalf("the Session on the reachable computer is cleaned up: %v", fw.killed)
	}
	for i := 0; i < 3; i++ {
		if err := service.ReconcileCompletedSessions(); err != nil {
			t.Fatalf("pass %d: %v", i, err)
		}
	}
	if fw.calls["%1"] != 4 || fw.calls["%2"] != 4 {
		t.Fatalf("every pass asks the offline computer again: %v", fw.calls)
	}
	if n := strings.Count(logs.String(), "wait for a computer that is not connected"); n != 1 {
		t.Fatalf("the wait is reported once, got %d:\n%s", n, logs.String())
	}
	if !strings.Contains(logs.String(), "computer=test-laptop") || !strings.Contains(logs.String(), "sessions=2") {
		t.Fatalf("the line names the computer and how many Sessions wait:\n%s", logs.String())
	}

	// The computer is back: the waiting Sessions are cleaned up and the end of
	// the wait is said once.
	delete(fw.refuse, "%1")
	delete(fw.refuse, "%2")
	if err := service.ReconcileCompletedSessions(); err != nil {
		t.Fatal(err)
	}
	if len(fw.killed) != 3 {
		t.Fatalf("all three cleaned up once the computer answers: %v", fw.killed)
	}
	if n := strings.Count(logs.String(), "no longer waits for a computer"); n != 1 {
		t.Fatalf("the end of the wait is reported once, got %d:\n%s", n, logs.String())
	}
}
