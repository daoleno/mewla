package brain

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
)

// This file is the adapter between the canonical lifecycle engine (the only
// writer of delegated-Work lifecycle state) and Brain's derived read models.
// See docs/work-lifecycle.md: Work is the aggregate root; every
// lifecycle transition is an engine command; presentation rows are a
// derived projection refreshed after each commit.

func workStatusFromLifecycle(status lifecycle.Status) WorkStatus {
	switch status {
	case lifecycle.StatusRunning:
		return WorkRunning
	case lifecycle.StatusWaiting:
		return WorkWaiting
	case lifecycle.StatusBlocked:
		return WorkNeedsInput
	case lifecycle.StatusDone:
		return WorkDone
	case lifecycle.StatusCancelled:
		return WorkCancelled
	default:
		return WorkOpen
	}
}

func lifecyclePolicyFromWork(policy CompletionPolicy) lifecycle.Policy {
	if policy == CompletionUntilDone {
		return lifecycle.PolicyUntilDone
	}
	return lifecycle.PolicyBounded
}

// fsmDefine seeds the canonical aggregate for a newly created Work row.
func (s *Store) fsmDefine(item Work) error {
	if s.fsm == nil {
		return fmt.Errorf("brain store is not configured")
	}
	_, err := s.fsm.DefineWork(lifecycle.WorkID(item.ID), lifecycle.DefineWorkInput{
		Title:           item.Title,
		Objective:       item.Objective,
		Policy:          lifecyclePolicyFromWork(item.CompletionPolicy),
		DoneCriteriaRef: item.DoneCriteriaRef,
		SourceThreadID:  item.SourceThreadID,
	})
	return err
}

// fsmState returns the canonical reduced state for a Work.
func (s *Store) fsmState(workID string) (*lifecycle.State, error) {
	if s.fsm == nil {
		return nil, fmt.Errorf("brain store is not configured")
	}
	return s.fsm.State(lifecycle.WorkID(strings.TrimSpace(workID)))
}

// fsmWorkByAttemptSession locates the Work whose live owner turn runs on the
// given delegated session.
func (s *Store) fsmWorkByAttemptSession(sessionID string) (*lifecycle.State, bool) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || s.fsm == nil {
		return nil, false
	}
	return s.fsm.Find(func(st *lifecycle.State) bool {
		return st.Attempt != nil && st.Attempt.SessionID == sessionID
	})
}

// ReleaseSessionAttempt records an explicitly closed delegated Session as lost
// in the canonical Work aggregate. Session teardown is transport cleanup; this
// command is the lifecycle boundary that releases the owner fence.
func (s *Store) ReleaseSessionAttempt(sessionID, reason string) (bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false, fmt.Errorf("session id is required")
	}
	st, found := s.fsmWorkByAttemptSession(sessionID)
	if !found || st.Attempt == nil {
		return false, nil
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "session_closed"
	}
	identity := lifecycle.AttemptIdentity{SessionID: st.Attempt.SessionID, TurnToken: st.Attempt.TurnToken, Fence: st.Attempt.Generation}
	if _, err := s.fsm.ReportTurnLost(st.ID, identity, reason); err != nil {
		if current, ok := s.fsmWorkByAttemptSession(sessionID); !ok || current.Attempt == nil {
			return false, nil
		}
		return false, err
	}
	if err := s.SyncWorkProjection(string(st.ID)); err != nil {
		return false, err
	}
	return true, nil
}

