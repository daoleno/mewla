package watcher

import (
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// sleeperProbe is an agent that says its running turn sleeps.
type sleeperProbe struct {
	ProviderActivityProbe
	until time.Time
}

func (p *sleeperProbe) AsleepUntil(string) time.Time { return p.until }

// The person's own Session, which has no delegated turn, says until when its
// agent sleeps, tells clients when that changes, and counts the waking as a
// sign of life.
func TestAWorkingSessionSaysItsAgentSleeps(t *testing.T) {
	w := New(time.Second)
	w.SetActivityProbe(classifier.DefaultActivityProbe())
	probe := &sleeperProbe{ProviderActivityProbe: &scriptedProviderActivityProbe{}}
	w.providerActivityProbe = probe
	windows := []sessionPane{{target: "own:@1", name: "own", cwd: "/r", command: "codex", panePID: 111}}
	screen := "• Watching.\n\n◦ Working (12m 3s • esc to interrupt)\n\n› Ask Codex to do anything\n"
	codex := fakeProcess(111, sessionAStarted)
	codex.comm, codex.args = "codex", "codex"
	defer installFakePollSeams(w, windows, map[string]string{"own:@1": screen}, map[int]processInfo{111: codex})()

	w.poll()
	drainWatcherEvents(w)
	if got := w.GetWorker("own:@1"); got == nil || got.State != classifier.StateRunning || got.AsleepUntil != nil {
		t.Fatalf("awake = %+v", got)
	}
	until := time.Date(2026, 12, 24, 15, 40, 0, 0, time.UTC)
	for _, step := range []time.Time{until, {}} {
		probe.until = step
		w.poll()
		events := collectWatcherEvents(w)
		if len(events) != 1 || events[0].Type != "worker_metadata_change" {
			t.Fatalf("until %v: events = %+v", step, events)
		}
		got := events[0].Worker
		if step.IsZero() {
			if got.AsleepUntil != nil || got.AwakeSince == nil {
				t.Fatalf("woken = %+v", got)
			}
		} else if got.AsleepUntil == nil || !got.AsleepUntil.Equal(until) {
			t.Fatalf("asleep = %+v", got)
		}
	}
}
