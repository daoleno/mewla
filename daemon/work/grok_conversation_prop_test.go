package work

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// propGrokHistory draws a Grok chat_history: people's messages, replies with
// any number of tool calls (a goal session can run hundreds in a row), tool
// results and reasoning. It returns the records and the bodies of the last
// user and assistant messages.
func propGrokHistory(t *rapid.T) (records []map[string]any, lastUser, lastAssistant string) {
	call := 0
	steps := rapid.IntRange(1, 12).Draw(t, "steps")
	for step := 0; step < steps; step++ {
		switch rapid.IntRange(0, 3).Draw(t, "kind") {
		case 0:
			lastUser = fmt.Sprintf("Please check part %d of the plan", step)
			records = append(records, map[string]any{"type": "user", "content": lastUser})
		case 1:
			var calls []map[string]any
			for range rapid.SampledFrom([]int{0, 1, 2, 3, 30, 260}).Draw(t, "tool calls") {
				call++
				calls = append(calls, map[string]any{"id": fmt.Sprintf("call-%d", call), "name": "Grep", "arguments": fmt.Sprintf(`{"pattern":"p%d"}`, call)})
			}
			record := map[string]any{"type": "assistant", "tool_calls": calls}
			if rapid.Bool().Draw(t, "says something") {
				lastAssistant = fmt.Sprintf("Looked at step %d and found it fine", step)
				record["content"] = lastAssistant
			}
			records = append(records, record)
		case 2:
			if call > 0 {
				records = append(records, map[string]any{"type": "tool_result", "tool_call_id": fmt.Sprintf("call-%d", rapid.IntRange(1, call).Draw(t, "result of")), "content": "found 1"})
			}
		case 3:
			records = append(records, map[string]any{"type": "reasoning", "summary": []map[string]any{{"type": "summary_text", "text": "Thinking about it"}}, "status": "completed"})
		}
	}
	return records, lastUser, lastAssistant
}

func propParseGrok(t *rapid.T, dir string, records []map[string]any) CodexConversation {
	summary, _ := json.Marshal(map[string]any{"info": map[string]any{"id": "grok-prop-1", "cwd": "/repo"}})
	if err := os.WriteFile(filepath.Join(dir, grokSummaryFile), summary, 0o644); err != nil {
		t.Fatal(err)
	}
	var lines strings.Builder
	for _, record := range records {
		raw, _ := json.Marshal(record)
		lines.Write(raw)
		lines.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(dir, grokChatHistoryFile), []byte(lines.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	conversation, err := parseGrokConversation(dir)
	if err != nil {
		t.Fatal(err)
	}
	return conversation
}

// Bug acce1458e: Grok event ids were "<session>:<line>", so one chat_history
// line with a reply and its tool calls made several events with one id and the
// chat list had duplicate keys. Property: for any chat history, every event of
// the conversation has its own id.
func TestPropGrokEventIDsAreUnique(t *testing.T) {
	dir := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		records, _, _ := propGrokHistory(t)
		conversation := propParseGrok(t, dir, records)
		seen := map[string]int{}
		for index, event := range conversation.Events {
			if previous, ok := seen[event.ID]; ok {
				t.Fatalf("events %d and %d share id %q", previous, index, event.ID)
			}
			seen[event.ID] = index
		}
	})
}

// Bug dc8a47794: the Grok chat kept the newest 240 events whatever they were,
// so a run of tool calls (and trailing tool spam) pushed the latest messages
// out and the chat ended on tools instead of the latest reply. Property: for
// any chat history, the latest user message and the latest reply are in the
// conversation, and no tool event comes after the last message.
func TestPropGrokChatEndsOnLatestMessages(t *testing.T) {
	dir := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		records, lastUser, lastAssistant := propGrokHistory(t)
		conversation := propParseGrok(t, dir, records)
		found := map[string]bool{}
		lastMessage := -1
		for index, event := range conversation.Events {
			if event.Kind == "user_message" || event.Kind == "assistant_message" {
				found[strings.TrimSpace(event.Body)] = true
				lastMessage = index
			}
		}
		for _, body := range []string{lastUser, lastAssistant} {
			if body != "" && !found[body] {
				t.Fatalf("latest message %q is not in the %d events", body, len(conversation.Events))
			}
		}
		if lastMessage < 0 {
			return
		}
		for _, event := range conversation.Events[lastMessage+1:] {
			if event.Kind == "tool" {
				t.Fatalf("tool %q after the last message (%d events)", event.ToolName, len(conversation.Events))
			}
		}
	})
}
