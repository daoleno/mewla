package brain

import (
	"strings"
	"testing"
)

// brainChatUserRows is Brain chat's user rows as the phone gets them (the
// thread's durable rows projected and annotated, as server.go and history.go
// send them).
func brainChatUserRows(t *testing.T, service *Service, threadID string) []struct{ id, body, workID, title string } {
	t.Helper()
	items, err := service.ThreadTimelineView(threadID, 0)
	if err != nil {
		t.Fatal(err)
	}
	events := TimelineItemsToConversationEvents(items)
	if err := service.AnnotateWorkResultEvents(events); err != nil {
		t.Fatal(err)
	}
	var out []struct{ id, body, workID, title string }
	for _, event := range events {
		if event.Kind == timelineKindUserMessage {
			out = append(out, struct{ id, body, workID, title string }{event.ID, event.Body, event.WorkID, event.Title})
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

// A message the person sends from Brain chat with a Work attached, on a Work
// already done: Brain reads it framed (and that the Work is closed, so it
// decides on reopening); the bubble shows the words; nothing is recorded on
// the closed Work.
func TestAMessageAboutADoneWorkTellsBrainItIsClosed(t *testing.T) {
	store, service, fw, threadID := newUserActionService(t)
	item, err := store.CreateWork(Work{Title: "跨期总报告", Objective: "report", SourceThreadID: threadID, CompletionPolicy: CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CloseWork(WorkCloseRequest{WorkID: item.ID, ExpectedRevision: item.Revision, Status: WorkDone, Actor: "brain", Reason: "delivered"}); err != nil {
		t.Fatal(err)
	}
	body, ok := service.WorkInputBody(item.ID, "按新的 prompt 重做 E16", nil)
	if !ok || !strings.Contains(body, "\n(It is closed: done.)\n") || !strings.HasSuffix(body, "\n按新的 prompt 重做 E16") {
		t.Fatalf("Brain's input = %q", body)
	}
	prepared, created, err := service.PrepareHostWorkInput("brain-host:@user-action", "chat-1", body, "brain-thread:"+threadID, WorkInput{WorkID: item.ID, Text: "按新的 prompt 重做 E16"})
	if err != nil || !created {
		t.Fatalf("prepare: created=%v err=%v", created, err)
	}
	if _, err := fw.SendInputWithReceiptResult(prepared.HostSessionID, body, "chat-1"); err != nil {
		t.Fatal(err)
	}
	if err := service.AdmitHostUserInput(prepared); err != nil {
		t.Fatal(err)
	}
	if err := service.RecordWorkInput(item.ID, "chat-1", "按新的 prompt 重做 E16", nil, ExternalInputAccepted); err != nil {
		t.Fatal(err)
	}
	rows := brainChatUserRows(t, service, threadID)
	if len(rows) != 1 || rows[0].body != "按新的 prompt 重做 E16" || rows[0].workID != item.ID || rows[0].title != "跨期总报告" {
		t.Fatalf("user rows = %+v", rows)
	}
	if _, found := store.workEventByDedupe(item.ID, "user:reply:chat-1"); found {
		t.Fatal("a closed Work records no reply: Brain decides whether it reopens")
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
