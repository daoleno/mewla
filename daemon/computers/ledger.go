package computers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/watcher"
)

// The Work ledger of a Worker on another computer is its owner's. The
// computer that runs it routes every ledger call its watcher makes for that
// Session to the owner (ledgerRouter); the owner applies it to its own ledger
// (applyLedger) after checking the call names only its own Workers there.
// Facts carry deterministic ids, so a retry is a no-op there.

const (
	ledgerTurn                 = "turn"
	ledgerApplyFact            = "apply_fact"
	ledgerDelegatedProgress    = "delegated_progress"
	ledgerPrepareAdmission     = "prepare_admission"
	ledgerAdmission            = "admission"
	ledgerPendingAdmissions    = "pending_admissions"
	ledgerResolveAdmission     = "resolve_admission"
	ledgerAbortAdmission       = "abort_admission"
	ledgerMarkAmbiguous        = "mark_ambiguous"
	ledgerAbortUnmarked        = "abort_unmarked"
	ledgerTransportStarted     = "transport_started"
	ledgerTurnRecoveries       = "turn_recoveries"
	ledgerRecordRecovery       = "record_recovery"
	ledgerEscalateStall        = "escalate_stall"
	ledgerPlanRelaunch         = "plan_relaunch"
	ledgerRecordRelaunch       = "record_relaunch"
	ledgerReportAgentEnd       = "report_agent_end"
	ledgerActiveWorkOfSession  = "active_work"
	ledgerCallTimeout          = 15 * time.Second
	ledgerUnavailableSentence  = "the computer that owns this Worker is not connected"
	ledgerUnknownMethodMessage = "unknown ledger call"
)

type ledgerArgs struct {
	SessionID      string                            `json:"session_id,omitempty"`
	TurnID         string                            `json:"turn_id,omitempty"`
	ProposedTurnID string                            `json:"proposed_turn_id,omitempty"`
	Receipt        string                            `json:"receipt,omitempty"`
	PayloadSHA256  string                            `json:"payload_sha256,omitempty"`
	Reason         string                            `json:"reason,omitempty"`
	Fact           *watcher.TurnFact                 `json:"fact,omitempty"`
	Admission      *watcher.InputAdmission           `json:"admission,omitempty"`
	Resolution     *watcher.InputAdmissionResolution `json:"resolution,omitempty"`
	Recovery       *watcher.TurnRecovery             `json:"recovery,omitempty"`
	Stall          *watcher.TurnStall                `json:"stall,omitempty"`
	End            *watcher.AgentEnd                 `json:"end,omitempty"`
	Plan           *watcher.AgentRelaunchPlan        `json:"plan,omitempty"`
	Relaunch       *watcher.AgentRelaunch            `json:"relaunch,omitempty"`
}

type ledgerReply struct {
	Snapshot   *watcher.TurnSnapshot       `json:"snapshot,omitempty"`
	Progress   *watcher.TurnProgressResult `json:"progress,omitempty"`
	Admission  *watcher.InputAdmission     `json:"admission,omitempty"`
	Admissions []watcher.InputAdmission    `json:"admissions,omitempty"`
	Recoveries []watcher.TurnRecovery      `json:"recoveries,omitempty"`
	Plan       *watcher.AgentRelaunchPlan  `json:"plan,omitempty"`
	WorkID     string                      `json:"work_id,omitempty"`
	Changed    bool                        `json:"changed,omitempty"`
	Found      bool                        `json:"found,omitempty"`
	Fault      string                      `json:"fault,omitempty"`
}