// fsmSyncWorkLocked refreshes the derived BrainWork row from canonical engine
// state. Caller holds s.mu. Lifecycle fields are never written anywhere else:
// every mutation path reaches this projector through an engine command first.
// It issues one of its own, the review of a question Brain is still owed
// (fsmRaiseOwedAsk).
func (s *Store) fsmSyncWorkLocked(database *presentationDatabase, workID string, now time.Time) error {
	st, err := s.fsmState(workID)
	if err != nil {
		return err
	}
	if st == nil {
		return nil
	}
	if err := database.whole(workID); err != nil {
		return err
	}
	if raised, err := s.fsmRaiseOwedAsk(database, st); err != nil {
		logger.Warn("a Worker's question is not raised", applog.Work(workID), applog.Err(err))
	} else {
		st = raised
	}
	index := database.workIndexOf(workID)
	if index < 0 {
		database.BrainWork = append(database.BrainWork, Work{
			ID: workID, Revision: st.Revision, Title: st.Title, Objective: st.Objective,
			Status: WorkOpen, SourceThreadID: st.SourceThreadID,
			CompletionPolicy: CompletionPolicy(st.Policy), DoneCriteriaRef: st.DoneCriteriaRef,
			NextAction: st.NextAction, CreatedAt: st.CreatedAt, UpdatedAt: st.UpdatedAt,
		})
		index = len(database.BrainWork) - 1
		database.noteWorkAppended()
	}
	// Its own copy of what the row points to: the projection below writes
	// through Review and its Lease, which the committed image shares.
	item := cloneWork(database.BrainWork[index])
	item.CompletionPolicy, item.DoneCriteriaRef = CompletionPolicy(st.Policy), st.DoneCriteriaRef

	// Until the engine has admitted at least one turn for this aggregate, it
	// holds no execution opinion: declared row fields (owner, status) remain
	// exactly as created. From the first canonical admission onward, every
	// lifecycle field below is a pure projection of engine state. Review and
	// next Attempt projections always run: Events are canonical regardless of
	// execution history.
	// A row still holding a wake the engine has released (a never-run Work
	// whose wait was answered) is engine-owned too, so the release projects.
	engineOwnsExecution := st.Fence > 0 || st.TerminalAt != nil || st.Wake != nil || st.Review != nil || item.Wake != nil
	before := item
	if engineOwnsExecution {
		item.Revision = st.Revision
		item.Status, item.NextAction, item.WaitFor = fsmProjectLifecycle(st, database, item)
		item.AttemptSessionID, item.AttemptDelegated = fsmProjectAttempt(st)
		if st.TerminalAt != nil {
			item.TerminalRevision = st.Revision
		} else if item.Status != WorkDone && item.Status != WorkCancelled {
			// A nonterminal aggregate never retains a terminal marker: the row
			// is a projection, and stale markers are validation failures.
			item.TerminalRevision = 0
		}
		item.Wake = fsmWakeFromState(st)
	}
	// A keep verdict holds only for the revision the judge saw; while it
	// holds, the Work waits on what the judge named.
	if kept := item.Kept; kept != nil {
		switch {
		case kept.Revision != st.Revision || st.TerminalAt != nil:
			item.Kept = nil
		case st.Attempt == nil && st.Wake == nil && strings.TrimSpace(item.Question) == "":
			item.Status, item.WaitFor = WorkWaiting, kept.Reason
		}
	}
	// updated_at is when the Work last changed, so "what changed since" stays
	// answerable: a sync that projects the same row (every Work on a daemon
	// start) leaves it alone.
	if engineOwnsExecution && fsmProjectionChanged(before, item) {
		item.UpdatedAt = now
	}

	// Review projection: the engine owns event lifecycle and the handler
	// lease; the row keeps its content pointer (EventID) so action
	// rendering finds the fact. An existing content pointer survives: the
	// newest eligible fact refreshes it without changing the event identity.
	if st.Review != nil {
		if strings.TrimSpace(st.Review.EventID) == "" {
			return fmt.Errorf("canonical review %s has no actionable event identity", st.Review.EventID)
		}
		canonicalIndex := database.eventIndexOf(st.Review.EventID)
		if canonicalIndex < 0 {
			projected := canonicalReviewEvent(*database, workID, st)
			database.NextEventSequence++
			projected.Sequence = database.NextEventSequence
			database.BrainWorkEvents = append(database.BrainWorkEvents, projected)
			canonicalIndex = len(database.BrainWorkEvents) - 1
			database.noteEventAppended()
		}
		// Projection may predate the terminal report or survive a torn write.
		// Refresh content without changing event identity, ordering or delivery.
		// A Worker's own ask is refreshed only until Brain claims it: what was
		// claimed is matched by digest when it arrives (event_delivery.go).
		_, asking := reportedAsk(*database, workID, st)
		if st.Review.Reason == "turn_done" || st.Review.Reason == "turn_failed" || asking && st.Review.Handler == nil {
			projected := canonicalReviewEvent(*database, workID, st)
			database.BrainWorkEvents[canonicalIndex].Summary = projected.Summary
			database.BrainWorkEvents[canonicalIndex].PayloadRef = projected.PayloadRef
			database.BrainWorkEvents[canonicalIndex].SourceName = projected.SourceName
		}
		// Lifecycle owns actionability. Development-era provider rows remain
		// audit evidence, but only the canonical review identity can be claimed.
		for _, eventIndex := range database.eventsOfWork(workID) {
			database.BrainWorkEvents[eventIndex].Actionable = eventIndex == canonicalIndex
		}
		if item.Review == nil || item.Review.EventID != st.Review.EventID {
			// A new canonical event is a new action identity. A torn projection
			// may still contain the prior event after the engine has closed it and
			// opened another; carrying that fact pointer forward would bind the
			// new handler/nextAttempt to stale review content. Within one event the
			// pointer may still advance to a newer eligible fact elsewhere.
			item.Review = &WorkReview{
				RequiredAt: st.Review.OpenedAt,
				EventID:    st.Review.EventID,
			}
		}
		item.Review.DeliveryFailure = nil
		if st.Review.DeliveryFailure != nil {
			failure := *st.Review.DeliveryFailure
			item.Review.DeliveryFailure = &failure
		}
		if st.Review.Handler == nil && item.Review.Lease != nil {
			// The canonical handler was released (end/recovery/actor closure);
			// the disposable delivery lease projection goes with it.
			item.Review.Lease = nil
		}
		if st.Review.Handler != nil {
			if item.Review.Lease == nil || item.Review.Lease.HandlingID != st.Review.Handler.HandlerID {
				hostSessionID := strings.TrimSpace(st.Review.Handler.HostSessionID)
				if hostSessionID == "" {
					return fmt.Errorf("canonical review handler %s has no Host Session identity", st.Review.Handler.HandlerID)
				}
				item.Review.Lease = &WorkReviewLease{
					HostSessionID:  hostSessionID,
					HandlingID:     st.Review.Handler.HandlerID,
					ProviderTurnID: string(st.Review.Handler.HandlerToken),
					// The capability freezes the projected revision it was
					// minted against.
					DeliveryWorkRevision:  item.Revision,
					DeliverySequenceFence: database.NextEventSequence,
					ClaimedAt:             st.Review.Handler.ClaimedAt,
					DeliveredAt:           st.Review.Handler.DeliveredAt,
				}
			} else {
				// Same handling: delivery state advances with the engine.
				item.Review.Lease.DeliveredAt = st.Review.Handler.DeliveredAt
			}
			item.Review.Lease.HandlingEndedAt = st.Review.Handler.EndedAt
		}
	} else {
		item.Review = nil
		// Canonical Review absence means no presentation row for this Work is
		// actionable. This also repairs development-era provider evidence that
		// was independently marked actionable before EventID became the sole
		// claim/card/disposition identity.
		for _, eventIndex := range database.eventsOfWork(workID) {
			database.BrainWorkEvents[eventIndex].Actionable = false
		}
	}

	// Accepted recovery input can resolve an older loss review without going
	// through ResolveWorkReview. Project the exact canonical resolution too;
	// otherwise that old running Turn loses its relinquishment evidence when
	// a later recovery closes and its typed wait is released.
	resolutions, err := s.fsm.ReviewResolutions(st.ID)
	if err != nil {
		return err
	}
	for _, event := range resolutions {
		resolution, ok := event.Payload.(lifecycle.ReviewResolvedPayload)
		if !ok {
			continue
		}
		resolvedIndex := database.eventIndexOf(resolution.EventID)
		if resolvedIndex < 0 {
			continue
		}
		row := &database.BrainWorkEvents[resolvedIndex]
		if row.WorkID != workID || row.HandledAt != nil {
			continue
		}
		at := event.At
		row.HandledAt = &at
		row.Disposition = WorkDisposition(resolution.Disposition)
		row.Actionable = false
	}
	database.BrainWork[index] = item
	// An Attempt admitted here releases, in the engine's same commit, any other
	// Work's Attempt on the same Session: project those Works too, or the image
	// would name the Session twice and refuse every write after.
	if session := item.AttemptSessionID; session != "" {
		var released []string
		for _, other := range database.BrainWork {
			if other.ID == workID || other.AttemptSessionID != session {
				continue
			}
			if held, err := s.fsmState(other.ID); err == nil && held != nil && (held.Attempt == nil || held.Attempt.SessionID != session) {
				released = append(released, other.ID)
			}
		}
		for _, otherID := range released {
			if err := s.fsmSyncWorkLocked(database, otherID, now); err != nil {
				return err
			}
		}
	}
	return nil
}

