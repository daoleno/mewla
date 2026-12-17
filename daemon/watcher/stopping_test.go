package watcher

import (
	"errors"
	"strings"
	"testing"
)

// 12-17 13:04: while the daemon drained its model relay for a restart, three
// Workers waiting on that drain were closed one after another. From the moment
// a stop or restart is asked for, a running Session stays: the close is
// refused as retryable, and nothing of the Session (its terminal, its
// resources) is touched.
func TestKillSessionKeepsARunningSessionWhileTheDaemonStops(t *testing.T) {
	unit := delegatedResourceUnit("abc123", "0123456789abcdef0123456789abcdef")
	manager := &fakeDelegatedResourceManager{boundTarget: "%7", boundUnit: unit}
	w := New(0)
	backend := useFakeSessionBackend(w, newFakeSessionBackend())
	backend.set("%7", fakeOwned)
	w.resources = manager

	w.SetStopping(true)
	err := w.KillSession("%7")
	if !errors.Is(err, ErrDaemonStopping) {
		t.Fatalf("close while stopping: %v, want ErrDaemonStopping", err)
	}
	if kills := backend.kills(); len(kills) != 0 {
		t.Fatalf("a running Session was closed while the daemon stopped: %v", kills)
	}
	if len(manager.released) != 0 {
		t.Fatalf("its resources were released while it runs: %v", manager.released)
	}

	// The daemon that comes back closes it when asked again.
	w.SetStopping(false)
	if err := w.KillSession("%7"); err != nil {
		t.Fatalf("close after the restart: %v", err)
	}
	if kills := backend.kills(); len(kills) != 1 || kills[0] != "%7" {
		t.Fatalf("kills=%v, want [%%7]", kills)
	}
}

// A Session whose program has ended runs nothing: closing it while the daemon
// stops loses nothing, so it is still allowed.
func TestKillSessionClosesAnEndedSessionWhileTheDaemonStops(t *testing.T) {
	w := New(0)
	backend := useFakeSessionBackend(w, newFakeSessionBackend())
	backend.set("%8", fakeOwned)
	backend.exited = map[string]int{"%8": 0}
	w.SetStopping(true)
	if err := w.KillSession("%8"); err != nil {
		t.Fatalf("close of an ended Session while stopping: %v", err)
	}
	if kills := backend.kills(); len(kills) != 1 {
		t.Fatalf("kills=%v", kills)
	}
}

// Every close names who asked for it, past the helpers that only pass it on.
func TestSessionCloseCallerNamesWhoAsked(t *testing.T) {
	got := askToCloseForTest()
	if !strings.Contains(got, "TestSessionCloseCallerNamesWhoAsked") {
		t.Fatalf("caller %q does not name the test that asked", got)
	}
	if strings.Contains(got, "runtime.") {
		t.Fatalf("caller %q names the runtime", got)
	}
}

// askToCloseForTest stands where KillSession calls sessionCloseCaller.
func askToCloseForTest() string { return sessionCloseCaller() }

// A close that goes through the watcher's input lock (KillCompletedSession,
// KillRestingSession, ReclaimIdleSession) still names who asked outside it.
func TestDescribeCloseCallerLooksPastTheWatchersOwnLock(t *testing.T) {
	const m = "github.com/daoleno/mewla/daemon/"
	got := describeCloseCaller([]string{
		"runtime.Callers",
		m + "watcher.(*Watcher).killOwnedSession.func1",
		m + "watcher.(*sessionInputOwner).serialized",
		m + "watcher.(*Watcher).killOwnedSession",
		m + "watcher.(*Watcher).KillCompletedSession",
		m + "brain.(*Service).reconcileCompletedSessionsWith.func1",
		m + "brain.(*Service).teardownSessionWith",
		m + "modelprofiles.TeardownSession",
		m + "brain.(*Service).reconcileCompletedSessionsWith",
		m + "brain.(*Service).reconcileCompletedSessionsPeriodic",
		m + "brain.(*Service).supervise",
	})
	want := "watcher.(*Watcher).killOwnedSession.func1 < brain.(*Service).reconcileCompletedSessionsWith.func1 < " +
		"brain.(*Service).reconcileCompletedSessionsWith < brain.(*Service).reconcileCompletedSessionsPeriodic"
	if got != want {
		t.Fatalf("caller\n got %s\nwant %s", got, want)
	}
}
