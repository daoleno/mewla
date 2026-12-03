package work

import (
	"path/filepath"
	"strings"
	"testing"
)

func claudeRewindUser(uuid, parent, text string) map[string]any {
	return map[string]any{
		"type": "user", "uuid": uuid, "parentUuid": parent, "sessionId": "rewind",
		"timestamp": "2026-10-21T01:00:00.000Z",
		"message":   map[string]any{"role": "user", "content": text},
	}
}

func claudeRewindAssistant(uuid, parent, text string) map[string]any {
	return map[string]any{
		"type": "assistant", "uuid": uuid, "parentUuid": parent, "sessionId": "rewind",
		"timestamp": "2026-10-21T01:00:01.000Z",
		"message": map[string]any{
			"role": "assistant", "stop_reason": "end_turn",
			"content": []map[string]any{{"type": "text", "text": text}},
		},
	}
}

func claudeConversationBodies(t *testing.T, path string) []string {
	t.Helper()
	got, err := parseClaudeConversation(path)
	if err != nil {
		t.Fatalf("parseClaudeConversation: %v", err)
	}
	var bodies []string
	for _, event := range got.Events {
		if event.Kind == "user_message" || event.Kind == "assistant_message" {
			bodies = append(bodies, event.Role+": "+event.Body)
		}
	}
	return bodies
}

// Parallel tool results share a parent with each other, never with a second
// human prompt, so they are not a fork.
func TestParseClaudeConversation_ParallelToolResultsAreNotAFork(t *testing.T) {
	toolResult := func(uuid, parent, id string) map[string]any {
		return map[string]any{
			"type": "user", "uuid": uuid, "parentUuid": parent, "sessionId": "rewind",
			"timestamp": "2026-10-21T01:00:02.000Z",
			"message": map[string]any{"role": "user", "content": []map[string]any{
				{"type": "tool_result", "tool_use_id": id, "content": "ok"},
			}},
		}
	}
	path := filepath.Join(t.TempDir(), "parallel.jsonl")
	writeJSONL(t, path,
		claudeRewindUser("u1", "", "run both"),
		claudeRewindAssistant("a1", "u1", "running"),
		toolResult("t1", "a1", "call-1"),
		toolResult("t2", "a1", "call-2"),
		claudeRewindAssistant("a2", "t2", "done"),
	)
	got := strings.Join(claudeConversationBodies(t, path), "\n")
	want := "user: run both\nassistant: running\nassistant: done"
	if got != want {
		t.Fatalf("parallel tool results changed the conversation:\n%s\nwant:\n%s", got, want)
	}
}

// Esc is recorded as a user-shaped line. It must not show as a prompt, and the
// turn it stopped must end, or the person could neither edit nor resend.
func TestParseClaudeConversation_InterruptEndsTheTurnWithoutAPrompt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "interrupt.jsonl")
	writeJSONL(t, path,
		claudeRewindUser("u1", "", "count slowly"),
		map[string]any{
			"type": "assistant", "uuid": "a1", "parentUuid": "u1", "sessionId": "rewind",
			"timestamp": "2026-10-21T01:00:01.000Z",
			"message": map[string]any{"role": "assistant", "stop_reason": "tool_use", "content": []map[string]any{
				{"type": "tool_use", "id": "call-1", "name": "Bash", "input": map[string]any{"command": "sleep 20"}},
			}},
		},
		map[string]any{
			"type": "user", "uuid": "u2", "parentUuid": "a1", "sessionId": "rewind",
			"timestamp": "2026-10-21T01:00:02.000Z",
			"message": map[string]any{"role": "user", "content": []map[string]any{
				{"type": "text", "text": "[Request interrupted by user for tool use]"},
			}},
		},
	)
	got, err := parseClaudeConversation(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range got.Events {
		if event.Kind == "user_message" && strings.HasPrefix(event.Body, "[Request interrupted") {
			t.Fatalf("the interrupt note showed as a prompt: %+v", event)
		}
	}
	if got.Activity != nil && got.Activity.Status == ProviderActivityRunning {
		t.Fatalf("the stopped turn is still running: %+v", got.Activity)
	}
}
