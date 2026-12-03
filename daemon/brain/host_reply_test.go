package brain

import (
	"testing"

	"github.com/daoleno/mewla/daemon/work"
)

// The Host is a hidden Session with no agent hooks, so its turn ends never
// reach the agent event Hub: a usage count of the first Brain reply hung on
// that Hub never fired (first_reply stayed 0 for every install). Brain sees
// its Host's replies as they land in Chat; OnHostReply hears each one once.
func TestOnHostReplyHearsEachHostReplyOnceAsItLandsInChat(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const threadID = "brain_thread_host_reply"
	if err := store.SetChatState(ChatState{ThreadID: threadID}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceHostSessionBinding("mh-host", "claude", "provider-1", "/t/provider-1.jsonl", "/t"); err != nil {
		t.Fatal(err)
	}
	var heard []HostReply
	store.OnHostReply(func(reply HostReply) { heard = append(heard, reply) })

	first := work.CodexConversation{Available: true, SessionID: "provider-1", Events: []work.CodexConversationEvent{
		{ID: "u1", Timestamp: "2026-12-03T09:00:00Z", Kind: "user_message", Role: "user", Body: "hello"},
		{ID: "a1", Timestamp: "2026-12-03T09:00:05Z", Kind: "assistant_message", Role: "assistant", Body: "Hi, I'm Brain."},
	}}
	// The App's read path (server) materializes what it shows.
	if err := store.MaterializeProviderConversation(threadID, first); err != nil {
		t.Fatal(err)
	}
	if len(heard) != 1 || heard[0].ExecutorID != "claude" || heard[0].Failure != nil {
		t.Fatalf("after the first reply heard %+v, want one claude reply", heard)
	}
	// A replay of rows already in Chat (the capture loop, a restart) tells nothing.
	if err := store.MaterializeProviderConversation(threadID, first); err != nil {
		t.Fatal(err)
	}
	binding := hostTranscriptBinding{ThreadID: threadID, ProviderSessionID: "provider-1", TranscriptPath: "/t/provider-1.jsonl", ProviderDataRoot: "/t"}
	if applied, err := store.materializeProviderConversationBound(binding, first); err != nil || !applied {
		t.Fatalf("bound replay = %v, %v", applied, err)
	}
	if len(heard) != 1 {
		t.Fatalf("a replay was heard again: %+v", heard)
	}

	// The daemon's own capture loop (no App watching) hears the next ones: a
	// progress update is not a reply, a provider refusal is a failed one.
	next := first
	next.Events = append(append([]work.CodexConversationEvent(nil), first.Events...),
		work.CodexConversationEvent{ID: "u2", Timestamp: "2026-12-03T09:01:00Z", Kind: "user_message", Role: "user", Body: "again"},
		work.CodexConversationEvent{ID: "p2", Timestamp: "2026-12-03T09:01:01Z", Kind: "update", Role: "assistant", Body: "Looking."},
		work.CodexConversationEvent{ID: "a2", Timestamp: "2026-12-03T09:01:02Z", Kind: "assistant_message", Role: "assistant", Body: "API Error: 401",
			ProviderError: &work.ProviderActivityError{Code: "authentication_failed", HTTPStatus: 401}},
	)
	if applied, err := store.materializeProviderConversationBound(binding, next); err != nil || !applied {
		t.Fatalf("bound capture = %v, %v", applied, err)
	}
	if len(heard) != 2 || heard[1].Failure == nil || heard[1].Failure.Code != "authentication_failed" || heard[1].ExecutorID != "claude" {
		t.Fatalf("after a refused reply heard %+v", heard)
	}

	// A capture read for a Host that is no longer bound appends nothing and tells nothing.
	stale := binding
	stale.ProviderSessionID = "provider-old"
	gone := next
	gone.Events = append(append([]work.CodexConversationEvent(nil), next.Events...),
		work.CodexConversationEvent{ID: "a3", Timestamp: "2026-12-03T09:02:00Z", Kind: "assistant_message", Role: "assistant", Body: "late"})
	if applied, err := store.materializeProviderConversationBound(stale, gone); err != nil || applied {
		t.Fatalf("stale capture = %v, %v", applied, err)
	}
	if len(heard) != 2 {
		t.Fatalf("a stale Host read was heard: %+v", heard)
	}
}
