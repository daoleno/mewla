package brain

import (
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
)

// 12-13 macOS CI (TestBothKindsOfBrainInputRecoverWithoutARestartAfterAnIdentityRefusal,
// first message answered input_pending): the person's message was persisted
// as a pending admission under dispatchMu, but marked in flight only after the
// lock was let go. The lane pass waiting on the lock (there, the re-drive after
// the refused review; live, also the 10 s pass or a watcher event) got in
// between, found a pending admission with no transport receipt yet, and settled
// it as never submitted. The provider then took the message, Admit failed on the
// terminal state, and the phone got input_pending for a message Brain received.
// A lane pass that runs right after Prepare lets go must leave it in flight.
func TestALanePassRightAfterChatPrepareLeavesTheMessageInFlight(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const (
		hostID    = "brain-host:@inflight-window"
		threadID  = "thread-inflight-window"
		requestID = "chat-1907"
	)
	if err := store.SetChatState(ChatState{ThreadID: threadID}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession(hostID, "codex"); err != nil {
		t.Fatal(err)
	}
	fw := &fakeWatcher{
		sessions: map[string]*classifier.Worker{
			hostID: {ID: hostID, Hidden: true, State: classifier.StateRunning},
		},
		// The exact generation is preserved and no receipt exists yet: the
		// evidence a lane pass reads as "never submitted" for a message that is
		// not in flight.
		ownedGenerations: map[string]string{hostID: "host-generation-one"},
		outcomes:         map[string]watcher.InputOutcome{},
		turnStore:        store,
	}
	service := newTestService(t, store, fw, nil)
	competingPasses := 0
	service.afterHostInputPrepared = func() {
		service.dispatchMu.Lock()
		defer service.dispatchMu.Unlock()
		competingPasses++
		if _, err := service.reconcileHostLaneLocked(); err != nil {
			t.Errorf("competing lane pass: %v", err)
		}
	}

	prepared, created, err := service.PrepareHostUserInput(
		hostID, requestID, strings.Repeat("问", 120), "brain-thread:"+threadID,
	)
	if err != nil || !created || prepared.State != BrainInputAdmissionPending {
		t.Fatalf("prepare created=%v admission=%+v err=%v", created, prepared, err)
	}
	if competingPasses != 1 {
		t.Fatalf("competing lane passes = %d, want the one in the window", competingPasses)
	}
	current, found, err := store.BrainInputAdmission(requestID, threadID)
	if err != nil || !found || current.State != BrainInputAdmissionPending {
		t.Fatalf("a lane pass settled the message on its way to the provider: found=%v admission=%+v err=%v", found, current, err)
	}
	// The provider took it: Admit makes it accepted (the server's input_sent).
	if err := service.AdmitHostUserInput(prepared); err != nil {
		t.Fatalf("Admit after the provider took the message: %v (the server would answer input_pending)", err)
	}
	accepted, _, err := store.BrainInputAdmission(requestID, threadID)
	if err != nil || accepted.State != BrainInputAdmissionAccepted {
		t.Fatalf("admission after Admit = %+v err=%v, want accepted", accepted, err)
	}
}
