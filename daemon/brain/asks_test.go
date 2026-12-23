package brain

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

const nemoAsk = "The clip is ready.\n\n```mewla-ask\nPost the Little Nemo clip to X?\n+ Post it\n- Not yet\n```"

// brainSays is a reply of Brain's Host landing in Chat.
func brainSays(t *testing.T, store *Store, threadID, id, body string) {
	t.Helper()
	at := store.now()
	if err := store.MaterializeProviderConversation(threadID, work.CodexConversation{Available: true, SessionID: "provider-1", Events: []work.CodexConversationEvent{
		{ID: id + "-asked", Timestamp: at.Format(time.RFC3339Nano), Kind: timelineKindUserMessage, Role: "user", Body: "And then?"},
		{ID: id, Timestamp: at.Format(time.RFC3339Nano), Kind: timelineKindAssistantMessage, Role: "assistant", Body: body},
	}}); err != nil {
		t.Fatal(err)
	}
}

func openAsk(t *testing.T, store *Store) asks.Ask {
	t.Helper()
	open := openAsks(store.shownAsks())
	if len(open) != 1 {
		t.Fatalf("open asks = %+v", open)
	}
	return open[0]
}

// An ask in a reply is held from then on: newer messages, a new Host, a
// compaction (which only shortens the Host's own context) and a daemon that
// starts again leave it open, and it touches no Work.
func TestAnAskStaysUntilItIsSettled(t *testing.T) {
	store, service, _, threadID := newUserActionService(t)
	item, err := store.CreateWork(Work{Title: "clip", Objective: "make it", CompletionPolicy: CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	done := WorkDone
	if _, err := store.UpdateWork(item.ID, WorkUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	before, _ := store.Work(item.ID)
	brainSays(t, store, threadID, "m1", strings.Replace(nemoAsk, "mewla-ask", "mewla-ask work="+item.ID, 1))
	ask := openAsk(t, store)
	if ask.ID != "a1" || ask.WorkID != item.ID || ask.Recommended != "Post it" || len(ask.Choices) != 2 || len(ask.Places) != 1 || !strings.Contains(ask.Places[0].MessageID, "m1") {
		t.Fatalf("%+v", ask)
	}
	for i := range 30 {
		brainSays(t, store, threadID, "later-"+string(rune('a'+i)), "Merged one more.\n\n<!--needs nothing-->")
	}
	if err := store.SetHostSession("brain-host:@another", "claude"); err != nil {
		t.Fatal(err)
	}
	if after, _ := store.Work(item.ID); after.Revision != before.Revision || after.Question != "" || after.Status != WorkDone {
		t.Fatalf("the ask touched its closed Work: %+v", after)
	}
	if note := service.AskNote(); !strings.Contains(note, "a1 · ") || !strings.Contains(note, "Post the Little Nemo clip") {
		t.Fatalf("note = %q", note)
	}
	reopened, err := NewStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	if got := openAsk(t, reopened); got.ID != "a1" {
		t.Fatalf("after a restart: %+v", got)
	}
	brainSays(t, reopened, threadID, "m2", "```mewla-ask a1 settled\nPost it\n```\nPosting it now.\n\n<!--needs nothing-->")
	shown := reopened.shownAsks()
	if len(shown) != 1 || shown[0].State != asks.Settled || shown[0].Answer != "Post it" {
		t.Fatalf("settled: %+v", shown)
	}
}

// A reply lands in Chat without the word that it needs nothing, while an ask
// stays in it for the app to draw.
func TestChatNeverShowsTheStatement(t *testing.T) {
	events := []work.CodexConversationEvent{
		{Kind: timelineKindAssistantMessage, Body: "Merged.\n\n<!--needs nothing-->"},
		{Kind: timelineKindAssistantMessage, Body: "<!--needs nothing-->"},
		{Kind: timelineKindAssistantMessage, Body: "Merged.\n\n<!--needs no", Partial: true},
		{Kind: timelineKindUserMessage, Body: "<!--needs nothing-->"},
		{Kind: timelineKindAssistantMessage, Body: nemoAsk},
	}
	got := withoutStatements(events)
	if len(got) != 4 || got[0].Body != "Merged." || got[1].Body != "Merged." || got[2].Body != "<!--needs nothing-->" || got[3].Body != nemoAsk {
		t.Fatalf("%+v", got)
	}
}

func TestAnAnswerReachesBrainAsThePersonsMessage(t *testing.T) {
	store, service, fw, threadID := newUserActionService(t)
	brainSays(t, store, threadID, "m1", nemoAsk)
	press := AskAnswer{ID: "a1", Text: "Post it", RequestID: "r1"}
	fw.sendErr = &watcher.InputSubmissionError{Result: watcher.InputResult{Outcome: watcher.InputNotSubmitted}}
	if _, _, err := service.AnswerAsk(AskAnswer{ID: "a1", Text: "Post it", RequestID: "r0"}); err == nil {
		t.Fatal("an answer Brain did not get counted")
	}
	openAsk(t, store)
	fw.sendErr, fw.sentCalls = nil, nil
	ask, admission, err := service.AnswerAsk(press)
	if err != nil || admission != ExternalInputAccepted || ask.State != asks.Answered || ask.Answer != "Post it" {
		t.Fatalf("%+v %q %v", ask, admission, err)
	}
	if len(fw.sentCalls) != 1 || fw.sentCalls[0].text != "Re: Post the Little Nemo clip to X? (ask a1)\nPost it" {
		t.Fatalf("sent %+v", fw.sentCalls)
	}
	// The same press again is no second message; another answer comes too late.
	if _, _, err := service.AnswerAsk(press); err != nil || len(fw.sentCalls) != 1 {
		t.Fatalf("%v %+v", err, fw.sentCalls)
	}
	if _, _, err := service.AnswerAsk(AskAnswer{ID: "a1", Text: "Not yet", RequestID: "r2"}); !errors.Is(err, asks.ErrClosed) || len(fw.sentCalls) != 1 {
		t.Fatalf("%v %+v", err, fw.sentCalls)
	}
	if note := service.AskNote(); note != "" {
		t.Fatalf("note = %q", note)
	}
}

func TestADismissedAskSendsNothing(t *testing.T) {
	store, service, fw, threadID := newUserActionService(t)
	brainSays(t, store, threadID, "m1", nemoAsk)
	for range 2 {
		if ask, err := service.DismissAsk("a1"); err != nil || ask.State != asks.Dismissed {
			t.Fatalf("%+v %v", ask, err)
		}
	}
	if len(fw.sentCalls) != 0 || len(openAsks(store.shownAsks())) != 0 {
		t.Fatal("dismissing said something, or left it open")
	}
	if note := service.AskNote(); !strings.Contains(note, "dismissed a1") {
		t.Fatalf("note = %q", note)
	}
	if _, err := service.DismissAsk("a9"); !errors.Is(err, asks.ErrNotFound) {
		t.Fatal(err)
	}
}

// A Work's own question (work update -question) is in the same list, and Brain
// settles it the same way.
func TestBrainSettlesAWorksQuestionInItsReply(t *testing.T) {
	store, service, _, threadID := newUserActionService(t)
	item := askUser(t, store, "sync fix", "Keep both")
	id := item.ID[:8]
	if note := service.AskNote(); !strings.Contains(note, id+" · ") || !strings.Contains(note, "Keep both copies") {
		t.Fatalf("note = %q", note)
	}
	brainSays(t, store, threadID, "m1", "```mewla-ask "+id+" settled\nKeep both\n```\nKeeping both.")
	if after, _ := store.Work(item.ID); after.Question != "" {
		t.Fatalf("still asks: %+v", after)
	}
}

// What stood in a chat before Mewla held asks is not asked again.
func TestAnOldChatAsksNothing(t *testing.T) {
	store, _, _, threadID := newUserActionService(t)
	store.asks = nil
	brainSays(t, store, threadID, "old", nemoAsk)
	if err := os.Remove(AsksPath(store.Root)); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.shownAsks(); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}
