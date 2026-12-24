package agentevents

import (
	"context"
	"errors"
	"testing"
	"time"
)

var t0 = time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)

func TestHubTracksATurnFromStartToFinish(t *testing.T) {
	h := NewHub()
	h.Publish(Event{WorkerID: "w", Kind: KindBound, Binding: &Binding{ConversationID: "c1", By: "launch"}})
	h.Publish(Event{WorkerID: "w", Kind: KindTurnStarted, TurnID: "t1", At: t0})
	h.Publish(Event{WorkerID: "w", Kind: KindProgress, At: t0.Add(time.Second)})
	s, ok := h.State("w")
	if !ok || !s.Bound || s.Binding.ConversationID != "c1" || s.Current == nil || s.Current.Status != TurnRunning ||
		!s.Current.ProgressAt.Equal(t0.Add(time.Second)) {
		t.Fatalf("running state = %+v", s)
	}
	h.Publish(Event{WorkerID: "w", Kind: KindTurnFinished, TurnID: "t1", Status: TurnCompleted, At: t0.Add(2 * time.Second)})
	s, _ = h.State("w")
	if s.Current.Status != TurnCompleted || !s.Current.StartedAt.Equal(t0) || !s.Current.SettledAt.Equal(t0.Add(2*time.Second)) ||
		len(s.Terminals) != 1 || s.Terminals[0].ID != "t1" {
		t.Fatalf("finished state = %+v / %+v", s.Current, s.Terminals)
	}
}

func TestHubTreatsARetriedFailureAsProgress(t *testing.T) {
	h := NewHub()
	h.Publish(Event{WorkerID: "w", Kind: KindTurnStarted, TurnID: "t1", At: t0})
	h.Publish(Event{WorkerID: "w", Kind: KindTurnFinished, TurnID: "t1", Status: TurnFailed, At: t0.Add(time.Second),
		Error: &TurnError{Class: ErrorNetwork, HTTPStatus: 404, WillRetry: true}})
	s, _ := h.State("w")
	if s.Current.Status != TurnRunning || s.Current.Error == nil || len(s.Terminals) != 0 {
		t.Fatalf("a retried failure ended the turn: %+v", s.Current)
	}
	h.Publish(Event{WorkerID: "w", Kind: KindTurnFinished, TurnID: "t1", Status: TurnFailed, At: t0.Add(2 * time.Second),
		Error: &TurnError{Class: ErrorNetwork, HTTPStatus: 404}})
	s, _ = h.State("w")
	if s.Current.Status != TurnFailed || s.Current.Error.HTTPStatus != 404 || len(s.Terminals) != 1 {
		t.Fatalf("final failure = %+v", s.Current)
	}
}

func TestHubKeepsPendingApprovalsUntilResolved(t *testing.T) {
	h := NewHub()
	h.Publish(Event{WorkerID: "w", Kind: KindApprovalRequest, Approval: &Approval{ID: "a1", Options: []ApprovalOption{{ID: "accept", Scope: "once"}}}})
	h.Publish(Event{WorkerID: "w", Kind: KindApprovalRequest, Approval: &Approval{ID: "a2"}})
	if s, _ := h.State("w"); len(s.Approvals) != 2 {
		t.Fatalf("approvals = %+v", s.Approvals)
	}
	h.Publish(Event{WorkerID: "w", Kind: KindApprovalResolved, ApprovalID: "a1", By: "agent-ui"})
	if s, _ := h.State("w"); len(s.Approvals) != 1 || s.Approvals[0].ID != "a2" {
		t.Fatalf("approvals = %+v", s.Approvals)
	}
}

func TestHubAdmissionCursorIncreases(t *testing.T) {
	h := NewHub()
	h.Publish(Event{WorkerID: "w", Kind: KindUserMessage, ID: "m1", InputSHA256: "aa", At: t0})
	h.Publish(Event{WorkerID: "w", Kind: KindUserMessage, ID: "m2", InputSHA256: "bb", At: t0.Add(time.Second)})
	s, _ := h.State("w")
	if s.Admission == nil || s.Admission.ID != "m2" || s.Admission.Cursor != 2 || s.Admission.InputSHA256 != "bb" {
		t.Fatalf("admission = %+v", s.Admission)
	}
}

func TestHubSubscriberMissesEventsInsteadOfBlocking(t *testing.T) {
	h := NewHub()
	ch, cancel := h.Subscribe("w")
	defer cancel()
	for i := 0; i < 200; i++ {
		h.Publish(Event{WorkerID: "w", Kind: KindProgress, At: t0.Add(time.Duration(i) * time.Millisecond)})
	}
	if got := len(ch); got != 64 {
		t.Fatalf("buffered %d events, want the bound of 64", got)
	}
	s, _ := h.State("w")
	if !s.LastEvent.Equal(t0.Add(199 * time.Millisecond)) {
		t.Fatalf("state missed events a subscriber dropped: %v", s.LastEvent)
	}
}

