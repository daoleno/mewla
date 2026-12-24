package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/agentevents/codex"
	"github.com/daoleno/mewla/daemon/applog/applogtest"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/codexctl"
	"github.com/daoleno/mewla/daemon/server"
	"github.com/daoleno/mewla/daemon/watcher"
)

// persistentWorker is a delegated Worker whose turn runs in Persistent mode.
func persistentWorker(t *testing.T, socket string, reportedDone *time.Time) (*codexEvents, *codexSession) {
	t.Helper()
	events := newCodexEvents(context.Background(), agentevents.NewHub())
	events.doneAt = func(string) (time.Time, bool) {
		if reportedDone == nil {
			return time.Time{}, false
		}
		return *reportedDone, true
	}
	client, err := codexctl.Open(context.Background(), socket, codexctl.DialOptions{ClientName: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	mapper := codex.NewMapper("w")
	s := &codexSession{owner: events, workerID: "w", socket: socket, cancel: func() {}, mapper: mapper, client: client, thread: "t-1"}
	events.sessions["w"] = s
	return events, s
}

func (s *codexSession) feed(t *testing.T, at time.Time, method string, params any) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	s.publish(s.mapper.Notification(method, raw, at)...)
	s.persistentStep(context.Background(), method, raw)
}

type m = map[string]any

func prompt(turn string) m {
	return m{"threadId": "t-1", "turnId": turn, "item": m{"type": "userMessage", "id": "u-" + turn, "content": []m{{"type": "text", "text": "go"}}}}
}

func sleepItem(at time.Time) m {
	return m{"threadId": "t-1", "turnId": "turn-1", "item": m{"type": "sleep", "id": "s1", "durationMs": 3600000, "startedAtMs": at.UnixMilli(), "completedAtMs": nil}}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal(what)
}

func TestPersistentModeEndsWithTheWork(t *testing.T) {
	// On the level an ordinary launch gets: the configured one, else the
	// model's default (also when the configuration names one it has not).
	for configured, want := range map[string]string{"high": "gpt-6-luna/high", "": "gpt-6-luna/medium", "persistent": "gpt-6-luna/medium", "retired": "gpt-6-luna/medium"} {
		t.Run("configured "+configured, func(t *testing.T) { testPersistentModeEnds(t, configured, want) })
	}
}

func testPersistentModeEnds(t *testing.T, configured, want string) {
	thread := startFakeCodexThread(t)
	thread.effort, thread.config = "persistent", configured
	at := time.Now().UTC().Add(-time.Minute)
	done := at.Add(30 * time.Second)
	_, s := persistentWorker(t, thread.socket, &done)
	s.feed(t, at, "thread/started", m{"thread": m{"id": "t-1"}})
	s.feed(t, at, "turn/started", m{"threadId": "t-1", "turn": m{"id": "turn-1"}})
	s.feed(t, at, "item/started", prompt("turn-1"))
	s.feed(t, done.Add(time.Second), "turn/completed", m{"threadId": "t-1", "turn": m{"id": "turn-1", "status": "completed"}})
	eventually(t, "the thread stayed in Persistent mode", func() bool {
		got := thread.applied()
		return len(got) == 1 && got[0] == want
	})
}

func TestPersistentModeStaysWhileTheWorkIsNotDone(t *testing.T) {
	thread := startFakeCodexThread(t)
	thread.effort = "persistent"
	at := time.Now().UTC().Add(-time.Minute)
	before := at.Add(-time.Second)
	for name, done := range map[string]*time.Time{"no report": nil, "told more since": &before} {
		_, s := persistentWorker(t, thread.socket, done)
		s.feed(t, at, "thread/started", m{"thread": m{"id": "t-1"}})
		s.feed(t, at, "turn/started", m{"threadId": "t-1", "turn": m{"id": "turn-1"}})
		s.feed(t, at, "item/started", prompt("turn-1"))
		s.feed(t, at, "item/started", sleepItem(at))
		s.feed(t, at.Add(time.Second), "turn/completed", m{"threadId": "t-1", "turn": m{"id": "turn-1", "status": "completed"}})
		time.Sleep(100 * time.Millisecond)
		if got := thread.applied(); len(got) != 0 {
			t.Fatalf("%s: settings changed: %v", name, got)
		}
	}
}

// An agent that reported its work done and then sleeps would go on beyond its
// brief.
func TestASleepAfterTheWorkIsDoneEndsTheTurn(t *testing.T) {
	app, socket := startStopAppServer(t, nil, 0)
	at := time.Now().UTC().Add(-time.Minute)
	done := at.Add(30 * time.Second)
	_, s := persistentWorker(t, socket, &done)
	s.feed(t, at, "thread/started", m{"thread": m{"id": "t-1"}})
	s.feed(t, at, "turn/started", m{"threadId": "t-1", "turn": m{"id": "turn-1"}})
	s.feed(t, at, "item/started", prompt("turn-1"))
	// A short wait in ordinary work is left alone.
	s.feed(t, done.Add(time.Second), "item/started", sleepItem(done))
	time.Sleep(100 * time.Millisecond)
	if methods, _ := app.calls(); slices.Contains(methods, "turn/interrupt") {
		t.Fatal("an ordinary turn's wait was ended")
	}
	s.feed(t, done.Add(time.Second), "thread/settings/updated", m{"threadId": "t-1", "threadSettings": m{"effort": "persistent"}})
	s.feed(t, done.Add(2*time.Second), "item/started", sleepItem(done))
	eventually(t, "the turn was not ended", func() bool {
		methods, params := app.calls()
		for i, method := range methods {
			if method == "turn/interrupt" && params[i]["turnId"] == "turn-1" {
				return true
			}
		}
		return false
	})
}

// After a daemon restart nothing names a sleeping turn but the thread the
// attach returns: a Stop must still reach it, and the Session still says until
// when it sleeps.
func TestAStopReachesATurnThatSleepsThroughARestart(t *testing.T) {
	app, socket := startStopAppServer(t, []codexctl.BackgroundTerminal{{ItemID: "c1", ProcessID: "7", Command: "serve"}}, 0)
	events, s := persistentWorker(t, socket, nil)
	now := time.Now().UTC().Truncate(time.Second)
	s.feed(t, now, "thread/started", m{"thread": m{"id": "t-1"}})
	resumed, _ := json.Marshal(m{"thread": m{"id": "t-1", "turns": []m{
		{"id": "old", "status": "completed", "items": []m{}},
		{"id": "turn-1", "status": "inProgress", "startedAt": now.Add(-time.Hour).Unix(), "items": []m{
			{"type": "userMessage", "id": "u1"},
			{"type": "commandExecution", "id": "c1", "status": "inProgress", "command": "serve"},
			{"type": "sleep", "id": "s0", "durationMs": 1000, "startedAtMs": now.Add(-time.Hour).UnixMilli(), "completedAtMs": now.Add(-59 * time.Minute).UnixMilli()},
			{"type": "sleep", "id": "s1", "durationMs": 3600000, "startedAtMs": now.Add(-10 * time.Minute).UnixMilli(), "completedAtMs": nil},
		}}}}})
	s.mapper.SetEffort("persistent")
	s.publish(s.mapper.Resumed(resumed, now)...)
	s.noteResumedCommands(resumed, s.mapper.Turn())

	probe := newEventActivityProbe(events.hub, transcriptProbe{watcher.ProviderActivityObservation{
		ProbeState: watcher.ProbeStateOK, Status: "running", ID: "rollout:activity:turn-1", AdmissionID: "e1", InputSHA256: "digest"}})
	got := probe.ObserveProviderActivity(classifier.Worker{ID: "w"}, now)
	until := now.Add(50 * time.Minute)
	if got.ID != "turn-1" || got.Status != "running" || !got.StartedAt.Equal(now.Add(-time.Hour)) || !got.AsleepUntil.Equal(until) || got.InputSHA256 != "digest" {
		t.Fatalf("observation = %+v", got)
	}
	if !got.Lively(now.Add(45*time.Minute), 10*time.Minute) || got.Lively(now.Add(61*time.Minute), 10*time.Minute) {
		t.Fatal("a sleeping turn is alive until its sleep is well over")
	}
	if at := probe.AsleepUntil("w"); !at.Equal(until) {
		t.Fatalf("asleep until %v", at)
	}

	if handled, err := events.interrupt("w"); !handled || err != nil {
		t.Fatalf("interrupt = %v, %v", handled, err)
	}
	methods, params := app.calls()
	interrupted, ended := false, false
	for i, method := range methods {
		interrupted = interrupted || method == "turn/interrupt" && params[i]["turnId"] == "turn-1"
		ended = ended || method == "thread/backgroundTerminals/terminate" && params[i]["processId"] == "7"
	}
	if !interrupted || !ended {
		t.Fatalf("calls = %v", methods)
	}

	// A message wakes it; the same turn goes on.
	s.feed(t, now, "item/completed", m{"threadId": "t-1", "turnId": "turn-1", "item": m{"type": "sleep", "id": "s1", "durationMs": 3600000, "startedAtMs": now.UnixMilli(), "completedAtMs": now.UnixMilli()}})
	if at := probe.AsleepUntil("w"); !at.IsZero() {
		t.Fatalf("still asleep until %v", at)
	}
}

// failures collects what Mewla says in the Session's thread.
func failures(events *codexEvents) func() string {
	lines := make(chan string, 8)
	events.hub.OnMewlaLine(func(e agentevents.Event) { lines <- e.Failure })
	return func() string {
		select {
		case line := <-lines:
			return line
		case <-time.After(5 * time.Second):
			return ""
		}
	}
}

// When Mewla cannot end the turn or the mode, the Session says so and why: the
// agent goes on, or the next message starts another day-long turn.
func TestWhatCannotBeEndedIsSaidOnTheSession(t *testing.T) {
	app, socket := startStopAppServer(t, nil, 0)
	at := time.Now().UTC().Add(-time.Minute)
	done := at.Add(30 * time.Second)
	events, s := persistentWorker(t, socket, &done)
	said := failures(events)
	log := applogtest.Capture(t)
	app.mu.Lock()
	app.refuse = map[string]string{"turn/interrupt": "no such turn", "thread/resume": "rollout is gone"}
	app.mu.Unlock()
	s.feed(t, at, "thread/started", m{"thread": m{"id": "t-1"}})
	s.feed(t, at, "thread/settings/updated", m{"threadId": "t-1", "threadSettings": m{"effort": "persistent"}})
	s.feed(t, at, "turn/started", m{"threadId": "t-1", "turn": m{"id": "turn-1"}})
	s.feed(t, at, "item/started", prompt("turn-1"))
	s.feed(t, done.Add(time.Second), "item/started", sleepItem(done))
	if line := said(); !strings.Contains(line, "could not be ended and goes on") || !strings.Contains(line, "no such turn") {
		t.Fatalf("said %q", line)
	}
	if strings.Contains(log.String(), "its turn was ended") {
		t.Fatalf("the log says it ended: %s", log.String())
	}
	s.feed(t, done.Add(2*time.Second), "turn/completed", m{"threadId": "t-1", "turn": m{"id": "turn-1", "status": "completed"}})
	if line := said(); !strings.Contains(line, "Persistent mode is still on") || !strings.Contains(line, "rollout is gone") {
		t.Fatalf("said %q", line)
	}
}

// The turn may end while no daemon runs: the mode ends when one is back.
func TestPersistentModeEndsAfterATurnNobodySawEnd(t *testing.T) {
	thread := startFakeCodexThread(t)
	thread.effort, thread.config = "persistent", "high"
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	events := newCodexEvents(ctx, agentevents.NewHub())
	events.doneAt = func(string) (time.Time, bool) { return time.Now().Add(-time.Minute), true }
	events.start("w", thread.socket, "/work")
	eventually(t, "the thread stayed in Persistent mode", func() bool { return slices.Equal(thread.applied(), []string{"gpt-6-luna/high"}) })
}

// A model or level the person picked during the turn is theirs: ending the
// mode does not undo it.
func TestEndingTheModeLeavesThePersonsPick(t *testing.T) {
	thread := startFakeCodexThread(t)
	thread.effort = "persistent"
	at := time.Now().UTC().Add(-time.Minute)
	events, s := persistentWorker(t, thread.socket, &at)
	events.later.poll = time.Hour
	s.feed(t, at, "thread/started", m{"thread": m{"id": "t-1"}})
	s.feed(t, at, "turn/started", m{"threadId": "t-1", "turn": m{"id": "turn-1"}})
	events.later.hold("w", server.AgentChoice{Model: "gpt-6-sol", Effort: "low"}, func(context.Context) error { return nil })
	s.endPersistent(context.Background())
	if got := thread.applied(); len(got) != 0 {
		t.Fatalf("settings changed: %v", got)
	}
}

type transcriptProbe struct {
	observation watcher.ProviderActivityObservation
}

func (p transcriptProbe) ObserveProviderActivity(classifier.Worker, time.Time) watcher.ProviderActivityObservation {
	return p.observation
}
func (transcriptProbe) ForgetProviderActivity(string) {}
