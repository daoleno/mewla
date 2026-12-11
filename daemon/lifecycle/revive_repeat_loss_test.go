package lifecycle

import (
	"testing"
	"time"
)

// A delegated Worker in a long Session (background shells, a build lock) ends
// its provider turn, the stall supervisor releases the turn as lost, Brain
// reads that once and parks the Work on a wait with an end. The Worker then
// reports on the same turn again (revive) and its provider turn ends again.
// Live 12-11: every such cycle opened a new turn_lost review (rev 229, 239,
// 249, 260 for one turn) and erased Brain's wait, so the Work also went on the
// no-owner list as not_finished.

const stallReason = "worker_stalled: stopped"

func loseAndHand(t *testing.T, e *Engine, id WorkID, session string, token TurnToken, fence uint64, handler TurnToken) *State {
	t.Helper()
	st, err := e.ReportTurnLost(id, attemptID(session, token, fence), stallReason)
	if err != nil {
		t.Fatalf("lose: %v", err)
	}
	if st.Review == nil || st.Review.Reason != "turn_lost" {
		t.Fatalf("first loss must open a turn_lost review: %+v", st.Review)
	}
	if _, err := e.ClaimReview(id, "host", "handling-"+string(handler), handler); err != nil {
		t.Fatal(err)
	}
	if _, err := e.MarkReviewDelivered(id, handler); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ReleaseReview(id, handler); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestRepeatLossOfRevivedTurnIsNotDeliveredAgainAndKeepsBrainsWait(t *testing.T) {
	e, _ := newTestEngine(t)
	define(t, e, "w1", PolicyBounded)
	st := admit(t, e, "w1", tok1, "s1")
	first := loseAndHand(t, e, "w1", "s1", tok1, st.Attempt.Generation, "hturn-1")
	firstEvent := first.Review.EventID

	until := time.Now().Add(10 * time.Hour).UTC().Truncate(time.Second)
	if _, err := e.SetWaitUntil("w1", WakeNamed, "build lock", &until); err != nil {
		t.Fatal(err)
	}

	for cycle := 0; cycle < 3; cycle++ {
		revived, err := e.ReviveLostAttempt("w1", "s1", tok1)
		if err != nil {
			t.Fatalf("cycle %d revive: %v", cycle, err)
		}
		if revived.Attempt == nil || revived.Wake != nil {
			t.Fatalf("cycle %d: a revived turn runs with no Wake beside it: %+v", cycle, revived)
		}
		lost, err := e.ReportTurnLost("w1", attemptID("s1", tok1, revived.Attempt.Generation), stallReason)
		if err != nil {
			t.Fatalf("cycle %d lose: %v", cycle, err)
		}
		if lost.Review != nil {
			t.Fatalf("cycle %d: the same loss was raised to Brain again (first %s, now %s)", cycle, firstEvent, lost.Review.EventID)
		}
		if lost.Attempt != nil || lost.Status != StatusWaiting || lost.Wake == nil ||
			lost.Wake.Kind != WakeNamed || lost.Wake.Ref != "build lock" ||
			lost.Wake.Until == nil || !lost.Wake.Until.Equal(until) {
			t.Fatalf("cycle %d: Brain's wait is not back: status=%s wake=%+v", cycle, lost.Status, lost.Wake)
		}
	}

	// The turn can still end for real: its done is a new fact for Brain.
	revived, err := e.ReviveLostAttempt("w1", "s1", tok1)
	if err != nil {
		t.Fatal(err)
	}
	done, err := e.ReportTurnDone("w1", attemptID("s1", tok1, revived.Attempt.Generation), DoneInput{OK: true, Summary: "built"})
	if err != nil {
		t.Fatal(err)
	}
	if done.Review == nil || done.Review.Reason != "turn_done" || done.Wake != nil {
		t.Fatalf("done of a revived turn must reach Brain: %+v", done)
	}
}

func TestRepeatLossWithoutAWaitStaysQuiet(t *testing.T) {
	e, _ := newTestEngine(t)
	define(t, e, "w1", PolicyBounded)
	st := admit(t, e, "w1", tok1, "s1")
	loseAndHand(t, e, "w1", "s1", tok1, st.Attempt.Generation, "hturn-1")

	revived, err := e.ReviveLostAttempt("w1", "s1", tok1)
	if err != nil {
		t.Fatal(err)
	}
	lost, err := e.ReportTurnLost("w1", attemptID("s1", tok1, revived.Attempt.Generation), "worker_stalled: idle")
	if err != nil {
		t.Fatal(err)
	}
	if lost.Review != nil || lost.Wake != nil || lost.Status != StatusBlocked || lost.Attempt != nil {
		t.Fatalf("a repeat stall must release quietly: %+v", lost)
	}
}

func TestLossBrainNeverReadStillReachesBrainAfterRevive(t *testing.T) {
	e, _ := newTestEngine(t)
	define(t, e, "w1", PolicyBounded)
	st := admit(t, e, "w1", tok1, "s1")
	if _, err := e.ReportTurnLost("w1", attemptID("s1", tok1, st.Attempt.Generation), stallReason); err != nil {
		t.Fatal(err)
	}
	// Revived before the review was delivered: Brain never had it.
	revived, err := e.ReviveLostAttempt("w1", "s1", tok1)
	if err != nil {
		t.Fatal(err)
	}
	lost, err := e.ReportTurnLost("w1", attemptID("s1", tok1, revived.Attempt.Generation), stallReason)
	if err != nil {
		t.Fatal(err)
	}
	if lost.Review == nil || lost.Review.Reason != "turn_lost" {
		t.Fatalf("a loss Brain was never handed must open its review: %+v", lost)
	}
}

func TestAnotherKindOfLossAfterReviveReachesBrain(t *testing.T) {
	e, _ := newTestEngine(t)
	define(t, e, "w1", PolicyBounded)
	st := admit(t, e, "w1", tok1, "s1")
	loseAndHand(t, e, "w1", "s1", tok1, st.Attempt.Generation, "hturn-1")
	until := time.Now().Add(time.Hour).UTC()
	if _, err := e.SetWaitUntil("w1", WakeNamed, "build lock", &until); err != nil {
		t.Fatal(err)
	}
	revived, err := e.ReviveLostAttempt("w1", "s1", tok1)
	if err != nil {
		t.Fatal(err)
	}
	lost, err := e.ReportTurnLost("w1", attemptID("s1", tok1, revived.Attempt.Generation), "process_loss")
	if err != nil {
		t.Fatal(err)
	}
	if lost.Review == nil || lost.Review.Reason != "turn_lost" || lost.Wake != nil {
		t.Fatalf("the Worker's process gone is news for Brain: %+v", lost)
	}
}

func TestRepeatLossSurvivesRestart(t *testing.T) {
	e, root := newTestEngine(t)
	define(t, e, "w1", PolicyBounded)
	st := admit(t, e, "w1", tok1, "s1")
	loseAndHand(t, e, "w1", "s1", tok1, st.Attempt.Generation, "hturn-1")
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	if _, err := e.SetWaitUntil("w1", WakeNamed, "build lock", &until); err != nil {
		t.Fatal(err)
	}
	revived, err := e.ReviveLostAttempt("w1", "s1", tok1)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := openAt(t, root)
	if err != nil {
		t.Fatal(err)
	}
	lost, err := reopened.ReportTurnLost("w1", attemptID("s1", tok1, revived.Attempt.Generation), stallReason)
	if err != nil {
		t.Fatal(err)
	}
	if lost.Review != nil || lost.Wake == nil || lost.Wake.Until == nil || !lost.Wake.Until.Equal(until) {
		t.Fatalf("the parked wait must survive a restart: review=%+v wake=%+v", lost.Review, lost.Wake)
	}
}