func TestHubExitDisconnects(t *testing.T) {
	h := NewHub()
	h.SetConnected("w", true)
	code := 1
	h.Publish(Event{WorkerID: "w", Kind: KindExit, ExitCode: &code})
	s, _ := h.State("w")
	if !s.Exited || s.Connected || s.ExitCode == nil || *s.ExitCode != 1 {
		t.Fatalf("state = %+v", s)
	}
	h.Forget("w")
	if _, ok := h.State("w"); ok {
		t.Fatal("forgotten worker still known")
	}
}

func TestAskWaitsForADecisionAndRefusesALateOne(t *testing.T) {
	h := NewHub()
	got := make(chan Decision, 1)
	go func() {
		d, ok := h.Ask(context.Background(), "w", Approval{ID: "a1"}, t0)
		if !ok {
			t.Error("ask was not decided")
		}
		got <- d
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if s, _ := h.State("w"); len(s.Approvals) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("approval was never published")
		}
		time.Sleep(time.Millisecond)
	}
	if err := h.Decide("w", "a1", "allow", t0); err != nil {
		t.Fatal(err)
	}
	if d := <-got; d.OptionID != "allow" || d.By != "mewla" {
		t.Fatalf("decision = %+v", d)
	}
	if err := h.Decide("w", "a1", "deny", t0); !errors.Is(err, ErrNoSuchApproval) {
		t.Fatalf("late decision err = %v", err)
	}
	if err := h.Decide("w", "nope", "allow", t0); !errors.Is(err, ErrNoSuchApproval) {
		t.Fatalf("unknown approval err = %v", err)
	}
}

func TestAskGivesUpWhenTheContextEndsAndLeavesNothingPending(t *testing.T) {
	h := NewHub()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, ok := h.Ask(ctx, "w", Approval{ID: "a1"}, t0); ok {
		t.Fatal("ask reported a decision")
	}
	if s, _ := h.State("w"); len(s.Approvals) != 0 {
		t.Fatalf("approvals = %+v", s.Approvals)
	}
}

func TestProgressAfterARequestMeansTheAgentAnsweredItselfElsewhere(t *testing.T) {
	h := NewHub()
	h.Publish(Event{WorkerID: "w", Kind: KindApprovalRequest, Approval: &Approval{ID: "a1"}})
	h.Publish(Event{WorkerID: "w", Kind: KindProgress, At: t0})
	if s, _ := h.State("w"); len(s.Approvals) != 0 {
		t.Fatalf("approvals = %+v", s.Approvals)
	}
}

type fakeAdapter struct{}

func (fakeAdapter) Descriptor() Descriptor {
	return Descriptor{Provider: "fake", Capabilities: map[Capability]Level{CapApprove: LevelHook, CapEvents: LevelHook}}
}
func (fakeAdapter) PrepareLaunch(c string) (Launch, error) { return Launch{Command: c}, nil }

func TestRegistryLevelsFallBackUntilTheAdapterIsConnected(t *testing.T) {
	r := NewRegistry()
	r.Register("fake", fakeAdapter{})
	if got := r.Levels("fake", false); got["approve"] != "keystroke" || got["events"] != "file" {
		t.Fatalf("unconnected levels = %v", got)
	}
	if got := r.Levels("fake", true); got["approve"] != "hook" || got["events"] != "hook" {
		t.Fatalf("connected levels = %v", got)
	}
	if got := r.Levels("other", true); got["approve"] != "keystroke" {
		t.Fatalf("an agent without an adapter must be described as unadapted: %v", got)
	}
}

func TestHubSaysWhenAWorkersPendingApprovalsChange(t *testing.T) {
	h := NewHub()
	var changed []string
	h.OnApprovalsChanged(func(id string) { changed = append(changed, id) })
	now := time.Now()
	h.Publish(Event{WorkerID: "w", Kind: KindTurnStarted, At: now, TurnID: "t"})
	h.Publish(Event{WorkerID: "w", Kind: KindApprovalRequest, At: now, Approval: &Approval{ID: "a1"}})
	h.Publish(Event{WorkerID: "w", Kind: KindProgress, At: now})
	h.Publish(Event{WorkerID: "w", Kind: KindProgress, At: now})
	if len(changed) != 2 || changed[0] != "w" {
		t.Fatalf("changes = %v, want one for the request and one for the agent moving on without it", changed)
	}
}

func TestHubAnnouncesABindingThatMoved(t *testing.T) {
	h := NewHub()
	var moved []string
	h.OnBound(func(workerID string) { moved = append(moved, workerID) })
	bind := func(id, ref, by string) {
		h.Publish(Event{WorkerID: "w", Kind: KindBound, Binding: &Binding{ConversationID: id, Ref: ref, By: by}})
	}
	bind("c1", "/t/c1.jsonl", "launch")
	bind("c1", "/t/c1.jsonl", "agent") // same conversation, learned another way
	h.Publish(Event{WorkerID: "w", Kind: KindProgress, At: t0})
	bind("c2", "/t/c2.jsonl", "agent") // /clear
	bind("c2", "/t/c2-moved.jsonl", "agent")
	if len(moved) != 3 {
		t.Fatalf("announced %d times, want first binding, clear and transcript move: %v", len(moved), moved)
	}
}

