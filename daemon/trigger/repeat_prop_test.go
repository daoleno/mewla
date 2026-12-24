package trigger

import (
	"context"
	"fmt"
	"os"
	"slices"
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
	fired   int // firings that opened a Review
	handled map[string]bool
	open    string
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
	if event.Actionable && !s.freeLocked() {
		event.Actionable = false
	}
	if event.Actionable {
		s.open = id
		if event.Kind == KindFired {
			s.fired++
		}
	}
	s.events = append(s.events, event)
	s.ids = append(s.ids, id)
	return Recorded{ID: id, Actionable: event.Actionable}, nil
}

func (s *propSink) freeLocked() bool { return s.open == "" || s.handled[s.open] }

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

// A Trigger once held news for most of an hour, having woken Brain its six
// times (12-24), and before that paused itself (b4ddf3125). Property: for any
// run of checks (new outputs, earlier ones coming back, any spacing, Brain
// handling firings or not), an output never printed before wakes a free Brain
// at its own check, every change reaches Brain once Brain keeps handling,
// repeats too, and the Trigger never pauses itself.
func TestPropTriggerSendsNewOutputAtItsCheck(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	rapid.Check(t, func(t *rapid.T) {
		now := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
		sink := &propSink{handled: map[string]bool{}}
		output := ""
		engine := NewEngine(store, sink, func(context.Context, Trigger) Result { return Result{Stdout: output} })
		engine.SetClock(func() time.Time { return now })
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
				t.Fatalf("the Trigger paused itself at %s", now.Format("15:04"))
			}
		}
		var seen []string // the new outputs
		changes := map[string]int{}
		steps := rapid.IntRange(1, 40).Draw(t, "checks")
		for step := 0; step < steps; step++ {
			now = now.Add(time.Duration(rapid.IntRange(1, 8).Draw(t, "minutes")) * time.Minute)
			previous, fresh := output, false
			switch rapid.IntRange(0, 4).Draw(t, "output") {
			case 0:
			case 1:
				output = ""
			case 2:
				if len(seen) > 0 {
					output = rapid.SampledFrom(seen).Draw(t, "earlier")
				}
			default:
				output, fresh = fmt.Sprintf("change-%d", step), true
				seen = append(seen, output)
			}
			if output != "" && output != previous {
				changes[output]++
			}
			if rapid.Bool().Draw(t, "brain handles") {
				sink.handleAll()
			}
			sink.mu.Lock()
			free, fired, events := sink.freeLocked(), sink.fired, len(sink.events)
			sink.mu.Unlock()
			check()
			// A notice raised in this check takes the Work first.
			noticed := slices.ContainsFunc(sink.events[events:], func(e Event) bool { return e.Kind == KindNoisy })
			if fresh && free && !noticed && sink.fired != fired+1 {
				t.Fatalf("new output %q did not wake Brain at %s", output, now.Format("15:04"))
			}
		}
		// Brain keeps handling; time passes; the same output repeats.
		for round := 0; round < 3; round++ {
			sink.handleAll()
			now = now.Add(61 * time.Minute)
			check()
		}
		var delivered strings.Builder
		for _, event := range sink.events {
			if event.Kind == KindFired {
				raw, _ := os.ReadFile(event.PayloadRef)
				delivered.Write(raw)
				delivered.WriteByte('\n')
			}
		}
		for change, times := range changes {
			if got := strings.Count(delivered.String(), "\n"+change+"\n"); got < times {
				t.Fatalf("%q changed %d times and reached Brain %d times", change, times, got)
			}
		}
	})
}
