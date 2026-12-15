package work

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const headTestSession = "019a0000-0000-7000-8000-00000000head"

func writeHeadRollout(t *testing.T, meta map[string]any, turns, pad int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout-head-"+headTestSession+".jsonl")
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	stamp := func(d time.Duration) string { return at.Add(d).Format("2006-01-02T15:04:05.000Z") }
	var out []byte
	add := func(d time.Duration, kind string, payload map[string]any) {
		raw, err := json.Marshal(map[string]any{"timestamp": stamp(d), "type": kind, "payload": payload})
		if err != nil {
			t.Fatal(err)
		}
		out = append(append(out, raw...), '\n')
	}
	add(0, "session_meta", meta)
	for i := 0; i < turns; i++ {
		d := time.Duration(i) * time.Second
		question := fmt.Sprintf("synthetic question %03d", i)
		answer := fmt.Sprintf("synthetic answer %03d", i)
		add(d, "response_item", map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": question}}})
		add(d, "event_msg", map[string]any{"type": "user_message", "message": question})
		add(d+100*time.Millisecond, "response_item", map[string]any{"type": "function_call_output", "call_id": fmt.Sprintf("call_%d", i), "output": strings.Repeat("x", pad)})
		add(d+200*time.Millisecond, "response_item", map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": answer}}})
		add(d+200*time.Millisecond, "event_msg", map[string]any{"type": "agent_message", "message": answer, "phase": "final_answer"})
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func headMeta() map[string]any {
	return map[string]any{"id": headTestSession, "cwd": "/synthetic", "originator": "codex_cli_rs"}
}

// The head read names every record as the tail read names it, and returns
// exactly the records before the one it was given.
func TestCodexHeadIDsMatchTheTailRead(t *testing.T) {
	path := writeHeadRollout(t, headMeta(), 60, 128<<10)
	tail, err := parseCodexConversation(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(tail.Events) == 0 {
		t.Fatal("empty tail")
	}
	first, ok := CodexEventMarker(tail.Events[0].ID, headTestSession)
	if !ok || first <= 1 {
		t.Fatalf("tail starts at %q: the fixture does not exceed the window", tail.Events[0].ID)
	}
	read, err := LoadCodexConversationHead(context.Background(), path, headTestSession, first)
	if err != nil || read.Outcome != CodexHeadRead {
		t.Fatalf("head: %s %v", read.Outcome, err)
	}
	head := read.Conversation
	if len(read.Boundary) == 0 || read.Boundary[0].ID != tail.Events[0].ID || read.Boundary[0].Body != tail.Events[0].Body {
		t.Fatalf("boundary %+v, tail's first %+v", read.Boundary, tail.Events[0])
	}
	tailIDs := map[string]CodexConversationEvent{}
	for _, event := range tail.Events {
		tailIDs[event.ID] = event
	}
	answers := 0
	for _, event := range head.Events {
		marker, ok := CodexEventMarker(event.ID, headTestSession)
		if !ok || marker >= first {
			t.Fatalf("head event %q at or past %d", event.ID, first)
		}
		if _, dup := tailIDs[event.ID]; dup {
			t.Fatalf("head and tail share %q", event.ID)
		}
		if event.Kind == "assistant_message" {
			answers++
		}
	}
	tailAnswers := 0
	for _, event := range tail.Events {
		if event.Kind == "assistant_message" {
			tailAnswers++
		}
	}
	if answers+tailAnswers != 60 {
		t.Fatalf("head %d + tail %d answers, want 60", answers, tailAnswers)
	}
	// A marker that names no record start (inside a record) reads nothing.
	if inside, err := LoadCodexConversationHead(context.Background(), path, headTestSession, first+1); err != nil || inside.Outcome != CodexHeadBoundaryMissing || len(inside.Conversation.Events) != 0 {
		t.Fatalf("marker inside a record: %s %v", inside.Outcome, err)
	}
	// A later boundary reads the same records under the same ids.
	second, ok := CodexEventMarker(tail.Events[1].ID, headTestSession)
	if !ok {
		t.Fatal("tail's second event")
	}
	longer, err := LoadCodexConversationHead(context.Background(), path, headTestSession, second)
	if err != nil || longer.Outcome != CodexHeadRead {
		t.Fatalf("longer: %s %v", longer.Outcome, err)
	}
	for i, event := range head.Events {
		if longer.Conversation.Events[i].ID != event.ID || longer.Conversation.Events[i].Body != event.Body {
			t.Fatalf("event %d moved: %q vs %q", i, event.ID, longer.Conversation.Events[i].ID)
		}
	}
}

func TestCodexHeadReadsOnlyItsOwnPlainSession(t *testing.T) {
	path := writeHeadRollout(t, headMeta(), 3, 10)
	if read, err := LoadCodexConversationHead(context.Background(), path, "another-session", 100); err != nil || read.Outcome != CodexHeadForeign {
		t.Fatalf("foreign: %s %v", read.Outcome, err)
	}
	rewound := headMeta()
	rewound["history_base"] = map[string]any{"thread_id": "019a0000-0000-7000-8000-0000000parent", "end_byte_offset": 10}
	path = writeHeadRollout(t, rewound, 3, 10)
	if read, err := LoadCodexConversationHead(context.Background(), path, headTestSession, 100); err != nil || read.Outcome != CodexHeadRewound {
		t.Fatalf("rewound: %s %v", read.Outcome, err)
	}
}

func TestCodexHeadBounds(t *testing.T) {
	path := writeHeadRollout(t, headMeta(), 3, 10)
	if read, err := LoadCodexConversationHead(context.Background(), path, headTestSession, maxCodexHeadRead+2); err != nil || read.Outcome != CodexHeadTooLarge {
		t.Fatalf("too large: %s %v", read.Outcome, err)
	}
	busy := writeHeadRollout(t, headMeta(), maxCodexHeadEvents, 1)
	last := lastRecordMarker(t, busy)
	if read, err := LoadCodexConversationHead(context.Background(), busy, headTestSession, last); err != nil || read.Outcome != CodexHeadTooMany {
		t.Fatalf("too many: %s %v", read.Outcome, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := LoadCodexConversationHead(ctx, busy, headTestSession, last); err == nil {
		t.Fatalf("a cancelled head read went on")
	}
}

// lastRecordMarker is the marker of a rollout's last record.
func lastRecordMarker(t *testing.T, path string) int {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	trimmed := strings.TrimSuffix(string(raw), "\n")
	return strings.LastIndex(trimmed, "\n") + 2
}

// Only whole records within the bound are read: a boundary record still
// being written (no newline) or over its own bound reads nothing.
func TestCodexHeadReadsOnlyWholeBoundedRecords(t *testing.T) {
	path := writeHeadRollout(t, headMeta(), 4, 10)
	last := lastRecordMarker(t, path)
	// (The last record is an assistant mirror: it reads, and shows no row.)
	if read, err := LoadCodexConversationHead(context.Background(), path, headTestSession, last); err != nil || read.Outcome != CodexHeadRead || len(read.Conversation.Events) == 0 {
		t.Fatalf("whole: %s %d %v", read.Outcome, len(read.Conversation.Events), err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw[:len(raw)-1], 0o600); err != nil {
		t.Fatal(err)
	}
	if read, err := LoadCodexConversationHead(context.Background(), path, headTestSession, last); err != nil || read.Outcome != CodexHeadBoundaryMissing || len(read.Conversation.Events) != 0 {
		t.Fatalf("unfinished boundary: %s %v", read.Outcome, err)
	}
	// A boundary record over its bound.
	huge := append(append([]byte(nil), raw[:last-1]...), []byte(`{"timestamp":"2026-12-01T08:01:00.000Z","type":"event_msg","payload":{"type":"agent_message","message":"`+strings.Repeat("y", maxCodexHeadBoundary)+`"}}`+"\n")...)
	if err := os.WriteFile(path, huge, 0o600); err != nil {
		t.Fatal(err)
	}
	if read, err := LoadCodexConversationHead(context.Background(), path, headTestSession, last); err != nil || read.Outcome != CodexHeadBoundaryMissing {
		t.Fatalf("oversized boundary: %s %v", read.Outcome, err)
	}
}
