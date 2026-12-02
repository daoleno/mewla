package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/screen"
)

// A run of Brain's on the person's screen: the run card names the person's ask and counts the steps; it ends the
// moment Brain's turn ends (not when the screen session would go idle), and the apps hear each change.
func TestQuickRunEndsWithBrainsTurn(t *testing.T) {
	const host = "mh-brain"
	svc := screen.NewServiceWith(t.TempDir(), screen.NewFakeBackend(2560, 1600))
	t.Cleanup(svc.StopAgent)
	q := newQuickScreen(t.TempDir(), svc, func() string { return host })
	q.on = true
	svc.SetOnScreen(q.onScreen)
	running := true
	q.turn = func() bool { return running }
	told := 0
	q.notify = func() { told++ }
	act := func(action screen.AgentAction) error {
		_, err := svc.Act(context.Background(), host, action)
		return err
	}
	ended := func() bool {
		for i := 0; i < 100; i++ {
			if q.Acting() == nil {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	}

	q.Asked(host, "Fill this form from the error in Terminal\nthanks")
	q.Asked("mh-other-worker", "not Brain")
	if err := act(screen.AgentAction{Action: "left_click", Coordinate: []int{100, 100}}); err != nil {
		t.Fatal(err)
	}
	q.tick()
	acting := q.Acting()
	if acting == nil || acting.Task != "Fill this form from the error in Terminal" || acting.Steps != 1 || acting.Target == nil {
		t.Fatalf("while Brain acts: %+v", acting)
	}
	if told == 0 {
		t.Fatal("the apps were not told")
	}

	// The turn is over: so is the run, at the next tick, though Brain acted a moment ago.
	running = false
	q.tick()
	if !ended() {
		t.Fatal("the run outlived Brain's turn")
	}
	// Not a Stop: Brain's next action, in its next turn, runs.
	running = true
	if err := act(screen.AgentAction{Action: "left_click", Coordinate: []int{100, 100}}); err != nil {
		t.Fatalf("after a run ended: %v", err)
	}
	q.tick()
	if q.Acting() == nil {
		t.Fatal("a new run did not show")
	}

	// Outside any turn (Work Brain does on its own), a run ends once Brain goes quiet.
	running = false
	svc.EndAgentFor(host)
	ended()
	if err := act(screen.AgentAction{Action: "left_click", Coordinate: []int{100, 100}}); err != nil {
		t.Fatal(err)
	}
	q.tick()
	if q.Acting() == nil {
		t.Fatal("a run outside a turn ended while Brain still acts")
	}
	quiet := quickRunQuiet
	quickRunQuiet = 0
	t.Cleanup(func() { quickRunQuiet = quiet })
	q.tick()
	if !ended() {
		t.Fatal("a quiet run outside a turn kept going")
	}

	// The person's Stop holds until they ask Brain again.
	quickRunQuiet = quiet
	running = true
	if err := act(screen.AgentAction{Action: "left_click", Coordinate: []int{100, 100}}); err != nil {
		t.Fatal(err)
	}
	q.Stop()
	for range 2 {
		if err := act(screen.AgentAction{Action: "type", Text: "1"}); !errors.Is(err, screen.ErrStoppedByPerson) {
			t.Fatalf("an action after Stop: %v", err)
		}
	}
	q.Asked(host, "go on")
	if err := act(screen.AgentAction{Action: "left_click", Coordinate: []int{100, 100}}); err != nil {
		t.Fatalf("after the person asked again: %v", err)
	}
}
