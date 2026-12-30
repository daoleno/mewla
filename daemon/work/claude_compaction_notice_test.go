package work

import (
	"path/filepath"
	"testing"
)

// Claude Code gives a compaction's summary the origin of the turn it lands in:
// in a turn a task's notification began it is "task_notification" (120 of them
// in one computer's transcripts). The summary is still a summary. Read as a
// notice it vanished from the conversation (30 Dec 2026). A turn compacted before
// its first reply stays dated and named from it, as Brain's delivery expects
// (brain/claude_compaction_delivery_test.go).
func TestParseClaudeConversation_CompactSummaryOfATaskTurnIsNotItsNotification(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claude-compact-task.jsonl")
	parent := ""
	record := func(kind, uuid, at string, extra map[string]any) map[string]any {
		line := map[string]any{"type": kind, "cwd": "/repo/mewla", "sessionId": "claude-compact-task", "uuid": uuid, "timestamp": "2026-12-30T" + at + "Z", "parentUuid": parent}
		for key, value := range extra {
			line[key] = value
		}
		parent = uuid
		return line
	}
	text := func(role, content, stop string) map[string]any {
		message := map[string]any{"role": role, "content": content}
		if stop != "" {
			message["content"], message["stop_reason"] = []any{map[string]any{"type": "text", "text": content}}, stop
		}
		return message
	}
	writeJSONL(t, path,
		record("user", "brief", "01:00:00.000", map[string]any{"message": text("user", "Watch the build.", "")}),
		record("assistant", "waiting", "01:00:05.000", map[string]any{"message": text("assistant", "Waiting for the build.", "end_turn")}),
		record("user", "notice", "01:16:20.000", map[string]any{"turnOrigin": "task_notification", "origin": map[string]any{"kind": "task-notification"},
			"message": text("user", "<task-notification>\n<task-id>b1</task-id>\n<status>completed</status>\n<summary>Build finished</summary>\n</task-notification>", "")}),
		record("system", "boundary", "01:16:21.925", map[string]any{"subtype": "compact_boundary", "logicalParentUuid": "notice", "parentUuid": nil}),
		record("user", "summary", "01:16:21.894", map[string]any{"isCompactSummary": true, "turnOrigin": "task_notification",
			"message": text("user", "This session is being continued from a previous conversation.", "")}),
		record("assistant", "reply", "01:16:40.000", map[string]any{"message": text("assistant", "The build passed.", "end_turn")}),
	)
	got, err := parseClaudeConversation(path)
	if err != nil {
		t.Fatal(err)
	}
	activity := got.Activity
	if activity == nil || activity.ID != providerActivityID("claude-compact-task", "summary", 0) || activity.StartedAt != "2026-12-30T01:16:21.894Z" {
		t.Fatalf("the compacted turn = %+v", activity)
	}
	var summaries int
	for _, event := range got.Events {
		if event.Kind == "user_message" && event.Origin == ConversationOriginProvider {
			summaries++
		}
	}
	if summaries != 1 {
		t.Fatalf("the summary is missing from the conversation: %+v", got.Events)
	}
}
