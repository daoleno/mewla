package watcher

import (
	"strings"
	"testing"
)

// styledScreen is Claude's input box as the Session host writes a styled
// capture: every change of style starts from a reset.
func styledScreen(input string) string {
	rule := "\x1b[0m\x1b[38;2;136;136;136m────────────────\x1b[0m"
	return "⏺ Done.\r\n\r\n" + rule + "\r\n❯\u00a0" + input + "\r\n" + rule + "\r\n  ⏵⏵ bypass permissions on (shift+tab to cycle)"
}

const ghostRun = "\x1b[0m\x1b[7mr\x1b[0m\x1b[2mun the tests again\x1b[0m"

func TestClaudeGhostText(t *testing.T) {
	for _, tc := range []struct{ name, screen, want string }{
		{"a suggestion under the cursor", styledScreen(ghostRun), "run the tests again"},
		{"a suggestion with no cursor drawn", styledScreen("\x1b[0m\x1b[2mrun the tests again\x1b[0m"), "run the tests again"},
		{"a named rule above", strings.Replace(styledScreen(ghostRun), "────\x1b[0m", "─ fix ─\x1b[0m", 1), "run the tests again"},
		{"typed text", styledScreen("run the tests again\x1b[0m\x1b[7m \x1b[0m"), ""},
		{"typed text with the cursor on it", styledScreen("\x1b[0m\x1b[7mr\x1b[0mun"), ""},
		{"one typed letter under the cursor", styledScreen("\x1b[0m\x1b[7mr\x1b[0m"), ""},
		{"dim text after typed text", styledScreen("run \x1b[0m\x1b[2mthe tests\x1b[0m"), ""},
		{"a colour whose numbers hold a 2", styledScreen("\x1b[0m\x1b[38;2;2;2;2mrun\x1b[0m"), ""},
		{"an empty box", styledScreen("\x1b[0m\x1b[7m \x1b[0m"), ""},
		{"a new conversation's hint", styledScreen("\x1b[0m\x1b[7mT\x1b[0m\x1b[2mry \"fix lint errors\"\x1b[0m"), ""},
		{"a queued message's hint", styledScreen("\x1b[0m\x1b[7mP\x1b[0m\x1b[2mress up to edit queued messages\x1b[0m"), ""},
		{"a permission dialog in the box's place", "Do you want to proceed?\r\n❯ 1. Yes\r\n  2. No", ""},
		{"an earlier message in the history", "\x1b[0m\x1b[2m❯ add a readme\x1b[0m\r\n⏺ Done.", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := claudeGhostText(tc.screen); got != tc.want {
				t.Fatalf("claudeGhostText = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWithoutClaudeGhostReadsAnEmptyInputBox(t *testing.T) {
	const plain = "Claude Code v2.1.355\n⏺ Done.\n────────\n❯\u00a0run the tests again\n────────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	if isClaudeInputReady(plain) || claudeComposerEmpty(parseClaudeRewindScreen(plain)) {
		t.Fatal("the suggestion read as an empty box before it was taken out")
	}
	if !claudeInputHoldsText(plain) {
		t.Fatal("the box holds text")
	}
	got := withoutClaudeGhost(plain, styledScreen(ghostRun))
	if !isClaudeInputReady(got) || !claudeComposerEmpty(parseClaudeRewindScreen(got)) || claudeInputHoldsText(got) {
		t.Fatalf("not an empty box: %q", got)
	}
	// The same words typed by the person stay.
	if got := withoutClaudeGhost(plain, styledScreen("run the tests again\x1b[0m\x1b[7m \x1b[0m")); got != plain {
		t.Fatalf("typed text was taken out: %q", got)
	}
	// The screen moved on between the two reads.
	if got := withoutClaudeGhost(strings.Replace(plain, "tests again", "linter", 1), styledScreen(ghostRun)); !strings.Contains(got, "run the linter") {
		t.Fatalf("another text was taken out: %q", got)
	}
}
