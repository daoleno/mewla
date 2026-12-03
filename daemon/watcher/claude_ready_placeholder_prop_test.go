package watcher

import (
	"regexp"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug 5e2086810: Claude 2.1.281 shows a built-in suggestion (`❯ Try "…"`) in
// its empty composer, and the watcher read it as a draft, so a ready Claude
// never took its first prompt. Property: in a ready Claude pane, an empty
// composer holding any Try suggestion (in any of its quotes) is ready, and a
// composer holding any other text is a draft and not ready.
func TestPropClaudeTrySuggestionIsEmptyButADraftIsNot(t *testing.T) {
	placeholder := regexp.MustCompile(`^\s*Try\s+("[^"]+"|“[^”]+”|'[^']+')\s*$`)
	pane := func(composer string) string {
		return "Claude Code v2.1.281\n\n❯" + composer + "\n────────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n"
	}
	rapid.Check(t, func(t *rapid.T) {
		words := rapid.StringMatching(`[a-zA-Z0-9][a-zA-Z0-9 ,.:/-]{0,30}`).Draw(t, "suggestion")
		quotes := rapid.SampledFrom([][2]string{{`"`, `"`}, {"“", "”"}, {"'", "'"}}).Draw(t, "quotes")
		suggestion := " Try " + quotes[0] + words + quotes[1]
		if !isClaudeInputReady(pane(suggestion)) {
			t.Fatalf("an empty composer showing %q is not ready", suggestion)
		}
		draft := rapid.StringMatching(`[a-zA-Z0-9"' ,.:/-]{0,30}[a-zA-Z0-9]`).Draw(t, "draft")
		if placeholder.MatchString(draft) || strings.HasPrefix(draft, "Resend your message") || strings.HasPrefix(draft, "Once fixed") {
			t.Skip("the draft is a suggestion")
		}
		if isClaudeInputReady(pane(" " + draft)) {
			t.Fatalf("a composer holding the draft %q is ready", draft)
		}
	})
}