// A sub-agent's request is settled by that sub-agent moving on, not by the
// Worker's own agent, which carries on or ends its turn while a background
// sub-agent waits at its prompt.
func TestHubKeepsASubAgentApprovalWhenTheWorkersOwnAgentMoves(t *testing.T) {
	h := NewHub()
	h.Publish(Event{WorkerID: "w", Kind: KindTurnStarted, TurnID: "t1", At: t0})
	h.Publish(Event{WorkerID: "w", Kind: KindApprovalRequest, At: t0, Approval: &Approval{ID: "sub", AgentID: "agent-1"}})
	h.Publish(Event{WorkerID: "w", Kind: KindApprovalRequest, At: t0, Approval: &Approval{ID: "main"}})

	h.Publish(Event{WorkerID: "w", Kind: KindProgress, At: t0.Add(time.Second)})
	if s, _ := h.State("w"); len(s.Approvals) != 1 || s.Approvals[0].ID != "sub" {
		t.Fatalf("the Worker's own progress settled the wrong requests: %+v", s.Approvals)
	}
	h.Publish(Event{WorkerID: "w", Kind: KindTurnFinished, TurnID: "t1", Status: TurnCompleted, At: t0.Add(2 * time.Second)})
	if s, _ := h.State("w"); len(s.Approvals) != 1 {
		t.Fatalf("the Worker's turn ending dropped a waiting sub-agent: %+v", s.Approvals)
	}
	h.Publish(Event{WorkerID: "w", Kind: KindProgress, AgentID: "other-agent", At: t0.Add(3 * time.Second)})
	if s, _ := h.State("w"); len(s.Approvals) != 1 {
		t.Fatalf("another sub-agent's progress settled the request: %+v", s.Approvals)
	}
	h.Publish(Event{WorkerID: "w", Kind: KindProgress, AgentID: "agent-1", At: t0.Add(4 * time.Second)})
	if s, _ := h.State("w"); len(s.Approvals) != 0 {
		t.Fatalf("the sub-agent moved on but its request stayed: %+v", s.Approvals)
	}
}

// What the agent says it started is the Worker's activity for as long as its
// turn runs: a started tool call never settles a decision another call waits
// on, and nothing stays over from the turn before.
func TestHubKeepsTheActivityOfTheRunningTurnOnly(t *testing.T) {
	h := NewHub()
	h.Publish(Event{WorkerID: "w", Kind: KindActivity, Activity: "Bash ls", At: t0})
	if s, _ := h.State("w"); s.Activity != "" {
		t.Fatalf("activity outside a turn = %q", s.Activity)
	}
	h.Publish(Event{WorkerID: "w", Kind: KindTurnStarted, TurnID: "t1", At: t0})
	h.Publish(Event{WorkerID: "w", Kind: KindApprovalRequest, Approval: &Approval{ID: "a1"}})
	h.Publish(Event{WorkerID: "w", Kind: KindActivity, Activity: "Bash curl -sI https://example.org", ActivityTool: "Bash", ActivitySummary: "curl -sI https://example.org", At: t0.Add(time.Second)})
	s, _ := h.State("w")
	if s.Activity != "Bash curl -sI https://example.org" || s.ActivityTool != "Bash" || s.ActivitySummary != "curl -sI https://example.org" || len(s.Approvals) != 1 {
		t.Fatalf("running turn: activity=%q approvals=%+v", s.Activity, s.Approvals)
	}
	h.Publish(Event{WorkerID: "w", Kind: KindTurnFinished, TurnID: "t1", Status: TurnCompleted, At: t0.Add(2 * time.Second)})
	if s, _ = h.State("w"); s.Activity != "" || s.ActivityTool != "" || s.ActivitySummary != "" {
		t.Fatalf("activity after the turn = %+v", s)
	}
}

func TestCommandsStoppedIsReportedAndMovesNothing(t *testing.T) {
	h := NewHub()
	at := time.Date(2026, 11, 19, 4, 0, 0, 0, time.UTC)
	h.Publish(Event{WorkerID: "w", Kind: KindTurnStarted, TurnID: "t1", At: at})
	h.Publish(Event{WorkerID: "w", Kind: KindApprovalRequest, At: at, Approval: &Approval{ID: "a1"}})
	var got []Event
	h.OnMewlaLine(func(e Event) { got = append(got, e) })
	h.Publish(Event{WorkerID: "w", Kind: KindCommandsStopped, TurnID: "t1", At: at.Add(time.Minute), Stopped: []StoppedCommand{{Command: "seq 1 30", Ended: true}}})
	h.Publish(Event{WorkerID: "w", Kind: KindMewlaFailed, At: at.Add(time.Minute), Failure: "it did not work"})
	if len(got) != 2 || got[0].TurnID != "t1" || len(got[0].Stopped) != 1 || !got[0].Stopped[0].Ended || got[1].Failure != "it did not work" {
		t.Fatalf("reported %+v", got)
	}
	state, _ := h.State("w")
	if len(state.Approvals) != 1 || !state.LastEvent.Equal(at) || state.Current == nil || state.Current.Status != TurnRunning {
		t.Fatalf("the report moved the state: %+v", state)
	}
}
