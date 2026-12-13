package brain

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
)

// abortingHostWatcher is the real watcher's pre-mutation abort as Brain sees it
// (watcher/session_input.go abortBeforeMutation): the Host delivery prepares its
// admission, the provider's process identity moves before the keystrokes
// (guardTargetIdentity), and the input owner aborts the admission through the
// ledger (computers.ledgerRouter -> Service.AbortInputAdmission) while it still
// holds the Session's input serialization and the caller still holds the lane.
type abortingHostWatcher struct {
	*fakeWatcher
	service *Service
	// session is the input owner's per-Session serialization (serialized()).
	session sync.Mutex
	mu      sync.Mutex
	aborts  int
}

func (w *abortingHostWatcher) SubmitBrainHostInput(
	sessionID, payload, claimToken, workID, providerTurnID string,
	acceptedAt time.Time,
) (watcher.InputResult, error) {
	w.session.Lock()
	defer w.session.Unlock()
	w.mu.Lock()
	w.aborts++
	w.mu.Unlock()
	digest := pendingSubmissionDigest(payload)
	if _, _, err := w.turnStore.PrepareInputAdmission(watcher.InputAdmission{
		WorkID: workID, SessionID: sessionID, ProposedTurnID: providerTurnID,
		Receipt: providerTurnID, ClaimToken: claimToken, PayloadSHA256: digest,
		ProcessIdentity: "host-process-identity", PaneGeneration: "host-pane-generation",
		AcceptedAt: acceptedAt.UTC(), Mode: watcher.InputAdmissionFresh,
	}); err != nil {
		return watcher.InputResult{Outcome: watcher.InputNotSubmitted, Receipt: providerTurnID, TurnID: providerTurnID}, err
	}
	result := watcher.InputResult{Outcome: watcher.InputNotSubmitted, Receipt: providerTurnID, TurnID: providerTurnID}
	if _, err := w.service.AbortInputAdmission(sessionID, providerTurnID, providerTurnID, digest); err != nil {
		result.Outcome = watcher.InputAmbiguous
		return result, &watcher.InputSubmissionError{Result: result, Cause: err}
	}
	return result, &watcher.InputSubmissionError{Result: result,
		Cause: fmt.Errorf("target provider process identity changed; terminal mutation was not sent")}
}

func (w *abortingHostWatcher) submissions() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.aborts
}

// returnsWithin fails the test when run does not return in time: the lane re-entering
// its own lock never returns at all.
func returnsWithin(t *testing.T, what string, run func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		run()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not return: the Brain lane is waiting on a lock its own caller holds", what)
	}
}

// Live 12-13 18:49: a Work review delivered to the Codex Host was refused
// before mutation (the provider's identity moved). The abort re-drove the lane
// from inside the lane, the daemon's Brain lane never let go again, and every
// later Chat message to Brain waited in NoteUserSteering with a clock.
func TestHostDeliveryAbortedBeforeMutationDoesNotWedgeTheLane(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const host = "host:@abort-redrive"
	if err := store.SetHostSession(host, "codex"); err != nil {
		t.Fatal(err)
	}
	item := createSignalTestWork(t, store, "review refused before mutation", "worker:@abort-redrive")
	appendSignalTestEvent(t, store, item, "abort-redrive")
	fw := &abortingHostWatcher{fakeWatcher: &fakeWatcher{
		sessions:  map[string]*classifier.Worker{host: {ID: host, Hidden: true}},
		turnStore: store,
	}}
	service := newTestService(t, store, fw, nil)
	fw.service = service

	var laneErr error
	returnsWithin(t, "the Host lane delivering a review that aborts before mutation", func() {
		_, laneErr = service.ReconcileHostLane()
	})
	if laneErr == nil {
		t.Fatal("the refused review delivery reported no error")
	}
	if got := fw.submissions(); got != 1 {
		t.Fatalf("Host submissions = %d, want the one refused attempt", got)
	}

	// The person's next Chat message enters the lane first (server
	// handleSessionInputMessage -> NoteUserSteering): it must get through.
	var steering bool
	returnsWithin(t, "a Chat message to Brain after the aborted delivery", func() {
		steering, err = service.NoteUserSteering(host)
	})
	if err != nil || !steering {
		t.Fatalf("NoteUserSteering = %v, %v; want the Host recognized", steering, err)
	}
	// The re-drive the abort asked for has run by now (it queues on the same
	// lane); it never sends the refused review again ahead of its backoff.
	returnsWithin(t, "another lane pass", func() { _, _ = service.ReconcileHostLane() })
	if got := fw.submissions(); got != 1 {
		t.Fatalf("Host submissions = %d after more passes; the refused review was retried ahead of its backoff", got)
	}
	if reviewLeaseDelivered(t, store, item.ID) {
		t.Fatal("a review refused before mutation was marked delivered")
	}
}