// applyLedger runs one ledger call on the owner. owns checks a Session id.
func applyLedger(ledger watcher.TurnLedger, method string, raw json.RawMessage, owns func(string) error) (any, error) {
	var a ledgerArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}
	ids := sessionIDs(a)
	if len(ids) == 0 {
		return nil, CodedError("not_found", "the ledger call names no Worker")
	}
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			continue
		}
		if err := owns(id); err != nil {
			return nil, err
		}
	}
	var r ledgerReply
	var err error
	need := func(v any) bool { return v != nil && !(fmt.Sprint(v) == "<nil>") }
	switch method {
	case ledgerTurn:
		var snapshot watcher.TurnSnapshot
		snapshot, r.Found, err = ledger.Turn(a.SessionID)
		r.Snapshot = &snapshot
	case ledgerApplyFact:
		if !need(a.Fact) {
			return nil, errors.New("fact is missing")
		}
		var snapshot watcher.TurnSnapshot
		snapshot, r.Changed, err = ledger.ApplyTurnFact(*a.Fact)
		r.Snapshot = &snapshot
	case ledgerDelegatedProgress:
		if !need(a.Fact) {
			return nil, errors.New("fact is missing")
		}
		var progress watcher.TurnProgressResult
		progress, err = ledger.ApplyDelegatedTurnProgress(*a.Fact)
		r.Progress = &progress
	case ledgerPrepareAdmission, ledgerAdmission, ledgerPendingAdmissions, ledgerResolveAdmission, ledgerAbortAdmission:
		admissions, ok := ledger.(watcher.InputAdmissionLedger)
		if !ok {
			return nil, errors.New("this Work ledger takes no input admissions")
		}
		var admission watcher.InputAdmission
		switch method {
		case ledgerPrepareAdmission:
			if a.Admission == nil {
				return nil, errors.New("admission is missing")
			}
			admission, r.Found, err = admissions.PrepareInputAdmission(*a.Admission)
		case ledgerAdmission:
			admission, r.Found, err = admissions.InputAdmission(a.SessionID, a.ProposedTurnID)
		case ledgerPendingAdmissions:
			r.Admissions, err = admissions.PendingInputAdmissions(a.SessionID)
		case ledgerResolveAdmission:
			if a.Resolution == nil {
				return nil, errors.New("resolution is missing")
			}
			admission, err = admissions.ResolveInputAdmission(*a.Resolution)
		case ledgerAbortAdmission:
			admission, err = admissions.AbortInputAdmission(a.SessionID, a.ProposedTurnID, a.Receipt, a.PayloadSHA256)
		}
		r.Admission = &admission
	case ledgerMarkAmbiguous:
		ambiguity, ok := ledger.(watcher.InputAdmissionAmbiguityLedger)
		if !ok {
			return nil, errors.New("this Work ledger cannot mark an admission ambiguous")
		}
		err = ambiguity.MarkInputAdmissionAmbiguous(a.SessionID, a.ProposedTurnID, a.Reason)
	case ledgerAbortUnmarked:
		repair, ok := ledger.(watcher.UnmarkedInputAdmissionLedger)
		if !ok || a.Admission == nil {
			return nil, errors.New("this Work ledger cannot abort an unmarked admission")
		}
		err = repair.AbortUnmarkedInputAdmission(*a.Admission)
	case ledgerTransportStarted:
		transport, ok := ledger.(watcher.InputAdmissionTransportLedger)
		if !ok {
			return nil, errors.New("this Work ledger does not record transport")
		}
		err = transport.MarkInputAdmissionTransportStarted(a.SessionID, a.TurnID)
	case ledgerTurnRecoveries, ledgerRecordRecovery, ledgerEscalateStall:
		recovery, ok := ledger.(watcher.TurnRecoveryLedger)
		if !ok {
			return nil, errors.New("this Work ledger does not recover turns")
		}
		switch method {
		case ledgerTurnRecoveries:
			r.WorkID, r.Recoveries, r.Found, err = recovery.TurnRecoveries(a.SessionID, a.TurnID)
		case ledgerRecordRecovery:
			if a.Recovery == nil {
				return nil, errors.New("recovery is missing")
			}
			err = recovery.RecordTurnRecovery(*a.Recovery)
		case ledgerEscalateStall:
			if a.Stall == nil {
				return nil, errors.New("stall is missing")
			}
			err = recovery.EscalateStalledTurn(*a.Stall)
		}
	case ledgerPlanRelaunch, ledgerRecordRelaunch, ledgerReportAgentEnd:
		relaunch, ok := ledger.(watcher.AgentRelaunchLedger)
		if !ok {
			return nil, errors.New("this Work ledger does not relaunch agents")
		}
		switch method {
		case ledgerPlanRelaunch:
			if a.End == nil {
				return nil, errors.New("agent end is missing")
			}
			var plan watcher.AgentRelaunchPlan
			plan, err = relaunch.PlanAgentRelaunch(*a.End)
			r.Plan = &plan
		case ledgerRecordRelaunch:
			if a.Relaunch == nil {
				return nil, errors.New("relaunch is missing")
			}
			err = relaunch.RecordAgentRelaunch(*a.Relaunch)
		case ledgerReportAgentEnd:
			if a.End == nil || a.Plan == nil {
				return nil, errors.New("agent end is missing")
			}
			r.Found, err = relaunch.ReportAgentEnd(*a.End, *a.Plan)
		}
	case ledgerActiveWorkOfSession:
		works, ok := ledger.(watcher.SessionWorkLedger)
		if ok {
			r.WorkID, r.Found = works.ActiveWorkOfSession(a.SessionID)
		}
	default:
		return nil, CodedError("unknown_method", "%s %q", ledgerUnknownMethodMessage, method)
	}
	if err != nil {
		r.Fault = err.Error()
	}
	return r, nil
}

