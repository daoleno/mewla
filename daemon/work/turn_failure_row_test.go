package work

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/opencodeapi/opencodeapitest"
)

// A turn that ends without an answer (the provider refused it, the agent
// exited) has one failure row carrying the provider's failure: Brain's Chat
// keeps that row as the turn's reply and counts it as reply_failed. Only
// Claude's reader marked one; every other agent's refusal was a live-only
// status row, or nothing at all (OpenCode, agy).

func failureRows(events []CodexConversationEvent) []CodexConversationEvent {
	var rows []CodexConversationEvent
	for _, event := range events {
		if event.ProviderError != nil {
			rows = append(rows, event)
		}
	}
	return rows
}

func TestCodexFailedTurnHasOneFailureRow(t *testing.T) {
	w := newCodexRolloutWriter()
	// Codex says it twice: the error, then the turn's end with it.
	w.turn("t1", "hi")
	w.record("event_msg", map[string]any{"type": "error", "message": "unexpected status 401 Unauthorized", "codex_error_info": "unauthorized"})
	w.record("event_msg", map[string]any{"type": "task_complete", "turn_id": "t1",
		"error": map[string]any{"message": "unexpected status 401 Unauthorized", "codex_error_info": "unauthorized"}})
	// A non-fatal error is not the turn's failure, nor is a good turn.
	w.turn("t2", "again")
	w.record("event_msg", map[string]any{"type": "error", "message": "rollback failed", "codex_error_info": "thread_rollback_failed"})
	w.response("Done.")
	w.end("t2")
	// The next refusal is its own turn's row.
	w.turn("t3", "once more")
	w.record("event_msg", map[string]any{"type": "task_complete", "turn_id": "t3",
		"error": map[string]any{"message": "usage limit reached", "codex_error_info": "usage_limit_exceeded"}})
	got := w.parse(t, t.TempDir(), len(w.lines))
	rows := failureRows(got.Events)
	if len(rows) != 2 {
		t.Fatalf("failure rows = %#v, want 2", rows)
	}
	if rows[0].Kind != "status" || rows[0].Status != "failed" || rows[0].Title != "Codex error" ||
		rows[0].Body != "unexpected status 401 Unauthorized" || rows[0].ProviderError.Code != "unauthorized" {
		t.Fatalf("first failure row = %#v (%+v)", rows[0], rows[0].ProviderError)
	}
	if rows[1].ProviderError.Code != "usage_limit_exceeded" || rows[1].Body != "usage limit reached" {
		t.Fatalf("second failure row = %#v (%+v)", rows[1], rows[1].ProviderError)
	}
}