// An abort outside the lane (a delegated Worker's refused input) still wakes
// Brain for what the abort made actionable, without the caller waiting on the
// lane (48290aa21 "Wake Brain after aborted submissions").
func TestAbortOutsideTheLaneStillRedrivesIt(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const host = "host:@abort-wakes"
	if err := store.SetHostSession(host, "claude"); err != nil {
		t.Fatal(err)
	}
	fw := &fakeWatcher{sessions: map[string]*classifier.Worker{host: {ID: host, Hidden: true}}, turnStore: store}
	service := newTestService(t, store, fw, nil)
	item := createSignalTestWork(t, store, "review waiting for a wake", "worker:@abort-wakes")
	appendSignalTestEvent(t, store, item, "abort-wakes")

	// Nothing to abort: the store refuses, and the lane is still re-driven.
	returnsWithin(t, "an abort from outside the lane", func() {
		_, _ = service.AbortInputAdmission("worker:@abort-wakes", "turn-missing", "receipt-missing", "sha")
	})
	deadline := time.Now().Add(5 * time.Second)
	for !reviewLeaseDelivered(t, store, item.ID) {
		if time.Now().After(deadline) {
			t.Fatal("the abort did not wake the Host lane for the waiting review")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// crashedAbortWatcher leaves what the wedged 12-13 daemon left: the Host
// delivery's admission aborted in the store, its pre-mutation transport receipt
// still marked ambiguous (the rollback after the abort never ran), and the
// review's lease still claimed (failReviewDelivery never ran).
type crashedAbortWatcher struct {
	*fakeWatcher
	receipt string
}

func (w *crashedAbortWatcher) SubmitBrainHostInput(
	sessionID, payload, claimToken, workID, providerTurnID string,
	acceptedAt time.Time,
) (watcher.InputResult, error) {
	digest := pendingSubmissionDigest(payload)
	if _, _, err := w.turnStore.PrepareInputAdmission(watcher.InputAdmission{
		WorkID: workID, SessionID: sessionID, ProposedTurnID: providerTurnID,
		Receipt: providerTurnID, ClaimToken: claimToken, PayloadSHA256: digest,
		ProcessIdentity: "host-process-identity", PaneGeneration: "host-pane-generation",
		AcceptedAt: acceptedAt.UTC(), Mode: watcher.InputAdmissionFresh,
	}); err != nil {
		return watcher.InputResult{Outcome: watcher.InputNotSubmitted}, err
	}
	if _, err := w.turnStore.AbortInputAdmission(sessionID, providerTurnID, providerTurnID, digest); err != nil {
		return watcher.InputResult{Outcome: watcher.InputNotSubmitted}, err
	}
	w.receipt = providerTurnID
	w.setReceiptOutcome(providerTurnID, watcher.InputAmbiguous)
	result := watcher.InputResult{Outcome: watcher.InputAmbiguous, Receipt: providerTurnID, TurnID: providerTurnID}
	return result, &watcher.InputSubmissionError{Result: result, Cause: fmt.Errorf("daemon stopped mid-abort")}
}

// The 12-13 restart as the live daemon ran it (20:42:13 to 20:42:17): the
// wedged delivery left its admission aborted, its transport receipt ambiguous
// and its review claim held past expiry. The person's Chat input is not gated
// by it, the lifecycle sweep releases the expired claim (the aborted admission
// proves nothing was typed), and the next lane pass delivers the review to the
// Host exactly once. The quarantine note the receipt pass writes first says
// "will not be replayed automatically"; on this path it is, once, and that is
// right: the provider never received it.
func TestRestartAfterAWedgedAbortDeliversTheReviewOnceAndLetsChatThrough(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const host = "host:@wedged-restart"
	if err := store.SetHostSession(host, "codex"); err != nil {
		t.Fatal(err)
	}
	item := createSignalTestWork(t, store, "review the wedged daemon was delivering", "worker:@wedged-restart")
	appendSignalTestEvent(t, store, item, "wedged-restart")
	crashed := &crashedAbortWatcher{fakeWatcher: &fakeWatcher{
		sessions: map[string]*classifier.Worker{host: {ID: host, Hidden: true}}, turnStore: store,
	}}
	if _, err := newTestService(t, store, crashed, nil).reconcileHostLaneLocked(); err == nil {
		t.Fatal("the interrupted delivery reported no error")
	}
	if crashed.receipt == "" {
		t.Fatal("the lane never tried the review")
	}

	// Restart well after the claim ran out (18:49:52 claim, 18:51:52 expiry,
	// 20:42 restart); the session host kept the receipt ledger, so the
	// receipt still reads ambiguous.
	later := time.Now().Add(2 * time.Hour)
	store.now = func() time.Time { return later }
	fw := &fakeWatcher{
		sessions: map[string]*classifier.Worker{host: {ID: host, Hidden: true}}, turnStore: store,
		outcomes: map[string]watcher.InputOutcome{crashed.receipt: watcher.InputAmbiguous},
	}
	service := newTestService(t, store, fw, nil)
	returnsWithin(t, "a Chat message to Brain after the restart", func() {
		if steering, err := service.NoteUserSteering(host); err != nil || !steering {
			t.Errorf("NoteUserSteering = %v, %v", steering, err)
		}
	})
	if pending, err := store.PendingHostInputAdmission(host); err != nil || pending {
		t.Fatalf("a Host admission still gates the person's input: pending=%v err=%v", pending, err)
	}
	// The daemon's periodic Brain pass: lifecycle sweep, then the lane.
	for range 3 {
		returnsWithin(t, "the periodic Brain pass after the restart", func() { service.ReconcileDelegatedSessions(nil) })
	}
	if len(fw.sentCalls) != 1 {
		t.Fatalf("Host submissions of the interrupted review = %d, want exactly one", len(fw.sentCalls))
	}
	if !reviewLeaseDelivered(t, store, item.ID) {
		t.Fatal("the interrupted review was not delivered after its claim expired")
	}
}
