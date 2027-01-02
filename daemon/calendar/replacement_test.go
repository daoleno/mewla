package calendar

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
)

type pickedBrain struct {
	scheduledActionThreadRegistry
}

func (b *pickedBrain) HostModelAndEffort(executor string) (string, string) {
	if executor == "codex" {
		return "gpt-picked", "high"
	}
	return "claude-picked", "low"
}

func TestAutomaticScheduledActionFollowsBrainAtEachLaunch(t *testing.T) {
	runner, launches, _ := choiceRunner(t, "")
	brain := &pickedBrain{scheduledActionThreadRegistry{known: true, host: "claude"}}
	runner.Brain = brain
	for _, host := range []string{"claude", "codex"} {
		brain.host = host
		if err := runChoice(t, runner, Item{}); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(launches.spawnRoles, []string{"claude", "codex"}) ||
		!strings.Contains(launches.spawnCommands[0], "--model claude-picked --effort low") ||
		!strings.Contains(launches.spawnCommands[1], `--model gpt-picked -c 'model_reasoning_effort="high"'`) {
		t.Fatalf("launches = %q", launches.spawnCommands)
	}
}

type replacementWatcher struct {
	*stuckWatcher
	outages                      map[string]watcher.ProviderOutage
	reclaimed, probes, continued int
	answered                     bool
	busy                         bool
}

func (w *replacementWatcher) ProviderOutage(family string) (watcher.ProviderOutage, bool) {
	outage, down := w.outages[family]
	return outage, down
}

func (w *replacementWatcher) ProviderProbe(family string, _ time.Time) (bool, time.Time) {
	w.probes++
	_, down := w.outages[family]
	return !down, time.Time{}
}

func (w *replacementWatcher) SendInput(string, string) error {
	w.continued++
	return nil
}

func (w *replacementWatcher) SessionMayHaveActed(classifier.Worker, watcher.ProviderActivityObservation) bool {
	return w.answered
}

func (w *replacementWatcher) ReclaimIdleSession(string) error {
	if w.busy {
		return watcher.ErrSessionNotIdle
	}
	w.reclaimed++
	w.worker, w.presence = nil, watcher.SessionPresenceAbsent
	return nil
}

func TestKnownOutageUsesOnlyAnAvailableBrainAndKeepsNormalPriority(t *testing.T) {
	for _, tc := range []struct {
		name    string
		item    Item
		outages map[string]watcher.ProviderOutage
		want    string
	}{
		{"row", Item{}, nil, "--model row-model"},
		{"item", Item{ActionExecutor: "claude", ActionModel: "own-model"}, nil, "--model own-model"},
		{"row unavailable", Item{}, map[string]watcher.ProviderOutage{"claude": {CanSwitch: true}}, "--model gpt-picked"},
		{"item unavailable", Item{ActionExecutor: "claude", ActionModel: "own-model"}, map[string]watcher.ProviderOutage{"claude": {CanSwitch: true}}, "--model gpt-picked"},
		{"account", Item{}, map[string]watcher.ProviderOutage{"claude": {Kind: "account"}}, "--model row-model"},
		{"both unavailable", Item{}, map[string]watcher.ProviderOutage{"claude": {CanSwitch: true}, "codex": {CanSwitch: true}}, "--model row-model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner, launches, _ := choiceRunner(t, "| Scheduled action | claude | row-model | low |")
			runner.Brain = &pickedBrain{scheduledActionThreadRegistry{known: true, host: "codex"}}
			runner.Watcher = &replacementWatcher{outages: tc.outages}
			if err := runChoice(t, runner, tc.item); err != nil {
				t.Fatal(err)
			}
			if len(launches.spawnCommands) != 1 || !strings.Contains(launches.spawnCommands[0], tc.want) {
				t.Fatalf("launches = %q, want %q", launches.spawnCommands, tc.want)
			}
		})
	}
}

func replacementFixture(t *testing.T) (*Scheduler, *replacementWatcher, *scheduledActionLaunchRunner, *pickedBrain) {
	t.Helper()
	runner, launches, _ := choiceRunner(t, "")
	brain := &pickedBrain{scheduledActionThreadRegistry{known: true, host: "claude"}}
	runner.Brain = brain
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	due := now
	_, err = store.Create(Item{ID: "brief", Title: "Brief", Kind: KindScheduledAction, DueAt: &due, Timezone: "UTC",
		ActionExecutor: "claude", ActionModel: "own-model", ActionReasoning: "low", ActionInstruction: "brief", SourceThreadID: "thread", Recurrence: RecurrenceDaily})
	if err != nil {
		t.Fatal(err)
	}
	s := NewScheduler(store, runner)
	s.now, runner.Now = store.now, store.now
	if _, err := s.run(context.Background(), "brief", false); err != nil {
		t.Fatal(err)
	}
	w := &replacementWatcher{stuckWatcher: &stuckWatcher{
		worker:   &classifier.Worker{ID: "claude-scheduled", Command: "claude", State: classifier.StateDone, Delegated: true},
		presence: watcher.SessionPresencePresent,
		evidence: &watcher.ProviderActivityObservation{ID: "a1", Status: "failed", SettledAt: now.Add(time.Second),
			Error:              &watcher.ProviderActivityError{Code: "quota_exceeded"},
			TerminalActivities: []watcher.ProviderTerminalActivity{{ID: "a1", Status: "failed"}}},
	}, outages: map[string]watcher.ProviderOutage{"claude": {CanSwitch: true}}}
	runner.Watcher = w
	now = now.Add(time.Minute * 2)
	launches.newID = "codex-new"
	return s, w, launches, brain
}

