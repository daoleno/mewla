package watcher

import (
	"strings"
	"testing"
)

func TestCodexPasteShown(t *testing.T) {
	footer := "\n\n  gpt-5.6 default · ~/work\n  ← for agents · ? for shortcuts"
	short := "Please reply briefly to this one line message MKR-1"
	var tall strings.Builder
	for i := 0; i < 60; i++ {
		tall.WriteString("row text\n")
	}
	tall.WriteString("MKR-tall-END")
	var tallScreen strings.Builder
	tallScreen.WriteString("  >_ OpenAI Codex (v0.172.0)\n› row text\n")
	for i := 0; i < 30; i++ {
		tallScreen.WriteString("  row text\n")
	}
	tallScreen.WriteString("  MKR-tall-END")
	tests := []struct {
		name, screen, typed, payload string
		want                         bool
	}{
		{"hint only", "› Ask Codex to do anything" + footer, "", short, false},
		{"text drawn", "› " + short + footer, "", short, true},
		{"text wrapped by Codex", "› Please reply briefly to this one\n  line message MKR-1" + footer, "", short, true},
		{"placeholder", "› [Pasted Content 1035 chars]" + footer, "", strings.Repeat("x", 1035), true},
		{"composer taller than the screen", tallScreen.String(), "", tall.String(), true},
		{"previous message in the transcript, empty composer", "› " + short + "\n\n• reply\n\n› Ask Codex to do anything" + footer, "", short, false},
		{"previous message in the footer", "› Ask Codex to do anything\n\n  gpt-5.6 default · ~/work · " + short + "\n  ← for agents", "", short, false},
		{"half drawn", "› Please reply briefly to this one line" + footer, "", short, false},
		{"typed prefix then paste", "› Execute: [Pasted Content 2000 chars]" + footer, DelegatedInputPrefix, strings.Repeat("y", 2000), true},
		{"typed prefix missing", "› [Pasted Content 2000 chars]" + footer, DelegatedInputPrefix, strings.Repeat("y", 2000), false},
		{"CJK", "› 请简短回答这个问题：我们今天把延迟降下来了吗？" + footer, "", "请简短回答这个问题：我们今天把延迟降下来了吗？", true},
		{"blank payload", "› Ask Codex to do anything" + footer, "", " \n ", false},
		{"no composer", "Update available", "", short, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := codexPasteShown(test.screen, test.typed, test.payload); got != test.want {
				t.Fatalf("codexPasteShown = %v, want %v", got, test.want)
			}
		})
	}
}

func TestPasteShownOnlyForCodex(t *testing.T) {
	if pasteShown("codex --dangerously-bypass-approvals-and-sandbox") == nil {
		t.Fatal("Codex has no paste-shown signal")
	}
	for _, command := range []string{"claude", "grok", "pi", "bash"} {
		if pasteShown(command) != nil {
			t.Fatalf("%s has a paste-shown signal", command)
		}
	}
}

func TestPasteStepsSeparateClearFromPasteForShownAgents(t *testing.T) {
	codex := sessionInputProviderForCommand("codex")
	steps := pasteSteps("hello", codex)
	last := steps[len(steps)-1]
	gap := steps[len(steps)-2]
	if last.Paste != "hello" || gap.SleepMS != int(pasteAfterClear.Milliseconds()) {
		t.Fatalf("Codex paste script ends %+v %+v, want a %v gap then the paste", gap, last, pasteAfterClear)
	}
	claude := sessionInputProviderForCommand("claude")
	for _, step := range pasteSteps("hello", claude) {
		if step.SleepMS > 0 {
			t.Fatalf("Claude paste script sleeps: %+v", step)
		}
	}
}
