package classifier

import (
	"os"
	"strings"
	"testing"
)

// Claude Code 2.1.332 asks "Switch model?" when /model changes the model of a
// conversation it has cached (frame from the 0.4.29 gate's pane poll, clock
// changed). Mewla's Model sheet answers it itself, about 0.3 s after it shows.
// Its footer ("Enter to confirm") is the launch-time menus' footer, so a screen
// read that caught it made it a startup prompt, "Waiting for your choice"; once
// it left, the chat sealed it as "You chose · Waiting for your choice" (gate c,
// held pick).
func TestClaudeModelSwitchConfirmIsNotAPrompt(t *testing.T) {
	// 2.1.358 (a 60x18 terminal, 12-29) writes its footer in lower case.
	for _, version := range []string{"claude-2.1.332", "claude-2.1.358"} {
		t.Run(version, func(t *testing.T) { modelSwitchConfirmIsNotAPrompt(t, version) })
	}
}

func modelSwitchConfirmIsNotAPrompt(t *testing.T, version string) {
	raw, err := os.ReadFile("testdata/" + version + "/model-switch-confirm.txt")
	if err != nil {
		t.Fatal(err)
	}
	signal := NewClaudeActivityAdapter().Infer(ActivityInput{Worker: Worker{Command: "claude"}, Capture: exactCaptureInfo, PaneContent: string(raw)})
	if signal.State == StateBlocked || signal.Prompt != nil {
		t.Fatalf("Claude's model switch confirm became a prompt: %+v (prompt %+v)", signal, signal.Prompt)
	}
	if !ClaudeModelSwitchConfirm(string(raw)) {
		t.Fatal("the confirm is not recognised")
	}
	// Nor is the Session blocked on it: its "?" line is no question to the person.
	if state, summary := Classify(true, strings.Split(string(raw), "\n"), "claude --model haiku"); state == StateBlocked {
		t.Fatalf("Claude's model switch confirm blocks the Session: %q", summary)
	}
}

// The folder question of Claude Code 2.1.358, its footer in lower case, is the
// person's to answer in Chat.
func TestClaudeFolderTrustIsAPromptInLowerCase(t *testing.T) {
	raw, err := os.ReadFile("testdata/claude-2.1.358/folder-trust.txt")
	if err != nil {
		t.Fatal(err)
	}
	signal := NewClaudeActivityAdapter().Infer(ActivityInput{Worker: Worker{Command: "claude"}, Capture: exactCaptureInfo, PaneContent: string(raw)})
	if signal.State != StateBlocked || signal.Prompt == nil || len(signal.Prompt.Options) != 2 {
		t.Fatalf("the folder question is not a prompt: %+v (prompt %+v)", signal, signal.Prompt)
	}
}
