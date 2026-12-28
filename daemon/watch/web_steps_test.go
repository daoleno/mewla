package watch

import (
	"slices"
	"strings"
	"testing"
)

func TestClaudeStepsKnowsWhichPagesWereRead(t *testing.T) {
	stdout := strings.Join([]string{
		`{"type":"system","subtype":"init"}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"WebFetch","input":{"url":"https://a.example"}},{"type":"tool_use","id":"b","name":"WebFetch","input":{"url":"https://b.example"}},{"type":"tool_use","id":"c","name":"WebFetch","input":{"url":"https://c.example"}},{"type":"tool_use","id":"s","name":"WebSearch","input":{"query":"q"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","content":"The page says so."},{"type":"tool_result","tool_use_id":"b","is_error":true,"content":"HTTP 403"},{"type":"tool_result","tool_use_id":"c","content":[{"type":"text","text":"REDIRECT DETECTED: https://d.example"}]},{"type":"tool_result","tool_use_id":"s","content":"results"}]}}`,
		`{"type":"user","message":{"content":"plain"}}`,
		`{"type":"result","is_error":false,"structured_output":{"x":1}}`,
	}, "\n")
	result, opened, pages := claudeSteps(stdout)
	if !strings.Contains(result, `"type":"result"`) || !slices.Equal(opened, []string{"https://a.example"}) || !strings.Contains(pages["https://a.example"], "says so") {
		t.Errorf("%q %v %v", result, opened, pages)
	}
	if result, _, _ := claudeSteps("command not found"); result != "command not found" {
		t.Errorf("%q", result)
	}
}
