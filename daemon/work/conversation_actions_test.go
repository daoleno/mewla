package work

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestConversationActionsAreWhereCallsActedNewestFirst(t *testing.T) {
	conversation := CodexConversation{Events: []CodexConversationEvent{
		{ID: "1", Kind: "tool_call", ToolName: "Edit", Input: `{"file_path":"/work/tree-a/app.ts","old_string":"x","new_string":"y"}`},
		{ID: "2", Kind: "tool_call", ToolName: "Read", Input: `{"file_path":"/work/tree-b/readme.md"}`},
		{ID: "3", Kind: "command", Command: "cd /work/tree-b && go test ./..."},
		{ID: "4", Kind: "patch", Files: []string{"/work/tree-c/main.go"}},
		{ID: "5", Kind: "assistant_message", Role: "assistant", Body: "Now in /work/tree-d"},
		{ID: "6", Kind: "tool_call", ToolName: "Grep", Input: `{"pattern":"x","path":"/work/tree-e"}`},
	}}
	texts := ConversationActions(conversation)
	if len(texts) != 3 {
		t.Fatalf("actions = %+v, want the patch, the command and the edit only", texts)
	}
	for index, want := range []struct {
		text string
		edit bool
	}{{"/work/tree-c/main.go", true}, {"/work/tree-b && go test", false}, {"/work/tree-a/app.ts", true}} {
		if !strings.Contains(texts[index].Text, want.text) || texts[index].Edit != want.edit {
			t.Fatalf("action %d = %+v, want %+v (newest first)", index, texts[index], want)
		}
	}
}

func TestConversationActionsOfEveryAgentsRecordedTurns(t *testing.T) {
	dir := filepath.Join("testdata", "tooldisplay")
	loads := map[string]func() (CodexConversation, error){
		"claude": func() (CodexConversation, error) {
			return parseClaudeConversationFull(filepath.Join(dir, "claude.jsonl"))
		},
		"codex": func() (CodexConversation, error) { return parseCodexConversation(filepath.Join(dir, "codex.jsonl")) },
		"pi":    func() (CodexConversation, error) { return parsePiConversation(filepath.Join(dir, "pi.jsonl")) },
	}
	for name, load := range loads {
		conversation, err := load()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := 0
		for _, event := range conversation.Events {
			if tool, ok := conversationToolOf(event); ok && (tool.Kind == ToolKindCommand || tool.Kind == ToolKindEdit) {
				want++
			}
		}
		if got := len(ConversationActions(conversation)); want == 0 || got == 0 || got > want {
			t.Fatalf("%s: %d texts for %d commands and edits", name, got, want)
		}
	}
}
