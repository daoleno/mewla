package screen

import (
	"fmt"
	"sort"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug 74fd3c4a5: every event an agent posted, key or pointer, was kept in one
// list, so a person's click right after the agent's typing read as the
// agent's own and was hidden. Property: for any history of the agents' key,
// pointer, app-key and app-click events and any input the computer reports, the
// input counts as the agents' own exactly when the nearest event before it of
// a kind that can explain it (a key for a key; a pointer event or app click for
// a click; a pointer event for a move or scroll) is within personMargin.
func TestPropOwnInputExplainedOnlyBySameKind(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		base := time.Now().Add(-10 * time.Second)
		ms := func(n int) time.Time { return base.Add(time.Duration(n) * time.Millisecond) }
		type event struct {
			at   int
			kind int // 0 key post, 1 pointer post, 2 app key, 3 app click
		}
		events := rapid.SliceOfN(rapid.Custom(func(t *rapid.T) event {
			return event{rapid.IntRange(0, 3000).Draw(t, "at"), rapid.IntRange(0, 3).Draw(t, "kind")}
		}), 0, 10).Draw(t, "events")
		sort.SliceStable(events, func(i, j int) bool { return events[i].at < events[j].at })
		p := &sharedPosts{}
		rings := [4][]int{}
		for _, e := range events {
			switch e.kind {
			case 0:
				p.noteKeyPost(ms(e.at))
			case 1:
				p.notePointerPost(ms(e.at))
			case 2:
				p.noteAppKey(ms(e.at))
			case 3:
				p.noteAppClick(ms(e.at))
			}
			rings[e.kind] = append(rings[e.kind], e.at)
		}
		kind := InputKind(rapid.IntRange(0, int(inputKinds)-1).Draw(t, "input"))
		at := rapid.IntRange(0, 3500).Draw(t, "inputAt")

		near := func(ring []int) bool {
			for i := len(ring) - 1; i >= 0; i-- {
				if ring[i] > at+50 {
					continue
				}
				return time.Duration(at-ring[i])*time.Millisecond <= personMargin
			}
			return false
		}
		var want bool
		switch kind {
		case InputKey:
			want = near(rings[0]) || near(rings[2])
		case InputClick:
			want = near(rings[1]) || near(rings[3])
		default:
			want = near(rings[1])
		}
		if got := p.ownAt(kind, ms(at)); got != want {
			t.Fatalf("%v at %d ms after %v: own=%v, want %v", kind, at, fmt.Sprint(events), got, want)
		}
	})
}