func canonicalReviewEvent(database presentationDatabase, workID string, st *lifecycle.State) WorkEvent {
	projected := WorkEvent{
		ID: st.Review.EventID, WorkID: workID, Kind: st.Review.Reason,
		DedupeKey: "lifecycle:" + st.Review.EventID, PayloadRef: st.Review.Ref,
		Summary: st.Review.Reason, Actionable: true, CreatedAt: st.Review.OpenedAt,
		WorkRevision: st.Revision,
	}
	if st.Review.Reason == "turn_done" || st.Review.Reason == "turn_failed" {
		projected.Summary = firstNonEmpty(st.LastSummary, projected.Summary)
		for _, turn := range database.BrainTurns {
			if turn.WorkID == workID && turn.TurnID == st.Review.Ref && !isHostHandlingTurn(turn) {
				projected.PayloadRef = "session:" + turn.SessionID
				projected.SourceName = turn.SessionID
				break
			}
		}
		return projected
	}
	if turn, found := reportedAsk(database, workID, st); found {
		projected.Summary = firstNonEmpty(turn.Summary, projected.Summary)
		projected.PayloadRef = "session:" + turn.SessionID
		projected.SourceName = turn.SessionID
		return projected
	}
	lossReview := st.Review.Reason == "turn_lost" || st.Review.Reason == "lease_expired"
	ownEvidence := false
	for index := len(database.BrainWorkEvents) - 1; index >= 0; index-- {
		evidence := database.BrainWorkEvents[index]
		if evidence.WorkID != workID || !isSessionLifecycleKind(evidence.Kind) ||
			!strings.Contains(evidence.DedupeKey, ":turn:"+st.Review.Ref+":") {
			continue
		}
		projected.PayloadRef = evidence.PayloadRef
		projected.SourceName = evidence.SourceName
		if lossReview && !lossOwnEvidence(evidence.Kind) {
			// Provider status rows (and their provisional "reported done" hints)
			// say what the provider did, not why the Worker was released; the
			// loss keeps its own reason and time instead of borrowing theirs.
			continue
		}
		projected.Summary = firstNonEmpty(evidence.Summary, projected.Summary)
		if lossReview {
			// What the lost Session left behind (brain/left_behind.go).
			projected.DetailsJSON = evidence.DetailsJSON
		}
		if !evidence.CreatedAt.IsZero() {
			projected.CreatedAt = evidence.CreatedAt
		}
		ownEvidence = true
		break
	}
	if lossReview && !ownEvidence && strings.TrimSpace(st.LastSummary) == "lease_expired_escalation" {
		projected.Summary = "The Worker did not check in before its lease ran out and showed no sign of work, so the turn was released as lost. It may still be waiting on a background task: look at the Session before replanning."
	}
	return projected
}

// reportedAsk is the turn whose own report this review is about: the one that
// report blocked, or the live Attempt's when a later report of it asks
// something newer. The review is named by the report, not by the turn, so its
// words are read here (12-24, Work c4a1489e: every such review reached Brain
// as the bare word "session.needs_input").
func reportedAsk(database presentationDatabase, workID string, st *lifecycle.State) (TurnRecord, bool) {
	report, ok := strings.CutPrefix(st.Review.Ref, reportRefPrefix)
	if !ok {
		return TurnRecord{}, false
	}
	if owed, ok := strings.CutPrefix(st.Review.Ref, owedRefPrefix); ok {
		turnID, _, _ := strings.Cut(owed, "\x00")
		for _, turn := range database.BrainTurns {
			if turn.WorkID == workID && turn.TurnID == turnID && !isHostHandlingTurn(turn) {
				turn.Summary = turn.Asked
				return turn, true
			}
		}
		return TurnRecord{}, false
	}
	var live TurnRecord
	found := false
	for _, turn := range database.BrainTurns {
		if turn.WorkID != workID || turn.Status != watcher.TurnBlocked || turn.BlockedBy == "" || isHostHandlingTurn(turn) {
			continue
		}
		if turn.BlockedBy == report {
			return turn, true
		}
		if st.Attempt != nil && turn.TurnID == string(st.Attempt.TurnToken) {
			live, found = turn, true
		}
	}
	return live, found
}

// reportRefPrefix starts the id of a Worker's progress report.
const reportRefPrefix = "control\x00"

// owedRefPrefix names the review of a question raised after the handling it was
// asked under: it carries the turn that asked, which may have gone on working
// or no longer be the Worker's.
const owedRefPrefix = reportRefPrefix + "owed\x00"

// ReportCopy says the row is the delivery copy of a Worker's report that asked
// something. The report has its own row, so a reader of the rows shows or
// forwards that one.
func (e WorkEvent) ReportCopy() bool {
	return strings.HasPrefix(e.DedupeKey, "lifecycle:"+reportRefPrefix)
}

// fsmRaiseOwedAsk opens a review for a Worker's question that no review has
// carried to Brain: the one its turn is blocked on, or else the newest it
// raised itself. None opens while Brain holds an earlier one, and by the time
// Brain is done the Worker may have gone on working, or been sent Brain's
// answer. So it is raised as a Work with no handling under way is projected,
// whatever ended the handling (12-24, #181 review).
func (s *Store) fsmRaiseOwedAsk(database *presentationDatabase, st *lifecycle.State) (*lifecycle.State, error) {
	handling := st.Review != nil && (st.Review.Handler == nil || st.Review.Handler.EndedAt == nil)
	// A prompt on its way to the Worker would close what is opened now when it
	// lands.
	if handling || st.TerminalAt != nil || followUpInFlight(st) {
		return st, nil
	}
	workID := string(st.ID)
	var owed TurnRecord
	blocked := false
	for index := range database.BrainTurns {
		// By reference: this runs on every projection, over every turn kept.
		turn := &database.BrainTurns[index]
		if turn.WorkID != workID || turn.HostHandling {
			continue
		}
		if st.Attempt != nil && turn.TurnID == string(st.Attempt.TurnToken) && turn.Status == watcher.TurnBlocked && turn.BlockedBy != "" {
			owed, blocked = *turn, true
			break
		}
		// A turn that is over has its result to say what it asked, which
		// replaces the review of its first question too.
		if turn.Asked != "" && !watcher.TurnTerminal(turn.Status) && turn.AskedAt.After(owed.AskedAt) {
			owed = *turn
		}
	}
	words, report := owed.Asked, owed.AskedBy
	if blocked {
		words, report = owed.Summary, owed.BlockedBy
	}
	// A report a review was opened for has been carried, whatever row holds it.
	const opened = "fsmreview:session.needs_input:"
	if words == "" || s.fsm.Saw(st.ID, opened+report, opened+reportRefPrefix+report) {
		return st, nil
	}
	for _, i := range database.eventsOfWork(workID) {
		row := database.BrainWorkEvents[i]
		if !strings.HasPrefix(row.DedupeKey, "lifecycle:") || row.Kind != "session.needs_input" || row.CreatedAt.Before(owed.AcceptedAt) {
			continue
		}
		// A row whose words are its bare kind is from before reviews carried
		// them: what it was for cannot be told, so it counts.
		if row.Summary == words || row.Summary == row.Kind {
			return st, nil
		}
	}
	ref := reportRefPrefix + owed.BlockedBy
	if !blocked {
		digest := sha256.Sum256([]byte(words))
		ref = fmt.Sprintf("%s%s\x00%x", owedRefPrefix, owed.TurnID, digest[:8])
	}
	return s.fsm.OpenReviewEvent(st.ID, "session.needs_input", ref, ref)
}