// ledgerRouter is the watcher's ledger on a computer that also runs Sessions
// for other computers.
type ledgerRouter struct {
	m     *Manager
	local watcher.TurnLedger
}

// owner returns the lent record of a Session this computer runs for another.
func (l *ledgerRouter) owner(sessionID string) (lentSession, bool) {
	return l.m.lentBySession(sessionID)
}

// call asks the owner. A computer that is not connected cannot be asked: the
// watcher holds the Session as it is and asks again later.
func (l *ledgerRouter) call(record lentSession, method string, args ledgerArgs) (ledgerReply, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ledgerCallTimeout)
	defer cancel()
	raw, err := json.Marshal(swapIDs(args, record.Session, record.ID))
	if err != nil {
		return ledgerReply{}, err
	}
	var reply ledgerReply
	if err := l.m.Call(ctx, record.PeerKey, methodLedger, ledgerCall{Method: method, Args: raw}, &reply); err != nil {
		if IsOffline(err) || errors.Is(err, context.DeadlineExceeded) {
			return ledgerReply{}, fmt.Errorf("%s: %w", ledgerUnavailableSentence, err)
		}
		return ledgerReply{}, err
	}
	reply = swapIDs(reply, record.ID, record.Session)
	if reply.Fault != "" {
		return reply, errors.New(reply.Fault)
	}
	return reply, nil
}

func (l *ledgerRouter) Turn(sessionID string) (watcher.TurnSnapshot, bool, error) {
	record, lent := l.owner(sessionID)
	if !lent {
		return l.local.Turn(sessionID)
	}
	reply, err := l.call(record, ledgerTurn, ledgerArgs{SessionID: sessionID})
	if err != nil || reply.Snapshot == nil {
		return watcher.TurnSnapshot{}, false, err
	}
	return *reply.Snapshot, reply.Found, nil
}

func (l *ledgerRouter) ApplyTurnFact(fact watcher.TurnFact) (watcher.TurnSnapshot, bool, error) {
	record, lent := l.owner(fact.SessionID)
	if !lent {
		return l.local.ApplyTurnFact(fact)
	}
	reply, err := l.call(record, ledgerApplyFact, ledgerArgs{SessionID: fact.SessionID, Fact: &fact})
	if err != nil || reply.Snapshot == nil {
		return watcher.TurnSnapshot{}, false, err
	}
	return *reply.Snapshot, reply.Changed, nil
}

func (l *ledgerRouter) ApplyDelegatedTurnProgress(fact watcher.TurnFact) (watcher.TurnProgressResult, error) {
	record, lent := l.owner(fact.SessionID)
	if !lent {
		return l.local.ApplyDelegatedTurnProgress(fact)
	}
	reply, err := l.call(record, ledgerDelegatedProgress, ledgerArgs{SessionID: fact.SessionID, Fact: &fact})
	if err != nil || reply.Progress == nil {
		return watcher.TurnProgressResult{}, err
	}
	return *reply.Progress, nil
}

func (l *ledgerRouter) localAdmissions() (watcher.InputAdmissionLedger, error) {
	admissions, ok := l.local.(watcher.InputAdmissionLedger)
	if !ok {
		return nil, watcher.ErrDelegatedInputAdmissionUnavailable
	}
	return admissions, nil
}

func (l *ledgerRouter) admission(record lentSession, method string, args ledgerArgs) (watcher.InputAdmission, bool, error) {
	reply, err := l.call(record, method, args)
	if reply.Admission == nil {
		return watcher.InputAdmission{}, false, err
	}
	return *reply.Admission, reply.Found, err
}

