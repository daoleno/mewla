package screen

import (
	"context"
	"errors"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"
)

// What the person's Stop must do to a batch of steps (the app's stop_agent):
// once the host has taken it, the batch starts no action, builds no session around
// it, and does not wait out the rest; and the agent hears so in this reply.

func fakePresses(b *FakeBackend) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.clicks)
}

func fakeStarts(b *FakeBackend) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Starts
}

func clickSteps(n int) []AgentAction {
	steps := make([]AgentAction, n)
	for i := range steps {
		steps[i] = AgentAction{Action: "left_click", Coordinate: []int{100 + 10*i, 100}}
	}
	return steps
}

// stopAfterPointers runs stop once, after the n-th pointer event, outside the
// backend's lock: the person pressing Stop at that moment of an action.
func stopAfterPointers(b *FakeBackend, n int, stop func()) {
	var once sync.Once
	b.AfterPointer = func(seen int) {
		if seen >= n {
			once.Do(stop)
		}
	}
}

// A Stop that comes after one step's input ends the batch there: the steps
// after it send nothing and open no new session, and the reply says so.
func TestAStopBetweenStepsEndsTheBatch(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	stopAfterPointers(backend, 3, func() { s.StopAgentFor("%7") }) // the first click's release
	_, err := s.Act(context.Background(), "%7", AgentAction{Action: "steps", Steps: clickSteps(4)})
	if !errors.Is(err, ErrStoppedByPerson) {
		t.Fatalf("the batch was not told the person pressed Stop: %v", err)
	}
	if !strings.Contains(err.Error(), "pressed Stop") || !strings.Contains(err.Error(), "did not run") {
		t.Fatalf("the reply does not say what ran and what did not:\n%v", err)
	}
	if n := fakePresses(backend); n != 1 {
		t.Fatalf("%d clicks landed, want only the first step's", n)
	}
	if n := fakeStarts(backend); n != 1 {
		t.Fatalf("%d sessions were begun: a step built a new one after Stop", n)
	}
	// It heard, once: the next call is the agent's own choice and runs.
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"}); err != nil {
		t.Fatalf("the Stop was told a second time: %v", err)
	}
}

// Another call of the same Worker meets the Stop first and uses up its one
// telling: the batch still ends, with no step after the Stop sent.
func TestAnotherCallConsumingTheStopDoesNotLetTheBatchGoOn(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	var parallel error
	stopAfterPointers(backend, 3, func() {
		s.StopAgentFor("%7")
		_, parallel = s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"})
	})
	_, err := s.Act(context.Background(), "%7", AgentAction{Action: "steps", Steps: clickSteps(4)})
	if !errors.Is(parallel, ErrStoppedByPerson) {
		t.Fatalf("the parallel call was not refused: %v", parallel)
	}
	if !errors.Is(err, ErrStoppedByPerson) || fakePresses(backend) != 1 || fakeStarts(backend) != 1 {
		t.Fatalf("batch after another call took the Stop: err=%v clicks=%d sessions=%d", err, fakePresses(backend), fakeStarts(backend))
	}
}

// A Stop that comes while the last step is under way: the input of that step is
// already out, and the agent hears it in this reply, not in the next call.
func TestAStopDuringTheLastStepIsToldInThatReply(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	stopAfterPointers(backend, 6, func() { s.StopAgentFor("%7") }) // the second click's release
	_, err := s.Act(context.Background(), "%7", AgentAction{Action: "steps", Steps: clickSteps(2)})
	if !errors.Is(err, ErrStoppedByPerson) {
		t.Fatalf("the last step's batch was not told: %v", err)
	}
	if fakePresses(backend) != 2 {
		t.Fatalf("%d clicks, the two sent before the Stop", fakePresses(backend))
	}
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"}); err != nil {
		t.Fatalf("told again by the next call: %v", err)
	}
}

