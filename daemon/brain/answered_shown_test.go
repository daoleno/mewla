package brain

import (
	"context"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/memorysearch"
	"github.com/daoleno/mewla/daemon/work"
)

// userEvents is what the apps get of the person's messages in Brain chat.
func userEvents(t *testing.T, service *Service, threadID string) []work.CodexConversationEvent {
	t.Helper()
	items, err := service.ThreadTimelineView(threadID, 0)
	if err != nil {
		t.Fatal(err)
	}
	events := TimelineItemsToConversationEvents(items)
	if err := service.AnnotateWorkResultEvents(events); err != nil {
		t.Fatal(err)
	}
	var out []work.CodexConversationEvent
	for _, event := range events {
		// Only what the person sent through Mewla: brainSays writes a prompt of its own.
		if event.Kind == timelineKindUserMessage && event.AdmissionSHA256 != "" {
			out = append(out, event)
		}
	}
	return out
}

// Owner 12-28, on a message a tap on an ask's answer had sent: the question
// and the answer stood in one bubble in the same type, and it could not be seen
// which was which. The bubble is the answer; the question is quoted over it.
func TestAnAnswerShowsAsTheAnswerWithItsQuestionQuoted(t *testing.T) {
	store, service, fw, threadID := newUserActionService(t)
	brainSays(t, store, threadID, "m1", nemoAsk)
	if _, _, err := service.AnswerAsk(AskAnswer{ID: "a1", Text: "Post it\nbut after nine", RequestID: "r1"}); err != nil {
		t.Fatal(err)
	}
	if got := fw.sentCalls[0].text; got != "Re: Post the Little Nemo clip to X? (ask a1)\nPost it\nbut after nine" {
		t.Fatalf("Brain must read what it read before: %q", got)
	}
	rows := userEvents(t, service, threadID)
	if len(rows) != 1 || rows[0].Body != "Post it\nbut after nine" || rows[0].WorkID != "" {
		t.Fatalf("bubble = %+v", rows)
	}
	asked := openAsks(store.shownAsks())
	to := rows[0].ReplyTo
	if len(asked) != 0 || to == nil || to.Words != "Post the Little Nemo clip to X?" || to.From != "brain" || to.AskID != "a1" || !strings.Contains(to.MessageID, "m1") || to.Title != "" {
		t.Fatalf("quote = %+v", to)
	}

	// Asked again and answered again: each message keeps its own words.
	brainSays(t, store, threadID, "m2", "```mewla-ask a1\nPost it tonight instead?\n+ Yes\n- No\n```")
	if _, _, err := service.AnswerAsk(AskAnswer{ID: "a1", Text: "No", RequestID: "r2"}); err != nil {
		t.Fatal(err)
	}
	rows = userEvents(t, service, threadID)
	if len(rows) != 2 || rows[0].Body != "Post it\nbut after nine" || rows[0].ReplyTo.Words != "Post the Little Nemo clip to X?" ||
		rows[1].Body != "No" || rows[1].ReplyTo.Words != "Post it tonight instead?" || !strings.Contains(rows[1].ReplyTo.MessageID, "m2") {
		t.Fatalf("after the second answer = %+v %+v", rows[0].ReplyTo, rows[len(rows)-1].ReplyTo)
	}

	// Search reads the answer, never the framing.
	for _, query := range []string{"ask a1", "Re:"} {
		found, err := service.FindHistory(context.Background(), memorysearch.FindOptions{Query: query, From: memorysearch.WhoUser})
		if err != nil || len(found.Hits) != 0 {
			t.Fatalf("%q: %+v %v", query, found.Hits, err)
		}
	}
	found, err := service.FindHistory(context.Background(), memorysearch.FindOptions{Query: "after nine", From: memorysearch.WhoUser})
	if err != nil || len(found.Hits) != 1 {
		t.Fatalf("%+v %v", found.Hits, err)
	}
}

