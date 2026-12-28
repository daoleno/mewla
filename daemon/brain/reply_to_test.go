package brain

import (
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/work"
)

// say sends the person's words to Brain as the app does (server.go
// send_input): framed with the Work, or the piece alone, and admitted.
func say(t *testing.T, service *Service, fw *fakeWatcher, threadID, request, workID, words string, to *work.ConversationReplyTo) string {
	t.Helper()
	scope := "brain-thread:" + threadID
	body, about := ReplyInputBody(to, words), ""
	if workID != "" {
		framed, ok := service.WorkInputBody(workID, request, scope, words, nil, to)
		if !ok {
			t.Fatalf("no body for a message about %s", workID)
		}
		body, about = framed, workID
	}
	prepared, created, err := service.PrepareHostWorkInput("brain-host:@user-action", request, body, scope, WorkInput{WorkID: about, Text: words, ReplyTo: to})
	if err != nil || !created {
		t.Fatalf("prepare %s: created=%v err=%v", request, created, err)
	}
	if _, err := fw.SendInputWithReceiptResult(prepared.HostSessionID, body, request); err != nil {
		t.Fatal(err)
	}
	if err := service.AdmitHostUserInput(prepared); err != nil {
		t.Fatal(err)
	}
	return body
}

func replyRows(t *testing.T, service *Service, threadID string) []work.CodexConversationEvent {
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
		if event.Kind == timelineKindUserMessage {
			out = append(out, event)
		}
	}
	return out
}

// Owner 12-28: the person holds one piece of Brain's chat and replies to it.
// One reply of Brain's speaks of two open Works: an answer to one names that
// Work and the words it answers, and nothing of the other; the bubble keeps the
// person's words with the piece over them.
func TestAReplyToOneOfTwoWorksNamesThatWorkAndItsWords(t *testing.T) {
	store, service, fw, threadID := newUserActionService(t)
	open := func(title string) Work {
		item, err := store.CreateWork(Work{Title: title, Objective: title, SourceThreadID: threadID, CompletionPolicy: CompletionBounded})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	price, check := open("Pricing page"), open("Checkout that sometimes fails")
	pieces := []struct {
		item  Work
		other Work
		quote string
		words string
	}{
		{check, price, "Found it: a card saved twice. Shall I put it live tonight?", "Yes, tonight."},
		{price, check, "The new layout is ready on a preview.", "Make the yearly plan bigger."},
	}
	for index, piece := range pieces {
		body := say(t, service, fw, threadID, []string{"r1", "r2"}[index], piece.item.ID, piece.words, &work.ConversationReplyTo{MessageID: "m1", From: "brain", Words: piece.quote})
		if want := "Re: " + piece.item.Title + " (work " + piece.item.ID + ")\n(They reply to these words of your message m1: \"" + piece.quote + "\")\n"; !strings.HasPrefix(body, want) || !strings.HasSuffix(body, "\n"+piece.words) {
			t.Fatalf("Brain reads %q, want it to open with %q", body, want)
		}
		if strings.Contains(body, piece.other.ID) || strings.Contains(body, piece.other.Title) {
			t.Fatalf("the other Work is in it: %q", body)
		}
		if got := workRepliedOn(body); got != piece.item.ID {
			t.Fatalf("the message is about %q, want %q", got, piece.item.ID)
		}
	}
	rows := replyRows(t, service, threadID)
	if len(rows) != 2 {
		t.Fatalf("%d rows", len(rows))
	}
	for index, piece := range pieces {
		row := rows[index]
		if row.Body != piece.words || row.WorkID != piece.item.ID || row.ReplyTo == nil || row.ReplyTo.Words != piece.quote || row.ReplyTo.MessageID != "m1" {
			t.Fatalf("bubble %d = %q on %q answering %+v", index, row.Body, row.WorkID, row.ReplyTo)
		}
	}
}

// Words about no Work go with a short quote and the message's id, and the
// bubble shows what was written, not the frame.
func TestAReplyToWordsAboutNoWorkGoesWithTheQuote(t *testing.T) {
	_, service, fw, threadID := newUserActionService(t)
	body := say(t, service, fw, threadID, "r1", "", "Which Friday?", &work.ConversationReplyTo{MessageID: "m0", From: "brain", Words: "The invoice from the print shop\nis due on Friday"})
	if body != "(They reply to these words of your message m0: \"The invoice from the print shop is due on Friday\")\nWhich Friday?" {
		t.Fatalf("Brain reads %q", body)
	}
	own := say(t, service, fw, threadID, "r2", "", "I meant the other one.", &work.ConversationReplyTo{MessageID: "r1", From: "you", Words: "Which Friday?"})
	if !strings.HasPrefix(own, "(They reply to these words of their own message r1: \"Which Friday?\")\n") {
		t.Fatalf("Brain reads %q", own)
	}
	rows := replyRows(t, service, threadID)
	if len(rows) != 2 || rows[0].Body != "Which Friday?" || rows[0].ReplyTo == nil || rows[0].WorkID != "" || rows[1].ReplyTo == nil || rows[1].ReplyTo.From != "you" {
		t.Fatalf("rows = %+v", rows)
	}
}

// An app from before replies names none, and what an app sends is bounded.
func TestAReplyToIsOptionalAndBounded(t *testing.T) {
	if got := ReplyInputBody(nil, "Hello"); got != "Hello" {
		t.Fatalf("a plain message became %q", got)
	}
	if got := CleanReplyTo(&work.ConversationReplyTo{MessageID: "a b)", Words: "x"}); got != nil {
		t.Fatalf("an id with a space was kept: %+v", got)
	}
	long := CleanReplyTo(&work.ConversationReplyTo{MessageID: "m1", From: "someone", Words: strings.Repeat("字", 500)})
	if long == nil || len([]rune(long.Words)) != replyWordsMax || long.From != "brain" {
		t.Fatalf("kept %+v", long)
	}
}