func (l *ledgerRouter) PrepareInputAdmission(submission watcher.InputAdmission) (watcher.InputAdmission, bool, error) {
	record, lent := l.owner(submission.SessionID)
	if !lent {
		local, err := l.localAdmissions()
		if err != nil {
			return watcher.InputAdmission{}, false, err
		}
		return local.PrepareInputAdmission(submission)
	}
	return l.admission(record, ledgerPrepareAdmission, ledgerArgs{SessionID: submission.SessionID, Admission: &submission})
}

func (l *ledgerRouter) InputAdmission(sessionID, proposedTurnID string) (watcher.InputAdmission, bool, error) {
	record, lent := l.owner(sessionID)
	if !lent {
		local, err := l.localAdmissions()
		if err != nil {
			return watcher.InputAdmission{}, false, err
		}
		return local.InputAdmission(sessionID, proposedTurnID)
	}
	return l.admission(record, ledgerAdmission, ledgerArgs{SessionID: sessionID, ProposedTurnID: proposedTurnID})
}

func (l *ledgerRouter) PendingInputAdmissions(sessionID string) ([]watcher.InputAdmission, error) {
	record, lent := l.owner(sessionID)
	if !lent {
		local, err := l.localAdmissions()
		if err != nil {
			return nil, err
		}
		return local.PendingInputAdmissions(sessionID)
	}
	reply, err := l.call(record, ledgerPendingAdmissions, ledgerArgs{SessionID: sessionID})
	return reply.Admissions, err
}

func (l *ledgerRouter) ResolveInputAdmission(resolution watcher.InputAdmissionResolution) (watcher.InputAdmission, error) {
	record, lent := l.owner(resolution.SessionID)
	if !lent {
		local, err := l.localAdmissions()
		if err != nil {
			return watcher.InputAdmission{}, err
		}
		return local.ResolveInputAdmission(resolution)
	}
	admission, _, err := l.admission(record, ledgerResolveAdmission, ledgerArgs{SessionID: resolution.SessionID, Resolution: &resolution})
	return admission, err
}

func (l *ledgerRouter) AbortInputAdmission(sessionID, proposedTurnID, receipt, payloadSHA256 string) (watcher.InputAdmission, error) {
	record, lent := l.owner(sessionID)
	if !lent {
		local, err := l.localAdmissions()
		if err != nil {
			return watcher.InputAdmission{}, err
		}
		return local.AbortInputAdmission(sessionID, proposedTurnID, receipt, payloadSHA256)
	}
	admission, _, err := l.admission(record, ledgerAbortAdmission, ledgerArgs{SessionID: sessionID, ProposedTurnID: proposedTurnID, Receipt: receipt, PayloadSHA256: payloadSHA256})
	return admission, err
}

func (l *ledgerRouter) MarkInputAdmissionAmbiguous(sessionID, proposedTurnID, reason string) error {
	record, lent := l.owner(sessionID)
	if !lent {
		local, ok := l.local.(watcher.InputAdmissionAmbiguityLedger)
		if !ok {
			return watcher.ErrDelegatedInputAdmissionUnavailable
		}
		return local.MarkInputAdmissionAmbiguous(sessionID, proposedTurnID, reason)
	}
	_, err := l.call(record, ledgerMarkAmbiguous, ledgerArgs{SessionID: sessionID, ProposedTurnID: proposedTurnID, Reason: reason})
	return err
}

func (l *ledgerRouter) AbortUnmarkedInputAdmission(candidate watcher.InputAdmission) error {
	record, lent := l.owner(candidate.SessionID)
	if !lent {
		local, ok := l.local.(watcher.UnmarkedInputAdmissionLedger)
		if !ok {
			return watcher.ErrDelegatedInputAdmissionUnavailable
		}
		return local.AbortUnmarkedInputAdmission(candidate)
	}
	_, err := l.call(record, ledgerAbortUnmarked, ledgerArgs{SessionID: candidate.SessionID, Admission: &candidate})
	return err
}