// lossOwnEvidence reports whether a session lifecycle row of this kind is
// evidence the supervisor wrote for a loss (a stall, an unknown outcome), as
// opposed to provider status.
func lossOwnEvidence(kind string) bool {
	return kind == "session.stale" || kind == "session.uncertain"
}

// fsmProjectAttempt derives the presentation fields from the active canonical
// Attempt only. Historical turns may remain visible as result sources, but
// they must never repopulate AttemptSessionID after the fence releases.
func fsmProjectAttempt(st *lifecycle.State) (string, bool) {
	if st.Attempt != nil {
		return st.Attempt.SessionID, st.Attempt.Delegated
	}
	return "", false
}

// fsmProjectLifecycle derives presentation status, next-action prose, and wait
// prose from canonical state plus the evidence ledger. The engine remains the
// only writer of lifecycle truth; this mapping is a read model. Brain's own
// note is st.NextAction; the row's NextAction is this function's last output
// and is never read back, so runtime prose cannot outlive the state it
// described.
func fsmProjectLifecycle(st *lifecycle.State, database *presentationDatabase, item Work) (WorkStatus, string, string) {
	sessionProse := func(sessionID string) string {
		if sessionID == "" {
			return ""
		}
		return "Session " + sessionID
	}
	switch {
	case st.TerminalAt != nil:
		return workStatusFromLifecycle(st.Status), "", ""
	case st.Wake != nil && st.Attempt == nil:
		return WorkWaiting, firstNonEmpty(st.NextAction, "Wait for the named external condition."), st.Wake.Ref
	}
	if st.Review != nil {
		// An open canonical event is the actionable obligation. Lease expiry
		// and evidence loss keep the owner live (the turn may still be
		// working); their attention still wins over plain execution prose.
		waitFor := ""
		if st.Attempt != nil {
			waitFor = sessionProse(st.Attempt.SessionID)
		}
		switch st.Review.Reason {
		case "turn_failed":
			if st.Attempt == nil {
				return WorkWaiting, "Inspect the delegated Session failure.", waitFor
			}
		case "lease_expired":
			return WorkNeedsInput, "Inspect the delegated Session lease expiry.", waitFor
		case "turn_lost":
			if st.LastSummary == "worker_stalled: stopped" {
				// The stall supervisor saw the provider's turn end and no
				// report follow; that is what Brain has to review.
				return WorkNeedsInput, "The Worker's turn ended without a progress report; review its result. Input will not be replayed.", waitFor
			}
			return WorkNeedsInput, "Inspect the delegated Session outcome and exit evidence; input will not be replayed.", waitFor
		case "submission_ambiguous", "submission_failed":
			return WorkNeedsInput, "Confirm whether the delegated Session received the prompt; delivery will not be replayed.", waitFor
		default:
			if st.Attempt == nil {
				return WorkWaiting, reviewResultNext, ""
			}
		}
	}
	switch {
	case st.Attempt != nil:
		waitFor := sessionProse(st.Attempt.SessionID)
		if fsmAttentionPending(database, st.Attempt.SessionID) {
			return WorkNeedsInput, "Resolve the delegated Session request.", waitFor
		}
		next := firstNonEmpty(st.NextAction, "Wait for the delegated Session.")
		if hint := fsmLiveTurnHint(database, st.Attempt.SessionID); hint != "" {
			next = hint
		}
		if fsmTurnEndedWithoutReport(database, st.Attempt.SessionID) {
			// The provider's turn ended and the Worker has not reported: the
			// Work is waiting on that report, not running.
			return WorkWaiting, "The Worker's turn ended without a progress report; Brain is told if none follows.", waitFor
		}
		return WorkRunning, next, waitFor
	default:
		return workStatusFromLifecycle(st.Status), st.NextAction, ""
	}
}

// fsmAttentionPending reports whether the session's current canonical turn is
// blocked on user input (orthogonal attention, never a second owner).
func fsmAttentionPending(database *presentationDatabase, sessionID string) bool {
	if database == nil || sessionID == "" {
		return false
	}
	turn, found := currentTurnForSession(*database, sessionID)
	return found && turn.Status == watcher.TurnBlocked && turn.Attention == "user_input"
}

// fsmLiveTurnHint projects a provisional provider hint (an unbound terminal
// awaiting confirmation) into next-action prose. Hints are presentation only.
func fsmLiveTurnHint(database *presentationDatabase, sessionID string) string {
	if database == nil || sessionID == "" {
		return ""
	}
	turn, found := currentTurnForSession(*database, sessionID)
	// A signal Turn is settled only by its Worker's own report: the provider
	// saying done is evidence, and an ended turn without a report has its
	// own projection (fsmTurnEndedWithoutReport).
	if !found || len(turn.Hints) == 0 || turn.SignalProtocol {
		return ""
	}
	for _, hint := range turn.Hints {
		switch hint.Kind {
		case "session.done", "session.failed":
			return "Delegated Session reported " + strings.TrimPrefix(hint.Kind, "session.") +
				"; awaiting provider confirmation"
		}
	}
	return ""
}

