package watcher

import (
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug 9dc254433: at a narrow pane Claude wraps its mode footer, so "bypass
// permissions" and its "shift+tab" landed on two lines and a ready Claude
// read as not ready (and a footer anywhere, even above the composer, counted).
// Property: a ready Claude pane stays ready whatever space and line breaks
// separate the footer's mode from its key hint and whatever startup text an
// earlier screen left above the current header; with the footer only above
// the composer it is not ready.
func TestPropClaudeReadyThroughAWrappedFooter(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		gap := strings.Repeat(" ", rapid.IntRange(1, 40).Draw(t, "spaces"))
		for range rapid.IntRange(0, 2).Draw(t, "line breaks") {
			gap += "\n" + strings.Repeat(" ", rapid.IntRange(0, 20).Draw(t, "indent"))
		}
		mode := rapid.SampledFrom([]string{"bypass permissions on", "manual mode"}).Draw(t, "mode")
		footer := "  ⏵⏵ " + mode + gap + "(shift+tab to cycle)"
		scrollback := ""
		if rapid.Bool().Draw(t, "earlier screen") {
			scrollback = "Claude Code v2.1.280\n" + rapid.SampledFrom([]string{"Loading…", "Select a model", "Press Enter to continue", "Starting Claude"}).Draw(t, "startup text") + "\n\n"
		}
		composer := "────────\n❯ \n────────\n"
		ready := scrollback + "Claude Code v2.1.281\n\n" + composer + footer + "\n"
		if !isClaudeInputReady(ready) {
			t.Fatalf("a ready pane is not ready:\n%s", ready)
		}
		above := "Claude Code v2.1.281\n" + footer + "\n\n" + composer
		if isClaudeInputReady(above) {
			t.Fatalf("a footer only above the composer made the pane ready:\n%s", above)
		}
	})
}
