package brain

import (
	"context"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/memorysearch"
)

// brainChatUserRows is Brain chat's user rows as the phone gets them (the
// thread's durable rows projected and annotated, as server.go and history.go
// send them).
func brainChatUserRows(t *testing.T, service *Service, threadID string) []struct{ id, body, workID, title, cardID string } {
	t.Helper()
	items, err := service.ThreadTimelineView(threadID, 0)
	if err != nil {
		t.Fatal(err)
	}
	events := TimelineItemsToConversationEvents(items)
	if err := service.AnnotateWorkResultEvents(events); err != nil {
		t.Fatal(err)
	}
	var out []struct{ id, body, workID, title, cardID string }
	for _, event := range events {
		if event.Kind == timelineKindUserMessage {
			out = append(out, struct{ id, body, workID, title, cardID string }{event.ID, event.Body, event.WorkID, event.Title, event.FeedCardID})
		}
	}
	return out
}

// Adam 12-09: his follow-up on a Work showed in Brain chat as
// "Re: Linkloud … (work 959d…)\n(Its wait still stands: … Change or end it if
// this reply settles it.)\n1. 希望按照新的prompt。" — the framing is for Brain.
// The person's bubble is what they wrote, with the Work's title beside it.
func TestAMessageAboutAWorkShowsInBrainChatAsThePersonWroteIt(t *testing.T) {
	store, service, fw, threadID := newUserActionService(t)
	text := func(s string) *string { return &s }
	item := parkOn(t, store, "Linkloud E11–E16 跨期总报告", WorkUpdate{WaitFor: text("待 Adam 审阅全系列交付物")})

	ownerReplies(t, service, item.ID, "1. 希望按照新的prompt。", "r1")
	if body := fw.sentCalls[0].text; !strings.HasPrefix(body, "Re: Linkloud E11–E16 跨期总报告 (work "+item.ID+")") || !strings.Contains(body, "Its wait still stands") {
		t.Fatalf("Brain must still read the framing: %q", body)
	}
	rows := brainChatUserRows(t, service, threadID)
	if len(rows) != 1 {
		t.Fatalf("user rows = %+v, want the one message", rows)
	}
	if got := rows[0]; got.body != "1. 希望按照新的prompt。" || got.workID != item.ID || got.title != "Linkloud E11–E16 跨期总报告" {
		t.Fatalf("the person's bubble = %+v, want their words with the Work's id and title", got)
	}
}

// Owner 12-09 (Adam: 「同一个work的交付物或者对话，在work界面里能直接看到」): a
// message the person sends from Brain chat with a done Work attached is a
// follow-up and reopens that Work, whoever closed it. On the real Brain a
// Brain-closed Work stayed closed and Brain made "E16 analysis v2"; now Brain
// reads that the person reopened it and continues there. The bubble shows the
// words; the Work's thread has the message; a retry is the same input.
func TestAMessageAboutADoneWorkReopensItForTheRedo(t *testing.T) {
	for _, actor := range []string{"brain", WorkUserActor} {
		t.Run(actor, func(t *testing.T) {
			store, service, fw, threadID := newUserActionService(t)
			item, err := store.CreateWork(Work{Title: "跨期总报告", Objective: "report", SourceThreadID: threadID, CompletionPolicy: CompletionBounded})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.CloseWork(WorkCloseRequest{WorkID: item.ID, ExpectedRevision: item.Revision, Status: WorkDone, Actor: actor, Reason: "delivered"}); err != nil {
				t.Fatal(err)
			}
			const words = "按新的 prompt 重做 E16"
			scope := "brain-thread:" + threadID
			body, ok := service.WorkInputBody(item.ID, "chat-1", scope, words, nil, nil)
			if !ok || !strings.HasPrefix(body, "Re: 跨期总报告 (work "+item.ID+")\n(It was done; this message from the person reopened it. Continue it here, in this Work, not in a new one.)\n") || !strings.HasSuffix(body, "\n"+words) {
				t.Fatalf("Brain's input = %q", body)
			}
			if reopened, err := store.Work(item.ID); err != nil || reopened.Status == WorkDone || reopened.Status == WorkCancelled {
				t.Fatalf("the Work must be open again: %+v err=%v", reopened.Status, err)
			}
			prepared, created, err := service.PrepareHostWorkInput("brain-host:@user-action", "chat-1", body, scope, WorkInput{WorkID: item.ID, Text: words})
			if err != nil || !created {
				t.Fatalf("prepare: created=%v err=%v", created, err)
			}
			if _, err := fw.SendInputWithReceiptResult(prepared.HostSessionID, body, "chat-1"); err != nil {
				t.Fatal(err)
			}
			if err := service.AdmitHostUserInput(prepared); err != nil {
				t.Fatal(err)
			}
			if err := service.RecordWorkInput(item.ID, "chat-1", words, nil, ExternalInputAccepted); err != nil {
				t.Fatal(err)
			}
			// The app sends the same request again (a lost answer): the same input, never a second identity.
			if again, ok := service.WorkInputBody(item.ID, "chat-1", scope, words, nil, nil); !ok || again != body {
				t.Fatalf("a retry must be the admitted input: %q", again)
			}
			rows := brainChatUserRows(t, service, threadID)
			if len(rows) != 1 || rows[0].body != words || rows[0].workID != item.ID || rows[0].title != "跨期总报告" {
				t.Fatalf("user rows = %+v", rows)
			}
			if _, found := store.workEventByDedupe(item.ID, "user:reply:chat-1"); !found {
				t.Fatal("the redo request belongs to the same Work's thread")
			}
		})
	}
}

