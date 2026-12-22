package watcher

import (
	"slices"
	"strings"
	"testing"
)

// Every agent Session Mewla starts runs with Claude Code's next-prompt
// suggestion off; a Shell the person opens keeps their own choice.
func TestCreateSessionTurnsClaudePromptSuggestionsOffForAgents(t *testing.T) {
	const off = claudePromptSuggestionEnv + "=false"
	for _, tc := range []struct {
		name string
		opts CreateSessionOptions
		want bool
	}{
		{"the person's new Claude Session", CreateSessionOptions{Command: "claude --model x"}, true},
		{"Brain's host", CreateSessionOptions{Command: "env PATH=/bin claude", Hidden: true, ProgressEnv: true}, true},
		{"a Worker", CreateSessionOptions{Command: "claude", ProgressEnv: true}, true},
		{"an executor that wraps Claude", CreateSessionOptions{Command: "my-agent", ExecutorID: "claude-work"}, true},
		{"a Shell", CreateSessionOptions{Command: "sh"}, false},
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
			env := backend.created[0].env
			if got := slices.Contains(env, off); got != tc.want {
				t.Fatalf("Session env has %q = %v, want %v", off, got, tc.want)
			}
			if tc.want {
				// The last entry of a name wins: nothing inherited follows ours.
				last := ""
				for _, entry := range env {
					if strings.HasPrefix(entry, claudePromptSuggestionEnv+"=") {
						last = entry
					}
				}
				if last != off {
					t.Fatalf("the Session ends with %q", last)
				}
			}
		})
	}
}
