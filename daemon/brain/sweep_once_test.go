package brain

import (
	"testing"

	"github.com/daoleno/mewla/daemon/lifecycle"
)

// A Work the engine no longer runs (its review resolved, no Attempt) keeps a
// row revision behind the engine's. The sweep projects it once for that
// revision, not on every sweep: each projection writes the whole
// presentation under the Store's lock.
func TestASweepProjectsAWorkOncePerEngineRevision(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateWork(Work{
		Title: "a Trigger's Work", Objective: "fires now and then",
		CompletionPolicy: CompletionUntilDone, DoneCriteriaRef: "never",
	})
	if err != nil {
		t.Fatal(err)
	}
	opened, err := store.FSM().OpenReviewEvent(lifecycle.WorkID(item.ID), "operator_review", "fired", "event:fired")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SyncWorkProjection(item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FSM().ResolveReview(lifecycle.WorkID(item.ID), opened.Review.EventID, lifecycle.ResolveReviewInput{
		Disposition: lifecycle.DispositionContinue, Actor: "test",
	}); err != nil {
		t.Fatal(err)
	}
	writes := 0
	store.presentationFault = func() error { writes++; return nil }
	for sweep := 0; sweep < 3; sweep++ {
		if err := store.SweepLifecycle(); err != nil {
			t.Fatal(err)
		}
	}
	if writes > 1 {
		t.Fatalf("three sweeps wrote the presentation %d times for one engine revision", writes)
	}
	// A new engine revision is projected again.
	if _, err := store.FSM().OpenReviewEvent(lifecycle.WorkID(item.ID), "operator_review", "fired again", "event:again"); err != nil {
		t.Fatal(err)
	}
	writes = 0
	if err := store.SweepLifecycle(); err != nil {
		t.Fatal(err)
	}
	if writes == 0 {
		t.Fatal("a new engine revision was not projected")
	}
	got, err := store.Work(item.ID)
	if err != nil || got.Review == nil || got.Review.EventID != "event:again" {
		t.Fatalf("after the new revision: review=%+v err=%v", got.Review, err)
	}
}
