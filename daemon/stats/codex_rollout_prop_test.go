package stats

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug 7eb976ef0: a Codex rollout line longer than 1 MiB (a big tool output, or
// a token_count event carrying a long payload) stopped the reader, and the
// collector fell back to the thread's tokens_used, overcounting large
// rollouts. Property: for any rollout of cumulative token_count events
// between other lines of any length (up to a few MiB), the usage read per day
// is exactly the sum of each event's increase on that day.
func TestPropCodexRolloutUsageSurvivesLongLines(t *testing.T) {
	dir := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		filler := func(label string) string {
			if rapid.IntRange(0, 9).Draw(t, label+"Long") == 0 {
				return strings.Repeat("x", rapid.IntRange(1<<20, 5<<19).Draw(t, label+"Size"))
			}
			return strings.Repeat("y", rapid.IntRange(0, 64).Draw(t, label+"Size"))
		}
		type usage struct{ input, cached, output, reasoning int64 }
		var lines []string
		var total usage
		want := map[string]usage{}
		at := time.Date(2026, 5, 1, 22, 0, 0, 0, time.UTC)
		events := rapid.IntRange(1, 6).Draw(t, "events")
		for i := 0; i < events; i++ {
			lines = append(lines, fmt.Sprintf(`{"type":"response_item","payload":{"output":%q}}`, filler(fmt.Sprintf("before%d", i))))
			at = at.Add(time.Duration(rapid.IntRange(1, 300).Draw(t, fmt.Sprintf("minutes%d", i))) * time.Minute)
			inc := usage{input: rapid.Int64Range(1, 5000).Draw(t, fmt.Sprintf("input%d", i))}
			inc.cached = rapid.Int64Range(0, inc.input).Draw(t, fmt.Sprintf("cached%d", i))
			inc.output = rapid.Int64Range(0, 3000).Draw(t, fmt.Sprintf("output%d", i))
			inc.reasoning = rapid.Int64Range(0, inc.output).Draw(t, fmt.Sprintf("reasoning%d", i))
			total = usage{total.input + inc.input, total.cached + inc.cached, total.output + inc.output, total.reasoning + inc.reasoning}
			day := at.Format("2006-01-02")
			d := want[day]
			want[day] = usage{d.input + inc.input, d.cached + inc.cached, d.output + inc.output, d.reasoning + inc.reasoning}
			lines = append(lines, fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d,"reasoning_output_tokens":%d,"total_tokens":%d}},"rate_limits":{"note":%q}}}`,
				at.Format(time.RFC3339), total.input, total.cached, total.output, total.reasoning, total.input+total.output, filler(fmt.Sprintf("event%d", i))))
		}
		lines = append(lines, filler("after"))
		f, err := os.CreateTemp(dir, "rollout-*.jsonl")
		if err != nil {
			t.Fatal(err)
		}
		path := f.Name()
		defer os.Remove(path)
		if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
			t.Fatal(err)
		}
		f.Close()

		got, err := readCodexUsageByDate(filepath.Clean(path), time.UTC)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		for day, w := range want {
			g := got[day]
			if g.inputTokens != w.input-w.cached || g.cacheRead != w.cached || g.outputTokens != w.output ||
				g.reasoningTokens != w.reasoning || g.totalTokens != w.input+w.output {
				t.Fatalf("%s: read %+v, want %+v", day, g, w)
			}
		}
		if len(got) != len(want) {
			t.Fatalf("read %d days, want %d", len(got), len(want))
		}
	})
}
