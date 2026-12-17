//go:build ghosttyvt && cgo && (linux || darwin)

package watcher

import (
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// endedHarness polls once so later polls supervise, as after startup.
func endedHarness(t *testing.T) *hostHarness {
	t.Helper()
	h := newHostHarness(t)
	h.w.poll()
	return h
}

func hostHas(t *testing.T, h *hostHarness, id string) bool {
	t.Helper()
	_, present, err := h.w.host().info(id)
	if err != nil {
		t.Fatal(err)
	}
	return present
}

// pollUntilGone polls until the host no longer has the Session and the
// watcher no longer lists it.
func pollUntilGone(t *testing.T, h *hostHarness, id string) {
	t.Helper()
	waitUntil(t, 10*time.Second, "Session "+id+" closed", func() bool {
		h.w.poll()
		return !hostHas(t, h, id) && h.w.GetWorker(id) == nil
	})
}

// A Session the person ended (exit, Ctrl-D: the shell exits) leaves the host
// and the list; the list hears it as a removal.
func TestPersonEndedSessionLeavesTheList(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command string
		labels  sessionLabels
	}{
		{"shell exit 0", "exec sh -c 'sleep 0.3; exit 0'", sessionLabels{}},
		{"shell Ctrl-D after a failed command", "exec sh -c 'sleep 0.3; exit 1'", sessionLabels{}},
		{"agent quit", "exec sh -c 'sleep 0.3; exit 0'", sessionLabels{executorID: "claude"}},
		{"agent Ctrl-C", "exec sh -c 'sleep 0.3; exit 130'", sessionLabels{executorID: "claude"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := endedHarness(t)
			events := h.w.Events()
			id := createHostSession(t, h.w, backendCreateSpec{name: "Mine", command: tc.command, labels: tc.labels})
			waitForHostInfo(t, h.w, id, func(info hostInfo) bool { return !info.Alive })
			removed := false
			waitUntil(t, 10*time.Second, "Session "+id+" closed", func() bool {
				h.w.poll()
				removed = removed || sawRemoval(events, id)
				return !hostHas(t, h, id) && h.w.GetWorker(id) == nil
			})
			if !removed && !sawRemoval(events, id) {
				t.Fatalf("no worker_removed for %s", id)
			}
		})
	}
}

// A person's Session that ended unexpectedly stays listed, failed, saying how
// it ended; closing it (Terminate) removes it.
func TestUnexpectedEndStaysListedUntilClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		start  string
		kill   bool
		status string
	}{
		{"agent error", "exec sh -c 'sleep 0.3; exit 1'", false, "exit code 1"},
		{"agent killed", "exec sleep 300", true, "signal kill"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := endedHarness(t)
			id := createHostSession(t, h.w, backendCreateSpec{name: "Agent", command: tc.start, labels: sessionLabels{executorID: "claude"}})
			info := waitForHostInfo(t, h.w, id, func(info hostInfo) bool { return info.PID > 0 })
			if tc.kill {
				if err := syscall.Kill(info.PID, syscall.SIGKILL); err != nil {
					t.Fatal(err)
				}
			}
			waitForHostInfo(t, h.w, id, func(info hostInfo) bool { return !info.Alive })
			for range 3 {
				h.w.poll()
				time.Sleep(50 * time.Millisecond)
			}
			worker := h.w.GetWorker(id)
			if !hostHas(t, h, id) || worker == nil {
				t.Fatalf("an unexpected end left the list: host %v worker %+v", hostHas(t, h, id), worker)
			}
			if worker.State != classifier.StateFailed || !strings.HasPrefix(worker.Summary, "Ended unexpectedly ("+tc.status+")") {
				t.Fatalf("state %s summary %q", worker.State, worker.Summary)
			}
			if err := h.w.KillSession(id); err != nil {
				t.Fatal(err)
			}
			pollUntilGone(t, h, id)
		})
	}
}

// One that ended unexpectedly is closed once it has been kept long enough.
func TestUnexpectedEndIsClosedAfterItIsKept(t *testing.T) {
	kept := unexpectedEndKept
	unexpectedEndKept = 0
	t.Cleanup(func() { unexpectedEndKept = kept })
	h := endedHarness(t)
	id := createHostSession(t, h.w, backendCreateSpec{name: "Agent", command: "exec sh -c 'sleep 0.3; exit 1'", labels: sessionLabels{executorID: "claude"}})
	waitForHostInfo(t, h.w, id, func(info hostInfo) bool { return !info.Alive })
	pollUntilGone(t, h, id)
}

// Delegated Workers and Brain's host keep their own lifecycle: an ended one
// is not closed here (its Work, or Brain's host recovery, needs it).
func TestEndedDelegatedAndHiddenSessionsAreKept(t *testing.T) {
	for _, tc := range []struct {
		name   string
		labels sessionLabels
	}{
		{"delegated", sessionLabels{delegated: true, executorID: "claude"}},
		{"Brain's host", sessionLabels{hidden: true, executorID: "claude"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := endedHarness(t)
			id := createHostSession(t, h.w, backendCreateSpec{name: "Kept", command: "exec sh -c 'sleep 0.3; exit 0'", labels: tc.labels})
			if tc.labels.delegated {
				h.w.mu.Lock()
				h.w.delegated[id] = true
				h.w.mu.Unlock()
			}
			waitForHostInfo(t, h.w, id, func(info hostInfo) bool { return !info.Alive })
			for range 3 {
				h.w.poll()
				time.Sleep(100 * time.Millisecond)
			}
			if !hostHas(t, h, id) {
				t.Fatalf("an ended %s Session was closed", tc.name)
			}
		})
	}
}

// The first inventory after startup closes nothing: only a supervised poll
// does, as with every other recovery.
func TestFirstInventoryClosesNoEndedSession(t *testing.T) {
	h := newHostHarness(t)
	id := createHostSession(t, h.w, backendCreateSpec{name: "Mine", command: "exec sh -c 'exit 0'"})
	waitForHostInfo(t, h.w, id, func(info hostInfo) bool { return !info.Alive })
	h.w.poll()
	time.Sleep(200 * time.Millisecond)
	if !hostHas(t, h, id) {
		t.Fatal("the first inventory closed an ended Session")
	}
	pollUntilGone(t, h, id)
}

func sawRemoval(events <-chan SessionEvent, id string) bool {
	for {
		select {
		case ev := <-events:
			if ev.Type == "worker_removed" && ev.WorkerID == id {
				return true
			}
		default:
			return false
		}
	}
}
