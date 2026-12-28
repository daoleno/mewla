package brain

import (
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// reactingService holds each emoji's delivery until pass, the grace over.
func reactingService(t *testing.T) (store *Store, service *Service, fw *fakeWatcher, threadID string, pass func()) {
	store, service, fw, threadID = newUserActionService(t)
	var waiting []func()
	service.afterGrace = func(run func()) { waiting = append(waiting, run) }
	return store, service, fw, threadID, func() {
		for _, run := range waiting {
			run()
		}
		waiting = nil
	}
}

func on(message, words string) *work.ConversationReplyTo {
	return &work.ConversationReplyTo{MessageID: message, From: "brain", Words: words}
}

func react(t *testing.T, service *Service, r PersonReaction) {
	t.Helper()
	if err := service.React(r); err != nil {
		t.Fatal(err)
	}
}

func sentTo(fw *fakeWatcher) []string {
	var out []string
	for _, call := range fw.sentCalls {
		out = append(out, call.text)
	}
	return out
}

// On words that ask nothing an emoji wakes nobody. Brain reads it once, beside
// whatever it is handed next; a turn that failed read nothing.
func TestAnEmojiOnPlainWordsGoesWithTheNextMessage(t *testing.T) {
	store, service, fw, threadID, pass := reactingService(t)
	brainSays(t, store, threadID, "m1", "The new layout is live.")
	react(t, service, PersonReaction{On: on("m1", "The new layout is live."), WorkID: "w1", Text: "The new layout is live: https://example.com/?a=1 `x?`", Emoji: "🎉"})
	pass()
	if sent := sentTo(fw); len(sent) != 0 {
		t.Fatalf("it cost a turn: %q", sent)
	}
	note := service.ReactionNote()
	if !strings.Contains(note, `🎉 · your message m1 (work w1) · "The new layout is live."`) {
		t.Fatalf("note = %q", note)
	}
	if again := service.ReactionNote(); again != "" {
		t.Fatalf("told twice: %q", again)
	}
	service.ReactionsAnswered(true)
	if again := service.ReactionNote(); again != note {
		t.Fatalf("a failed turn lost it: %q", again)
	}
	service.ReactionsAnswered(false)
	service.ReactionsAnswered(true)
	if again := service.ReactionNote(); again != "" {
		t.Fatalf("told again after an answer: %q", again)
	}
	reopened, err := NewStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.reactions.shownOn(map[string]bool{"m1": true})["m1"]; len(got) != 1 || got[0].Emoji != "🎉" {
		t.Fatalf("after a restart: %+v", got)
	}
}

// Taken back before Brain read it, it leaves nothing; afterwards Brain hears so.
func TestAnEmojiTakenBack(t *testing.T) {
	_, service, _, _, _ := reactingService(t)
	put := PersonReaction{On: on("m1", "Done."), Text: "Done.", Emoji: "👍"}
	back := put
	back.Emoji = ""
	before := service.ConversationProjectionVersion()
	react(t, service, put)
	if service.ConversationProjectionVersion() == before {
		t.Fatal("the open apps are never sent the thread with it")
	}
	react(t, service, back)
	if note := service.ReactionNote(); note != "" || len(service.store.reactions.items) != 0 {
		t.Fatalf("something is left: %q %+v", note, service.store.reactions.items)
	}
	react(t, service, put)
	_ = service.ReactionNote()
	react(t, service, back)
	if note := service.ReactionNote(); !strings.Contains(note, "took back 👍 · your message m1") {
		t.Fatalf("note = %q", note)
	}
	if len(service.store.reactions.items) != 0 {
		t.Fatalf("%+v", service.store.reactions.items)
	}
}

// On words that ask it goes at once, bound to its Work and its ask. Neither
// closes: Brain says what the answer was. The thread shows no message.
func TestAnEmojiOnAQuestionGoesAtOnceAndClosesNothing(t *testing.T) {
	store, service, fw, threadID, pass := reactingService(t)
	item := askUser(t, store, "sync fix", "Keep both")
	brainSays(t, store, threadID, "m1", nemoAsk)
	message := openAsk(t, store).Places[0].MessageID
	react(t, service, PersonReaction{On: on(message, "It is ready."), Text: "It is ready.", Emoji: "👍"})
	react(t, service, PersonReaction{On: on("m2", "Both copies are there."), WorkID: item.ID, Text: "Both copies are there.", Emoji: "👌"})
	react(t, service, PersonReaction{On: on("m3", "Shall I go on"), Text: "Shall I go on? Or wait.", Emoji: "✅"})
	pass()
	sent := strings.Join(sentTo(fw), "\n---\n")
	for _, want := range []string{
		`these words of your message ` + message + `: "It is ready." (ask a1)`,
		"Re: sync fix (work " + item.ID + ")\n(They put this emoji on these words of your message m2: \"Both copies are there.\"",
		"your message m3",
	} {
		if !strings.Contains(sent, want) {
			t.Fatalf("no %q in %s", want, sent)
		}
	}
	openAsk(t, store)
	if after, _ := store.Work(item.ID); after.Question == "" {
		t.Fatal("the Work's question was closed")
	}
	if note := service.ReactionNote(); note != "" {
		t.Fatalf("told twice: %q", note)
	}
	aside := 0
	for _, row := range replyRows(t, service, threadID) {
		if strings.Contains(row.Body, "They put") {
			t.Fatalf("the thread shows Brain's own text: %q", row.Body)
		}
		if row.Aside && (row.Body == "👍" || row.Body == "👌" || row.Body == "✅") {
			aside++
		}
	}
	if aside != 3 {
		t.Fatalf("%d of 3 emoji are left out of Chat", aside)
	}
}

// Changed or taken back in the first moment, a slip never reaches Brain. One
// that Brain could not be given waits for its next message.
func TestASlipOnAQuestionAndABrainThatIsAway(t *testing.T) {
	_, service, fw, _, pass := reactingService(t)
	ask := PersonReaction{On: on("m1", "Send it?"), Text: "Send it?", Emoji: "👍"}
	react(t, service, ask)
	ask.Emoji = "👎"
	react(t, service, ask)
	pass()
	if sent := sentTo(fw); len(sent) != 1 || !strings.HasSuffix(sent[0], "\n👎") {
		t.Fatalf("sent %q", sent)
	}
	fw.sendErr = &watcher.InputSubmissionError{Result: watcher.InputResult{Outcome: watcher.InputNotSubmitted}}
	ask.Emoji = "👍"
	react(t, service, ask)
	pass()
	if note := service.ReactionNote(); !strings.Contains(note, "👍 · your message m1") {
		t.Fatalf("note = %q", note)
	}
}

func TestOnlyAnEmojiIsTaken(t *testing.T) {
	for text, want := range map[string]bool{"👍": true, "👍🏽": true, "❤️": true, "👨‍👩‍👧": true, "🇨🇳": true, "1️⃣": true, "✅": true, "‼️": true,
		"yes": false, "👍 ok": false, "1": false, "好": false, "?": false, "\u200d": false, strings.Repeat("👍", 20): false} {
		if isEmoji(text) != want {
			t.Errorf("isEmoji(%q) = %v", text, !want)
		}
	}
	_, service, _, _, _ := reactingService(t)
	if err := service.React(PersonReaction{On: on("m1", "x"), Emoji: "sure"}); err == nil {
		t.Fatal("words were taken as an emoji")
	}
	if err := service.React(PersonReaction{Emoji: "👍"}); err == nil {
		t.Fatal("an emoji on nothing was taken")
	}
}
