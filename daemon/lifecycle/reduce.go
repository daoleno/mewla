package lifecycle

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

// Reduce applies one event to a state and returns the next state. It is pure:
// no clock, no IO, no randomness. Callers assign Seq/At and mint IDs before
// invocation so replay is byte-deterministic.
//
// Unknown or stale events reduce to the identical state (idempotent reject),
// except that they still bump Revision: the log records that the fact was
// considered, and Revision remains "count of applied events".
func Reduce(prev *State, ev Event) *State {
	s := prev.Clone()
	if s == nil {
		s = &State{}
	}
	if s.SeenSources == nil {
		s.SeenSources = map[string]bool{}
	}
	if ev.SourceID != "" {
		if s.SeenSources[ev.SourceID] {
			return s // I4: duplicate source applies once (first wins)
		}
		s.SeenSources[ev.SourceID] = true
	}
	s.UpdatedAt = ev.At

	switch ev.Kind {
	case KWorkDefined:
		p := payload[DefinedPayload](ev)
		s.ID = ev.WorkID
		s.Status = StatusQueued
		s.Title = p.Title
		s.Objective = p.Objective
		s.Policy = p.Policy
		if s.Policy == "" {
			s.Policy = PolicyBounded
		}
		s.DoneCriteriaRef = p.DoneCriteriaRef
		s.SourceThreadID = p.SourceThreadID
		s.CreatedAt = ev.At

	case KWorkAmended:
		if terminal(s) {
			return noop(s, ev)
		}
		p := payload[AmendedPayload](ev)
		if p.Policy != nil {
			s.Policy = *p.Policy
		}
		if p.Title != nil {
			s.Title = *p.Title
		}
		if p.Objective != nil {
			s.Objective = *p.Objective
		}
		if p.DoneCriteriaRef != nil {
			s.DoneCriteriaRef = *p.DoneCriteriaRef
		}
		if p.NextAction != nil {
			s.NextAction = *p.NextAction
		}
		if p.Status != nil && p.Status.Terminal() {
			releaseAttempt(s, ev.At)
			s.Status = *p.Status
			at := ev.At
			s.TerminalAt = &at
			s.Review, s.Wake = nil, nil
		}

	case KWorkCancelled:
		if terminal(s) {
			return noop(s, ev)
		}
		releaseAttempt(s, ev.At)
		s.Status = StatusCancelled
		now := ev.At
		s.TerminalAt = &now
		s.ClosedBy = payload[CancelledPayload](ev).Actor
		s.Review = nil
		s.Wake = nil

	case KWorkCompleted:
		if terminal(s) {
			return noop(s, ev)
		}
		releaseAttempt(s, ev.At)
		s.Status = StatusDone
		now := ev.At
		s.TerminalAt = &now
		s.ClosedBy = payload[CancelledPayload](ev).Actor
		s.Review = nil
		s.Wake = nil

	case KWorkReopened:
		// Only a runtime settlement is reopenable by Brain; an explicit Brain
		// or user close stays final. The person's follow-up to its Worker
		// reopens any close.
		if !terminal(s) || (s.ClosedBy != ActorRuntime && payload[CancelledPayload](ev).Actor != ActorPerson) {
			return noop(s, ev)
		}
		s.Status = StatusQueued
		s.TerminalAt = nil
		s.ClosedBy = ""

	case KAdmissionPrepared:
		p := payload[AdmissionPreparedPayload](ev)
		active := s.ActiveAdmission()
		if terminal(s) || ev.TurnToken == "" || s.AdmissionByToken(ev.TurnToken) != nil ||
			(active != nil && (active.Status != AdmissionAmbiguous || p.ClaimToken != "")) {
			return noop(s, ev)
		}
		if p.SessionID == "" || p.Receipt == "" || p.PayloadSHA256 == "" ||
			p.ProcessIdentity == "" || p.PaneGeneration == "" || p.AttemptedAt.IsZero() {
			return noop(s, ev)
		}
		if s.Admissions == nil {
			s.Admissions = make(map[TurnToken]*AdmissionState)
		}
		s.Admissions[ev.TurnToken] = &AdmissionState{
			TurnToken: ev.TurnToken, SessionID: p.SessionID, Receipt: p.Receipt,
			ClaimToken: p.ClaimToken, PayloadSHA256: p.PayloadSHA256,
			ProcessIdentity: p.ProcessIdentity, PaneGeneration: p.PaneGeneration,
			Mode: p.Mode, ExistingTurnToken: p.ExistingTurnToken,
			BaselineActivityID: p.BaselineActivityID, SignalProtocol: p.SignalProtocol,
			AttemptedAt:        p.AttemptedAt,
			TranscriptProvider: p.TranscriptProvider, TranscriptFlag: p.TranscriptFlag, TranscriptPath: p.TranscriptPath,
			Purpose: p.Purpose, PurposeID: p.PurposeID,
			Status: AdmissionPrepared, PreparedAt: ev.At, PreparedSeq: ev.Seq,
		}

	case KAdmissionTransportStarted:
		a := s.AdmissionByToken(ev.TurnToken)
		if a == nil || a.Status != AdmissionPrepared || a.TransportStartedAt != nil {
			return noop(s, ev)
		}
		at := ev.At
		a.TransportStartedAt = &at

	case KAdmissionRetired:
		a := s.AdmissionByToken(ev.TurnToken)
		if a == nil || a.Status != AdmissionPrepared || a.ClaimToken != "" || a.Purpose != "" || !a.SignalProtocol {
			return noop(s, ev)
		}
		at := ev.At
		a.Status, a.SettledAt, a.Reason = AdmissionRetired, &at, payload[AdmissionAbortedPayload](ev).Reason

	case KAdmissionAmbiguous:
		a := s.AdmissionByToken(ev.TurnToken)
		if a == nil || a.Status != AdmissionPrepared {
			return noop(s, ev)
		}
		p := payload[AdmissionAmbiguousPayload](ev)
		a.Status = AdmissionAmbiguous
		a.Reason = p.Reason

	case KAdmissionRearmed:
		a := s.AdmissionByToken(ev.TurnToken)
		if a == nil || a.Status != AdmissionAborted {
			return noop(s, ev)
		}
		p := payload[AdmissionPreparedPayload](ev)
		a.Status = AdmissionPrepared
		a.Reason = ""
		a.PreparedAt = ev.At
		a.PreparedSeq = ev.Seq
		a.AttemptedAt = p.AttemptedAt
		a.TransportStartedAt = nil

	case KAdmissionAccepted:
		a := s.AdmissionByToken(ev.TurnToken)
		if a == nil || (a.Status != AdmissionPrepared && a.Status != AdmissionAmbiguous &&
			!(a.Status == AdmissionAccepted && a.ActivityID == "")) {
			return noop(s, ev)
		}
		p := payload[AdmissionAcceptedPayload](ev)
		now := ev.At
		a.Status = AdmissionAccepted
		a.AcceptedSeq = ev.Seq
		if a.SettledAt == nil {
			a.SettledAt = &now
		}
		a.ActivityID, a.AdmissionStream, a.AdmissionID = p.ActivityID, p.AdmissionStream, p.AdmissionID
		a.AdmissionCursor, a.AdmissionAt, a.ResultTurnToken = p.AdmissionCursor, p.AdmissionAt, p.ResultTurnToken

	case KAdmissionAborted:
		a := s.AdmissionByToken(ev.TurnToken)
		if a == nil || (a.Status != AdmissionPrepared && a.Status != AdmissionAmbiguous) {
			return noop(s, ev)
		}
		p := payload[AdmissionAbortedPayload](ev)
		now := ev.At
		a.Status, a.SettledAt, a.Reason = AdmissionAborted, &now, p.Reason

	case KTurnAdmitted:
		if terminal(s) {
			return noop(s, ev)
		}
		p := payload[AdmittedPayload](ev)
		token := ev.TurnToken
		if token == "" || p.SessionID == "" {
			return noop(s, ev)
		}
		if s.Attempt != nil {
			// One active Attempt (I2). Admission is rejected unless it
			// is the exact prepared next Attempt Session taking over a released
			// takes an empty slot, which cannot happen until release clears Attempt.
			return noop(s, ev)
		}
		var revived *RevivedLoss
		if p.Revived != nil {
			// A revived turn keeps the wait Brain set while it was released:
			// the same loss again restores it instead of asking Brain again.
			revived = p.Revived.clone()
			revived.Wake = s.Wake.clone()
		}
		if s.Wake != nil {
			// Admission implies the wait is satisfied by execution resuming.
			s.Wake = nil
		}
		s.Fence++
		s.Attempt = &Attempt{
			SessionID:     p.SessionID,
			Delegated:     p.Delegated,
			Generation:    s.Fence,
			TurnToken:     token,
			FollowUpOf:    p.FollowUpOf,
			AdmittedAt:    ev.At,
			LeaseDeadline: ev.At.Add(LeaseGrace),
			LeaseEpoch:    0,
			Revived:       revived,
		}
		s.Status = StatusRunning

	case KTurnHeartbeat:
		if !eventMatchesAttempt(s, ev) {
			return noop(s, ev)
		}
		p := payload[HeartbeatPayload](ev)
		if p.LeaseSeconds > 0 {
			deadline := ev.At.Add(time.Duration(p.LeaseSeconds) * time.Second)
			// A declared lease is the Worker's latest word; any other
			// heartbeat only extends.
			if p.Declared || deadline.After(s.Attempt.LeaseDeadline) {
				s.Attempt.LeaseDeadline = deadline
			}
		}

	case KTurnProgress:
		if !eventMatchesAttempt(s, ev) {
			return noop(s, ev)
		}
		s.Attempt.LeaseDeadline = ev.At.Add(LeaseGrace)

	case KTurnDone:
		upgrade := !eventMatchesAttempt(s, ev)
		if upgrade && !recoverableTerminal(s, ev.TurnToken, ev.Fence) {
			return noop(s, ev)
		}
		p := payload[DonePayload](ev)
		// Terminal evidence supersedes the prior decision and its handler.
		s.Review, s.Wake = nil, nil
		s.LastSummary = p.Summary
		releaseAttempt(s, ev.At)
		applyCompletionRule(s, ev, p)

	case KTurnRelinquished:
		if !eventMatchesAttempt(s, ev) {
			return noop(s, ev)
		}
		p := payload[RelinquishedPayload](ev)
		s.LastSummary = p.Reason
		releaseAttempt(s, ev.At)
		s.Status = StatusQueued

	case KTurnLost:
		if !eventMatchesAttempt(s, ev) {
			return noop(s, ev)
		}
		p := payload[LostPayload](ev)
		if p.Repeat && s.Review == nil && s.Attempt.Revived != nil {
			// Brain was handed this turn's loss before it revived: the same
			// loss again is not news. The Work goes back to where Brain left
			// it, its wait (with its end) included.
			wake := s.Attempt.Revived.Wake.clone()
			s.LastSummary = p.Reason
			releaseAttempt(s, ev.At)
			s.Status = StatusBlocked
			if wake != nil {
				s.Wake, s.Status = wake, StatusWaiting
			}
			break
		}
		s.Review = nil
		s.LastSummary = p.Reason
		releaseAttempt(s, ev.At)
		s.Status = StatusBlocked
		openReview(s, ev, "turn_lost", string(ev.TurnToken))

	case KLeaseExpired:
		if !eventMatchesAttempt(s, ev) {
			return noop(s, ev)
		}
		s.Attempt.LeaseEpoch++
		// A check-in deadline is supervision evidence, not a Brain decision.

	case KWakeSet:
		if terminal(s) {
			return noop(s, ev)
		}
		if s.Attempt != nil {
			return noop(s, ev) // waits apply only without an active Attempt
		}
		p := payload[WakePayload](ev)
		since := ev.At
		if s.Wake != nil && s.Wake.Kind == p.WakeKind && s.Wake.Ref == p.Ref {
			since = s.Wake.Since // the same wait set again moves only its end
		}
		s.Wake = &WakeState{Kind: p.WakeKind, Ref: p.Ref, Since: since, NextAttemptAt: p.NextAttemptAt, Until: p.Until}
		s.Status = StatusWaiting

	case KWakeCleared:
		if s.Wake == nil {
			return noop(s, ev)
		}
		p := payload[WakeClearedPayload](ev)
		if s.Wake.Kind != p.WakeKind || s.Wake.Ref != p.Ref {
			return noop(s, ev)
		}
		s.Wake = nil
		if s.Status == StatusWaiting {
			s.Status = StatusQueued
		}

	case KReviewOpened:
		p := payload[ReviewOpenedPayload](ev)
		if p.EventID == "" {
			return noop(s, ev)
		}
		if terminal(s) || (s.Review != nil && (s.Review.Handler == nil || s.Review.Handler.EndedAt == nil ||
			(s.Review.Reason == p.Reason && s.Review.Ref == p.Ref))) {
			return noop(s, ev)
		}
		// Opening the exact review consumes any parked Wake in the same
		// canonical Event and revision.
		s.Wake = nil
		if s.Status == StatusWaiting {
			s.Status = StatusQueued
		}
		s.Review = &ReviewState{EventID: p.EventID, Reason: p.Reason, Ref: p.Ref, OpenedAt: ev.At}

	case KReviewClaimed:
		if s.Review == nil {
			return noop(s, ev)
		}
		p := payload[ReviewClaimedPayload](ev)
		if p.EventID != s.Review.EventID || s.Review.Handler != nil {
			return noop(s, ev)
		}
		s.Review.Handler = &ReviewHandler{
			HostSessionID:  p.HostSessionID,
			HandlerID:      p.HandlerID,
			HandlerToken:   p.HandlerToken,
			ClaimedAt:      ev.At,
			ClaimExpiresAt: p.ExpiresAt,
		}

	case KReviewDelivered:
		if s.Review == nil || s.Review.Handler == nil {
			return noop(s, ev)
		}
		p := payload[ReviewDeliveredPayload](ev)
		if p.EventID != s.Review.EventID || p.HandlerToken != s.Review.Handler.HandlerToken {
			return noop(s, ev)
		}
		now := ev.At
		s.Review.Handler.DeliveredAt = &now
		s.Review.DeliveryFailure = nil

	case KReviewDeliveryFailed:
		p := payload[ReviewDeliveryFailedPayload](ev)
		if s.Review == nil || s.Review.Handler == nil || p.EventID != s.Review.EventID ||
			p.HandlerToken != s.Review.Handler.HandlerToken || s.Review.Handler.DeliveredAt != nil {
			return noop(s, ev)
		}
		failure := p.Failure
		s.Review.DeliveryFailure = &failure
		s.Review.Handler = nil

	case KReviewReleased:
		if s.Review == nil || s.Review.Handler == nil {
			return noop(s, ev)
		}
		p := payload[ReviewReleasedPayload](ev)
		if p.EventID != s.Review.EventID || p.HandlerToken != s.Review.Handler.HandlerToken {
			return noop(s, ev)
		}
		if s.Review.Handler.DeliveredAt != nil {
			at := ev.At
			s.Review.Handler.EndedAt = &at
		} else {
			s.Review.Handler = nil
		}

	case KReviewDeliveryResolved:
		if s.Review == nil || s.Review.Handler == nil {
			return noop(s, ev)
		}
		p := payload[ReviewDeliveryResolvedPayload](ev)
		if p.EventID != s.Review.EventID || p.HandlerToken != s.Review.Handler.HandlerToken ||
			(s.Review.Handler.DeliveredAt != nil && s.Review.Handler.EndedAt == nil) {
			return noop(s, ev)
		}
		if p.Action == ReviewDeliveryDiscard {
			s.Review = nil
		} else {
			s.Review.Handler = nil
		}

	case KReviewResolved:
		if terminal(s) || s.Review == nil {
			return noop(s, ev)
		}
		p := payload[ReviewResolvedPayload](ev)
		if p.EventID != s.Review.EventID {
			return noop(s, ev)
		}
		s.Review = nil
		switch p.Disposition {
		case DispositionComplete:
			releaseAttempt(s, ev.At)
			s.Status = StatusDone
			now := ev.At
			s.TerminalAt = &now
			s.Wake = nil
		case DispositionCancel:
			releaseAttempt(s, ev.At)
			s.Status = StatusCancelled
			now := ev.At
			s.TerminalAt = &now
			s.Wake = nil
		case DispositionWait:
			if s.Attempt == nil {
				s.Wake = &WakeState{
					Kind: p.WakeKind, Ref: p.WakeRef,
					Since: ev.At, NextAttemptAt: p.NextAttemptAt, Until: p.WakeUntil,
				}
				s.Status = StatusWaiting
			}
		case DispositionContinue:
			if s.Attempt == nil && s.Status != StatusWaiting {
				s.Status = StatusQueued
			}
		}

	default:
		// Unknown kinds are audit-only.
	}

	s.Revision++
	return s
}

