package classifier

import (
	"os"
	"strings"
	"testing"
)

func readClaude2347(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/claude-2.1.347/" + name + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Claude Code 2.1.347 redrew AskUserQuestion ("Ask" tab bar, lowercase footer
// ending "esc to cancel") and the permission footer ("tab to amend · … · esc
// to cancel"). Each real screen, wide and narrow, reads as the blocked prompt
// it is; before, every one read as an idle Claude (12-15 report).
func TestClaude2347PromptsReadAsBlocked(t *testing.T) {
	adapter := NewClaudeActivityAdapter()
	for name, source := range map[string]string{
		"wide_q1_multi":              "claude_pane_choice",
		"wide_review":                "claude_pane_choice",
		"narrow_review_tabs_wrapped": "claude_pane_choice",
		"narrow_q1_other_wrapped":    "claude_pane_choice",
		"wide_lone_single":           "claude_pane_choice",
		"permission_wide":            "claude_pane_blocked",
		"permission_narrow":          "claude_pane_blocked",
	} {
		pane := readClaude2347(t, name)
		signal := adapter.Infer(ActivityInput{Worker: Worker{Command: "claude"}, PaneContent: pane, Capture: &CaptureInfo{Exact: true}})
		if signal.State != StateBlocked || signal.Source != source {
			t.Errorf("%s: %s %s, want blocked %s", name, signal.State, signal.Source, source)
		}
		if !ClaudeMenuOpen(pane) {
			t.Errorf("%s: no menu open", name)
		}
		if source == "claude_pane_blocked" && (signal.Prompt == nil || signal.Prompt.Kind != PromptPermission || len(signal.Prompt.Options) != 4) {
			t.Errorf("%s: permission prompt %+v", name, signal.Prompt)
		}
		if got := ClaudeAskPromptOpen(pane); got != (source == "claude_pane_choice") {
			t.Errorf("%s: ask prompt open = %v", name, got)
		}
	}
}

// The status line of an idle or working Claude is no menu, and a menu row in
// the conversation above the input box is not one either.
func TestClaudeMenuOpenNeedsAMenuAtTheBottom(t *testing.T) {
	rule := strings.Repeat("─", 40)
	for name, pane := range map[string]string{
		"idle":               "❯ earlier prompt\n  ❯ 1. Old menu row\n" + rule + "\n❯ \n" + rule + "\n  ⏵⏵ auto mode on (shift+tab to cycle)\n",
		"working":            "● working\n" + rule + "\n❯ \n" + rule + "\n  ⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt\n",
		"row above the rule": "  ❯ 1. Old menu row\n" + rule + "\n  Something\n  esc to cancel\n",
	} {
		if ClaudeMenuOpen(pane) || ClaudeAskPromptOpen(pane) {
			t.Errorf("%s: read as a menu", name)
		}
	}
}
