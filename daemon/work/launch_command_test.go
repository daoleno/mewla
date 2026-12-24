package work

import (
	"errors"
	"strings"
	"testing"
)

func TestResolveWorkerCommandAppliesPerLaunchModelAndReasoning(t *testing.T) {
	cfg := NewExecutorConfig(map[string]Executor{
		"codex":    {Name: "codex", Command: "codex"},
		"claude":   {Name: "claude", Command: "claude --model sonnet --effort=low"},
		"pi":       {Name: "pi", Command: "pi --thinking low", Kind: "pi"},
		"grok":     {Name: "grok", Command: "grok -m old"},
		"opencode": {Name: "opencode", Command: "opencode", Kind: "opencode"},
	})
	for _, tc := range []struct {
		executor, model, reasoning string
		want                       []string
		absent                     []string
	}{
		{"codex", "gpt-6-astra", "high", []string{"codex --model gpt-6-astra -c 'model_reasoning_effort=\"high\"'", CodexFullAuthorizationFlag}, nil},
		{"claude", "claude-opus-5-6", "high", []string{"claude --model claude-opus-5-6 --effort high", ClaudeBypassPermissionFlag}, []string{"sonnet", "low"}},
		{"pi", "opencode-go/deepseek-v4.1-flash", "high", []string{"pi --model opencode-go/deepseek-v4.1-flash --thinking high", "--session /"}, []string{"low"}},
		{"grok", "grok-5", "", []string{"grok --model grok-5"}, []string{"old"}},
		{"opencode", "", "", []string{"opencode --auto --session ses_"}, nil},
		{"claude", "", "", []string{"claude --model sonnet --effort=low"}, nil},
	} {
		got, err := cfg.ResolveWorkerCommand(tc.executor, "", tc.model, tc.reasoning, true)
		if err != nil {
			t.Fatalf("%s: %v", tc.executor, err)
		}
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Fatalf("%s command = %q, want %q", tc.executor, got, want)
			}
		}
		for _, absent := range tc.absent {
			if strings.Contains(got, absent) {
				t.Fatalf("%s command = %q, must not keep %q", tc.executor, got, absent)
			}
		}
	}
}

func TestResolveWorkerCommandRejectsUnsupportedSelection(t *testing.T) {
	fakeAgents(t)
	cfg := NewExecutorConfig(map[string]Executor{
		"claude":   {Name: "claude", Command: "claude"},
		"codex":    {Name: "codex", Command: "codex"},
		"pi":       {Name: "pi", Command: "pi", Kind: "pi"},
		"grok":     {Name: "grok", Command: "grok"},
		"dsh":      {Name: "dsh", Command: "dsh", Kind: "dsh"},
		"opencode": {Name: "opencode", Command: "opencode", Kind: "opencode"},
	})
	for _, tc := range []struct{ executor, model, reasoning, want string }{
		{"claude", "", "ultra", `Claude Code has no reasoning level "ultra"; it has: low, brisk, max`},
		{"pi", "", "extreme", "it has: off, low, high"},
		{"pi", "sonnet:high", "low", "already carries a thinking level"},
		{"codex", "gpt-y", "persistent", `Codex with gpt-y has no reasoning level "persistent"; it has: low`},
		{"codex", "", "high; rm", "is not a reasoning level"},
		{"dsh", "x", "", "no per-launch model/reasoning option"},
		// OpenCode 2's client rejects --model; it uses its saved model.
		{"opencode", "openai/gpt-6", "", "no per-launch model/reasoning option"},
	} {
		_, err := cfg.ResolveWorkerCommand(tc.executor, "", tc.model, tc.reasoning, true)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s %q/%q err = %v, want %q", tc.executor, tc.model, tc.reasoning, err, tc.want)
		}
	}
	if _, err := cfg.ResolveWorkerCommand("", "", "", "", true); !errors.Is(err, ErrUnknownExecutor) {
		t.Fatalf("empty executor err = %v, want ErrUnknownExecutor", err)
	}
}

// What the agent itself lists goes through, and so does a word for an agent
// that does not say what it takes.
func TestResolveWorkerCommandPassesTheLevelsTheAgentHas(t *testing.T) {
	fakeAgents(t)
	cfg := NewExecutorConfig(map[string]Executor{
		"claude": {Name: "claude", Command: "claude"},
		"codex":  {Name: "codex", Command: "codex"},
		"grok":   {Name: "grok", Command: "grok"},
	})
	for _, tc := range []struct{ executor, model, reasoning, want string }{
		{"claude", "", "brisk", "--effort brisk"},
		{"codex", "gpt-x", "persistent", `model_reasoning_effort="persistent"`},
		{"codex", "gpt-unlisted", "persistent", `model_reasoning_effort="persistent"`},
		{"grok", "", "anything", "--reasoning-effort anything"},
	} {
		got, err := cfg.ResolveWorkerCommand(tc.executor, "", tc.model, tc.reasoning, true)
		if err != nil || !strings.Contains(got, tc.want) {
			t.Fatalf("%s %q/%q = %q, %v; want %q", tc.executor, tc.model, tc.reasoning, got, err, tc.want)
		}
	}
}
