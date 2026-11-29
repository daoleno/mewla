package work

import (
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/shellquote"
)

// Records as Claude Code 2.1.332 writes them: a session-only switch that kept
// the effort names none, the request of each turn carries the effort it sent,
// /effort answers on its own line (as a user record, or a system one).
const (
	effortSwitch  = `{"type":"user","timestamp":"2026-01-01T00:00:01Z","message":{"role":"user","content":"<command-name>/model</command-name>\n            <command-message>model</command-message>\n            <command-args></command-args>"}}` + "\n" + `{"type":"user","timestamp":"2026-01-01T00:00:01Z","message":{"role":"user","content":"<local-command-stdout>Set model to ` + "`Opus 5.5`" + ` for this session only</local-command-stdout>"}}`
	effortRequest = `{"type":"api-request","timestamp":"2026-01-01T00:00:05Z","querySource":"repl_main_thread","params":{"model":"claude-opus-5-5","output_config":{"effort":"high"},"thinking":{"type":"adaptive"}}}`
	effortSide    = `{"type":"api-request","timestamp":"2026-01-01T00:00:06Z","querySource":"compact","params":{"model":"claude-haiku-5-5","output_config":{"effort":"low"}}}`
	effortReply   = `{"type":"assistant","timestamp":"2026-01-01T00:00:07Z","message":{"model":"claude-opus-5-5","role":"assistant"}}`
	effortTyped   = `{"type":"user","timestamp":"2026-01-01T00:00:08Z","message":{"role":"user","content":"<local-command-stdout>Set effort level to medium (saved as your default for new sessions): Balanced</local-command-stdout>"}}`
	effortSystem  = `{"type":"system","subtype":"local_command","timestamp":"2026-01-01T00:00:09Z","content":"<local-command-stdout>Set effort level to xhigh: Deeper</local-command-stdout>"}`
)

// The effort a Claude runs is what it says: its latest turn's request, or a
// later /effort. A reply or a switch that names no effort does not make it
// unknown (11-29: Brain on High read as Default after its next reply).
func TestClaudeTranscriptStateReadsTheEffortClaudeRuns(t *testing.T) {
	tail := func(lines ...string) []byte { return []byte(strings.Join(lines, "\n") + "\n") }
	if got := ClaudeTranscriptState(tail(effortSwitch)); got.EffortKnown || got.Named != "Opus 5.5" {
		t.Fatalf("a switch that kept the effort: %#v", got)
	}
	got := ClaudeTranscriptState(tail(effortSwitch, effortRequest, effortSide, effortReply))
	if !got.EffortKnown || got.Effort != "high" || got.Resolved != "claude-opus-5-5" || got.EffortAt.Second() != 5 {
		t.Fatalf("after a turn: %#v", got)
	}
	if got := ClaudeTranscriptState(tail(effortSwitch, effortRequest, effortReply, effortTyped)); got.Effort != "medium" || got.EffortAt.Second() != 8 {
		t.Fatalf("after /effort: %#v", got)
	}
	if got := ClaudeTranscriptState(tail(effortRequest, effortSystem)); got.Effort != "xhigh" {
		t.Fatalf("after /effort as a system record: %#v", got)
	}
}

// A Claude started again on the conversation (--resume) runs its own launch:
// what the Claude before it ran is not read as its effort.
func TestClaudeTranscriptStateSinceTheProcessStarted(t *testing.T) {
	low := `{"type":"user","timestamp":"2026-01-01T00:00:01Z","message":{"role":"user","content":"<local-command-stdout>Set model to ` + "`Opus 5.5`" + ` for this session only with ` + "`low`" + ` effort</local-command-stdout>"}}`
	before := `{"type":"api-request","timestamp":"2026-01-01T00:00:02Z","querySource":"repl_main_thread","params":{"model":"claude-opus-5-5","output_config":{"effort":"low"}}}`
	after := `{"type":"api-request","timestamp":"2026-01-01T00:01:00Z","querySource":"repl_main_thread","params":{"model":"claude-opus-5-5","output_config":{"effort":"high"}}}`
	restarted := time.Date(2026, 1, 1, 0, 0, 30, 0, time.UTC)
	tail := []byte(low + "\n" + before + "\n")
	if got := ClaudeTranscriptStateSince(tail, restarted); got.EffortKnown || got.Named != "" {
		t.Fatalf("the earlier Claude's records were read: %#v", got)
	}
	if got := ClaudeTranscriptStateSince(append(tail, after+"\n"...), restarted); got.Effort != "high" {
		t.Fatalf("after the restarted Claude's turn: %#v", got)
	}
	if got := ClaudeTranscriptStateSince(tail, time.Time{}); got.Effort != "low" {
		t.Fatalf("an unknown start reads everything: %#v", got)
	}
}

func TestWithClaudeModelEffortReplacesTheLaunchFlags(t *testing.T) {
	for _, tc := range []struct{ command, model, effort, want string }{
		{"claude --model claude-opus-5-5 --permission-mode bypassPermissions", "fable", "high", "claude --permission-mode bypassPermissions --model fable --effort high"},
		{"claude --model=opus --effort low", "", "max", "claude --model=opus --effort max"},
		{"claude --effort low", "sonnet", "", "claude --effort low --model sonnet"},
		{"claude", "", "", "claude"},
		{"claude -- --model x", "opus", "high", "claude -- --model x"},
	} {
		if got := WithClaudeModelEffort(tc.command, tc.model, tc.effort); got != tc.want {
			t.Errorf("%q + %q/%q = %q, want %q", tc.command, tc.model, tc.effort, got, tc.want)
		}
	}
	// Other arguments keep their quoting byte for byte.
	command := `env CLAUDE_CONFIG_DIR=/x claude --model opus --settings '{"permissions":{"defaultMode":"bypassPermissions"}}' --add-dir '/home/a b'`
	got := WithClaudeModelEffort(command, "default", "high")
	fields, ok := shellquote.Fields(got)
	if !ok || strings.Join(fields, "|") != `env|CLAUDE_CONFIG_DIR=/x|claude|--settings|{"permissions":{"defaultMode":"bypassPermissions"}}|--add-dir|/home/a b|--model|default|--effort|high` {
		t.Fatalf("got %q (%q)", got, fields)
	}
}