// fsmTurnEndedWithoutReport reports a live signal turn whose provider turn
// ended without the Worker's progress report.
func fsmTurnEndedWithoutReport(database *presentationDatabase, sessionID string) bool {
	if database == nil || sessionID == "" {
		return false
	}
	turn, found := currentTurnForSession(*database, sessionID)
	return found && turn.SignalProtocol && !watcher.TurnTerminal(turn.Status) && turn.Summary == turnEndedWithoutReport
}

// blockedRequestRepeats says a blocked report only repeats the request the
// turn is already blocked on: the turn (as it stood before this fact) was
// Blocked and the report asks nothing new. A Worker left waiting on the
// person renews its lease with the same report every few minutes; each
// opened a review, and each review was a Brain turn over the same question
// (12-20: seven in 25 minutes). Brain wakes once per new fact.
func blockedRequestRepeats(turn *TurnRecord, fact watcher.TurnFact) bool {
	return turn != nil && blockedRepeat(turn.Status, turn.Summary, fact)
}

// blockedRepeat is blockedRequestRepeats for a turn's status and summary.
func blockedRepeat(status watcher.TurnStatus, summary string, fact watcher.TurnFact) bool {
	if status != watcher.TurnBlocked {
		return false
	}
	asked := strings.TrimSpace(fact.Summary)
	return asked == "" || asked == strings.TrimSpace(summary)
}

// fsmAdmitTurn admits one delegated turn as the active Attempt. It is
// idempotent by turn token and rejects while another Attempt is active.
func (s *Store) fsmAdmitTurn(workID, sessionID, turnToken string, delegated bool) error {
	applied, _, err := s.fsm.AdmitTurn(lifecycle.WorkID(workID), lifecycle.AdmitTurnInput{
		SessionID: sessionID,
		Delegated: delegated,
		TurnToken: lifecycle.TurnToken(turnToken),
	})
	if err != nil {
		return err
	}
	_ = applied
	return nil
}

// fsmTranslateCanonicalTransitionLocked routes one canonical ledger
// transition into engine commands (docs/work-lifecycle.md: the engine
// is the only writer of Work lifecycle state). Only transitions that moved
// canonical turn state are translated; hint-only observations stay evidence.
// Every command is an idempotent reject against stale fences/tokens, so
// replaying a durable fact after a crash converges instead of duplicating.
//
// Execution results never accept the larger Work on Brain's behalf.
func (s *Store) fsmTranslateCanonicalTransition(turn *TurnRecord, fact watcher.TurnFact, status watcher.TurnStatus, eventKind string) error {
	if turn == nil || strings.TrimSpace(turn.WorkID) == "" {
		return nil
	}
	workID := turn.WorkID
	sessionID := turn.SessionID
	token := lifecycle.TurnToken(turn.TurnID)
	attemptState := func() *lifecycle.State {
		st, found := s.fsmWorkByAttemptSession(sessionID)
		if !found || st.Attempt == nil || st.Attempt.TurnToken != token {
			return nil
		}
		workID = string(st.ID)
		return st
	}
	switch {
	case status == watcher.TurnAccepted:
		// Admission promotion (receipt/provider tuple/signal). Idempotent by
		// token: fixtures and submission resolution already admitted it.
		return fsmObservationResult(s.fsmAdmitTurn(workID, sessionID, turn.TurnID, true))
	case status == watcher.TurnRunning && fact.Class == watcher.EvidenceControl:
		if st := attemptState(); st != nil {
			identity := lifecycle.AttemptIdentity{SessionID: sessionID, TurnToken: token, Fence: st.Attempt.Generation}
			_, err := s.fsm.Heartbeat(st.ID, identity, fact.LeaseSeconds)
			return fsmObservationResult(err)
		}
	case status == watcher.TurnRunning && fact.Class == watcher.EvidenceProvider:
		if st := attemptState(); st != nil {
			identity := lifecycle.AttemptIdentity{SessionID: sessionID, TurnToken: token, Fence: st.Attempt.Generation}
			_, err := s.fsm.Progress(st.ID, identity, fact.Summary)
			return fsmObservationResult(err)
		}
	case status == watcher.TurnBlocked:
		if st := attemptState(); st != nil {
			identity := lifecycle.AttemptIdentity{SessionID: sessionID, TurnToken: token, Fence: st.Attempt.Generation}
			if _, err := s.fsm.Heartbeat(st.ID, identity, fact.LeaseSeconds); err != nil {
				return fsmObservationResult(err)
			}
			if blockedRequestRepeats(turn, fact) {
				// The Worker renewed its lease on the question Brain already
				// has: no new fact, so no review and no Brain turn.
				return nil
			}
			reason := firstNonEmpty(eventKind, "session.needs_input")
			eventID := strings.TrimSpace(fact.SourceID)
			if eventID == "" {
				return fmt.Errorf("blocked Turn evidence requires an exact Event identity")
			}
			_, err := s.fsm.OpenReviewEvent(st.ID, reason, eventID, eventID)
			return fsmObservationResult(err)
		}
	case status == watcher.TurnDone || status == watcher.TurnFailed:
		ok := status == watcher.TurnDone
		fence := uint64(0)
		if st := attemptState(); st != nil {
			fence = st.Attempt.Generation
		}
		summary := firstNonEmpty(fact.Summary, mutationEventSummary(eventKind))
		identity := lifecycle.AttemptIdentity{SessionID: sessionID, TurnToken: token, Fence: fence}
		if fence == 0 {
			historical, found, err := s.fsm.AdmittedAttempt(lifecycle.WorkID(workID), token)
			if err != nil {
				return fsmObservationResult(err)
			}
			if found && historical.SessionID == sessionID {
				identity = historical
			}
		}
		_, err := s.fsm.ReportTurnDone(lifecycle.WorkID(workID), identity, lifecycle.DoneInput{
			OK: ok, Summary: summary,
		})
		if err != nil {
			return fsmObservationResult(err)
		}
		return s.fsmFanoutSessionTerminal(sessionID, turn.TurnID)
	case status == watcher.TurnUnknown:
		reason := "evidence_loss"
		if fact.Class == watcher.EvidenceLiveness && fact.Kind == "ownership_lost" {
			reason = "ownership_lost"
		}
		aggregate, stateErr := s.fsm.State(lifecycle.WorkID(workID))
		if stateErr != nil {
			return fsmObservationResult(stateErr)
		}
		identity := lifecycle.AttemptIdentity{SessionID: sessionID, TurnToken: token}
		if aggregate.Attempt != nil && aggregate.Attempt.SessionID == sessionID && aggregate.Attempt.TurnToken == token {
			identity.Fence = aggregate.Attempt.Generation
		}
		if _, err := s.fsm.ReportTurnLost(lifecycle.WorkID(workID), identity, reason); err != nil {
			return fsmObservationResult(err)
		}
		return s.fsmFanoutSessionTerminal(sessionID, turn.TurnID)
	default:
		if eventKind == "session.stale" {
			// The ledger's per-turn deadline expired; record the idempotent
			// expiry in the engine (shares the sweep's source identity).
			_, err := s.fsm.ReportLeaseExpired(lifecycle.WorkID(workID), token)
			return fsmObservationResult(err)
		}
	}
	return nil
}

