package trigger

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// propSink is a Work that holds one Review at a time: an actionable event
// opens one only when Brain handled the previous one.
type propSink struct {
	mu      sync.Mutex
	events  []Event
	ids     []string
	wakeAt  []time.Time
	handled map[string]bool
	open    string
	now     func() time.Time
}

func (s *propSink) Append(event Event) (Recorded, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for index, existing := range s.events {
		if existing.WorkID == event.WorkID && existing.DedupeKey == event.DedupeKey {
			return Recorded{ID: s.ids[index], Actionable: existing.Actionable}, nil
		}
	}
	id := fmt.Sprintf("ev-%d", len(s.events)+1)
	if event.Actionable && s.open != "" && !s.handled[s.open] {
		event.Actionable = false
	}
	if event.Actionable {
		s.open = id
		if event.Kind == KindFired {
			s.wakeAt = append(s.wakeAt, s.now())
		}
	}
	s.events = append(s.events, event)
	s.ids = append(s.ids, id)
	return Recorded{ID: id, Actionable: event.Actionable}, nil
}

func (s *propSink) EventHandled(_, id string) (bool, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.handled[id], true, nil
}

func (s *propSink) handleAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.ids {
		s.handled[id] = true
	}
}

// Bug b4ddf3125: a Trigger that woke Brain WakesPerHour times within an hour
// paused itself, and everything it saw after that waited until someone
// resumed it. Property: for any run of checks (any outputs, any spacing, Brain
// handling firings or not), the Trigger never pauses itself, never wakes Brain
// more than WakesPerHour times in any hour, and every output it saw change
// reaches Brain in a firing once Brain keeps handling them.
func TestPropTriggerWakeBudgetDelaysInsteadOfPausing(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rapid.Check(t, func(t *rapid.T) {
		now := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
		clock := func() time.Time { return now }
		sink := &propSink{handled: map[string]bool{}, now: clock}
		output := ""
		engine := NewEngine(store, sink, func(context.Context, Trigger) Result { return Result{Stdout: output} })
		engine.SetClock(clock)
		item, err := store.Create(Trigger{Title: "watch", Check: "./poll.sh", IntervalSeconds: 60, WorkID: "work-1"})
		if err != nil {
			t.Fatal(err)
		}
		check := func() {
			got, _, err := engine.CheckNow(context.Background(), item.ID)
			if err != nil {
				t.Fatalf("check at %s: %v", now.Format("15:04"), err)
			}
			if got.Paused {
				t.Fatalf("the Trigger paused itself at %s after %d wakes", now.Format("15:04"), len(sink.wakeAt))
			}
		}
		var seen []string
		steps := rapid.IntRange(1, 25).Draw(t, "checks")
		for step := 0; step < steps; step++ {
			now = now.Add(time.Duration(rapid.IntRange(1, 8).Draw(t, "minutes")) * time.Minute)
			if rapid.IntRange(0, 3).Draw(t, "output") > 0 {
				output = fmt.Sprintf("change-%d", step)
				seen = append(seen, output)
			}
			if rapid.Bool().Draw(t, "brain handles") {
				sink.handleAll()
			}
			check()
		}
		// Brain keeps handling; time passes; the same output repeats.
		for round := 0; round < 3; round++ {
			sink.handleAll()
			now = now.Add(61 * time.Minute)
			check()
		}
		for index, at := range sink.wakeAt {
			inHour := 0
			for _, other := range sink.wakeAt[index:] {
				if other.Sub(at) < time.Hour {
					inHour++
				}
			}
			if inHour > WakesPerHour {
				t.Fatalf("%d wakes in the hour from %s", inHour, at.Format("15:04"))
			}
		}
		var delivered strings.Builder
		for _, event := range sink.events {
			if event.Kind == KindFired {
				raw, _ := os.ReadFile(event.PayloadRef)
				delivered.Write(raw)
				delivered.WriteByte('\n')
			}
		}
		for _, change := range seen {
			if !strings.Contains(delivered.String(), change+"\n") {
				t.Fatalf("output %q never reached Brain", change)
			}
		}
	})
}
