package work

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"pgregory.net/rapid"
)

// Bug fdbca99ec: a message Claude absorbed mid-turn is recorded as a
// queued_command whose prompt is the bare paste envelope, and its digest was
// not unwrapped, so Brain's admission never claimed the echo and the message
// showed twice. Property: for any submitted text and paste id, the
// queued_command of its bare envelope projects one user message whose
// unwrapped digest is the submitted text's own and whose native digest is the
// envelope's.
func TestPropClaudeQueuedPasteKeepsSubmittedDigest(t *testing.T) {
	dir := t.TempDir()
	text := rapid.StringOf(rapid.OneOf(
		rapid.RuneFrom([]rune("ab \n\t<>/\"为啥呢-:")),
		rapid.Rune(),
	))
	rapid.Check(t, func(t *rapid.T) {
		submitted := "x" + text.Draw(t, "text")
		id := rapid.StringMatching(`[0-9a-f]{4}`).Draw(t, "id")
		bare := fmt.Sprintf("<pasted_content id=%q>\n%s\n</pasted_content id=%q>", id, submitted, id)
		record, err := json.Marshal(map[string]any{
			"type": "attachment", "uuid": "q1", "timestamp": "2026-11-14T15:58:59.152Z", "sessionId": "5ecced80-be50-44b3-aa3e-7dfa7243c74e",
			"attachment": map[string]any{
				"type": "queued_command", "prompt": bare, "commandMode": "prompt",
				"origin": map[string]any{"kind": "human"}, "humanTurn": true,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "claude.jsonl")
		if err := os.WriteFile(path, append(record, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		conversation, err := parseClaudeConversation(path)
		if err != nil {
			t.Fatal(err)
		}
		var users []CodexConversationEvent
		for _, event := range conversation.Events {
			if event.Kind == "user_message" {
				users = append(users, event)
			}
		}
		if len(users) != 1 {
			t.Fatalf("%d user messages for %q", len(users), bare)
		}
		if got, want := users[0].AdmissionSHA256, fmt.Sprintf("%x", sha256.Sum256([]byte(bare))); got != want {
			t.Fatalf("native digest %q, want the envelope's %q", got, want)
		}
		if got, want := users[0].AdmissionUnwrappedSHA256, fmt.Sprintf("%x", sha256.Sum256([]byte(submitted))); got != want {
			t.Fatalf("unwrapped digest of %q is %q, want the submitted text's %q", bare, got, want)
		}
	})
}