// fsmObservationResult classifies canonical idempotent rejection explicitly.
// Late evidence for a settled generation remains audit evidence; all storage,
// validation, and current-authority failures propagate to the caller.
func fsmObservationResult(err error) error {
	if errors.Is(err, lifecycle.ErrStaleInput) || errors.Is(err, lifecycle.ErrTerminal) {
		return nil
	}
	return err
}

func mutationEventSummary(eventKind string) string {
	switch eventKind {
	case "session.failed":
		return "Delegated Session reported failure"
	default:
		return ""
	}
}

// fsmFanoutSessionTerminal releases Works parked on this producer terminal.
func (s *Store) fsmFanoutSessionTerminal(sessionID, turnID string) error {
	if s.fsm == nil {
		return nil
	}
	ref := SessionTerminalWakeRef(sessionID, turnID)
	var waiting []lifecycle.WorkID
	s.fsm.Each(func(st *lifecycle.State) {
		if st.Wake != nil && st.Wake.Kind == lifecycle.WakeSessionTerminal && st.Wake.Ref == ref {
			waiting = append(waiting, st.ID)
		}
	})
	for _, id := range waiting {
		if _, err := s.fsm.ClearWait(id, lifecycle.WakeSessionTerminal, ref, "turn:"+turnID); err != nil {
			return err
		}
	}
	return nil
}

// syncWorkCardLocked replaces the one timeline slot owned by a Work. The
// visible card ID is the canonical Review.EventID; WorkID selects the lineage
// slot so successive canonical reviews replace rather than duplicate it.
// Caller holds s.mu.
func (s *Store) syncWorkCardLocked(workID string, trigger *WorkEvent) (TimelineItem, bool, error) {
	if trigger == nil || strings.TrimSpace(trigger.ID) == "" || !isProjectedWorkResultEvent(trigger.Kind) {
		return TimelineItem{}, false, nil
	}
	database := s.readPresentationLocked()
	index := workIndex(database.BrainWork, workID)
	if index < 0 {
		return TimelineItem{}, false, ErrWorkNotFound
	}
	item := database.BrainWork[index]
	projected := workCardTimelineItem(item, *trigger, true)
	items, err := s.readAllTimelineItemsLocked()
	if err != nil {
		return TimelineItem{}, false, err
	}
	// One slip per Work lineage. Re-syncing the same result keeps its slot;
	// a newer result moves the slip to when that result came back, so the
	// conversation shows Work at the moment it happened instead of updating a
	// slip buried at the Work's first result.
	out := make([]TimelineItem, 0, len(items)+1)
	found := false
	moved := false
	for _, current := range items {
		if current.Kind != timelineKindWorkCard || current.WorkID != item.ID {
			out = append(out, current)
			continue
		}
		if found {
			continue
		}
		found = true
		if current.ID != projected.ID {
			moved = true
			continue
		}
		if !current.CreatedAt.IsZero() {
			projected.CreatedAt = current.CreatedAt
		}
		projected.Unread = current.Unread || projected.Unread
		out = append(out, projected)
	}
	if !found || moved {
		out = append(out, projected)
	}
	if err := s.rewriteTimelineLocked(out); err != nil {
		return TimelineItem{}, false, err
	}
	return projected, !found, nil
}

// fsmResolveReview applies one typed disposition to the open canonical event.
func (s *Store) fsmResolveReview(workID string, disposition lifecycle.Disposition, wake *WorkWake) error {
	st, err := s.fsmState(workID)
	if err != nil {
		return err
	}
	if st.Review == nil {
		return ErrNoOpenReviewFSM
	}
	in := lifecycle.ResolveReviewInput{Disposition: disposition}
	if wake != nil && disposition == lifecycle.DispositionWait {
		ended, err := withWaitEnd(wake, wake.Until, s.nowUTC())
		if err != nil {
			return err
		}
		wake = ended
	}
	if wake != nil {
		in.WakeKind = lifecycle.WakeKind(wake.Kind)
		in.WakeRef = wake.Ref
		in.NextAttemptAt = wake.NextAttemptAt
		in.WakeUntil = wake.Until
	}
	_, err = s.fsm.ResolveReview(lifecycle.WorkID(workID), st.Review.EventID, in)
	return err
}

// fsmWakeFromState projects the typed wait into Brain's read shape.
func fsmWakeFromState(st *lifecycle.State) *WorkWake {
	if st.Wake == nil {
		return nil
	}
	return &WorkWake{Kind: WorkWakeKind(st.Wake.Kind), Ref: st.Wake.Ref, NextAttemptAt: st.Wake.NextAttemptAt, Until: st.Wake.Until}
}

// ErrNoOpenReviewFSM reports a missing canonical event.
var ErrNoOpenReviewFSM = fmt.Errorf("no open canonical review event")

// SyncWorkProjection refreshes one Work's derived row and single lineage card
// from canonical engine state. Safe for concurrent callers.
func (s *Store) SyncWorkProjection(workID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.loadPresentationLocked()
	if err != nil {
		return err
	}
	if err := s.fsmSyncWorkLocked(&database, workID, s.nowUTC()); err != nil {
		return err
	}
	var cardEvent *WorkEvent
	if index := workIndex(database.BrainWork, workID); index >= 0 && database.BrainWork[index].Review != nil {
		if eventIndex := workEventIndex(database.BrainWorkEvents, database.BrainWork[index].Review.EventID); eventIndex >= 0 {
			event := cardEventForCanonicalReview(database, database.BrainWorkEvents[eventIndex])
			cardEvent = &event
		}
	}
	if err := s.persistPresentationLocked(database); err != nil {
		return err
	}
	_, _, err = s.syncWorkCardLocked(workID, cardEvent)
	return err
}

