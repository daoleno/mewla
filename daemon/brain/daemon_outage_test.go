package brain

import (
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/downtime"
)

// A daemon back after an unclean death tells Brain once: when, why, and what
// each Work did since (the event of 12-01 that Brain had to piece together).
func TestDaemonOutageTellsBrainOnceWhatResumedAndWhatDidNot(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetChatState(ChatState{ThreadID: "outage-test-thread"}); err != nil {
		t.Fatal(err)
	}
	service := newTestService(t, store, &fakeWatcher{}, nil)
	started := time.Now().UTC()
	resumed := createSignalTestWork(t, store, "Release v0.4.40", "worker-a")
	lost := createSignalTestWork(t, store, "Look over the windows install", "worker-b")
	for _, event := range []WorkEvent{
		{WorkID: resumed.ID, Kind: workEventKindAutoResumed, DedupeKey: "a", Summary: "Automatic resume 1", CreatedAt: started.Add(30 * time.Second)},
		{WorkID: lost.ID, Kind: "turn_lost", DedupeKey: "b", Summary: "No sign of work", CreatedAt: started.Add(10 * time.Second)},
		// Before this daemon started: not this outage's.
		{WorkID: resumed.ID, Kind: "turn_lost", DedupeKey: "c", Summary: "old", CreatedAt: started.Add(-time.Hour)},
	} {
		if _, err := store.appendWorkAuditEvent(event); err != nil {
			t.Fatal(err)
		}
	}
	from := started.Add(-113 * time.Minute)
	outage := downtime.Outage{From: from, To: started, PID: 42, Unit: "tmux-spawn-x.scope",
		Cause: "out of memory: the kernel killed chrome (pid 7) in Mewla's systemd unit tmux-spawn-x.scope, and systemd stopped the whole unit", Killed: []string{"chrome (pid 7)"}}
	_ = service.RouteDaemonOutage(outage, started)
	_ = service.RouteDaemonOutage(outage, started) // a second call is the same event
	events, err := store.ListWorkEvents(daemonOutageWorkPrefix + from.Format("20060102T150405Z"))
	if err != nil {
		t.Fatal(err)
	}
	var found []WorkEvent
	for _, event := range events {
		if event.Kind == "daemon_down" {
			found = append(found, event)
		}
	}
	if len(found) != 1 || !found[0].Actionable {
		t.Fatalf("daemon_down events = %+v", events)
	}
	summary := found[0].Summary
	for _, want := range []string{"Mewla was down", "(1 h 53 min)", "out of memory", "Not resumed (1): Look over the windows install.", "Resumed by themselves (1): Release v0.4.40."} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary misses %q:\n%s", want, summary)
		}
	}
}