// A button held by one step is let go when the Stop ends the batch, not left
// down because the step that would have let go never ran.
func TestAStopMidBatchLetsGoOfAHeldButton(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	stopAfterPointers(backend, 1, func() { s.StopAgentFor("%7") }) // the press
	_, err := s.Act(context.Background(), "%7", AgentAction{Action: "steps", Steps: []AgentAction{
		{Action: "left_mouse_down", Coordinate: []int{200, 200}},
		{Action: "mouse_move", Coordinate: []int{300, 300}},
		{Action: "left_mouse_up"},
	}})
	if !errors.Is(err, ErrStoppedByPerson) {
		t.Fatalf("held-button batch: %v", err)
	}
	waitFor(t, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		return backend.Pointers[len(backend.Pointers)-1].Buttons == 0 && len(backend.clicks) > 0
	})
	backend.mu.Lock()
	defer backend.mu.Unlock()
	if backend.Pointers[0].Buttons&1 == 0 {
		t.Fatalf("the first event was not the press: %+v", backend.Pointers)
	}
	for _, p := range backend.Pointers[1:] {
		if p.X == 300 {
			t.Fatalf("a step after the Stop moved the pointer: %+v", backend.Pointers)
		}
	}
}

// A wait under way ends at once, and the rest of the batch is not waited for.
func TestAStopEndsAWaitAndTheRestOfTheBatch(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	go func() {
		time.Sleep(150 * time.Millisecond)
		s.StopAgentFor("%7")
	}()
	start := time.Now()
	_, err := s.Act(context.Background(), "%7", AgentAction{Action: "steps", Steps: []AgentAction{
		{Action: "wait", Duration: 20},
		{Action: "left_click", Coordinate: []int{100, 100}},
		{Action: "wait", Duration: 20},
	}})
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the batch went on %s after Stop", took)
	}
	if !errors.Is(err, ErrStoppedByPerson) || fakePresses(backend) != 0 {
		t.Fatalf("wait: err=%v clicks=%d", err, fakePresses(backend))
	}
}

// A Stop for every Worker (the app's Stop all) ends a batch the same way.
func TestStopForEveryWorkerEndsABatchToo(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	stopAfterPointers(backend, 3, s.StopAgentsByPerson)
	_, err := s.Act(context.Background(), "%7", AgentAction{Action: "steps", Steps: clickSteps(3)})
	if !errors.Is(err, ErrStoppedByPerson) || fakePresses(backend) != 1 || fakeStarts(backend) != 1 {
		t.Fatalf("stop all: err=%v clicks=%d sessions=%d", err, fakePresses(backend), fakeStarts(backend))
	}
}

// Quick Chat's Stop is held: a batch it ends stays ended, every later action is
// refused until it is released, and a hold set while a batch runs ends that
// batch too. Another Worker is never held.
func TestAHeldStopRefusesTheBatchAndEveryCallAfter(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	stopAfterPointers(backend, 3, func() { s.HoldStop("%7") }) // a hold alone, no session cancel
	_, err := s.Act(context.Background(), "%7", AgentAction{Action: "steps", Steps: clickSteps(3)})
	if !errors.Is(err, ErrStoppedByPerson) || fakePresses(backend) != 1 {
		t.Fatalf("hold set mid-batch: err=%v clicks=%d", err, fakePresses(backend))
	}
	for i := 0; i < 2; i++ {
		if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"}); !errors.Is(err, ErrStoppedByPerson) {
			t.Fatalf("call %d under a held Stop: %v", i, err)
		}
	}
	if _, err := s.Act(context.Background(), "%8", AgentAction{Action: "screenshot"}); err != nil {
		t.Fatalf("another Worker was held: %v", err)
	}
	s.ReleaseStop("%7")
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"}); err != nil {
		t.Fatalf("after release: %v", err)
	}
}

