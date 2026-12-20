package brain

import (
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
)

// A Worker left waiting on the person renews its lease with the same blocked
// report every few minutes. Brain hears the question once: each repeat only
// renews the lease and opens no new review, so it never starts another Brain
// turn (12-20: a friend's idle daemon spent his Claude quota on Brain turns
// over unchanged Work events; that day one unchanged request here woke Brain 7
// times in 25 minutes). A different question is a new fact and is heard.
func TestAnUnchangedBlockedRequestWakesBrainOnce(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC()
	now := base
	store.now = func() time.Time { return now }
	item := createSignalTestWork(t, store, "apple sign-in", "worker")
	sessionID, turnID := "worker", "turn:blocked-repeat"
	if _, created, err := store.PrepareInputAdmission(watcher.InputAdmission{
		WorkID: item.ID, SessionID: sessionID, ProposedTurnID: turnID, Receipt: turnID,
		PayloadSHA256: pendingSubmissionDigest("brief"), ProcessIdentity: "proc", PaneGeneration: "pane",
		AcceptedAt: base, Mode: watcher.InputAdmissionFresh, SignalProtocol: true,
	}); err != nil || !created {
		t.Fatalf("prepare created=%v err=%v", created, err)
	}
	report := func(id, summary string, at time.Duration) {
		t.Helper()
		now = base.Add(at)
		if _, err := store.ApplyDelegatedTurnProgress(watcher.TurnFact{
			SessionID: sessionID, TurnID: turnID, Class: watcher.EvidenceControl, Kind: "attention", Attention: "user_input",
			SourceID: "control\x00" + id, Summary: summary, At: now, LeaseSeconds: 300,
		}); err != nil {
			t.Fatal(err)
		}
	}
	state := func() *lifecycle.State {
		t.Helper()
		st, err := store.FSM().State(lifecycle.WorkID(item.ID))
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	resolve := func() {
		t.Helper()
		st := state()
		if st.Review == nil {
			t.Fatal("no review to resolve")
		}
		if _, err := store.FSM().ResolveReview(lifecycle.WorkID(item.ID), st.Review.EventID, lifecycle.ResolveReviewInput{
			Disposition: lifecycle.DispositionContinue,
		}); err != nil {
			t.Fatal(err)
		}
	}

	const question = "Page ready: Apple sign-in waits at the password step"
	report("first", question, time.Second)
	if st := state(); st.Review == nil || st.Review.EventID != "control\x00first" {
		t.Fatalf("the question opened no review: %+v", st.Review)
	}
	resolve() // Brain told the person and went back to waiting

	for i, id := range []string{"renew-1", "renew-2", "renew-3", "renew-4", "renew-5", "renew-6", "renew-7"} {
		report(id, question, time.Duration(i+1)*4*time.Minute)
		if st := state(); st.Review != nil {
			t.Fatalf("repeat %d of an unchanged request opened a review for Brain: %+v", i+1, st.Review)
		}
	}
	turn, _, _ := store.Turn(sessionID)
	if want := base.Add(28*time.Minute + 300*time.Second); !turn.LeaseDeadline.Equal(want) {
		t.Fatalf("a repeat did not renew the lease: deadline %v, want %v", turn.LeaseDeadline, want)
	}
	if turn.Status != watcher.TurnBlocked {
		t.Fatalf("turn left Blocked: %+v", turn)
	}

	report("new-question", "Apple now asks for the 6-digit code sent to the owner's iPhone", 30*time.Minute)
	if st := state(); st.Review == nil || st.Review.EventID != "control\x00new-question" {
		t.Fatalf("a new question was not heard: %+v", st.Review)
	}
	resolve()
	report("renew-8", "Apple now asks for the 6-digit code sent to the owner's iPhone", 34*time.Minute)
	if st := state(); st.Review != nil {
		t.Fatalf("a repeat of the new question opened a review: %+v", st.Review)
	}
}