// SweepLifecycle applies every due durable timer and immediately refreshes
// the derived Work rows before Host admission reads them. The engine remains
// the sole lifecycle writer; projection repair is idempotent and cannot
// advance a Work revision.
func (s *Store) SweepLifecycle() error {
	if s == nil || s.fsm == nil {
		return fmt.Errorf("brain store is not configured")
	}
	if err := s.fsm.Sweep(); err != nil {
		return err
	}
	works := s.committedWorks()
	revisions := make(map[string]uint64, len(works))
	for _, item := range works {
		revisions[item.ID] = item.Revision
	}
	// A Work the engine does not run (a Trigger's Work between firings, the
	// no-owner list once its review resolved) keeps the row revision it had
	// when the engine last did: its row lags the engine's revision for good.
	// Projecting it again changes nothing, yet each projection writes the
	// whole presentation (about 0.2s on a large Brain) under s.mu; sweeping
	// every 10s, 17 such Works held the Store for 3s of every 10. So a Work is
	// projected once per engine revision.
	s.mu.Lock()
	swept := make(map[string]uint64, len(s.sweptRevision))
	for id, revision := range s.sweptRevision {
		swept[id] = revision
	}
	s.mu.Unlock()
	type canonical struct {
		id       lifecycle.WorkID
		revision uint64
	}
	var all []canonical
	s.fsm.Each(func(st *lifecycle.State) { all = append(all, canonical{st.ID, st.Revision}) })
	sort.Slice(all, func(i, j int) bool { return all[i].id < all[j].id })
	var firstErr error
	for _, st := range all {
		revision, found := revisions[string(st.id)]
		if !found {
			if firstErr == nil {
				firstErr = fmt.Errorf("read Work %s after lifecycle sweep: %w", st.id, ErrWorkNotFound)
			}
			continue
		}
		if revision == st.revision || swept[string(st.id)] == st.revision {
			continue
		}
		if err := s.SyncWorkProjection(string(st.id)); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("project Work %s after lifecycle sweep: %w", st.id, err)
			}
			continue
		}
		s.mu.Lock()
		if s.sweptRevision == nil {
			s.sweptRevision = map[string]uint64{}
		}
		s.sweptRevision[string(st.id)] = st.revision
		s.mu.Unlock()
	}
	s.mu.Lock()
	if now := s.nowUTC(); s.restedAt.IsZero() || now.Sub(s.restedAt) >= restEvery {
		s.restedAt = now
		s.restWorksLocked(now)
	}
	s.mu.Unlock()
	return firstErr
}

func cardEventForCanonicalReview(database presentationDatabase, canonical WorkEvent) WorkEvent {
	// Loss can originate in the supervisor without a provider result row.
	// The canonical review must still replace the old running card.
	lost := canonical.Kind == "turn_lost"
	if lost {
		canonical.Kind = "session.uncertain"
		canonical.Summary = "Session outcome is unknown; execution evidence was lost."
	}
	for _, evidence := range database.BrainWorkEvents {
		if evidence.WorkID != canonical.WorkID || !isProjectedWorkResultEvent(evidence.Kind) ||
			!strings.Contains(evidence.DedupeKey, ":turn:"+canonical.PayloadRef+":") {
			continue
		}
		if lost && evidence.Kind == "session.stale" {
			// A recovery stall keeps the loss presentation and names why.
			canonical.PayloadRef = evidence.PayloadRef
			canonical.SourceName = evidence.SourceName
			canonical.Summary = firstNonEmpty(evidence.Summary, canonical.Summary)
			break
		}
		if lost && evidence.Kind != "session.uncertain" {
			continue
		}
		canonical.Kind = evidence.Kind
		canonical.PayloadRef = evidence.PayloadRef
		canonical.SourceName = evidence.SourceName
		canonical.Summary = firstNonEmpty(evidence.Summary, canonical.Summary)
		canonical.Phase = evidence.Phase
		canonical.Attention = evidence.Attention
		canonical.EventKind = evidence.EventKind
		canonical.DetailsJSON = evidence.DetailsJSON
		if !evidence.CreatedAt.IsZero() {
			canonical.CreatedAt = evidence.CreatedAt
		}
		break
	}
	return canonical
}

// SyncWorkCard projects the single lineage card for one Work. Safe wrapper.
func (s *Store) SyncWorkCard(workID string, trigger *WorkEvent) (TimelineItem, bool, error) {
	s.mu.Lock()
	item, created, err := s.syncWorkCardLocked(workID, trigger)
	s.mu.Unlock()
	return item, created, err
}

// rebuildWorkCardsLocked repairs startup cards from the committed presentation
// in one timeline replacement. It preserves unrelated history, original card
// positions/timestamps and unread state, and removes duplicate lineage slots.
// Caller holds s.mu; a failed write remains repairable at the next startup.
func (s *Store) rebuildWorkCardsLocked(database presentationDatabase, workIDs []string) error {
	cards := make(map[string]TimelineItem)
	for _, id := range workIDs {
		index := workIndex(database.BrainWork, id)
		if index < 0 || database.BrainWork[index].Review == nil {
			continue
		}
		item := database.BrainWork[index]
		eventIndex := workEventIndex(database.BrainWorkEvents, item.Review.EventID)
		if eventIndex < 0 {
			continue
		}
		event := cardEventForCanonicalReview(database, database.BrainWorkEvents[eventIndex])
		if event.ID == "" || !isProjectedWorkResultEvent(event.Kind) {
			continue
		}
		cards[id] = workCardTimelineItem(item, event, true)
	}
	if len(cards) == 0 {
		return nil
	}
	items, err := s.readAllTimelineItemsLocked()
	if err != nil {
		return err
	}
	out := make([]TimelineItem, 0, len(items)+len(cards))
	seen := make(map[string]bool, len(cards))
	for _, current := range items {
		projected, repair := cards[current.WorkID]
		if current.Kind != timelineKindWorkCard || !repair {
			out = append(out, current)
			continue
		}
		if seen[current.WorkID] {
			continue
		}
		seen[current.WorkID] = true
		if !current.CreatedAt.IsZero() {
			projected.CreatedAt = current.CreatedAt
		}
		projected.Unread = current.Unread || projected.Unread
		out = append(out, projected)
	}
	for _, id := range workIDs {
		if card, ok := cards[id]; ok && !seen[id] {
			out = append(out, card)
		}
	}
	return s.rewriteTimelineLocked(out)
}