func TestPiTurnEndingOnErrorHasFailureRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	content := strings.Join([]string{
		`{"type":"session","version":3,"id":"sess-f","timestamp":"2026-08-06T00:00:00.000Z","cwd":"/repo"}`,
		`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-08-06T00:00:01.000Z","message":{"role":"user","content":"go"}}`,
		`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-08-06T00:00:02.000Z","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"401 invalid x-api-key"}}`,
		// A recovered error (the provider went on) is not the turn's failure.
		`{"type":"message","id":"u2","parentId":"a1","timestamp":"2026-08-06T00:00:03.000Z","message":{"role":"user","content":"again"}}`,
		`{"type":"message","id":"a2","parentId":"u2","timestamp":"2026-08-06T00:00:04.000Z","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"upstream HTTP 503"}}`,
		`{"type":"message","id":"a3","parentId":"a2","timestamp":"2026-08-06T00:00:05.000Z","message":{"role":"assistant","content":[{"type":"text","text":"done"}],"stopReason":"stop"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := parsePiConversation(path)
	if err != nil {
		t.Fatal(err)
	}
	rows := failureRows(got.Events)
	if len(rows) != 1 || rows[0].Body != "401 invalid x-api-key" || rows[0].Status != "failed" ||
		rows[0].ProviderError.Message != "401 invalid x-api-key" {
		t.Fatalf("failure rows = %#v", rows)
	}
}

func TestOpenCodeFailedIdleHasFailureRow(t *testing.T) {
	service := opencodeapitest.Install(t)
	started := time.Date(2026, 8, 6, 0, 0, 10, 0, time.UTC)
	service.PutSession(opencodeapitest.Session{ID: "ses_f", Directory: "/repo", Created: started, Updated: started})
	service.PutMessage("ses_f", opencodeapitest.User("msg_u", started, "go"))
	idle := opencodeapitest.Idle("msg_i", started.Add(time.Second), "failed")
	idle["error"] = map[string]any{"_tag": "ProviderAuthError", "message": "No API key for anthropic"}
	service.PutMessage("ses_f", idle)
	// An interrupted turn the person stopped is no failure.
	service.PutMessage("ses_f", opencodeapitest.User("msg_u2", started.Add(2*time.Second), "again"))
	stopped := opencodeapitest.Idle("msg_i2", started.Add(3*time.Second), "interrupted")
	stopped["error"] = map[string]any{"_tag": "MessageAbortedError", "message": "aborted"}
	service.PutMessage("ses_f", stopped)
	conversation, err := parseOpenCodeConversation("ses_f")
	if err != nil {
		t.Fatal(err)
	}
	rows := failureRows(conversation.Events)
	if len(rows) != 1 || rows[0].ID != "msg_i:error" || rows[0].Body != "No API key for anthropic" ||
		rows[0].Title != "OpenCode error" || rows[0].ProviderError.Code != "ProviderAuthError" {
		t.Fatalf("failure rows = %#v", rows)
	}
}

func TestAntigravityFailedTurnHasFailureRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agy.jsonl")
	var lines []string
	for _, record := range []map[string]any{
		{"t": "session", "at": "2026-08-06T00:00:00Z", "conversation": "agy-conv"},
		{"t": "user", "at": "2026-08-06T00:00:01Z", "turn": "agy-conv:1", "text": "hi"},
		{"t": "turn_end", "at": "2026-08-06T00:00:02Z", "turn": "agy-conv:1", "stop": "error",
			"error": "429 resource exhausted", "error_code": "resource_exhausted", "http_status": 429},
	} {
		raw, _ := json.Marshal(record)
		lines = append(lines, string(raw))
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	conversation, err := ParseAntigravitySessionLog(path)
	if err != nil {
		t.Fatal(err)
	}
	rows := failureRows(conversation.Events)
	if len(rows) != 1 || rows[0].ID != "agy-conv:failed:agy-conv:1" || rows[0].Body != "429 resource exhausted" ||
		rows[0].ProviderError.HTTPStatus != 429 || rows[0].Timestamp == "" {
		t.Fatalf("failure rows = %#v", rows)
	}
	if last := conversation.Events[len(conversation.Events)-1]; last.ID != rows[0].ID {
		t.Fatalf("failure row is not last (agy rows are numbered by position): %#v", conversation.Events)
	}
}

// Claude's refusal is an assistant record of its own (isApiErrorMessage): the
// row is the assistant message, carrying the failure.
func TestClaudeRefusalReplyCarriesFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	lines := []string{
		`{"type":"user","uuid":"u1","timestamp":"2026-10-11T16:15:00.000Z","sessionId":"s1","message":{"role":"user","content":"hi"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-10-11T16:15:01.000Z","sessionId":"s1","isApiErrorMessage":true,"error":"authentication_failed","apiErrorStatus":401,"message":{"model":"<synthetic>","role":"assistant","stop_reason":"stop_sequence","content":[{"type":"text","text":"API Error: 401 Invalid authentication credentials"}]}}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	conversation, err := parseClaudeConversation(path)
	if err != nil {
		t.Fatal(err)
	}
	rows := failureRows(conversation.Events)
	if len(rows) != 1 || rows[0].Kind != "assistant_message" || rows[0].ProviderError.Code != "authentication_failed" ||
		rows[0].ProviderError.HTTPStatus != 401 {
		t.Fatalf("failure rows = %#v", rows)
	}
}
