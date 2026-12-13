package server

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
)

// abortingHostDeliveryWatcher refuses every Work review delivered to the Host
// the way the real watcher does when the provider's process identity moves
// before the keystrokes: it prepares the admission and aborts it through the
// ledger (Service.AbortInputAdmission) while still holding the Session's input
// serialization.
type abortingHostDeliveryWatcher struct {
	*brainServiceTestWatcher
	service *brain.Service
	session sync.Mutex
	mu      sync.Mutex
	refused int
	// acceptAfterRefusal lets every later attempt through (the provider's
	// identity settled again), counting what reaches the Host.
	acceptAfterRefusal bool
	delivered          int
}

func (w *abortingHostDeliveryWatcher) SubmitBrainHostInput(
	sessionID, payload, claimToken, workID, providerTurnID string, acceptedAt time.Time,
) (watcher.InputResult, error) {
	w.session.Lock()
	defer w.session.Unlock()
	w.mu.Lock()
	if w.acceptAfterRefusal && w.refused > 0 {
		w.delivered++
		w.mu.Unlock()
		return w.brainServiceTestWatcher.SubmitBrainHostInput(sessionID, payload, claimToken, workID, providerTurnID, acceptedAt)
	}
	w.refused++
	w.mu.Unlock()
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))
	result := watcher.InputResult{Outcome: watcher.InputNotSubmitted, Receipt: providerTurnID, TurnID: providerTurnID}
	if _, _, err := w.turnStore.PrepareInputAdmission(watcher.InputAdmission{
		WorkID: workID, SessionID: sessionID, ProposedTurnID: providerTurnID,
		Receipt: providerTurnID, ClaimToken: claimToken, PayloadSHA256: digest,
		ProcessIdentity: "host-process-identity", PaneGeneration: "host-pane-generation",
		AcceptedAt: acceptedAt.UTC(), Mode: watcher.InputAdmissionFresh,
	}); err != nil {
		return result, err
	}
	if _, err := w.service.AbortInputAdmission(sessionID, providerTurnID, providerTurnID, digest); err != nil {
		result.Outcome = watcher.InputAmbiguous
		return result, &watcher.InputSubmissionError{Result: result, Cause: err}
	}
	return result, &watcher.InputSubmissionError{Result: result,
		Cause: fmt.Errorf("target provider process identity changed; terminal mutation was not sent")}
}

func (w *abortingHostDeliveryWatcher) refusals() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.refused
}

func (w *abortingHostDeliveryWatcher) deliveries() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.delivered
}