// fsmProjectionChanged reports whether a projection sync changed what the
// lifecycle projects onto the row.
func fsmProjectionChanged(before, after Work) bool {
	return before.Revision != after.Revision || before.TerminalRevision != after.TerminalRevision ||
		before.Status != after.Status || before.NextAction != after.NextAction || before.WaitFor != after.WaitFor ||
		before.AttemptSessionID != after.AttemptSessionID || before.AttemptDelegated != after.AttemptDelegated ||
		!workWakeEqual(before.Wake, after.Wake) || (before.Kept == nil) != (after.Kept == nil)
}

// presentationSyncIndex finds Works, events and Turns by identity in one
// image that is projected or validated as a whole (rebuildFSMProjections, and
// every write's validation): the per-Work lookups otherwise scan every event
// or Turn once per Work. Each map is built on its first lookup. It belongs to
// the one image copy that set it; copies and commits drop it, and any change
// in the number of rows it did not record (an append elsewhere) drops its maps
// before the next lookup.
type presentationSyncIndex struct {
	works, events, turns int
	workAt               map[string]int
	eventAt              map[string]int
	eventsOf             map[string][]int
	turnAt               map[string]int
}

func (d *presentationDatabase) indexForSync() {
	d.syncIndex = &presentationSyncIndex{works: len(d.BrainWork), events: len(d.BrainWorkEvents), turns: len(d.BrainTurns)}
}

// freshSyncIndex is the index when there is one, emptied of maps that may no
// longer cover every row.
func (d *presentationDatabase) freshSyncIndex() *presentationSyncIndex {
	if d.syncIndex == nil {
		return nil
	}
	if d.syncIndex.works != len(d.BrainWork) || d.syncIndex.events != len(d.BrainWorkEvents) ||
		d.syncIndex.turns != len(d.BrainTurns) {
		d.indexForSync()
	}
	return d.syncIndex
}

func (d *presentationDatabase) workIndexOf(workID string) int {
	idx := d.freshSyncIndex()
	if idx == nil {
		return workIndex(d.BrainWork, workID)
	}
	if idx.workAt == nil {
		idx.workAt = make(map[string]int, len(d.BrainWork))
		for index := range d.BrainWork {
			if _, ok := idx.workAt[d.BrainWork[index].ID]; !ok {
				idx.workAt[d.BrainWork[index].ID] = index
			}
		}
	}
	if index, ok := idx.workAt[workID]; ok {
		return index
	}
	return -1
}

func (d *presentationDatabase) eventIndexOf(eventID string) int {
	idx := d.freshSyncIndex()
	if idx == nil {
		return workEventIndex(d.BrainWorkEvents, eventID)
	}
	if idx.eventAt == nil {
		idx.eventAt = make(map[string]int, len(d.BrainWorkEvents))
		for index := range d.BrainWorkEvents {
			if _, ok := idx.eventAt[d.BrainWorkEvents[index].ID]; !ok {
				idx.eventAt[d.BrainWorkEvents[index].ID] = index
			}
		}
	}
	if index, ok := idx.eventAt[eventID]; ok {
		return index
	}
	return -1
}

// eventsOfWork lists the positions of workID's events in order.
func (d *presentationDatabase) eventsOfWork(workID string) []int {
	idx := d.freshSyncIndex()
	if idx == nil {
		var out []int
		for index := range d.BrainWorkEvents {
			if d.BrainWorkEvents[index].WorkID == workID {
				out = append(out, index)
			}
		}
		return out
	}
	if idx.eventsOf == nil {
		idx.eventsOf = make(map[string][]int, len(d.BrainWork))
		for index := range d.BrainWorkEvents {
			idx.eventsOf[d.BrainWorkEvents[index].WorkID] = append(idx.eventsOf[d.BrainWorkEvents[index].WorkID], index)
		}
	}
	return idx.eventsOf[workID]
}

// turnIndexOf finds one exact Turn of a Session, or -1.
func (d *presentationDatabase) turnIndexOf(sessionID, turnID string) int {
	idx := d.freshSyncIndex()
	if idx == nil {
		for index := range d.BrainTurns {
			if d.BrainTurns[index].SessionID == sessionID && d.BrainTurns[index].TurnID == turnID {
				return index
			}
		}
		return -1
	}
	if idx.turnAt == nil {
		idx.turnAt = make(map[string]int, len(d.BrainTurns))
		for index := range d.BrainTurns {
			key := turnRecordKey(d.BrainTurns[index].SessionID, d.BrainTurns[index].TurnID)
			if _, ok := idx.turnAt[key]; !ok {
				idx.turnAt[key] = index
			}
		}
	}
	if index, ok := idx.turnAt[turnRecordKey(sessionID, turnID)]; ok {
		return index
	}
	return -1
}

// noteWorkAppended records the Work just appended to the indexed image.
func (d *presentationDatabase) noteWorkAppended() {
	idx := d.syncIndex
	if idx == nil || idx.works != len(d.BrainWork)-1 {
		return
	}
	index := len(d.BrainWork) - 1
	if _, ok := idx.workAt[d.BrainWork[index].ID]; idx.workAt != nil && !ok {
		idx.workAt[d.BrainWork[index].ID] = index
	}
	idx.works++
}

// noteEventAppended records the event just appended to the indexed image.
func (d *presentationDatabase) noteEventAppended() {
	idx := d.syncIndex
	if idx == nil || idx.events != len(d.BrainWorkEvents)-1 {
		return
	}
	index := len(d.BrainWorkEvents) - 1
	event := &d.BrainWorkEvents[index]
	if _, ok := idx.eventAt[event.ID]; idx.eventAt != nil && !ok {
		idx.eventAt[event.ID] = index
	}
	if idx.eventsOf != nil {
		idx.eventsOf[event.WorkID] = append(idx.eventsOf[event.WorkID], index)
	}
	idx.events++
}

// noteTurnAppended records the Turn just appended to the indexed image.
func (d *presentationDatabase) noteTurnAppended() {
	idx := d.syncIndex
	if idx == nil || idx.turns != len(d.BrainTurns)-1 {
		return
	}
	index := len(d.BrainTurns) - 1
	key := turnRecordKey(d.BrainTurns[index].SessionID, d.BrainTurns[index].TurnID)
	if _, ok := idx.turnAt[key]; idx.turnAt != nil && !ok {
		idx.turnAt[key] = index
	}
	idx.turns++
}

// eventByID is the first event with eventID, as workEventByID finds it.
func (d *presentationDatabase) eventByID(eventID string) (WorkEvent, bool) {
	index := d.eventIndexOf(eventID)
	if index < 0 {
		return WorkEvent{}, false
	}
	return d.BrainWorkEvents[index], true
}