// One Worker's Stop leaves another's batch running.
func TestOneWorkersStopLeavesAnothersBatchRunning(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	stopAfterPointers(backend, 1, func() { s.StopAgentFor("%8") })
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "steps", Steps: clickSteps(3)}); err != nil {
		t.Fatalf("the other Worker's Stop ended this batch: %v", err)
	}
	if fakePresses(backend) != 3 {
		t.Fatalf("%d clicks", fakePresses(backend))
	}
}

// A Stop with no action under way is still told once, on the next action, and
// then the agent goes on (the single-action semantics are unchanged).
func TestAStopWithNothingUnderWayIsToldOnceOnTheNextCall(t *testing.T) {
	s, _, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	s.StopAgentFor("%7")
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "steps", Steps: clickSteps(2)}); !errors.Is(err, ErrStoppedByPerson) {
		t.Fatalf("next call after a Stop: %v", err)
	}
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "steps", Steps: clickSteps(2)}); err != nil {
		t.Fatalf("told twice: %v", err)
	}
	// A Worker that never began is not under a Stop it never saw.
	s.StopAgentFor("%9")
	if _, err := s.Act(context.Background(), "%9", AgentAction{Action: "screenshot"}); err != nil {
		t.Fatalf("a Worker with no session was told: %v", err)
	}
}

// The Stop lands at a random moment of long batches, over and over (run with
// -race): once StopAgentFor has returned the batch starts no new session and
// sends at most the one input event already under way; its reply is the Stop.
func TestAStopAtAnyMomentLeavesNoStepStartedAfterIt(t *testing.T) {
	trials := 40
	if testing.Short() {
		trials = 10
	}
	rng := rand.New(rand.NewSource(7))
	s, backend, _ := newAgentService(t)
	for trial := 0; trial < trials; trial++ {
		// Opens a session again after the last trial's Stop (and takes a Stop it never heard).
		_, _ = s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"})
		if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"}); err != nil {
			t.Fatalf("trial %d: %v", trial, err)
		}
		pressesBefore := fakePresses(backend)
		steps := make([]AgentAction, 0, 20)
		for i := 0; i < 10; i++ {
			steps = append(steps, AgentAction{Action: "left_click", Coordinate: []int{100 + 10*i, 100}})
			if i%2 == 0 {
				steps = append(steps, AgentAction{Action: "wait", Duration: 0.01})
			} else {
				steps = append(steps, AgentAction{Action: "screenshot"})
			}
		}
		type outcome struct{ err error }
		done := make(chan outcome, 1)
		go func() {
			_, err := s.Act(context.Background(), "%7", AgentAction{Action: "steps", Steps: steps})
			done <- outcome{err}
		}()
		time.Sleep(time.Duration(rng.Intn(60000)) * time.Microsecond)
		s.StopAgentFor("%7")
		pressesAtStop, startsAtStop := fakePresses(backend), fakeStarts(backend)
		var out outcome
		select {
		case out = <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("trial %d: the batch did not end", trial)
		}
		if after := fakeStarts(backend) - startsAtStop; after != 0 {
			t.Fatalf("trial %d: %d sessions begun after the Stop returned", trial, after)
		}
		// One press may have been in the Stop's own hands already (input sent as it came); the release that
		// follows it is the batch letting go, not a new action.
		if after := fakePresses(backend) - pressesAtStop; after > 1 {
			t.Fatalf("trial %d: %d clicks began after the Stop returned", trial, after)
		}
		if out.err != nil && !errors.Is(out.err, ErrStoppedByPerson) {
			t.Fatalf("trial %d: ended with %v", trial, out.err)
		}
		if out.err == nil && fakePresses(backend)-pressesBefore < 10 {
			t.Fatalf("trial %d: a batch with a Stop in it came back as done after %d of 10 clicks", trial, fakePresses(backend)-pressesBefore)
		}
		// Whatever it was told, the agent hears of one Stop once.
		if out.err != nil {
			if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"}); err != nil {
				t.Fatalf("trial %d: told again: %v", trial, err)
			}
		}
	}
}