func TestRefusedOccurrenceMovesToCurrentBrainOnceWithoutWaitingForOldProbe(t *testing.T) {
	for _, mode := range []string{"live", "gone", "busy", "first quota", "existing hold"} {
		t.Run(mode, func(t *testing.T) {
			s, w, launches, brain := replacementFixture(t)
			_, first := activeRun(t, s.store, "brief")
			if mode == "existing hold" {
				_, err := s.store.SetRunHold("brief", first.ID, &RunHold{Provider: "claude", Kind: "rate limit", Refused: []string{"a1"}, NoWork: true, Since: w.evidence.SettledAt})
				if err != nil {
					t.Fatal(err)
				}
			}
			if mode == "gone" {
				s.Tick(context.Background())
				w.worker = nil
				w.notReady = true
				w.presence = watcher.SessionPresenceAbsent
				brain.host = "codex"
				s.Tick(context.Background())
				w.notReady = false
				w.presence = watcher.SessionPresenceUnknown
				s.Tick(context.Background())
				if len(launches.spawnRoles) != 1 {
					t.Fatal("uncertain Session presence allowed another launch")
				}
				w.presence = watcher.SessionPresenceAbsent
			}
			brain.host = "codex"
			if mode == "busy" {
				w.busy = true
				s.Tick(context.Background())
				if len(launches.spawnRoles) != 1 || w.continued != 0 {
					t.Fatal("a busy Session was replayed or continued")
				}
				w.busy = false
			}
			if mode == "first quota" {
				w.outages = nil
			}
			probes := w.probes
			s.Tick(context.Background())
			item, run := activeRun(t, s.store, "brief")
			if len(item.Runs) != 1 || first.ID != run.ID || run.Held != nil || run.WorkID != first.WorkID || run.WorkerSession != "codex-new" ||
				run.Status != StatusRunning || item.ActionExecutor != "claude" || item.ActionModel != "own-model" ||
				!slices.Equal(launches.spawnRoles, []string{"claude", "codex"}) || !strings.Contains(launches.spawnCommands[1], "--model gpt-picked") ||
				(w.reclaimed == 1) != (mode != "gone") || w.continued != 0 || w.probes != probes {
				t.Fatalf("run %+v commands %q reclaimed %d continued %d probes %d", run, launches.spawnCommands, w.reclaimed, w.continued, w.probes)
			}
			// Even if the replacement vanishes immediately there is no stale
			// hold authorizing another start.
			s.Tick(context.Background())
			if len(launches.spawnRoles) != 2 {
				t.Fatalf("replacement replayed: %q", launches.spawnRoles)
			}
		})
	}
}

func TestRefusalCannotReplayWorkOrBypassAuthorization(t *testing.T) {
	for _, reason := range []string{"same", "prior answer", "partial turn", "missing history", "403", "policy", "changed Work", "expired", "continued"} {
		t.Run(reason, func(t *testing.T) {
			s, w, launches, brain := replacementFixture(t)
			brain.host = "codex"
			switch reason {
			case "same":
				brain.host = "claude"
			case "prior answer":
				w.evidence.TerminalActivities = append(w.evidence.TerminalActivities, watcher.ProviderTerminalActivity{ID: "answered"})
			case "partial turn":
				w.answered = true
			case "missing history":
				w.evidence.TerminalActivities = nil
			case "403":
				w.evidence.Error.HTTPStatus = 403
			case "policy":
				w.evidence.Error = &watcher.ProviderActivityError{Code: "permission_error", HTTPStatus: 503}
			case "expired":
				s.now = func() time.Time { return w.evidence.SettledAt.Add(heldRunWindow) }
			case "continued":
				brain.host = "claude"
				w.outages = nil
				s.Tick(context.Background())
				if w.continued != 1 {
					t.Fatalf("continues %d", w.continued)
				}
				brain.host = "codex"
			case "changed Work":
				item, run := activeRun(t, s.store, "brief")
				runner := s.runner.(*WorkRunner)
				work, err := runner.readCurrentScheduledWork(item, run)
				if err != nil {
					t.Fatal(err)
				}
				work.Body += "already acted\n"
				if _, err := runner.Store.Write(work, time.Time{}); err != nil {
					t.Fatal(err)
				}
			}
			s.Tick(context.Background())
			if reason != "same" {
				w.worker = nil
				w.presence = watcher.SessionPresenceAbsent
				s.Tick(context.Background())
			}
			if len(launches.spawnRoles) != 1 || w.reclaimed != 0 {
				t.Fatalf("replayed after %s: %q, reclaimed %d", reason, launches.spawnRoles, w.reclaimed)
			}
		})
	}
}
