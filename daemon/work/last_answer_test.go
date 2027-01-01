package work

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheLastAnswerIsReadFromATranscriptsEnd(t *testing.T) {
	clock := func(value string) time.Time {
		at, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	claudeAnswer := `{"type":"assistant","timestamp":"2027-01-01T02:50:30.100Z","message":{"model":"claude-opus-5-6","stop_reason":"tool_use","content":[]}}`
	codexAnswer := `{"timestamp":"2027-01-01T02:50:30.100Z","type":"response_item","payload":{"type":"custom_tool_call"}}`
	// A tool's output far longer than the first look back.
	long := strings.Repeat("x", 300<<10)
	for name, c := range map[string]struct {
		lines    []string
		answerAt func([]byte) time.Time
		want     string
	}{
		"claude: in the middle of a turn, before a long tool result": {
			[]string{claudeAnswer, `{"type":"user","timestamp":"2027-01-01T02:51:00Z","message":{"role":"user","content":"\"type\":\"assistant\" ` + long + `"}}`}, claudeAnswerAt, "2027-01-01T02:50:30.1Z"},
		"claude: a refusal is no answer": {
			[]string{claudeAnswer, `{"type":"assistant","timestamp":"2027-01-01T02:52:00Z","isApiErrorMessage":true,"message":{"model":"<synthetic>"}}`}, claudeAnswerAt, "2027-01-01T02:50:30.1Z"},
		"claude: nor is a line of Claude's own": {
			[]string{claudeAnswer, `{"type":"assistant","timestamp":"2027-01-01T02:52:00Z","message":{"model":"<synthetic>"}}`}, claudeAnswerAt, "2027-01-01T02:50:30.1Z"},
		"claude: a line still being written": {
			[]string{claudeAnswer, `{"type":"assistant","timestamp":"2027-01-01T02:52:00Z","mess`}, claudeAnswerAt, "2027-01-01T02:50:30.1Z"},
		"claude: never answered": {
			[]string{`{"type":"user","timestamp":"2027-01-01T02:51:00Z"}`}, claudeAnswerAt, ""},
		"codex: a tool call, not its output nor the person": {
			[]string{codexAnswer, `{"timestamp":"2027-01-01T02:51:00Z","type":"response_item","payload":{"type":"custom_tool_call_output"}}`,
				`{"timestamp":"2027-01-01T02:52:00Z","type":"response_item","payload":{"type":"message","role":"user"}}`}, codexAnswerAt, "2027-01-01T02:50:30.1Z"},
	} {
		path := filepath.Join(t.TempDir(), "t.jsonl")
		if err := os.WriteFile(path, []byte(strings.Join(c.lines, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
		want := time.Time{}
		if c.want != "" {
			want = clock(c.want)
		}
		if got := lastAnswerInTail(path, c.answerAt); !got.Equal(want) {
			t.Errorf("%s: last answer = %v, want %v", name, got, want)
		}
	}
}
