package brain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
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
	if _, err := service.React(r); err != nil {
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
	note := service.ReactionNote(time.Time{})
	if !strings.Contains(note, `🎉 · your message m1 (work w1) · "The new layout is live."`) {
		t.Fatalf("note = %q", note)
	}
	if again := service.ReactionNote(time.Time{}); again != "" {
		t.Fatalf("told twice: %q", again)
	}
	service.ReactionsAnswered(true)
	if again := service.ReactionNote(time.Time{}); again != note {
		t.Fatalf("a failed turn lost it: %q", again)
	}
	service.ReactionsAnswered(false)
	service.ReactionsAnswered(true)
	if again := service.ReactionNote(time.Time{}); again != "" {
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
	if note := service.ReactionNote(time.Time{}); note != "" {
		t.Fatalf("Brain hears of it: %q", note)
	}
	react(t, service, put)
	_ = service.ReactionNote(time.Time{})
	react(t, service, back)
	if note := service.ReactionNote(time.Time{}); !strings.Contains(note, "took back 👍 · your message m1") {
		t.Fatalf("note = %q", note)
	}
}

// On words that ask it goes at once, bound to its Work and its ask. Neither
// closes, and nothing tells Brain what it means. The thread shows no message.
func TestAnEmojiOnAQuestionGoesAtOnceAndClosesNothing(t *testing.T) {
	store, service, fw, threadID, pass := reactingService(t)
	item := askUser(t, store, "sync fix", "Keep both")
	brainSays(t, store, threadID, "m1", nemoAsk)
	message := openAsk(t, store).Places[0].MessageID
	react(t, service, PersonReaction{On: on(message, "The clip is ready."), Text: "The clip is ready.\n\nPost the Little Nemo clip to X?\n- Post it\n- Not yet", Emoji: "👍"})
	react(t, service, PersonReaction{On: on("m2", "Both copies are there."), WorkID: item.ID, Text: "Both copies are there. Keep them?", Emoji: "👌"})
	react(t, service, PersonReaction{On: on("m3", "Shall I go on"), Text: "Shall I go on? Or wait.", Emoji: "✅"})
	pass()
	sent := strings.Join(sentTo(fw), "\n---\n")
	for _, want := range []string{
		`these words of your message ` + message + `: "The clip is ready. Post the Little Nemo clip to X? - Post it - Not yet" (ask a1, still open). What it means is yours to judge. Before anything that cannot be undone (money, sending, publishing, deleting), ask them.)` + "\n👍",
		"Re: sync fix (work " + item.ID + ")\n(They put this emoji on these words of your message m2: \"Both copies are there. Keep them?\". What it means",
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
	if note := service.ReactionNote(time.Time{}); note != "" {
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
	if note := service.ReactionNote(time.Time{}); !strings.Contains(note, "👍 · your message m1") {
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
	if _, err := service.React(PersonReaction{On: on("m1", "x"), Emoji: "sure"}); err == nil {
		t.Fatal("words were taken as an emoji")
	}
	if _, err := service.React(PersonReaction{Emoji: "👍"}); err == nil {
		t.Fatal("an emoji on nothing was taken")
	}
}

const twoAsks = "The backup finished.\n\nFirst.\n\n```mewla-ask\nPost the clip?\n+ Post\n- No\n```\n\nSecond.\n\n```mewla-ask\nDelete the old backups?\n+ Delete\n- Keep\n```"

// An emoji is about the piece it stands on: never another ask of the same
// message, nor what its Work asks somewhere else.
func TestAnEmojiIsAboutItsOwnPieceOnly(t *testing.T) {
	store, service, fw, threadID, pass := reactingService(t)
	brainSays(t, store, threadID, "m1", twoAsks)
	message := openAsks(store.asks.All())[0].Places[0].MessageID
	item := askUser(t, store, "sync fix", "Keep both")
	react(t, service, PersonReaction{On: on(message, "The backup finished."), Text: "The backup finished.", Emoji: "👍"})
	react(t, service, PersonReaction{On: on("m0", "The layout is ready."), WorkID: item.ID, Text: "The layout is ready.", Emoji: "👍"})
	pass()
	if sent := sentTo(fw); len(sent) != 0 {
		t.Fatalf("plain words were sent as an answer: %q", sent)
	}
	if note := service.ReactionNote(time.Time{}); strings.Contains(note, "(ask") || strings.Contains(note, "ask them something") {
		t.Fatalf("note %q", note)
	}
	react(t, service, PersonReaction{On: on(message, "Second."), Text: "Second.\n\nDelete the **old** backups?\n- Delete\n- Keep", Emoji: "👍"})
	pass()
	if sent := sentTo(fw); len(sent) != 1 || !strings.Contains(sent[0], "(ask a2, still open)") || strings.Contains(sent[0], "a1") {
		t.Fatalf("sent %q", sent)
	}
	both := PersonReaction{On: on(message, "All of it"), Text: "First.\n\nPost the clip?\n- Post\n- No\n\nSecond.\n\nDelete the old backups?\n- Delete\n- Keep", Emoji: "✅"}
	if _, err := store.asks.End("a1", asks.Dismissed, "", store.now()); err != nil {
		t.Fatal(err)
	}
	react(t, service, both)
	pass()
	if sent := sentTo(fw); len(sent) != 2 || !strings.Contains(sent[1], "(ask a1, they set it aside; ask a2, still open)") {
		t.Fatalf("sent %q", sent)
	}
}

// The question of the piece's own Work, asked in those words, is that Work's.
func TestAnEmojiOnTheWorksOwnQuestionNamesIt(t *testing.T) {
	store, service, fw, _, pass := reactingService(t)
	item := askUser(t, store, "sync fix", "Keep both")
	about, err := store.Work(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	react(t, service, PersonReaction{On: on("m1", "x"), WorkID: item.ID, Text: "It is done. " + about.Question, Emoji: "👍"})
	pass()
	if sent := sentTo(fw); len(sent) != 1 || !strings.Contains(sent[0], "(ask "+workAskID(item.ID)+", still open)") {
		t.Fatalf("sent %q", sent)
	}
}

// Settled before the emoji, or in the moment it waits, an ask wakes nobody:
// Brain hears of it with the next message, and that it was settled.
func TestAnEmojiOnASettledAskWakesNobody(t *testing.T) {
	for name, after := range map[string]bool{"before": false, "in the moment": true} {
		t.Run(name, func(t *testing.T) {
			store, service, fw, threadID, pass := reactingService(t)
			brainSays(t, store, threadID, "m1", nemoAsk)
			ask := openAsk(t, store)
			end := func() {
				if _, err := store.asks.End(ask.ID, asks.Answered, "Not yet", store.now()); err != nil {
					t.Fatal(err)
				}
			}
			if !after {
				end()
			}
			react(t, service, PersonReaction{On: on(ask.Places[0].MessageID, "The clip is ready."), Text: "The clip is ready.\n\nPost the Little Nemo clip to X?\n- Post it\n- Not yet", Emoji: "👍"})
			if after {
				end()
			}
			pass()
			if sent := sentTo(fw); len(sent) != 0 {
				t.Fatalf("sent %q", sent)
			}
			if note := service.ReactionNote(time.Time{}); !strings.Contains(note, `(ask a1, already answered: "Not yet")`) || strings.Contains(note, "ask them something") {
				t.Fatalf("note %q", note)
			}
		})
	}
}

// Beside another message, or after Brain was away, Brain still hears that the
// words asked something and which ask it was.
func TestAnEmojiOnAQuestionThatWaitedStillSaysSo(t *testing.T) {
	store, service, fw, threadID, pass := reactingService(t)
	brainSays(t, store, threadID, "m1", nemoAsk)
	message := openAsk(t, store).Places[0].MessageID
	fw.sendErr = &watcher.InputSubmissionError{Result: watcher.InputResult{Outcome: watcher.InputNotSubmitted}}
	react(t, service, PersonReaction{On: on(message, "The clip is ready."), Text: "The clip is ready.\n\nPost the Little Nemo clip to X?\n- Post it\n- Not yet", Emoji: "👍"})
	pass()
	note := service.ReactionNote(time.Time{})
	for _, want := range []string{"Post the Little Nemo clip to X?", "(ask a1, still open) · these words ask them something", "yours to judge", "cannot be undone"} {
		if !strings.Contains(note, want) {
			t.Fatalf("no %q in %q", want, note)
		}
	}
}

// A note nobody waits for any more tells nothing.
func TestANoteTooLateKeepsTheEmoji(t *testing.T) {
	_, service, _, _, _ := reactingService(t)
	react(t, service, PersonReaction{On: on("m1", "Done."), Text: "Done.", Emoji: "👍"})
	if note := service.ReactionNote(time.Now().Add(-time.Millisecond)); note != "" {
		t.Fatalf("note %q", note)
	}
	if note := service.ReactionNote(time.Now().Add(time.Minute)); !strings.Contains(note, "👍 · your message m1") {
		t.Fatalf("it was lost: %q", note)
	}
}

func TestABrokenReactionsFileIsSetAside(t *testing.T) {
	store, _, _, _, _ := reactingService(t)
	path := filepath.Join(store.Root, "state", reactionsFile)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(store.Root); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(path + ".broken"); err != nil || string(raw) != "{" {
		t.Fatalf("%q %v", raw, err)
	}
}

// The thread says when each piece was last changed, a taking back too, and so
// does the answer to the app: by it an app with an older pick lets go of it.
func TestTheThreadCarriesATakingBackAndWhen(t *testing.T) {
	store, service, _, _, _ := reactingService(t)
	shown := func() work.ConversationReaction {
		events := []work.CodexConversationEvent{{ID: "m1"}}
		store.annotateReactions(events)
		if len(events[0].Reactions) != 1 {
			t.Fatalf("%+v", events[0].Reactions)
		}
		return events[0].Reactions[0]
	}
	last := int64(0)
	for _, emoji := range []string{"👍", "❤️", ""} {
		at, err := service.React(PersonReaction{On: on("m1", "Done."), Text: "Done.", Emoji: emoji})
		if err != nil {
			t.Fatal(err)
		}
		if got := shown(); got.Emoji != emoji || got.At != at.UnixMilli() || got.At <= last {
			t.Fatalf("%q at %v after %d: %+v", emoji, at, last, got)
		}
		last = at.UnixMilli()
	}
	reopened, err := NewStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	store = reopened
	if got := shown(); got.Emoji != "" || got.At != last {
		t.Fatalf("after a restart: %+v", got)
	}
}