// ---- reduction helpers ----

func payload[T any](ev Event) T {
	p, _ := ev.Payload.(T)
	return p
}

func noop(s *State, ev Event) *State {
	s.Revision++
	return s
}

func terminal(s *State) bool {
	return s.Status.Terminal()
}

func eventMatchesAttempt(s *State, ev Event) bool {
	if s.Attempt == nil || ev.TurnToken == "" {
		return false
	}
	return s.Attempt.TurnToken == ev.TurnToken && s.Attempt.Generation == ev.Fence
}

func currentAttempt(s *State, identity AttemptIdentity) bool {
	if s.Attempt == nil || identity.SessionID == "" || identity.TurnToken == "" || identity.Fence == 0 {
		return false
	}
	return s.Attempt.SessionID == identity.SessionID &&
		s.Attempt.TurnToken == identity.TurnToken && s.Attempt.Generation == identity.Fence
}

func releaseAttempt(s *State, at time.Time) {
	if s.Attempt == nil {
		return
	}
	s.Fence++ // I3: fence strictly increases on every Attempt transition
	s.Attempt = nil
}

func recoverableTerminal(s *State, token TurnToken, fence uint64) bool {
	if s == nil || s.Attempt != nil || terminal(s) || fence == 0 || s.Fence != fence+1 {
		return false
	}
	// A loss releases (and increments) the fence; any newer execution invalidates
	// this authority. Review resolution does not erase the producer's loss fact.
	return s.SeenSources["lost:"+string(token)] ||
		(s.Review != nil && s.Review.Ref == string(token) &&
			(s.Review.Reason == "turn_lost" || s.Review.Reason == "lease_expired"))
}

func openReview(s *State, ev Event, reason, ref string) {
	if s.Review != nil {
		return
	}
	eventID := stableID("actionable-event", string(s.ID), ev.SourceID, reason, ref)
	s.Review = &ReviewState{
		EventID:  eventID,
		Reason:   reason,
		Ref:      ref,
		OpenedAt: ev.At,
	}
}

func applyCompletionRule(s *State, ev Event, p DonePayload) {
	switch {
	case !p.OK:
		s.Status = StatusBlocked
		openReview(s, ev, "turn_failed", string(ev.TurnToken))
	default:
		// An unaffirmed result awaits Brain judgment. until_done changes only
		// whether this result can implicitly complete the Work; it never queues
		// execution, invents a task, or creates a Session.
		s.Status = StatusQueued
		openReview(s, ev, "turn_done", string(ev.TurnToken))
	}
}

func stableID(parts ...string) string {
	h := sha256.Sum256([]byte(fmt.Sprint(parts)))
	return hex.EncodeToString(h[:8])
}