// A reply sent from a Work's page before admissions named their Work (0.4.62)
// shows as written too: its user.replied event says what the person wrote.
func TestAReplyAdmittedBeforeWorkInputsShowsAsWritten(t *testing.T) {
	store, service, _, threadID := newUserActionService(t)
	text := func(s string) *string { return &s }
	item := parkOn(t, store, "Linkloud", WorkUpdate{WaitFor: text("review")})
	receipt := workReplyReceiptPrefix + item.ID + ":old"
	body := WorkReplyBody(item, "看提醒", nil)
	disposition, err := service.SubmitExternalUserInput(receipt, body)
	if err != nil || disposition != ExternalInputAccepted {
		t.Fatalf("submit: %v %v", disposition, err)
	}
	if _, _, err := store.RecordWorkUserAction(WorkUserActionRequest{WorkID: item.ID, Kind: WorkUserReply, Text: "看提醒"}, disposition, receipt); err != nil {
		t.Fatal(err)
	}
	rows := brainChatUserRows(t, service, threadID)
	if len(rows) != 1 || rows[0].body != "看提醒" || rows[0].workID != item.ID {
		t.Fatalf("user rows = %+v", rows)
	}
}

// Find shows such a message as written too: its snippet is the person's words,
// and a search for what only the framing said (the Work's title) finds none of
// the person's messages.
func TestFindShowsAMessageAboutAWorkAsWritten(t *testing.T) {
	store, service, _, _ := newUserActionService(t)
	text := func(s string) *string { return &s }
	item := parkOn(t, store, "Linkloud 跨期总报告", WorkUpdate{WaitFor: text("待 Adam 审阅")})
	ownerReplies(t, service, item.ID, "希望按照新的 prompt 重做", "r1")

	found, err := service.FindHistory(context.Background(), memorysearch.FindOptions{Query: "prompt"})
	if err != nil {
		t.Fatal(err)
	}
	var said string
	for _, hit := range found.Hits {
		if hit.Who == memorysearch.WhoUser {
			for _, run := range hit.Segments {
				said += run.Text
			}
			if hit.WorkID != item.ID {
				t.Fatalf("the hit names its Work: %+v", hit)
			}
		}
	}
	if said != "希望按照新的 prompt 重做" {
		t.Fatalf("Find's snippet = %q, want the person's words only", said)
	}
	byTitle, err := service.FindHistory(context.Background(), memorysearch.FindOptions{Query: "Linkloud", From: memorysearch.WhoUser})
	if err != nil {
		t.Fatal(err)
	}
	if len(byTitle.Hits) != 0 || byTitle.Total != 0 {
		t.Fatalf("only the framing named the title: %+v", byTitle)
	}
}