// Live 12-13: a Work review the lane delivered to the Codex Host was refused
// before mutation, the lane never let go, and the person's two Chat messages to
// Brain (a question, then "?") sat with a clock: the daemon never answered and
// never admitted them. Each now gets its answer, in order, reaches the Host
// once, and a resend of the first after a lost acknowledgement starts nothing.
func TestBrainChatMessagesGoThroughAfterAHostDeliveryRefusedBeforeMutation(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const (
		hostID   = "brain-host:@lane-abort"
		threadID = "thread-lane-abort"
	)
	if err := store.SetChatState(brain.ChatState{ThreadID: threadID}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession(hostID, "codex"); err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateWork(brain.Work{
		Title: "Review refused before mutation", Objective: "A review the Host lane tries to deliver first.",
		Status: brain.WorkWaiting, CompletionPolicy: brain.CompletionBounded,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FSM().OpenReviewEvent(
		lifecycle.WorkID(item.ID), "review.ready", "lane-abort", "event-lane-abort",
	); err != nil {
		t.Fatal(err)
	}
	if err := store.SyncWorkProjection(item.ID); err != nil {
		t.Fatal(err)
	}
	fw := &abortingHostDeliveryWatcher{brainServiceTestWatcher: &brainServiceTestWatcher{
		sessions: map[string]*classifier.Worker{
			hostID: {ID: hostID, Hidden: true, State: classifier.StateRunning, PaneAlive: true},
		},
		turnStore: store,
	}}
	service := brain.NewService(store, fw, nil)
	fw.service = service
	var mu sync.Mutex
	var delivered []string
	srv := &Server{
		brain: service,
		sendInputWithReceiptOverride: func(workerID, text, receipt string) error {
			mu.Lock()
			defer mu.Unlock()
			if workerID != hostID {
				t.Errorf("provider call for %q", workerID)
			}
			delivered = append(delivered, receipt+"="+text)
			return nil
		},
	}
	send := func(conn interface{ WriteJSON(any) error }, requestID, text string) {
		t.Helper()
		if err := conn.WriteJSON(clientMessage{
			Type: "send_input", RequestID: requestID, WorkerID: hostID, Text: text,
			ConversationScopeKey: "brain-thread:" + threadID,
		}); err != nil {
			t.Fatal(err)
		}
	}

	phone := openThinProxyTestSocket(t, srv)
	send(phone, "chat-question", "question with a long link")
	send(phone, "chat-mark", "?")
	var answers []string
	for range 2 {
		response := readThinProxyResponse(t, phone, 5*time.Second)
		answers = append(answers, response.Type+":"+response.RequestID)
	}
	if fmt.Sprint(answers) != "[input_sent:chat-question input_sent:chat-mark]" {
		t.Fatalf("answers = %v", answers)
	}

	// The first acknowledgement was lost with its connection: the phone sends
	// the same id again on the next one. It is answered and starts nothing.
	_ = phone.Close()
	again := openThinProxyTestSocket(t, srv)
	send(again, "chat-question", "question with a long link")
	if response := readThinProxyResponse(t, again, 5*time.Second); response.Type != "input_sent" || response.RequestID != "chat-question" {
		t.Fatalf("resend answer = %#v", response)
	}
	mu.Lock()
	got := fmt.Sprint(delivered)
	mu.Unlock()
	if got != "[chat-question=question with a long link\n chat-mark=?\n]" {
		t.Fatalf("Host received %s; want each message once, in order", got)
	}
	for _, requestID := range []string{"chat-question", "chat-mark"} {
		admission, found, err := store.BrainInputAdmission(requestID, threadID)
		if err != nil || !found || admission.State != brain.BrainInputAdmissionAccepted {
			t.Fatalf("%s admission found=%v row=%+v err=%v", requestID, found, admission, err)
		}
	}
	if got := fw.refusals(); got != 1 {
		t.Fatalf("Host review deliveries = %d; the refused review was retried ahead of its backoff", got)
	}
}

// The rest of 12-13, without the restart that was needed then: after the
// refused review, the person's three Chat messages (19:07 the question, 19:13
// "?", 19:56 a third) each get their answer and reach the Host once, in order;
// the refused review itself reaches the Host once, by the daemon's own
// periodic Brain pass after its backoff, and it is never held as ambiguous (the
// abort proved nothing was typed).
func TestBothKindsOfBrainInputRecoverWithoutARestartAfterAnIdentityRefusal(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const (
		hostID   = "brain-host:@lane-recover"
		threadID = "thread-lane-recover"
	)
	if err := store.SetChatState(brain.ChatState{ThreadID: threadID}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession(hostID, "codex"); err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateWork(brain.Work{
		Title: "Review refused before mutation", Objective: "A Worker's turn ended; Brain reviews it.",
		Status: brain.WorkWaiting, CompletionPolicy: brain.CompletionBounded,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FSM().OpenReviewEvent(
		lifecycle.WorkID(item.ID), "review.ready", "lane-recover", "event-lane-recover",
	); err != nil {
		t.Fatal(err)
	}
	if err := store.SyncWorkProjection(item.ID); err != nil {
		t.Fatal(err)
	}
	fw := &abortingHostDeliveryWatcher{
		brainServiceTestWatcher: &brainServiceTestWatcher{
			sessions: map[string]*classifier.Worker{
				hostID: {ID: hostID, Hidden: true, State: classifier.StateRunning, PaneAlive: true},
			},
			turnStore: store,
		},
		acceptAfterRefusal: true,
	}
	service := brain.NewService(store, fw, nil)
	fw.service = service
	var mu sync.Mutex
	var chats []string
	srv := &Server{
		brain: service,
		sendInputWithReceiptOverride: func(workerID, text, receipt string) error {
			mu.Lock()
			defer mu.Unlock()
			chats = append(chats, receipt)
			return nil
		},
	}
	messages := []struct{ id, text string }{
		{"chat-1907", strings.Repeat("问", 120) + " https://example.invalid/archives/C000/p1000000000000001"},
		{"chat-1913", "?"},
		{"chat-1956", strings.Repeat("再", 36)},
	}
	phone := openThinProxyTestSocket(t, srv)
	for _, message := range messages {
		if err := phone.WriteJSON(clientMessage{
			Type: "send_input", RequestID: message.id, WorkerID: hostID, Text: message.text,
			ConversationScopeKey: "brain-thread:" + threadID,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, message := range messages {
		response := readThinProxyResponse(t, phone, 5*time.Second)
		if response.Type != "input_sent" || response.RequestID != message.id {
			t.Fatalf("answer = %s:%s; want input_sent:%s", response.Type, response.RequestID, message.id)
		}
	}
	if got := fw.refusals(); got != 1 {
		t.Fatalf("refused review attempts = %d, want the one identity refusal", got)
	}

	// No restart: the daemon's own periodic Brain pass (runBrainSessionReconcile,
	// every 10 s) runs on; the review's backoff after a proven non-submission
	// is 5 s.
	deadline := time.Now().Add(20 * time.Second)
	for fw.deliveries() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the refused review never reached the Host without a restart")
		}
		passDone := make(chan struct{})
		go func() {
			defer close(passDone)
			service.ReconcileDelegatedSessions(nil)
		}()
		select {
		case <-passDone:
		case <-time.After(5 * time.Second):
			t.Fatal("the periodic Brain pass is stuck behind the lane")
		}
		time.Sleep(250 * time.Millisecond)
	}
	for range 3 {
		service.ReconcileDelegatedSessions(nil)
	}
	if got := fw.deliveries(); got != 1 {
		t.Fatalf("review reached the Host %d times, want once", got)
	}
	mu.Lock()
	gotChats := fmt.Sprint(chats)
	mu.Unlock()
	if gotChats != "[chat-1907 chat-1913 chat-1956]" {
		t.Fatalf("Chat messages at the Host = %s; want each once, in order", gotChats)
	}
	for _, message := range messages {
		admission, found, err := store.BrainInputAdmission(message.id, threadID)
		if err != nil || !found || admission.State != brain.BrainInputAdmissionAccepted {
			t.Fatalf("%s admission found=%v row=%+v err=%v", message.id, found, admission, err)
		}
	}
	events, err := store.ListWorkEvents(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Kind == "delivery.ambiguous" {
			t.Fatalf("the refused review was held as ambiguous: %+v", event)
		}
	}
}