func (l *ledgerRouter) MarkInputAdmissionTransportStarted(sessionID, turnID string) error {
	record, lent := l.owner(sessionID)
	if !lent {
		local, ok := l.local.(watcher.InputAdmissionTransportLedger)
		if !ok {
			return nil
		}
		return local.MarkInputAdmissionTransportStarted(sessionID, turnID)
	}
	_, err := l.call(record, ledgerTransportStarted, ledgerArgs{SessionID: sessionID, TurnID: turnID})
	return err
}

func (l *ledgerRouter) TurnRecoveries(sessionID, turnID string) (string, []watcher.TurnRecovery, bool, error) {
	record, lent := l.owner(sessionID)
	if !lent {
		local, ok := l.local.(watcher.TurnRecoveryLedger)
		if !ok {
			return "", nil, false, nil
		}
		return local.TurnRecoveries(sessionID, turnID)
	}
	reply, err := l.call(record, ledgerTurnRecoveries, ledgerArgs{SessionID: sessionID, TurnID: turnID})
	return reply.WorkID, reply.Recoveries, reply.Found, err
}

func (l *ledgerRouter) RecordTurnRecovery(recovery watcher.TurnRecovery) error {
	record, lent := l.owner(recovery.SessionID)
	if !lent {
		local, ok := l.local.(watcher.TurnRecoveryLedger)
		if !ok {
			return nil
		}
		return local.RecordTurnRecovery(recovery)
	}
	_, err := l.call(record, ledgerRecordRecovery, ledgerArgs{SessionID: recovery.SessionID, Recovery: &recovery})
	return err
}

func (l *ledgerRouter) EscalateStalledTurn(stall watcher.TurnStall) error {
	record, lent := l.owner(stall.SessionID)
	if !lent {
		local, ok := l.local.(watcher.TurnRecoveryLedger)
		if !ok {
			return nil
		}
		return local.EscalateStalledTurn(stall)
	}
	_, err := l.call(record, ledgerEscalateStall, ledgerArgs{SessionID: stall.SessionID, Stall: &stall})
	return err
}

func (l *ledgerRouter) PlanAgentRelaunch(end watcher.AgentEnd) (watcher.AgentRelaunchPlan, error) {
	record, lent := l.owner(end.SessionID)
	if !lent {
		local, ok := l.local.(watcher.AgentRelaunchLedger)
		if !ok {
			return watcher.AgentRelaunchPlan{}, nil
		}
		return local.PlanAgentRelaunch(end)
	}
	reply, err := l.call(record, ledgerPlanRelaunch, ledgerArgs{SessionID: end.SessionID, End: &end})
	if err != nil || reply.Plan == nil {
		// No relaunch without the owner's word: starting the agent again could
		// repeat what it did.
		return watcher.AgentRelaunchPlan{}, err
	}
	return *reply.Plan, nil
}

func (l *ledgerRouter) RecordAgentRelaunch(relaunch watcher.AgentRelaunch) error {
	record, lent := l.owner(relaunch.SessionID)
	if !lent {
		local, ok := l.local.(watcher.AgentRelaunchLedger)
		if !ok {
			return nil
		}
		return local.RecordAgentRelaunch(relaunch)
	}
	_, err := l.call(record, ledgerRecordRelaunch, ledgerArgs{SessionID: relaunch.SessionID, Relaunch: &relaunch})
	return err
}

func (l *ledgerRouter) ReportAgentEnd(end watcher.AgentEnd, plan watcher.AgentRelaunchPlan) (bool, error) {
	record, lent := l.owner(end.SessionID)
	if !lent {
		local, ok := l.local.(watcher.AgentRelaunchLedger)
		if !ok {
			return false, nil
		}
		return local.ReportAgentEnd(end, plan)
	}
	reply, err := l.call(record, ledgerReportAgentEnd, ledgerArgs{SessionID: end.SessionID, End: &end, Plan: &plan})
	return reply.Found, err
}

func (l *ledgerRouter) ActiveWorkOfSession(sessionID string) (string, bool) {
	record, lent := l.owner(sessionID)
	if !lent {
		local, ok := l.local.(watcher.SessionWorkLedger)
		if !ok {
			return "", false
		}
		return local.ActiveWorkOfSession(sessionID)
	}
	reply, err := l.call(record, ledgerActiveWorkOfSession, ledgerArgs{SessionID: sessionID})
	if err != nil {
		return "", false
	}
	return reply.WorkID, reply.Found
}
