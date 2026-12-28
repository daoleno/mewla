package main

import (
	"errors"
	"testing"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/lifecycle"
)

// A launch can fail twice in the same words. Once Brain has decided the first,
// the second is its own failure and reaches Brain too.
func TestASecondLaunchFailureWithTheSameErrorOpensAReview(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() }) // Windows cannot remove an open database
	item, err := store.CreateWork(brain.Work{Title: "launch", Objective: "start a Worker", CompletionPolicy: brain.CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	app := &controlApp{brainStore: store}
	review := func() *lifecycle.ReviewState {
		t.Helper()
		st, err := store.FSM().State(lifecycle.WorkID(item.ID))
		if err != nil {
			t.Fatal(err)
		}
		return st.Review
	}
	fail := func() { app.recordSpawnWorkFailure(item, errors.New("agent did not start"), false) }

	fail()
	first := review()
	if first == nil {
		t.Fatal("no review for the first failure")
	}
	fail()
	if again := review(); again == nil || again.EventID != first.EventID {
		t.Fatalf("a failure while the review stands replaced it: %+v", again)
	}
	if _, err := store.FSM().ResolveReview(lifecycle.WorkID(item.ID), first.EventID,
		lifecycle.ResolveReviewInput{Disposition: lifecycle.DispositionContinue}); err != nil {
		t.Fatal(err)
	}
	fail()
	if second := review(); second == nil || second.EventID == first.EventID || second.Ref != first.Ref {
		t.Fatalf("the second failure opened no review of its own: %+v", second)
	}
}
