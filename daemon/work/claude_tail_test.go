package work

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type claudeTailFixture struct {
	lines  []string
	parent string
	next   int
}

func (f *claudeTailFixture) record(kind, content, parent string) string {
	f.next++
	uuid := fmt.Sprintf("u%06d", f.next)
	pad := strings.Repeat("x", 600)
	stopReason := ""
	if kind == "assistant" {
		stopReason = "end_turn"
	}
	f.lines = append(f.lines, fmt.Sprintf(
		`{"type":%q,"uuid":%q,"parentUuid":%q,"sessionId":"sess","cwd":"/work","timestamp":"2026-10-23T00:%02d:00Z","message":{"role":%q,"content":%s,"stop_reason":%q},"pad":%q}`,
		kind, uuid, parent, f.next%60, kind, content, stopReason, pad))
	return uuid
}

// turn appends one prompt and its reply on the live branch.
func (f *claudeTailFixture) turn(n int) (prompt string) {
	prompt = f.record("user", fmt.Sprintf("%q", fmt.Sprintf("prompt %d", n)), f.parent)
	f.parent = f.record("assistant", fmt.Sprintf(`[{"type":"text","text":"reply %d"}]`, n), prompt)
	return prompt
}

func (f *claudeTailFixture) write(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sess.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(f.lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func withSmallClaudeTail(t *testing.T) {
	t.Helper()
	minBytes, window := claudeTailMinBytes, claudeTailInitialWindow
	claudeTailMinBytes, claudeTailInitialWindow = 1<<10, 16<<10
	t.Cleanup(func() { claudeTailMinBytes, claudeTailInitialWindow = minBytes, window })
}

func requireTailMatchesFull(t *testing.T, path string) (parsedLines int) {
	t.Helper()
	claudeTailObserve = func(lines int) { parsedLines = lines }
	t.Cleanup(func() { claudeTailObserve = nil })
	tail, ok, err := parseClaudeConversationTail(path)
	if err != nil || !ok {
		t.Fatalf("tail parse ok=%v err=%v", ok, err)
	}
	full, err := parseClaudeConversationFull(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tail, full) {
		if !reflect.DeepEqual(tail.Events, full.Events) {
			t.Fatalf("tail parse events differ from full parse")
		}
		t.Fatalf("tail parse differs from full parse:\n tail=%+v\n full=%+v", tail.Activity, full.Activity)
	}
	if len(tail.Events) != maxCodexConversationEvents {
		t.Fatalf("events = %d, want %d", len(tail.Events), maxCodexConversationEvents)
	}
	return parsedLines
}

func TestClaudeTailParseMatchesFullParseAndStaysBounded(t *testing.T) {
	withSmallClaudeTail(t)
	small, large := &claudeTailFixture{}, &claudeTailFixture{}
	for n := 0; n < 400; n++ {
		small.turn(n)
	}
	for n := 0; n < 4000; n++ {
		large.turn(n)
	}
	smallLines := requireTailMatchesFull(t, small.write(t))
	largeLines := requireTailMatchesFull(t, large.write(t))
	if largeLines != smallLines {
		t.Fatalf("a 10x larger transcript parsed %d lines, want the same %d", largeLines, smallLines)
	}
	if largeLines > 2000 {
		t.Fatalf("parsed %d lines of an 8000-line transcript", largeLines)
	}
}

func TestClaudeTailParseKeepsSeqOfBlankLineTranscripts(t *testing.T) {
	withSmallClaudeTail(t)
	f := &claudeTailFixture{}
	for n := 0; n < 400; n++ {
		f.turn(n)
		if n%7 == 0 {
			f.lines = append(f.lines, "")
		}
	}
	requireTailMatchesFull(t, f.write(t))
}

func TestClaudeTailParseSkipsSmallTranscripts(t *testing.T) {
	f := &claudeTailFixture{}
	for n := 0; n < 400; n++ {
		f.turn(n)
	}
	if _, ok, err := parseClaudeConversationTail(f.write(t)); ok || err != nil {
		t.Fatalf("small transcript ok=%v err=%v, want the full parse", ok, err)
	}
}

// Proving what Claude was given reads back to when it was sent, however many
// events came after; what Chat shows stays the newest.
func TestClaudeConversationSinceHoldsEveryLaterEvent(t *testing.T) {
	f := &claudeTailFixture{}
	started := time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC)
	stamp := func(n int) string { return started.Add(time.Duration(n) * time.Second).Format(time.RFC3339) }
	for n := 0; n < 2000; n++ {
		f.turn(n)
		for back, at := 2, stamp(2*n); back > 0; back, at = back-1, stamp(2*n+1) {
			line := &f.lines[len(f.lines)-back]
			from := strings.Index(*line, `"timestamp":"`) + len(`"timestamp":"`)
			*line = (*line)[:from] + at + (*line)[from+strings.Index((*line)[from:], `"`):]
		}
	}
	path := f.write(t)
	since := started.Add(2 * 1000 * time.Second)
	for _, tail := range []bool{false, true} {
		if tail {
			withSmallClaudeTail(t)
		}
		conversation, err := parseClaudeConversationSince(path, since)
		if err != nil {
			t.Fatal(err)
		}
		prompts := 0
		for _, event := range conversation.Events {
			if event.Kind == "user_message" && !parseNormalizedCodexTimestamp(event.Timestamp).Before(since) {
				prompts++
			}
		}
		if prompts != 1000 {
			t.Fatalf("tail=%v: %d of the 1000 prompts since", tail, prompts)
		}
		if tail && len(conversation.Events) == 4000 {
			t.Fatal("the whole transcript was read for its second half")
		}
		turns := conversation.Turns
		if len(turns) < 1000 || turns[len(turns)-1] != *conversation.Activity || turns[len(turns)-1000].StartedAt != normalizeCodexTimestamp(stamp(2000)) {
			t.Fatalf("tail=%v: %d turns do not name the one of each prompt", tail, len(turns))
		}
	}
	shown, err := parseClaudeConversationFull(path)
	if err != nil || len(shown.Events) != maxCodexConversationEvents {
		t.Fatalf("shown events=%d err=%v", len(shown.Events), err)
	}
}
