package watcher

import (
	"errors"
	"testing"
)

// What each platform's process table gives for a command line it could not
// read stands for "unknown", never for a command.
func TestCommandLineUnread(t *testing.T) {
	denied := errors.New("STATUS_PARTIAL_COPY")
	for _, tc := range []struct {
		comm, args string
		err        error
		want       bool
	}{
		{"codex", "(codex)", nil, true},   // macOS ps
		{"claude", "[claude]", nil, true}, // Linux, an empty /proc cmdline
		{"claude", "", nil, true},         // nothing read
		{"claude", "  ", nil, true},       // nothing read
		{"claude", "", denied, true},      // Windows read failed
		{"claude", "claude.exe", denied, true},
		{"codex", "/opt/homebrew/bin/codex --remote ws://127.0.0.1:1", nil, false},
		{"claude", "claude --session-id 7d9b", nil, false},
		{"node", "(codex)", nil, false}, // another program's parenthesized name is an argument
	} {
		if got := commandLineUnread(tc.comm, tc.args, tc.err); got != tc.want {
			t.Errorf("commandLineUnread(%q, %q, %v) = %v, want %v", tc.comm, tc.args, tc.err, got, tc.want)
		}
	}
}
