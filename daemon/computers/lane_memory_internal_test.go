package computers

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// What is remembered of calls that came by lane has a limit. What no longer
// fits is said to be unknown when it is asked for again, and never runs again.
func TestWhatALaneRemembersHasALimit(t *testing.T) {
	var s laneCalls
	now := time.Now()
	run := func(id string, size int) {
		t.Helper()
		if first, _ := s.first(id, false, now); !first {
			t.Fatalf("%s is new and did not run", id)
		}
		s.done(id, &answer{ID: id, Result: json.RawMessage(strings.Repeat("1", size))}, false, now)
	}
	again := func(id string) string {
		first, out := s.first(id, true, now)
		switch {
		case first:
			return "runs"
		case out == nil:
			return "comes"
		case out.Code == codeAnswerLost:
			return "unknown"
		}
		return "answered"
	}
	expect := func(id, want string) {
		t.Helper()
		if got := again(id); got != want {
			t.Fatalf("%s asked again: %s, want %s", id, got, want)
		}
	}
	s.first("long", false, now) // runs all along
	expect("never arrived", "runs")
	run("big", laneAnswerBytes+1)
	expect("big", "unknown")
	for i := range 1000 {
		run(fmt.Sprint("a", i), 30<<10)
		if s.bytes > laneMemoryBytes {
			t.Fatalf("%d bytes kept", s.bytes)
		}
	}
	expect("a999", "answered")
	expect("a0", "unknown")
	for i := range 3 * laneMemoryCalls {
		run(fmt.Sprint("b", i), 1)
		if len(s.ended) > laneMemoryCalls || len(s.kept) > laneMemoryCalls || len(s.byID) > laneMemoryCalls+2 {
			t.Fatalf("%d calls, %d ended, %d answers", len(s.byID), len(s.ended), len(s.kept))
		}
	}
	expect("a999", "unknown") // forgotten altogether
	expect("long", "comes")
	expect("b0", "unknown")
	s.done("long", &answer{ID: "long"}, true, now)
	expect("long", "comes")
	// Nothing was forgotten for as long as anything is remembered: what is not
	// known never came.
	now = now.Add(laneMemory + time.Second)
	expect("lately lost on its way", "runs")
	run("c", 1)
	if len(s.ended) != 1 || len(s.kept) != 1 || s.bytes != 1 {
		t.Fatalf("still kept: %d calls, %d answers, %d bytes", len(s.ended), len(s.kept), s.bytes)
	}
}
