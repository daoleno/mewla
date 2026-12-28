package server

import (
	"testing"

	"github.com/daoleno/mewla/daemon/work"
)

// The person's emoji and the piece a message answers are part of the row: one
// that changes alone is sent to the apps that have the row already.
func TestAnEmojiAndAQuoteAreChangesToSend(t *testing.T) {
	row := work.CodexConversationEvent{ID: "m1", Kind: "assistant_message", Body: "Shall I?"}
	with := row
	with.Reactions = []work.ConversationReaction{{Emoji: "👍", Words: "Shall I?"}}
	other := row
	other.Reactions = []work.ConversationReaction{{Emoji: "👎", Words: "Shall I?"}}
	quoted := row
	quoted.ReplyTo = &work.ConversationReplyTo{MessageID: "m0", Words: "Hi."}
	seen := map[string]bool{}
	for _, event := range []work.CodexConversationEvent{row, with, other, quoted} {
		seen[codexConversationEventFingerprint(event)] = true
	}
	if len(seen) != 4 {
		t.Fatalf("%d different rows of 4", len(seen))
	}
	if upserts, _ := codexConversationDelta(codexConversationEventsByID([]work.CodexConversationEvent{row}), []work.CodexConversationEvent{with}); len(upserts) != 1 {
		t.Fatalf("the row with its emoji is not sent: %+v", upserts)
	}
}
