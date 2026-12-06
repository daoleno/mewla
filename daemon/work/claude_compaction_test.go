package work

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Turn recovery waits on Claude's compact_boundary after sending /compact.
func TestClaudeConversationRecordsWhenItWasCompacted(t *testing.T) {
	b := newClaudeConversationBuilder("s1")
	lines := []string{
		`{"type":"user","uuid":"u1","timestamp":"2026-11-18T19:20:43.104Z","sessionId":"s1","message":{"role":"user","content":"Now a long answer"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-11-18T19:20:43.173Z","sessionId":"s1","isApiErrorMessage":true,"error":"invalid_request","apiErrorStatus":413,"message":{"role":"assistant","content":[{"type":"text","text":"Request too large (max 32MB). Run /compact"}]}}`,
	}
	for i, line := range lines {
		b.consumeLine(i+1, []byte(line))
	}
	if got := b.conversation().CompactedAt; got != "" {
		t.Fatalf("compacted before any compaction: %q", got)
	}
	b.consumeLine(3, []byte(`{"type":"system","subtype":"compact_boundary","uuid":"c1","timestamp":"2026-11-18T19:24:12.367Z","sessionId":"s1","content":"Conversation compacted"}`))
	got := b.conversation().CompactedAt
	if got == "" || got[:19] != "2026-11-18T19:24:12" {
		t.Fatalf("CompactedAt = %q", got)
	}
	// The incremental reader answers with snapshot(), which the turn-recovery
	// supervisor polls; it used to leave the field out.
	if snap := b.snapshot().CompactedAt; snap != got {
		t.Fatalf("snapshot CompactedAt = %q, want %q", snap, got)
	}
}

// A /compact Claude could not carry out is a local_command record with a
// failed outcome; turn recovery reads it instead of waiting out its bound.
func TestClaudeConversationRecordsAFailedCompaction(t *testing.T) {
	b := newClaudeConversationBuilder("s1")
	b.consumeLine(1, []byte(`{"type":"user","uuid":"u1","timestamp":"2026-11-18T19:51:57.734Z","sessionId":"s1","message":{"role":"user","content":"<command-name>/compact</command-name>"}}`))
	b.consumeLine(2, []byte(`{"type":"system","subtype":"local_command","content":"<local-command-stderr>Compaction failed · attached media exceeds size limits</local-command-stderr>","level":"info","timestamp":"2026-11-18T19:51:57.811Z","uuid":"c2","isMeta":false,"commandRun":{"command":"compact","args":""},"commandOutcome":{"kind":"failed"},"sessionId":"s1"}`))
	for name, got := range map[string]CodexConversation{"conversation": b.conversation(), "snapshot": b.snapshot()} {
		if got.CompactedAt != "" || got.CompactFailedAt == "" || got.CompactFailedAt[:19] != "2026-11-18T19:51:57" ||
			got.CompactFailure != "Compaction failed · attached media exceeds size limits" {
			t.Fatalf("%s: compacted %q failed %q %q", name, got.CompactedAt, got.CompactFailedAt, got.CompactFailure)
		}
	}
}

// A real compaction (Claude Code 2.1.336 /compact, captured in testdata): the
// summary that opens the compacted conversation is the one record that reads
// like a message. It must stay marked as the provider's own, so Chat shows a
// status row instead of the summary; the /compact bookkeeping records stay
// off the conversation, and the person's and Claude's real messages stay.
func TestClaudeConversationMarksARealCompactionSummaryAsTheProviders(t *testing.T) {
	got, err := parseClaudeConversation(filepath.Join("testdata", "claude_compact.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var shape []string
	for _, event := range got.Events {
		shape = append(shape, event.Kind+"/"+event.Origin)
		if event.Origin == ConversationOriginProvider && !strings.HasPrefix(event.Body, "This session is being continued from a previous conversation") {
			t.Fatalf("provider row is not the summary: %.80q", event.Body)
		}
	}
	want := []string{"user_message/", "assistant_message/", "user_message/provider"}
	if !slices.Equal(shape, want) {
		t.Fatalf("events = %v, want %v", shape, want)
	}
	if got.CompactedAt == "" {
		t.Fatal("compact_boundary not recorded")
	}
}

// A Brain host's compaction summary opens with a <system-reminder> (Claude Code
// 2.1.337), the mark of a private bootstrap: it must still reach Chat (as
// "Conversation compacted"), and so must the reply Brain goes on to write after
// an auto-compaction mid-turn.
func TestHostConversationKeepsTheCompactionSummaryAndTheReplyAfterIt(t *testing.T) {
	got, err := parseClaudeConversation(filepath.Join("testdata", "claude_host_compact.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var shape []string
	for _, event := range SuppressPrivateHostTurns(got.Events) {
		if event.Kind == "user_message" || event.Kind == "assistant_message" {
			shape = append(shape, event.Kind+"/"+event.Origin)
		}
	}
	want := []string{"user_message/", "user_message/provider", "assistant_message/"}
	if !slices.Equal(shape, want) {
		t.Fatalf("host chat events = %v, want %v", shape, want)
	}
}
