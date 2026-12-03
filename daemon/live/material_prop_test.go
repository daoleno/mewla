package live

import (
	"testing"

	"pgregory.net/rapid"
)

// Bug 49131571c: a running row's line moves with each report, and it was part
// of what makes a new live state, so every report pushed a new state to the
// phone. Property: for any rows, changing the line of rows that need nothing
// never makes a new state (the material key stays), while changing what a
// row needing the person asks always does.
func TestPropLiveRunningLineMakesNoNewState(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		lines := rapid.SampledFrom([]string{"", "Reading files", "Running tests", "Allow Bash?"})
		n := rapid.IntRange(1, 5).Draw(t, "rows")
		state := State{Kind: "work", Title: "w"}
		for i := range n {
			state.Items = append(state.Items, Item{
				Key:   "session:" + string(rune('a'+i)),
				Title: "row",
				Line:  lines.Draw(t, "line"),
				Needs: rapid.SampledFrom([]string{"", "", NeedsAnswer, NeedsApprove}).Draw(t, "needs"),
			})
		}
		before := materialKey(state)
		next := state
		next.Items = append([]Item(nil), state.Items...)
		i := rapid.IntRange(0, n-1).Draw(t, "changed")
		line := lines.Draw(t, "new line")
		if line == next.Items[i].Line {
			t.Skip("no change")
		}
		next.Items[i].Line = line
		changed := materialKey(next) != before
		if needs := next.Items[i].Needs != ""; changed != needs {
			t.Fatalf("row %d (needs %q) line %q → %q: new state %v, want %v", i, next.Items[i].Needs, state.Items[i].Line, line, changed, needs)
		}
	})
}
