package server

import (
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/gorilla/websocket"
)

// delegatedWorkerForTest gives the brain store a Work whose Worker runs on
// sessionID, as a delegated prompt admitted to it leaves it.
func delegatedWorkerForTest(t *testing.T, store *brain.Store, sessionID string) brain.Work {
	t.Helper()
	if err := store.SetHostSession("host", "codex"); err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateWork(brain.Work{Title: "deploy", Objective: "deploy the preview build"})
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("deploy")))
	at := time.Now().UTC()
	if _, _, err := store.PrepareInputAdmission(watcher.InputAdmission{
		WorkID: item.ID, SessionID: sessionID, ProposedTurnID: "turn:first", Receipt: "turn:first",
		PayloadSHA256: digest, ProcessIdentity: "delegated-process", PaneGeneration: "delegated-pane",
		AcceptedAt: at, Mode: watcher.InputAdmissionFresh, SignalProtocol: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResolveInputAdmission(watcher.InputAdmissionResolution{
		SessionID: sessionID, ProposedTurnID: "turn:first", Receipt: "turn:first", PayloadSHA256: digest,
		ActivityID: "activity", ResolvedAt: at.Add(time.Millisecond),
		Admission: watcher.TurnAdmission{Stream: "provider", ID: "admission", Cursor: 1, SHA256: digest, At: at.Add(time.Millisecond)},
	}); err != nil {
		t.Fatal(err)
	}
	return item
}

// Adam (12-04): what the person sends to a delegated Worker from its Session's
// chat lands on the Worker's Work, so Brain, the judges and a later Worker
// read it.
func TestAPersonsMessageToAWorkerLandsOnItsWork(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item := delegatedWorkerForTest(t, store, "worker")
	srv := &Server{
		brain:                        brain.NewService(store, nil, nil),
		sendInputWithReceiptOverride: func(string, string, string) error { return nil },
	}
	conn := openThinProxyTestSocket(t, srv)
	text := "Background: staging needs the new build too."
	if response := sendThinProxyRequest(t, conn, clientMessage{Type: "send_input", RequestID: "req-1", WorkerID: "worker", Text: text}); response.Type != "input_sent" {
		t.Fatalf("response = %#v", response)
	}
	events, err := store.ListWorkEvents(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range events {
		found = found || (event.Kind == "person.message" && event.Summary == text && event.PayloadRef == "session:worker")
	}
	if !found {
		t.Fatalf("the person's message is not on the Work: %+v", events)
	}
}

// The composer's unsent text holds its Session from teardown until it is sent
// or emptied, and a Session on screen is held while it is.
func TestADraftOrAnOpenSessionHoldsIt(t *testing.T) {
	srv := &Server{active: map[*websocket.Conn]string{}, sendInputWithReceiptOverride: func(string, string, string) error { return nil }}
	conn := openThinProxyTestSocket(t, srv)
	waitHold := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for srv.personHold("worker") != want {
			if time.Now().After(deadline) {
				t.Fatalf("hold = %q, want %q", srv.personHold("worker"), want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if err := conn.WriteJSON(clientMessage{Type: "session_draft", WorkerID: "worker", HasDraft: true}); err != nil {
		t.Fatal(err)
	}
	waitHold("the person has typed in it and not sent")
	if response := sendThinProxyRequest(t, conn, clientMessage{Type: "send_input", RequestID: "req-1", WorkerID: "worker", Text: "go"}); response.Type != "input_sent" {
		t.Fatalf("response = %#v", response)
	}
	waitHold("")
	if err := conn.WriteJSON(clientMessage{Type: "session_draft", WorkerID: "worker", HasDraft: true}); err != nil {
		t.Fatal(err)
	}
	waitHold("the person has typed in it and not sent")
	if err := conn.WriteJSON(clientMessage{Type: "session_draft", WorkerID: "worker", HasDraft: false}); err != nil {
		t.Fatal(err)
	}
	waitHold("")

	// A draft a day old no longer holds it.
	srv.drafts.set("worker", true, time.Now().Add(-brain.WaitDefaultEnd-time.Minute))
	waitHold("")


	if err := conn.WriteJSON(clientMessage{Type: "set_active_worker", WorkerID: "worker"}); err != nil {
		t.Fatal(err)
	}
	waitHold("the person has it open")
	if err := conn.WriteJSON(clientMessage{Type: "set_active_worker", WorkerID: ""}); err != nil {
		t.Fatal(err)
	}
	waitHold("")
}
