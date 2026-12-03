package work

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug 323d1ddd0: the Model row read Claude's effort only from a /model switch
// that named one, so after a turn (or a switch that kept the effort) a Brain
// running High showed Default. Property: for any Claude transcript of
// switches, turn requests, side queries, replies and /effort answers, the
// effort read is the one stated by the latest record that states it (the
// main thread's request, a /effort answer, or a switch naming an effort).
func TestPropClaudeEffortIsTheLatestStated(t *testing.T) {
	efforts := []string{"low", "medium", "high", "xhigh", "max"}
	rapid.Check(t, func(t *rapid.T) {
		at := time.Date(2026, 11, 29, 19, 0, 0, 0, time.UTC)
		stamp := func() string {
			at = at.Add(time.Second)
			return at.Format(time.RFC3339)
		}
		var lines []string
		want := ""
		for step, steps := 0, rapid.IntRange(1, 8).Draw(t, "records"); step < steps; step++ {
			effort := rapid.SampledFrom(efforts).Draw(t, "effort")
			switch rapid.IntRange(0, 5).Draw(t, "record") {
			case 0: // a switch that keeps the effort names none
				lines = append(lines,
					fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":"<command-name>/model</command-name>\n            <command-message>model</command-message>\n            <command-args></command-args>"}}`, stamp()),
					fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":"<local-command-stdout>Set model to `+"`Opus 5.5`"+` for this session only</local-command-stdout>"}}`, stamp()))
			case 1: // a switch that names its effort
				lines = append(lines,
					fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":"<command-name>/model</command-name>\n            <command-message>model</command-message>\n            <command-args></command-args>"}}`, stamp()),
					fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"role":"user","content":"<local-command-stdout>Set model to `+"`Opus 5.5`"+` for this session only with `+"`%s`"+` effort</local-command-stdout>"}}`, stamp(), effort))
				want = effort
			case 2: // the main thread's request of a turn
				lines = append(lines, fmt.Sprintf(`{"type":"api-request","timestamp":%q,"querySource":"repl_main_thread","params":{"model":"claude-opus-5-5","output_config":{"effort":%q}}}`, stamp(), effort))
				want = effort
			case 3: // a side query has an effort of its own
				lines = append(lines, fmt.Sprintf(`{"type":"api-request","timestamp":%q,"querySource":"compact","params":{"model":"claude-haiku-5-5","output_config":{"effort":%q}}}`, stamp(), effort))
			case 4: // a reply says nothing about effort
				lines = append(lines, fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"model":"claude-opus-5-5","role":"assistant"}}`, stamp()))
			case 5: // /effort
				lines = append(lines, fmt.Sprintf(`{"type":"system","subtype":"local_command","timestamp":%q,"content":"<local-command-stdout>Set effort level to %s: Deeper</local-command-stdout>"}`, stamp(), effort))
				want = effort
			}
		}
		got := ClaudeTranscriptState([]byte(strings.Join(lines, "\n") + "\n"))
		if got.Effort != want {
			t.Fatalf("effort read %q, the latest record states %q:\n%s", got.Effort, want, strings.Join(lines, "\n"))
		}
	})
}
