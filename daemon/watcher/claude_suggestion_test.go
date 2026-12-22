package watcher

import (
	"slices"
	"strings"
	"testing"
)

// Claude Code's next-prompt suggestion is on in a Session the person talks to
// in Chat and off in every other agent Session; a Shell the person opens keeps
// their own choice.
func TestCreateSessionSetsClaudePromptSuggestions(t *testing.T) {
	const on, off = claudePromptSuggestionEnv + "=true", claudePromptSuggestionEnv + "=false"
	for _, tc := range []struct {
		name string
		opts CreateSessionOptions
		want string
	}{
		{"the person's new Claude Session", CreateSessionOptions{Command: "claude --model x", PromptSuggestion: true}, on},
		{"Brain's host", CreateSessionOptions{Command: "env PATH=/bin claude", Hidden: true, ProgressEnv: true, PromptSuggestion: true}, on},
		{"a delegated Worker", CreateSessionOptions{Command: "claude", ProgressEnv: true, Delegated: true}, off},
		{"a delegated Worker asked for them", CreateSessionOptions{Command: "claude", Delegated: true, PromptSuggestion: true}, off},
		{"a hidden run", CreateSessionOptions{Command: "claude", Hidden: true}, off},
		{"an executor that wraps Claude", CreateSessionOptions{Command: "my-agent", ExecutorID: "claude-work"}, off},
		{"a Shell", CreateSessionOptions{Command: "sh", PromptSuggestion: true}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateClaudeHome(t)
			t.Setenv(claudePromptSuggestionEnv, "")
			w := New(0)
			backend := useFakeSessionBackend(w, newFakeSessionBackend())
			tc.opts.Name, tc.opts.Detached = "s", true
			if _, err := w.CreateSession("", tc.opts); err != nil {
				t.Fatal(err)
			}
			// The last entry of a name wins: nothing inherited follows ours.
			last := ""
			for _, entry := range backend.created[0].env {
				if strings.HasPrefix(entry, claudePromptSuggestionEnv+"=") {
					last = entry
				}
			}
			if tc.want == "" && slices.Contains(backend.created[0].env, on) {
				t.Fatalf("a Shell was given %q", on)
			}
			if tc.want != "" && last != tc.want {
				t.Fatalf("the Session ends with %q, want %q", last, tc.want)
			}
		})
	}
}
