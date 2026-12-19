package lifecycle

import (
	"errors"
	"testing"
	"time"
)

// A Worker send that never crossed its transport marker is released exactly
// once; a marked send, a Host delivery and a changed preparation are not, and
// a released send can no longer be marked (so never sent).
func TestReleaseUnsentPreparedAdmission(t *testing.T) {
	for _, mode := range []string{"plain", "review-tagged", "marked", "host-claim", "stale"} {
		t.Run(mode, func(t *testing.T) {
			e, _ := newTestEngine(t)
			now := time.Now().UTC()
			e.SetNow(func() time.Time { return now })
			define(t, e, "work", PolicyBounded)
			in := PrepareAdmissionInput{SessionID: "worker", TurnToken: "answer", Receipt: "answer", PayloadSHA256: "digest",
				ProcessIdentity: "process", PaneGeneration: "pane", Mode: AdmissionFresh, SignalProtocol: true, AttemptedAt: now}
			if mode == "review-tagged" || mode == "host-claim" {
				if _, err := e.OpenReviewEvent("work", "session.needs_input", "asked", "event"); err != nil {
					t.Fatal(err)
				}
				if _, err := e.ClaimReview("work", "host", "handling", "host-turn"); err != nil {
					t.Fatal(err)
				}
				in.Purpose, in.PurposeID = AdmissionPurposeReview, "handling"
				if mode == "host-claim" {
					in.SessionID, in.TurnToken, in.Receipt, in.ClaimToken, in.SignalProtocol = "host", "host-turn", "host-turn", "handling", false
				}
			}
			if _, _, err := e.PrepareAdmission("work", in); err != nil {
				t.Fatal(err)
			}
			if mode == "marked" {
				if _, err := e.MarkAdmissionTransportStarted("work", in.TurnToken); err != nil {
					t.Fatal(err)
				}
			}
			st, _ := e.State("work")
			prior := *st.AdmissionByToken(in.TurnToken)
			if mode == "stale" {
				prior.PreparedSeq++
			}
			_, err := e.ReleaseUnsentPreparedAdmission("work", prior, "daemon_stopped_before_send")
			st, _ = e.State("work")
			a := st.AdmissionByToken(in.TurnToken)
			switch mode {
			case "plain", "review-tagged":
				if err != nil || a.Status != AdmissionAborted || st.ActiveAdmission() != nil {
					t.Fatalf("not released: %v %+v", err, a)
				}
				if _, err := e.MarkAdmissionTransportStarted("work", in.TurnToken); !errors.Is(err, ErrStaleInput) {
					t.Fatalf("a released send could still be marked: %v", err)
				}
				if _, err := e.ReleaseUnsentPreparedAdmission("work", prior, "daemon_stopped_before_send"); err != nil {
					t.Fatalf("repeat release: %v", err)
				}
			default:
				if !errors.Is(err, ErrStaleInput) || a.Status != AdmissionPrepared {
					t.Fatalf("unsafe release for %s: %v %+v", mode, err, a)
				}
			}
		})
	}
}

// A review-tagged Worker send to a Session proven gone is retired like any
// other Worker send, so the Work takes a new Worker.
func TestRetireAbsentReviewTaggedWorkerSend(t *testing.T) {
	e, _ := newTestEngine(t)
	now := time.Now().UTC()
	e.SetNow(func() time.Time { return now })
	define(t, e, "work", PolicyBounded)
	if _, err := e.OpenReviewEvent("work", "session.needs_input", "asked", "event"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ClaimReview("work", "host", "handling", "host-turn"); err != nil {
		t.Fatal(err)
	}
	in := PrepareAdmissionInput{SessionID: "worker", TurnToken: "answer", Receipt: "answer", PayloadSHA256: "digest",
		ProcessIdentity: "process", PaneGeneration: "pane", Mode: AdmissionFresh, SignalProtocol: true, AttemptedAt: now,
		Purpose: AdmissionPurposeReview, PurposeID: "handling"}
	if _, _, err := e.PrepareAdmission("work", in); err != nil {
		t.Fatal(err)
	}
	st, _ := e.State("work")
	if _, err := e.RetireAbsentPreparedAdmission("work", *st.AdmissionByToken("answer")); err != nil {
		t.Fatal(err)
	}
	st, _ = e.State("work")
	if st.AdmissionByToken("answer").Status != AdmissionRetired || st.ActiveAdmission() != nil {
		t.Fatalf("still blocking: %+v", st.AdmissionByToken("answer"))
	}
	next := in
	next.SessionID, next.TurnToken, next.Receipt = "fresh", "next", "next"
	if _, _, err := e.PrepareAdmission("work", next); err != nil {
		t.Fatalf("the next Worker was refused: %v", err)
	}
}
