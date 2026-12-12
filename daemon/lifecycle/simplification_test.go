package lifecycle

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestDueRetryIgnoresUnrelatedInputAndWakesExactlyOnce(t *testing.T) {
	root := t.TempDir()
	e, err := openAt(t, root)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 23, 8, 0, 0, 0, time.UTC)
	setNow(e, now)
	define(t, e, "w-due-retry", PolicyBounded)
	opened, err := e.OpenReviewEvent("w-due-retry", "external_check", "run:49dc23f4", "event:external-check")
	if err != nil {
		t.Fatal(err)
	}
	dueAt := now.Add(5 * time.Minute)
	waiting, err := e.ResolveReview("w-due-retry", opened.Review.EventID, ResolveReviewInput{
		Disposition:   DispositionWait,
		WakeKind:      WakeDueRetry,
		WakeRef:       "external-run:49dc23f4",
		NextAttemptAt: &dueAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if waiting.Status != StatusWaiting || waiting.Review != nil || waiting.Wake == nil ||
		waiting.Wake.Kind != WakeDueRetry || waiting.Wake.NextAttemptAt == nil || !waiting.Wake.NextAttemptAt.Equal(dueAt) {
		t.Fatalf("durable due wait=%+v", waiting)
	}

	revision := waiting.Revision
	eventCount := len(allEvents(t, e))
	for i := 0; i < 32; i++ {
		unrelated, clearErr := e.ClearWait("w-due-retry", WakeUserInput, "brain-thread:unrelated", fmt.Sprintf("message:%d", i))
		if clearErr != nil {
			t.Fatal(clearErr)
		}
		if unrelated.Revision != revision {
			t.Fatalf("unrelated input revised Work: %d -> %d", revision, unrelated.Revision)
		}
	}
	if got := len(allEvents(t, e)); got != eventCount {
		t.Fatalf("unrelated input appended lifecycle Events: %d -> %d", eventCount, got)
	}

	reopened, err := openAt(t, root)
	if err != nil {
		t.Fatal(err)
	}

	setNow(reopened, dueAt.Add(-time.Nanosecond))
	if next, ok := reopened.NextWakeAt(); !ok || !next.Equal(dueAt) {
		t.Fatalf("reloaded next wake=(%v,%v), want %v", next, ok, dueAt)
	}
	if err := reopened.Sweep(); err != nil {
		t.Fatal(err)
	}
	beforeDue, _ := reopened.State("w-due-retry")
	if beforeDue.Revision != revision || beforeDue.Review != nil {
		t.Fatalf("retry woke before due: %+v", beforeDue)
	}

	setNow(reopened, dueAt)
	for i := 0; i < 32; i++ {
		if err := reopened.Sweep(); err != nil {
			t.Fatal(err)
		}
	}
	due, err := reopened.State("w-due-retry")
	if err != nil {
		t.Fatal(err)
	}
	if due.Revision != revision+1 || due.Status != StatusQueued || due.Wake != nil ||
		due.Review == nil || due.Review.Reason != "retry_due" || due.Review.Ref != "external-run:49dc23f4" {
		t.Fatalf("due retry state=%+v", due)
	}
	if cards := reopened.Cards(); len(cards) != 1 || !cards[0].Actionable || cards[0].Reason != "retry_due" {
		t.Fatalf("due retry cards=%+v", cards)
	}
	dueSource := fmt.Sprintf("due-retry:%s:%d", "external-run:49dc23f4", dueAt.UnixNano())
	if got := countEngineEvents(reopened, "w-due-retry", KReviewOpened, dueSource); got != 1 {
		t.Fatalf("due retry actionable Events=%d, want 1", got)
	}
}

func TestExpiredClaimReusesExactEventID(t *testing.T) {
	e, _ := newTestEngine(t)

	define(t, e, "w-claim", PolicyBounded)
	opened, err := e.OpenReviewEvent("w-claim", "needs_input", "question", "event-exact")
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := e.ClaimReview("w-claim", "brain-host", "parallel-handler-id", "host-turn-1")
	if err != nil {
		t.Fatal(err)
	}
	if claimed.Review.EventID != "event-exact" ||
		claimed.Review.Handler.HandlerID != "parallel-handler-id" {
		t.Fatalf("event identity split: %+v", claimed.Review)
	}
	setNow(e, claimed.Review.Handler.ClaimExpiresAt)
	if err := e.Sweep(); err != nil {
		t.Fatal(err)
	}
	expired, _ := e.State("w-claim")
	if expired.Review == nil || expired.Review.EventID != opened.Review.EventID || expired.Review.Handler != nil {
		t.Fatalf("claim expiry replaced event: %+v", expired.Review)
	}
	reclaimed, err := e.ClaimReview("w-claim", "brain-host", "ignored", "host-turn-2")
	if err != nil || reclaimed.Review.EventID != "event-exact" {
		t.Fatalf("same event not reclaimable: review=%+v err=%v", reclaimed.Review, err)
	}
	delivered, err := e.MarkReviewDelivered("w-claim", "host-turn-2")
	if err != nil {
		t.Fatal(err)
	}
	if delivered.Review.Handler.DeliveredAt == nil {
		t.Fatalf("same Review delivery not recorded: %+v", delivered.Review)
	}
}

func TestAttemptSessionTokenFenceAndHeartbeatSemantics(t *testing.T) {
	e, _ := newTestEngine(t)

	define(t, e, "w-fence", PolicyUntilDone)
	st := admit(t, e, "w-fence", "turn-current", "session-current")
	// The first declared lease replaces the admission grace; the same lease
	// again changes nothing.
	if _, err := e.Heartbeat("w-fence", attemptID("session-current", "turn-current", st.Attempt.Generation), 300); err != nil {
		t.Fatal(err)
	}
	settled, _ := e.State("w-fence")
	base := settled.Revision
	if _, err := e.Heartbeat("w-fence", attemptID("session-current", "turn-current", st.Attempt.Generation), 300); err != nil {
		t.Fatal(err)
	}
	unchanged, _ := e.State("w-fence")
	if unchanged.Revision != base {
		t.Fatalf("identical heartbeat advanced Work revision: %d -> %d", base, unchanged.Revision)
	}
	if _, err := e.Heartbeat("w-fence", attemptID("session-wrong", "turn-current", st.Attempt.Generation), 300); !errors.Is(err, ErrStaleInput) {
		t.Fatalf("wrong Session accepted: %v", err)
	}
	if _, err := e.ReportTurnDone("w-fence", attemptID("session-current", "turn-old", st.Attempt.Generation), DoneInput{OK: true}); !errors.Is(err, ErrStaleInput) {
		t.Fatalf("old token accepted: %v", err)
	}
	if _, err := e.ReportTurnDone("w-fence", attemptID("session-current", "turn-current", st.Attempt.Generation+1), DoneInput{OK: true}); !errors.Is(err, ErrStaleInput) {
		t.Fatalf("wrong fence accepted: %v", err)
	}
	completed, err := e.ReportTurnDone("w-fence", attemptID("session-current", "turn-current", st.Attempt.Generation), DoneInput{OK: true})
	if err != nil {
		t.Fatal(err)
	}
	revision := completed.Revision
	again, err := e.ReportTurnDone("w-fence", attemptID("session-current", "turn-current", st.Attempt.Generation), DoneInput{OK: true})
	if err != nil || again.Revision != revision {
		t.Fatalf("exact duplicate completion mutated state: rev=%d -> %d err=%v", revision, again.Revision, err)
	}
}

func TestAttemptTokenCannotBeReusedByAnotherSession(t *testing.T) {
	e, _ := newTestEngine(t)

	define(t, e, "w-token-session", PolicyUntilDone)
	admit(t, e, "w-token-session", "turn-exact", "session-1")
	applied, _, err := e.AdmitTurn("w-token-session", AdmitTurnInput{SessionID: "session-2", TurnToken: "turn-exact", Delegated: true})
	if applied || !errors.Is(err, ErrStaleInput) {
		t.Fatalf("token reused by another Session: applied=%v err=%v", applied, err)
	}
}

func TestLateExactTerminalSupersedesLostEventAndBrainCanContinue(t *testing.T) {
	e, _ := newTestEngine(t)

	define(t, e, "w-late-terminal", PolicyUntilDone)
	admitted := admit(t, e, "w-late-terminal", "turn-old", "session-1")
	identity := attemptID("session-1", "turn-old", admitted.Attempt.Generation)
	setNow(e, admitted.Attempt.LeaseDeadline.Add(LostGrace+time.Minute))
	if err := e.Sweep(); err != nil {
		t.Fatal(err)
	}
	lost, _ := e.State("w-late-terminal")
	if lost.Attempt != nil || lost.Review == nil || lost.Review.Reason != "turn_lost" {
		t.Fatalf("provisional lease result=%+v", lost)
	}
	eventID, lostRevision := lost.Review.EventID, lost.Revision

	stronger, err := e.ReportTurnDone("w-late-terminal", identity, DoneInput{
		OK: true, Summary: "provider later confirmed the exact turn completed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if stronger.Revision != lostRevision+1 || stronger.Review == nil ||
		stronger.Review.EventID == eventID || stronger.Review.Reason != "turn_done" {
		t.Fatalf("stronger evidence did not replace provisional Event: %+v", stronger)
	}
	eventID = stronger.Review.EventID
	if cards := e.Cards(); len(cards) != 1 || !cards[0].Actionable || cards[0].Reason != "turn_done" {
		t.Fatalf("stronger evidence cards=%+v", cards)
	}

	claimed, err := e.ClaimReview("w-late-terminal", "brain-host", "brain-handler", "brain-turn")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.MarkReviewDelivered("w-late-terminal", "brain-turn"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.PrepareAdmission("w-late-terminal", PrepareAdmissionInput{
		SessionID: "session-2", TurnToken: "turn-next", Receipt: "scoped follow-up",
		PayloadSHA256: "digest-next", ProcessIdentity: "process-2", PaneGeneration: "pane-2",
		Mode: AdmissionFresh, Purpose: AdmissionPurposeReview,
		PurposeID: claimed.Review.Handler.HandlerID, AttemptedAt: time.Now().UTC(), SignalProtocol: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AcceptAdmissionBySignal("w-late-terminal", "turn-next", "session-2"); err != nil {
		t.Fatal(err)
	}
	continued, err := e.State("w-late-terminal")
	if err != nil {
		t.Fatal(err)
	}
	if continued.Review != nil || continued.Attempt == nil || continued.Attempt.TurnToken != "turn-next" {
		t.Fatalf("Brain could not disposition stable Event from stronger evidence: %+v", continued)
	}
}

// A lease the Worker declares is the latest report's, shorter or longer: one
// large lease must not hide a dead Worker for days (F49).
func TestHeartbeatLeaseIsTheLatestDeclaredShorterOrLonger(t *testing.T) {
	e, _ := newTestEngine(t)
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	setNow(e, now)
	define(t, e, "w-lease", PolicyUntilDone)
	st := admit(t, e, "w-lease", "turn-lease", "session-lease")
	id := attemptID("session-lease", "turn-lease", st.Attempt.Generation)

	deadline := func() time.Time {
		t.Helper()
		cur, err := e.State("w-lease")
		if err != nil {
			t.Fatal(err)
		}
		return cur.Attempt.LeaseDeadline
	}

	if _, err := e.Heartbeat("w-lease", id, 86400); err != nil {
		t.Fatal(err)
	}
	if got, want := deadline(), now.Add(24*time.Hour); !got.Equal(want) {
		t.Fatalf("long lease deadline = %s, want %s", got, want)
	}

	// Shorter takes effect, even though it ends before the earlier deadline.
	setNow(e, now.Add(time.Minute))
	if _, err := e.Heartbeat("w-lease", id, 3600); err != nil {
		t.Fatal(err)
	}
	if got, want := deadline(), now.Add(time.Minute+time.Hour); !got.Equal(want) {
		t.Fatalf("shortened deadline = %s, want %s", got, want)
	}

	// Longer extends again.
	setNow(e, now.Add(2*time.Minute))
	if _, err := e.Heartbeat("w-lease", id, 7200); err != nil {
		t.Fatal(err)
	}
	if got, want := deadline(), now.Add(2*time.Minute+2*time.Hour); !got.Equal(want) {
		t.Fatalf("extended deadline = %s, want %s", got, want)
	}

	// A heartbeat that declares no lease leaves the deadline alone.
	before := deadline()
	if _, err := e.Heartbeat("w-lease", id, 0); err != nil {
		t.Fatal(err)
	}
	if got := deadline(); !got.Equal(before) {
		t.Fatalf("zero lease moved the deadline: %s -> %s", before, got)
	}
}

// A lease past the cap is cut to it, as ValidateProgress does at the owner.
func TestHeartbeatLeaseIsCappedAtTwentyFourHours(t *testing.T) {
	e, _ := newTestEngine(t)
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	setNow(e, now)
	define(t, e, "w-cap", PolicyUntilDone)
	st := admit(t, e, "w-cap", "turn-cap", "session-cap")
	if _, err := e.Heartbeat("w-cap", attemptID("session-cap", "turn-cap", st.Attempt.Generation), 999999); err != nil {
		t.Fatal(err)
	}
	cur, _ := e.State("w-cap")
	if want := now.Add(24 * time.Hour); !cur.Attempt.LeaseDeadline.Equal(want) {
		t.Fatalf("capped deadline = %s, want %s", cur.Attempt.LeaseDeadline, want)
	}
}
