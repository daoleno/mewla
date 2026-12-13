package server

import (
	"crypto/sha256"
	"fmt"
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
}

func (w *abortingHostDeliveryWatcher) SubmitBrainHostInput(
	sessionID, payload, claimToken, workID, providerTurnID string, acceptedAt time.Time,
) (watcher.InputResult, error) {
	w.session.Lock()
	defer w.session.Unlock()
	w.mu.Lock()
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