func TestATodoMarkedDoneAndAWorksAskNameTheirQuestion(t *testing.T) {
	store, service, _, threadID := newUserActionService(t)
	item, err := store.CreateWork(Work{Title: "Store listing", Objective: "ship it", CompletionPolicy: CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	brainSays(t, store, threadID, "m1", "```mewla-ask work="+item.ID+"\nSign in to the store account\n```")
	if _, _, err := service.AnswerAsk(AskAnswer{ID: "a1", Text: "Done", RequestID: "r1"}); err != nil {
		t.Fatal(err)
	}
	rows := userEvents(t, service, threadID)
	if len(rows) != 1 || rows[0].Body != "Done" || rows[0].ReplyTo == nil || rows[0].ReplyTo.Words != "Sign in to the store account" ||
		rows[0].ReplyTo.WorkID != item.ID || rows[0].ReplyTo.Title != "Store listing" {
		t.Fatalf("%+v %+v", rows, rows[0].ReplyTo)
	}
	// The quote says whose it is; the message itself stays about no Work, as sent.
	if rows[0].WorkID != "" {
		t.Fatalf("an ask's answer is not a message about the Work: %+v", rows[0])
	}
}

func TestAnAnswerToAWorksOwnQuestionQuotesIt(t *testing.T) {
	store, service, fw, threadID := newUserActionService(t)
	text := func(s string) *string { return &s }
	asked := parkOn(t, store, "Trip notes", WorkUpdate{Question: text("Which copy should stay?\nThe older one goes to the trash.")})
	ownerReplies(t, service, asked.ID, "The newest", "r1")
	if got := fw.sentCalls[0].text; !strings.HasPrefix(got, "Re: Trip notes (work "+asked.ID+")\n> Which copy should stay?\nThe older one goes to the trash.\nThe newest") {
		t.Fatalf("Brain must read what it read before: %q", got)
	}
	rows := userEvents(t, service, threadID)
	to := rows[0].ReplyTo
	if len(rows) != 1 || rows[0].Body != "The newest" || rows[0].WorkID != asked.ID || rows[0].Title != "Trip notes" ||
		to == nil || to.Words != "Which copy should stay? The older one goes to the trash." || to.MessageID != "work-question:"+asked.ID {
		t.Fatalf("%+v %+v", rows, to)
	}

	// Nothing asked: the Work's title stands beside the words, and no quote.
	waiting := parkOn(t, store, "Weekly report", WorkUpdate{WaitFor: text("the numbers")})
	ownerReplies(t, service, waiting.ID, "Use last week's", "r2")
	rows = userEvents(t, service, threadID)
	if len(rows) != 2 || rows[1].Body != "Use last week's" || rows[1].ReplyTo != nil || rows[1].WorkID != waiting.ID {
		t.Fatalf("%+v", rows)
	}
}

// A reply to a piece of the thread keeps the piece the person picked.
func TestAPersonsOwnReplyKeepsItsQuote(t *testing.T) {
	store, service, fw, threadID := newUserActionService(t)
	text := func(s string) *string { return &s }
	item := parkOn(t, store, "Trip notes", WorkUpdate{Question: text("Which copy should stay?")})
	piece := &work.ConversationReplyTo{MessageID: "m0", From: "brain", Words: "There are two copies.", WorkID: "someone-elses", Title: "not this"}
	body, ok := service.WorkInputBody(item.ID, "chat-1", "brain-thread:"+threadID, "The newest", nil, piece)
	if !ok {
		t.Fatal("no body")
	}
	prepared, _, err := service.PrepareHostWorkInput("brain-host:@user-action", "chat-1", body, "brain-thread:"+threadID, WorkInput{WorkID: item.ID, Text: "The newest", ReplyTo: piece})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.SendInputWithReceiptResult(prepared.HostSessionID, body, "chat-1"); err != nil {
		t.Fatal(err)
	}
	if err := service.AdmitHostUserInput(prepared); err != nil {
		t.Fatal(err)
	}
	rows := userEvents(t, service, threadID)
	to := rows[0].ReplyTo
	if len(rows) != 1 || rows[0].Body != "The newest" || to == nil || to.MessageID != "m0" || to.Title != "" || to.WorkID != "" {
		t.Fatalf("%+v %+v", rows, to)
	}
}

// An edited answer is sent as a reply quoting its ask. The ask keeps it, so its
// card says what the person says now, and Brain reads which ask it was however
// long the question, or whatever it links to.
func TestAChangedAnswerReachesItsAsk(t *testing.T) {
	store, service, fw, threadID := newUserActionService(t)
	question := "Publish the [release notes](https://example.org/notes) " + strings.Repeat("with every line checked ", 10) + "tonight?"
	brainSays(t, store, threadID, "m1", "```mewla-ask\n"+question+"\n+ Publish\n- Hold\n```")
	if _, _, err := service.AnswerAsk(AskAnswer{ID: "a1", Text: "Publish", RequestID: "r1"}); err != nil {
		t.Fatal(err)
	}
	quote := userEvents(t, service, threadID)[0].ReplyTo
	if strings.Contains(quote.Words, "](") || !strings.HasSuffix(quote.Words, "…") || !strings.Contains(quote.MessageID, "m1") {
		t.Fatalf("%+v", quote)
	}
	// As the app sends it: the quote as it shows it.
	change := func(receipt, words string) string {
		t.Helper()
		to := work.ConversationReplyTo{MessageID: quote.MessageID, From: "brain", Words: quote.Words, AskID: "a1"}
		scope := "brain-thread:" + threadID
		body := service.ReplyInputBody(receipt, scope, &to, words)
		prepared, created, err := service.PrepareHostWorkInput("brain-host:@user-action", receipt, body, scope, WorkInput{Text: words, ReplyTo: &to})
		if err != nil {
			t.Fatal(err)
		}
		if created {
			if _, err := fw.SendInputWithReceiptResult(prepared.HostSessionID, body, receipt); err != nil {
				t.Fatal(err)
			}
		}
		if err := service.AdmitHostUserInput(prepared); err != nil {
			t.Fatal(err)
		}
		return body
	}
	body := change("chat-1", "Hold")
	if !strings.Contains(body, "ask a1, already answered: \"Publish\"") || !strings.HasSuffix(body, "\nHold") {
		t.Fatalf("Brain reads which ask: %q", body)
	}
	if got := store.shownAsks(); len(got) != 1 || got[0].State != asks.Answered || got[0].Answer != "Hold" {
		t.Fatalf("%+v", got)
	}
	rows := userEvents(t, service, threadID)
	if len(rows) != 2 || rows[1].Body != "Hold" || rows[1].ReplyTo.AskID != "a1" || rows[1].ReplyTo.Words != quote.Words {
		t.Fatalf("%+v", rows)
	}

	// Changed once more, and then the first change comes again, its receipt lost.
	change("chat-1b", "Publish after all")
	change("chat-1", "Hold")
	if got := store.shownAsks(); got[0].Answer != "Publish after all" {
		t.Fatalf("an old change sent again took over: %+v", got[0])
	}

	// Asked again in other words: the old answer changes nothing of the new one,
	// and each message's quote goes to the card it was answered on.
	brainSays(t, store, threadID, "m2", "```mewla-ask a1\nPublish on Friday instead?\n+ Yes\n- No\n```")
	if _, _, err := service.AnswerAsk(AskAnswer{ID: "a1", Text: "Yes", RequestID: "r2"}); err != nil {
		t.Fatal(err)
	}
	change("chat-2", "Publish after all")
	if got := store.shownAsks(); got[0].Answer != "Yes" {
		t.Fatalf("%+v", got[0])
	}
	if first := userEvents(t, service, threadID)[0].ReplyTo; !strings.Contains(first.MessageID, "m1") {
		t.Fatalf("the first answer's quote: %+v", first)
	}
}

// Messages from before: replies sent on a Work's page before admissions named
// their Work, and what only looks like the framing.
func TestOldFramingsAreReadAsTheyWereSent(t *testing.T) {
	const id = "11111111-2222-3333-4444-555555555555"
	works := map[string]Work{id: {ID: id, Title: "Trip notes"}}
	admissions := []BrainInputAdmission{
		{RequestID: "old", DisplayBody: "Re: Trip notes (work " + id + ")\n> Which copy?\nBoth,\nfor now"},
		{RequestID: "mine", DisplayBody: "Re: the invoice (work from last week)\n> a line I quoted\nsee above"},
		{RequestID: "ask", DisplayBody: "Re: Keep it? (ask a9)\nDone", AskID: "a9"},
		{RequestID: "emoji", DisplayBody: "Re: Trip notes (work " + id + ")\n> Which copy?\n👍", Emoji: true},
	}
	ids := map[string]bool{"old": true, "mine": true, "ask": true, "emoji": true}
	shown := map[string]workInputShown{}
	(&Store{}).showAnswers(shown, ids, admissions, works)
	if got := shown["old"]; got.text != "Both,\nfor now" || got.workID != id || got.title != "Trip notes" || got.reply == nil || got.reply.Words != "Which copy?" {
		t.Fatalf("old = %+v %+v", got, got.reply)
	}
	if got := shown["ask"]; got.text != "Done" || got.reply == nil || got.reply.Words != "Keep it?" || got.reply.MessageID != "ask:a9" {
		t.Fatalf("an ask no longer on record = %+v %+v", got, got.reply)
	}
	if len(shown) != 2 {
		t.Fatalf("shown = %+v", shown)
	}
}

// A title may hold what looks like the head's own id.
func TestAWorksTitleDoesNotGiveTheQuoteItsID(t *testing.T) {
	store, service, _, threadID := newUserActionService(t)
	text := func(s string) *string { return &s }
	item := parkOn(t, store, "Redo (work w-other) notes", WorkUpdate{Question: text("Which copy?")})
	ownerReplies(t, service, item.ID, "Both", "r1")
	rows := userEvents(t, service, threadID)
	if len(rows) != 1 || rows[0].ReplyTo == nil || rows[0].ReplyTo.MessageID != "work-question:"+item.ID {
		t.Fatalf("%+v", rows)
	}
}

func TestWorkFramedReadsNotesFilesAndLongQuestions(t *testing.T) {
	const head = "Re: T (work w1)\n"
	files := []attachment.File{{Name: "a.png", Path: "/uploads/a.png"}}
	for _, c := range []struct{ body, wrote, question, text string }{
		{head + "(They reply to your message m1.)\n(It was done; reopened.)\n> Q?\nyes", "yes", "Q?", "yes"},
		{head + "> Q?\n· one\n· two\nthe first\nand why", "the first\nand why", "Q?\n· one\n· two", "the first\nand why"},
		{head + "> Q?\nyes", "", "Q?", "yes"},
		{head + "(Its wait still stands: x.)\nfine", "fine", "", "fine"},
		{head + "> Q?\n" + attachment.Message{Text: "this one", Files: files}.Render(), "this one", "Q?", "this one"},
		{head + "> Q?\n" + attachment.Message{Files: files}.Render(), "", "Q?", ""},
		{head + "> Q?\n· more\n" + attachment.Message{Files: files}.Render(), "", "Q?\n· more", ""},
		// Nothing was asked: the person's own first lines are no question and no note.
		{head + "> Shall I put it live?\nYes", "> Shall I put it live?\nYes", "", "> Shall I put it live?\nYes"},
		{head + "(Its wait still stands: x.)\n> Shall I?\nYes", "> Shall I?\nYes", "", "> Shall I?\nYes"},
		{head + "(maybe) later", "(maybe) later", "", "(maybe) later"},
	} {
		if question, text := workFramed(c.body, c.wrote); question != c.question || text != c.text {
			t.Errorf("%q: question %q text %q", c.body, question, text)
		}
	}
}
