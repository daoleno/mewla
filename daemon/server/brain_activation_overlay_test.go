package server

import (
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/work"
)

// 12-13 first-run walks: a new person's Brain Chat opened on the agent's answer
// to Mewla's own activation prompt ("I'll check for any work that needs
// attention." / Read AGENTS.md / "Ready. No active work or pending reviews."):
// the live overlay laid the Host Session's live conversation over the timeline
// without the filter the bound transcript and the timeline have. The first
// thing a stranger sees is Chat's own greeting, and Brain's reply to the
// person's first message.
func TestBrainChatOverlayLeavesOutTheActivationTurn(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const threadID, hostID = "brain-thread-first-run", "%0"
	if err := store.SetChatState(brain.ChatState{ThreadID: threadID}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession(hostID, "claude"); err != nil {
		t.Fatal(err)
	}
	srv := &Server{brain: brain.NewService(store, nil, nil)}
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	stamp := func(seconds int) string { return at.Add(time.Duration(seconds) * time.Second).Format(time.RFC3339Nano) }
	activation := "Brain Host activation contract:\nRead AGENTS.md before continuing."
	turn := func(prefix string, start int) []work.CodexConversationEvent {
		return []work.CodexConversationEvent{
			{ID: prefix + "u", Kind: "user_message", Role: "user", Body: activation, Timestamp: stamp(start)},
			{ID: prefix + "a1", Kind: "assistant_message", Role: "assistant", Body: "I'll check for any work that needs attention.", Timestamp: stamp(start + 1)},
			{ID: prefix + "t", Kind: "tool_call", Role: "assistant", Title: "Read AGENTS.md", Timestamp: stamp(start + 2)},
			{ID: prefix + "a2", Kind: "assistant_message", Role: "assistant", Body: "Ready. No active work or pending reviews.", Timestamp: stamp(start + 3)},
		}
	}
	events := turn("first-", 0)
	events = append(events,
		work.CodexConversationEvent{ID: "p1", Kind: "user_message", Role: "user", Body: "Hi Brain", Timestamp: stamp(60)},
		work.CodexConversationEvent{ID: "r1", Kind: "assistant_message", Role: "assistant", Body: "Hi! What should we start with?", Timestamp: stamp(61)},
	)
	// A Host that restarted later is activated again, after public history.
	events = append(events, turn("again-", 120)...)
	live := work.CodexConversation{Available: true, SessionID: "host-claude", Events: events}
	got := srv.brainScopedConversation("brain-thread:"+threadID, projectProviderConversation(live, true), time.Now().UTC())
	var shown []string
	for _, event := range got.Events {
		if event.Kind != "user_message" {
			shown = append(shown, event.ID)
		}
	}
	if len(shown) != 1 || shown[0] != "r1" {
		t.Fatalf("Chat shows %q, want only Brain's reply to the person (r1)", shown)
	}
}
