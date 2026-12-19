package brain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
)

// askedWork is the Work of the 12-19 incident at the moment the owner answered:
// its Worker's turn is live and asked a question, and Brain's handling of that
// question was delivered and released. A prompt to the Worker then carries the
// review as its purpose.
func askedWork(t *testing.T, s *Store) string {
	t.Helper()
	w, err := s.CreateWork(Work{Title: "asked", Objective: "answer reaches the Worker"})
	if err != nil {
		t.Fatal(err)
	}
	id := lifecycle.WorkID(w.ID)
	engine := s.FSM()
	if _, _, err := engine.AdmitTurn(id, lifecycle.AdmitTurnInput{SessionID: "worker", TurnToken: "turn:asked", Delegated: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.OpenReviewEvent(id, "session.needs_input", "turn:asked", "event-asked"); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ClaimReview(id, "host", "handling:asked", "host:turn:handling"); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.MarkReviewDelivered(id, "host:turn:handling"); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ReleaseReview(id, "host:turn:handling"); err != nil {
		t.Fatal(err)
	}
	return w.ID
}

func answerCandidate(workID, sessionID, turnID string) watcher.InputAdmission {
	candidate := delegatedSubmissionCandidate(workID, sessionID, turnID, "logged in: "+turnID, time.Now().UTC())
	candidate.SignalProtocol = true
	candidate.ExistingTurnID = "turn:asked"
	return candidate
}

// The 12-19 incident: the daemon stopped (a hot reload) after the owner's
// answer was prepared and before its transport marker. Every later prompt to
// the Work, from any Session, was refused "admission … is still prepared", and
// nothing ever released it. The next daemon releases it as unsent, tells Brain
// on the Work, and the answer sent again reaches the Worker.
func TestUnsentAnswerFromStoppedDaemonIsReleasedAndResent(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	workID := askedWork(t, s)
	answer := answerCandidate(workID, "worker", "turn:answer")
	if _, _, err := s.PrepareInputAdmission(answer); err != nil {
		t.Fatal(err)
	}
	st, _ := s.FSM().State(lifecycle.WorkID(workID))
	if a := st.AdmissionByToken("turn:answer"); a == nil || a.Purpose != lifecycle.AdmissionPurposeReview || a.ClaimToken != "" {
		t.Fatalf("the answer is not the review-tagged Worker send of the incident: %+v", a)
	}
	// The incident's refusal, from the same Session and from a new one.
	for _, retry := range []watcher.InputAdmission{answerCandidate(workID, "worker", "turn:retry"), answerCandidate(workID, "fresh", "turn:spawn")} {
		if _, _, err := s.PrepareInputAdmission(retry); !errors.Is(err, lifecycle.ErrAttemptActive) || !strings.Contains(err.Error(), "still prepared") {
			t.Fatalf("expected the incident's refusal, got %v", err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	bootedAt := time.Now().UTC()
	s, err = NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	// A send this daemon prepared is in flight under its Session lock: never
	// released, however the pass runs.
	if n, err := s.ReleaseUnsentPreparedAdmissions(bootedAt.Add(-time.Hour)); err != nil || n != 0 {
		t.Fatalf("released a send prepared by the running daemon: n=%d err=%v", n, err)
	}
	n, err := s.ReleaseUnsentPreparedAdmissions(bootedAt)
	if err != nil || n != 1 {
		t.Fatalf("release: n=%d err=%v", n, err)
	}
	st, _ = s.FSM().State(lifecycle.WorkID(workID))
	if a := st.AdmissionByToken("turn:answer"); a.Status != lifecycle.AdmissionAborted || a.Reason != "daemon_stopped_before_send" {
		t.Fatalf("answer still blocks the Work: %+v", a)
	}
	if st.ActiveAdmission() != nil {
		t.Fatalf("an admission is still active: %+v", st.ActiveAdmission())
	}
	// A sender of the stopped daemon that somehow resumes cannot send it now.
	if err := s.MarkInputAdmissionTransportStarted("worker", "turn:answer"); err == nil {
		t.Fatal("a released send could still cross its transport marker")
	}
	events, err := s.ListWorkEvents(workID)
	if err != nil {
		t.Fatal(err)
	}
	reported := 0
	for _, event := range events {
		if event.Kind == workerSendUnsentKind {
			reported++
			// The asked turn still owns the Work, so the report is history
			// on the Work rather than a wake (appendWorkEvent's rule).
			if !strings.Contains(event.Summary, "send it again") || !strings.Contains(event.Summary, "turn:answer") {
				t.Fatalf("report does not ask Brain to resend: %+v", event)
			}
		}
	}
	if reported != 1 {
		t.Fatalf("unsent answer reported %d times", reported)
	}
	if n, err := s.ReleaseUnsentPreparedAdmissions(bootedAt); err != nil || n != 0 {
		t.Fatalf("second pass: n=%d err=%v", n, err)
	}

	resend := answerCandidate(workID, "worker", "turn:resend")
	if _, created, err := s.PrepareInputAdmission(resend); err != nil || !created {
		t.Fatalf("the answer sent again was refused: created=%v err=%v", created, err)
	}
	if err := s.MarkInputAdmissionTransportStarted("worker", "turn:resend"); err != nil {
		t.Fatalf("the answer sent again cannot reach the Worker: %v", err)
	}
}

// The reconcile pass releases it on its own: no later prompt is needed.
func TestReconcilePassReleasesUnsentPreparationOfEndedDaemon(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workID := askedWork(t, s)
	if _, _, err := s.PrepareInputAdmission(answerCandidate(workID, "worker", "turn:answer")); err != nil {
		t.Fatal(err)
	}
	service := newTestService(t, s, nil, nil)
	service.ReconcileDelegatedSessions(nil)
	st, _ := s.FSM().State(lifecycle.WorkID(workID))
	if st.AdmissionByToken("turn:answer").Status != lifecycle.AdmissionPrepared {
		t.Fatal("released a send prepared by this daemon")
	}
	service.startedAt = time.Now().UTC().Add(time.Second)
	service.ReconcileDelegatedSessions(nil)
	st, _ = s.FSM().State(lifecycle.WorkID(workID))
	if st.AdmissionByToken("turn:answer").Status != lifecycle.AdmissionAborted {
		t.Fatal("the reconcile pass left the unsent answer blocking the Work")
	}
}

// worker close -force frees the Work: a review-tagged prompt to the closed
// Session, sent or not, no longer refuses the next Worker's.
func TestClosingWorkerFreesReviewTaggedPreparation(t *testing.T) {
	for _, marked := range []bool{false, true} {
		s, err := NewStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		workID := askedWork(t, s)
		if _, _, err := s.PrepareInputAdmission(answerCandidate(workID, "worker", "turn:answer")); err != nil {
			t.Fatal(err)
		}
		if marked {
			if err := s.MarkInputAdmissionTransportStarted("worker", "turn:answer"); err != nil {
				t.Fatal(err)
			}
		}
		// What handleWorkerClose runs once the Session is closed.
		if n, err := s.ReconcileAbsentPreparedAdmissions("", func(id string) (bool, error) { return id == "worker", nil }); err != nil || n != 1 {
			t.Fatalf("marked=%v: close released n=%d err=%v", marked, n, err)
		}
		if _, err := s.ReleaseSessionAttempt("worker", "session_closed"); err != nil {
			t.Fatal(err)
		}
		st, _ := s.FSM().State(lifecycle.WorkID(workID))
		if st.ActiveAdmission() != nil {
			t.Fatalf("marked=%v: close left %+v active", marked, st.ActiveAdmission())
		}
		if _, created, err := s.PrepareInputAdmission(answerCandidate(workID, "fresh", "turn:next")); err != nil || !created {
			t.Fatalf("marked=%v: the next Worker was refused: %v", marked, err)
		}
		_ = s.Close()
	}
}

// The same-Session repair a new prompt runs covers a review-tagged
// preparation; a Host delivery (claim held) keeps its own rules.
func TestUnmarkedRepairCoversReviewTaggedWorkerSend(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	workID := askedWork(t, s)
	answer := answerCandidate(workID, "worker", "turn:answer")
	prepared, _, err := s.PrepareInputAdmission(answer)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AbortUnmarkedInputAdmission(prepared); err != nil {
		t.Fatalf("repair refused a review-tagged Worker send: %v", err)
	}
	st, _ := s.FSM().State(lifecycle.WorkID(workID))
	if st.AdmissionByToken("turn:answer").Status != lifecycle.AdmissionAborted {
		t.Fatal("repair left the preparation")
	}
}

// A Session whose host cannot be read (a remote computer offline) does not
// keep the absence pass from freeing another Work.
func TestAbsencePassGoesOnPastAnUnreadableSession(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	offline := askedWork(t, s)
	closed := askedWork(t, s)
	if _, _, err := s.PrepareInputAdmission(answerCandidate(offline, "offline", "turn:offline")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.PrepareInputAdmission(answerCandidate(closed, "closed", "turn:closed")); err != nil {
		t.Fatal(err)
	}
	probeErr := errors.New("computer is not connected")
	n, err := s.ReconcileAbsentPreparedAdmissions("", func(id string) (bool, error) {
		if id == "offline" {
			return false, probeErr
		}
		return id == "closed", nil
	})
	if n != 1 || !errors.Is(err, probeErr) {
		t.Fatalf("n=%d err=%v", n, err)
	}
	st, _ := s.FSM().State(lifecycle.WorkID(closed))
	if st.ActiveAdmission() != nil {
		t.Fatal("an unreadable Session kept another Work blocked")
	}
	st, _ = s.FSM().State(lifecycle.WorkID(offline))
	if st.AdmissionByToken("turn:offline").Status != lifecycle.AdmissionPrepared {
		t.Fatal("an unreadable Session's admission was released without proof")
	}
}
