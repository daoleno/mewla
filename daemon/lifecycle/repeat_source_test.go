package lifecycle

import (
	"testing"
	"time"
)

// A command can be given again, word for word, after what it did was undone.
// That later one is a new fact and must hold; the same command repeated while
// its effect stands is still one Event.

func eventCount(t *testing.T, e *Engine, id WorkID, kind Kind) int {
	t.Helper()
	events, err := eventsOf(e.db, id, kind, "")
	if err != nil {
		t.Fatal(err)
	}
	return len(events)
}

func mustState(t *testing.T) func(*State, error) *State {
	t.Helper()
	return func(st *State, err error) *State {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
}

func TestAWaitSetAgainAfterAWorkerTurnHolds(t *testing.T) {
	e, root := newTestEngine(t)
	define(t, e, "w", PolicyBounded)
	until := time.Now().Add(time.Hour)
	set := func() *State { return mustState(t)(e.SetWaitUntil("w", WakeNamed, "X", &until)) }

	set()
	set()
	if n := eventCount(t, e, "w", KWakeSet); n != 1 {
		t.Fatalf("a repeat while the wait stands made %d events", n)
	}

	admit(t, e, "w", tok1, "s1")
	st := mustState(t)(e.State("w"))
	mustState(t)(e.ReportTurnDone("w", attemptID("s1", tok1, st.Attempt.Generation), DoneInput{OK: true}))
	st = mustState(t)(e.State("w"))
	st = mustState(t)(e.ResolveReview("w", st.Review.EventID, ResolveReviewInput{Disposition: DispositionContinue}))
	if st.Wake != nil || st.Status != StatusQueued {
		t.Fatalf("after the turn: status=%s wake=%+v", st.Status, st.Wake)
	}

	st = set()
	if st.Status != StatusWaiting || st.Wake == nil || st.Wake.Ref != "X" {
		t.Fatalf("the same wait set again did not hold: status=%s wake=%+v", st.Status, st.Wake)
	}
	set()
	if n := eventCount(t, e, "w", KWakeSet); n != 2 {
		t.Fatalf("wait.set events=%d, want 2", n)
	}

	reopened, err := openAt(t, root)
	if err != nil {
		t.Fatal(err)
	}
	if st = mustState(t)(reopened.State("w")); st.Status != StatusWaiting || st.Wake == nil {
		t.Fatalf("after restart: status=%s wake=%+v", st.Status, st.Wake)
	}
}

func TestAWaitsEndMovesBackToAnEarlierOne(t *testing.T) {
	e, _ := newTestEngine(t)
	define(t, e, "w", PolicyBounded)
	first, second := time.Now().Add(time.Hour), time.Now().Add(2*time.Hour)
	for _, until := range []time.Time{first, second, first} {
		st := mustState(t)(e.SetWaitUntil("w", WakeNamed, "X", &until))
		if st.Wake == nil || st.Wake.Until == nil || !st.Wake.Until.Equal(until) {
			t.Fatalf("wait end=%+v, want %s", st.Wake, until)
		}
	}
}

func TestANamedWaitClearsAgain(t *testing.T) {
	e, _ := newTestEngine(t)
	define(t, e, "w", PolicyBounded)
	for round := 1; round <= 3; round++ {
		// Another end each time, so only the clear repeats itself.
		until := time.Now().Add(time.Duration(round) * time.Hour)
		mustState(t)(e.SetWaitUntil("w", WakeNamed, "X", &until))
		mustState(t)(e.ClearWait("w", WakeNamed, "X", "operator"))
		st := mustState(t)(e.ClearWait("w", WakeNamed, "X", "operator"))
		if st.Wake != nil || st.Status != StatusQueued {
			t.Fatalf("round %d: clear did not hold: status=%s wake=%+v", round, st.Status, st.Wake)
		}
		if n := eventCount(t, e, "w", KWakeCleared); n != round {
			t.Fatalf("round %d: wait.cleared events=%d", round, n)
		}
	}
}

// An input that proved not submitted is retried under the same identity, which
// re-arms its admission; that attempt can end the same ways as the first.
func TestARearmedAdmissionEndsAgain(t *testing.T) {
	ends := map[string]struct {
		end  func(e *Engine) (*State, error)
		want AdmissionStatus
		kind Kind
	}{
		"aborted": {func(e *Engine) (*State, error) {
			return e.AbortAdmission("w", tok1, string(tok1), "digest-turn-1", "proved_not_submitted")
		}, AdmissionAborted, KAdmissionAborted},
		"ambiguous": {func(e *Engine) (*State, error) {
			return e.MarkAdmissionAmbiguous("w", tok1, "unknown")
		}, AdmissionAmbiguous, KAdmissionAmbiguous},
	}
	for name, c := range ends {
		t.Run(name, func(t *testing.T) {
			e, _ := newTestEngine(t)
			define(t, e, "w", PolicyBounded)
			at := time.Now().UTC()
			prepare := func() {
				t.Helper()
				if _, _, err := e.PrepareAdmission("w", PrepareAdmissionInput{
					SessionID: "s1", TurnToken: tok1, Receipt: string(tok1), PayloadSHA256: "digest-turn-1",
					ProcessIdentity: "process-1", PaneGeneration: "pane-1", Mode: AdmissionFresh, AttemptedAt: at,
				}); err != nil {
					t.Fatal(err)
				}
			}
			prepare()
			mustState(t)(c.end(e))
			if name == "ambiguous" {
				mustState(t)(e.AbortAdmission("w", tok1, string(tok1), "digest-turn-1", "proved_not_submitted"))
			}
			prepare()
			before := eventCount(t, e, "w", c.kind)
			mustState(t)(c.end(e))
			st := mustState(t)(c.end(e))
			if got := st.AdmissionByToken(tok1).Status; got != c.want {
				t.Fatalf("re-armed admission is %s, want %s", got, c.want)
			}
			if n := eventCount(t, e, "w", c.kind); n != before+1 {
				t.Fatalf("%s events=%d, want %d", c.kind, n, before+1)
			}
		})
	}
}

func TestAFailedDeliveryOfARearmedReviewReleasesItsAdmission(t *testing.T) {
	e, _ := newTestEngine(t)
	define(t, e, "w", PolicyBounded)
	mustState(t)(e.OpenReviewEvent("w", "turn_lost", "worker-turn", "event"))
	mustState(t)(e.ClaimReview("w", "host", "handling", "host-turn"))
	prepare := func() {
		t.Helper()
		if _, _, err := e.PrepareAdmission("w", PrepareAdmissionInput{
			SessionID: "host", TurnToken: "host-turn", Receipt: "host-turn", ClaimToken: "handling",
			PayloadSHA256: "digest", ProcessIdentity: "process", PaneGeneration: "pane", Mode: AdmissionFresh,
			Purpose: AdmissionPurposeReview, PurposeID: "handling", AttemptedAt: time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	prepare()
	mustState(t)(e.AbortAdmission("w", "host-turn", "host-turn", "digest", "proved_not_submitted"))
	prepare()
	st := mustState(t)(e.FailReviewDelivery("w", "host-turn", "not submitted"))
	if a := st.ActiveAdmission(); a != nil {
		t.Fatalf("admission still %s after the delivery failed", a.Status)
	}
}

func TestAReviewClaimExpiresAgain(t *testing.T) {
	e, _ := newTestEngine(t)
	now := time.Now()
	setNow(e, now)
	define(t, e, "w", PolicyBounded)
	mustState(t)(e.OpenReviewEvent("w", "turn_lost", "worker-turn", "event"))
	for round, token := range []TurnToken{"host-1", "host-2", "host-3"} {
		mustState(t)(e.ClaimReview("w", "host", "handling-"+string(token), token))
		now = now.Add(EventClaimTTL + time.Second)
		setNow(e, now)
		if err := e.Sweep(); err != nil {
			t.Fatal(err)
		}
		if st := mustState(t)(e.State("w")); st.Review.Handler != nil {
			t.Fatalf("claim %d expired and was not released", round+1)
		}
	}
}
