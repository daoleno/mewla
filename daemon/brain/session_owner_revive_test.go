package brain

import (
	"testing"

	"github.com/daoleno/mewla/daemon/lifecycle"
)

// SESS-OWNER (spec/INVARIANTS.md), found by TestSessionOwnershipAndProgressInvariants:
// Work A's turn on a Session was released as lost, Brain then sent the same
// Session a prompt for Work B, and Work A's Worker reported its old turn
// running. The report was refused as superseded, but the lost Attempt had
// already been revived first, so Work A and Work B both held an Attempt on
// the one Session (and the projection then failed to persist: "already owns
// active Work"). A newer prompt to the Session keeps it; the old turn's
// report is refused and changes nothing.
func TestALostTurnIsNotRevivedOnASessionNowRunningAnotherWork(t *testing.T) {
	f := newProgressBindingFixture(t)
	first := f.workID
	f.admitted(t, "turn-a")
	f.stall(t, "turn-a")

	other, err := f.store.CreateWork(Work{
		Title: "other", Objective: "reuses the Session",
		CompletionPolicy: CompletionUntilDone, DoneCriteriaRef: "released",
	})
	if err != nil {
		t.Fatal(err)
	}
	f.workID = other.ID
	f.admitted(t, "turn-b")

	f.workID = first
	result, err := f.report("turn-a", "running")
	if err != nil {
		t.Fatal(err)
	}
	if result.Matched || result.Rejection == "" || result.CurrentTurnID != "turn-b" {
		t.Fatalf("old turn's report = %+v, want refused naming turn-b", result)
	}
	st, err := f.store.FSM().State(lifecycle.WorkID(first))
	if err != nil {
		t.Fatal(err)
	}
	if st.Attempt != nil {
		t.Fatalf("Work %s revived Attempt %+v on a Session that runs Work %s", first, st.Attempt, other.ID)
	}
	owner, err := f.store.FSM().State(lifecycle.WorkID(other.ID))
	if err != nil || owner.Attempt == nil || owner.Attempt.TurnToken != "turn-b" {
		t.Fatalf("Work %s lost its Attempt: %+v err=%v", other.ID, owner.Attempt, err)
	}
}

// SESS-OWNER, second shape: Brain sent Work B's prompt to a Session whose
// Work A turn never reported its end (A's Attempt still held the Session).
// B's first report admitted B while A kept its Attempt, then was refused as
// "superseded" by A's older turn, telling the Worker to report B's work on
// A's turn. The newest prompt owns the Session: A's turn is released as lost
// (Brain hears it) and B's report lands on B.
func TestANewerPromptForAnotherWorkTakesTheSession(t *testing.T) {
	f := newProgressBindingFixture(t)
	first := f.workID
	f.admitted(t, "turn-a")

	other, err := f.store.CreateWork(Work{
		Title: "other", Objective: "reuses the Session",
		CompletionPolicy: CompletionUntilDone, DoneCriteriaRef: "released",
	})
	if err != nil {
		t.Fatal(err)
	}
	f.workID = other.ID
	f.send(t, "turn-b")
	result, err := f.report("turn-b", "running")
	if err != nil || !result.Matched || result.Rejection != "" {
		t.Fatalf("newest prompt's report = %+v err=%v, want it applied", result, err)
	}
	owner, err := f.store.FSM().State(lifecycle.WorkID(other.ID))
	if err != nil || owner.Attempt == nil || owner.Attempt.TurnToken != "turn-b" {
		t.Fatalf("Work %s attempt = %+v err=%v, want turn-b", other.ID, owner.Attempt, err)
	}
	previous, err := f.store.FSM().State(lifecycle.WorkID(first))
	if err != nil {
		t.Fatal(err)
	}
	if previous.Attempt != nil {
		t.Fatalf("Work %s still holds %+v on the Session turn-b took", first, previous.Attempt)
	}
	if previous.Review == nil || previous.Review.Reason != "turn_lost" {
		t.Fatalf("Work %s review = %+v, want its released turn to reach Brain", first, previous.Review)
	}
	// The old turn's later reports are refused and change nothing.
	f.workID = first
	if stale, err := f.report("turn-a", "done"); err != nil || stale.Matched || stale.CurrentTurnID != "turn-b" {
		t.Fatalf("old turn's done = %+v err=%v, want refused naming turn-b", stale, err)
	}
	if owner, _ := f.store.FSM().State(lifecycle.WorkID(other.ID)); owner.Attempt == nil || owner.Attempt.TurnToken != "turn-b" {
		t.Fatalf("old turn's report moved turn-b: %+v", owner.Attempt)
	}
}

// Found reading the code while re-syncing spec/tla/WorkAdmission.tla: a lost
// turn whose Worker then reported done was revived by a later running report;
// its next done was deduped away (the turn's "done:" source was already seen)
// and the Work read running until the lease lost it again, ~40 min.
func TestALostTurnThatReportedDoneIsNotRevived(t *testing.T) {
	f := newProgressBindingFixture(t)
	f.admitted(t, "turn-a")
	f.stall(t, "turn-a")
	if r, err := f.report("turn-a", "done"); err != nil || !r.Matched {
		t.Fatalf("late done = %+v err=%v", r, err)
	}
	r, err := f.report("turn-a", "running")
	if err != nil {
		t.Fatal(err)
	}
	if r.Matched || r.Rejection == "" {
		t.Fatalf("running after done = %+v, want refused", r)
	}
	st, err := f.store.FSM().State(lifecycle.WorkID(f.workID))
	if err != nil {
		t.Fatal(err)
	}
	if st.Attempt != nil || st.Status == lifecycle.StatusRunning {
		t.Fatalf("finished turn revived: status=%s attempt=%+v", st.Status, st.Attempt)
	}
}
