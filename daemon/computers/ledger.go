package computers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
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
	ledgerUnavailableSentence  = "the computer that owns this Worker is not connected"
	ledgerSlowSentence         = "the computer that owns this Worker did not answer in time"
	ledgerUnknownMethodMessage = "unknown ledger call"
)

var (
	ledgerCallTimeout = 15 * time.Second
	// ledgerAdmissionTimeout bounds a call about an input being handed over.
	// The owner waits minutes for that input (it sent it), and its ledger can
	// be busy for longer than ledgerCallTimeout; giving up sooner would turn
	// a slow answer into an input that was definitely not submitted.
	ledgerAdmissionTimeout = 60 * time.Second
	// factRetryEvery is how often facts kept for an owner that is connected
	// but did not answer in time are told again.
	factRetryEvery = 5 * time.Second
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

// applyLedger runs one ledger call on the owner. check is given every Session
// and Work the call names; it refuses any that is not the caller's.
func applyLedger(ledger watcher.TurnLedger, method string, raw json.RawMessage, check func(sessions, works []string) error) (any, error) {
	var a ledgerArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}
	var sessions, works []string
	for _, id := range sessionIDs(a) {
		if id = strings.TrimSpace(id); id != "" {
			sessions = append(sessions, id)
		}
	}
	for _, id := range fieldValues(a, "WorkID") {
		if id = strings.TrimSpace(id); id != "" {
			works = append(works, id)
		}
	}
	if len(sessions) == 0 {
		return nil, CodedError("not_found", "the ledger call names no Worker")
	}
	if err := check(sessions, works); err != nil {
		return nil, err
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
			if a.End.Runner == nil {
				// Mewla there predates completing the launch itself: it would
				// start the agent without its Worker environment.
				return nil, CodedError("outdated", "the computer that runs this Worker needs a newer Mewla to start its agent again")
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

// call asks the owner. A computer that is not connected cannot be asked: a
// read fails (the watcher holds the Session as it is and asks again), a fact
// waits here in order (queueable) and the caller gets queued=true.
func (l *ledgerRouter) call(record lentSession, method string, args ledgerArgs) (ledgerReply, error) {
	reply, _, err := l.callOrQueue(record, method, args, false)
	return reply, err
}

// fact sends a ledger fact, or keeps it here, in order, while the owner
// cannot be told. Facts carry deterministic ids, so one that reached the owner
// before the channel dropped is a no-op when it arrives again.
func (l *ledgerRouter) fact(record lentSession, method string, args ledgerArgs) (ledgerReply, bool, error) {
	return l.callOrQueue(record, method, args, true)
}

func (l *ledgerRouter) callOrQueue(record lentSession, method string, args ledgerArgs, queueable bool) (ledgerReply, bool, error) {
	raw, err := json.Marshal(swapIDs(args, record.Session, record.ID))
	if err != nil {
		return ledgerReply{}, false, err
	}
	lends := l.m.lends(record.ID)
	if !lends && !queueable {
		return ledgerReply{}, false, fmt.Errorf("%s: it may not work with this computer now", ledgerUnavailableSentence)
	}
	if queueable && (!lends || l.m.factsWaiting(record.PeerKey)) {
		// Earlier facts are still waiting: this one goes behind them.
		return ledgerReply{}, true, l.m.queueFact(record, method, raw)
	}
	timeout := ledgerCallTimeout
	if admissionCall(method) {
		timeout = ledgerAdmissionTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var reply ledgerReply
	if err := l.m.Call(ctx, record.PeerKey, methodLedger, ledgerCall{Method: method, Args: raw}, &reply); err != nil {
		if IsOffline(err) || errors.Is(err, context.DeadlineExceeded) {
			if queueable {
				return ledgerReply{}, true, l.m.queueFact(record, method, raw)
			}
			if online, _ := l.m.Online(record.PeerKey); online {
				return ledgerReply{}, false, fmt.Errorf("%s (%s): %w", ledgerSlowSentence, timeout, err)
			}
			return ledgerReply{}, false, fmt.Errorf("%s: %w", ledgerUnavailableSentence, err)
		}
		return ledgerReply{}, false, err
	}
	reply = swapIDs(reply, record.ID, record.Session)
	if reply.Snapshot != nil {
		l.m.noteSnapshot(record.ID, *reply.Snapshot)
	}
	if reply.Fault != "" {
		return reply, false, errors.New(reply.Fault)
	}
	return reply, false, nil
}

// admissionCall reports whether a ledger method is made only while handing
// an input over, which its sender waits for. Pending, resolve and ambiguity
// calls are also made by the watcher's own sweeps, which must not stall a
// minute on a busy owner; they keep ledgerCallTimeout.
func admissionCall(method string) bool {
	switch method {
	case ledgerPrepareAdmission, ledgerAdmission, ledgerAbortAdmission, ledgerAbortUnmarked, ledgerTransportStarted:
		return true
	}
	return false
}

func (l *ledgerRouter) Turn(sessionID string) (watcher.TurnSnapshot, bool, error) {
	record, lent := l.owner(sessionID)
	if !lent {
		return l.local.Turn(sessionID)
	}
	reply, err := l.call(record, ledgerTurn, ledgerArgs{SessionID: sessionID})
	if err != nil {
		// While the owner cannot be asked, the turn is what it last said,
		// with the facts kept here still to come.
		if snapshot, ok := l.m.lastSnapshot(record.ID); ok {
			snapshot.SessionID = sessionID
			return snapshot, true, nil
		}
		return watcher.TurnSnapshot{}, false, err
	}
	if reply.Snapshot == nil {
		return watcher.TurnSnapshot{}, false, nil
	}
	return *reply.Snapshot, reply.Found, nil
}

func (l *ledgerRouter) ApplyTurnFact(fact watcher.TurnFact) (watcher.TurnSnapshot, bool, error) {
	record, lent := l.owner(fact.SessionID)
	if !lent {
		return l.local.ApplyTurnFact(fact)
	}
	reply, queued, err := l.fact(record, ledgerApplyFact, ledgerArgs{SessionID: fact.SessionID, Fact: &fact})
	if queued || err != nil || reply.Snapshot == nil {
		snapshot, _ := l.m.lastSnapshot(record.ID)
		snapshot.SessionID = fact.SessionID
		return snapshot, false, err
	}
	return *reply.Snapshot, reply.Changed, nil
}

func (l *ledgerRouter) ApplyDelegatedTurnProgress(fact watcher.TurnFact) (watcher.TurnProgressResult, error) {
	record, lent := l.owner(fact.SessionID)
	if !lent {
		return l.local.ApplyDelegatedTurnProgress(fact)
	}
	reply, queued, err := l.fact(record, ledgerDelegatedProgress, ledgerArgs{SessionID: fact.SessionID, Fact: &fact})
	if queued && err == nil {
		snapshot, _ := l.m.lastSnapshot(record.ID)
		snapshot.SessionID = fact.SessionID
		notice := fmt.Sprintf("%s is not connected now; this report is kept here and reaches it, in order, when it is back. Keep working.", l.m.PeerName(record.PeerKey))
		if online, _ := l.m.Online(record.PeerKey); online {
			notice = fmt.Sprintf("%s is slow to answer now; this report is kept here and reaches it, in order, in a few seconds. Keep working.", l.m.PeerName(record.PeerKey))
		}
		return watcher.TurnProgressResult{
			Turn: snapshot, Owned: true, Matched: true, CurrentTurnID: fact.TurnID,
			Notice: notice,
		}, nil
	}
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
	_, _, err := l.fact(record, ledgerMarkAmbiguous, ledgerArgs{SessionID: sessionID, ProposedTurnID: proposedTurnID, Reason: reason})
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
	_, _, err := l.fact(record, ledgerTransportStarted, ledgerArgs{SessionID: sessionID, TurnID: turnID})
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
	_, _, err := l.fact(record, ledgerRecordRecovery, ledgerArgs{SessionID: recovery.SessionID, Recovery: &recovery})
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
	_, _, err := l.fact(record, ledgerEscalateStall, ledgerArgs{SessionID: stall.SessionID, Stall: &stall})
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
	starter, ok := l.local.(watcher.AgentStarter)
	if !ok {
		return watcher.AgentRelaunchPlan{}, nil
	}
	runner := starter.AgentRunner(record.Command, end)
	end.Runner = &runner
	reply, err := l.callNow(record, ledgerPlanRelaunch, ledgerArgs{SessionID: end.SessionID, End: &end})
	if ownerAway(err) {
		// No relaunch without the owner's word: starting the agent again could
		// repeat what it did. The end is held and the owner asked again, so an
		// owner away for a minute does not lose the Worker.
		owner := l.m.PeerName(record.PeerKey)
		return watcher.AgentRelaunchPlan{
			Action: watcher.AgentEndWait,
			Words:  "The agent " + end.Cause() + "; it is started again once " + owner + ", whose Worker it is, answers.",
			Line:   "Waiting for " + owner,
		}, nil
	}
	if err != nil || reply.Plan == nil {
		return watcher.AgentRelaunchPlan{}, err
	}
	plan := *reply.Plan
	if plan.Action != watcher.AgentEndRelaunch {
		return plan, nil
	}
	// The owner decided; what runs is what this computer started, with this
	// computer's own environment and still marked as the owner's.
	plan.Name, plan.Cwd = record.Name, record.Cwd
	plan = starter.LaunchAgain(plan, record.Command, end)
	if plan.Action == watcher.AgentEndRelaunch {
		if plan.Env == nil {
			plan.Env = map[string]string{}
		}
		plan.Env[PeerCallerEnv] = PeerCaller(l.m.PeerName(record.PeerKey))
	}
	return plan, nil
}

// callNow is call for what the watcher's own poll asks about an ended agent
// and asks again soon. With the link down it fails at once, where a call waits
// for the redial, which several ended agents would each add to the poll. So it
// does while facts wait for the owner: one may be that agent's own done, and
// without it the owner would have a finished task carried on.
func (l *ledgerRouter) callNow(record lentSession, method string, args ledgerArgs) (ledgerReply, error) {
	if online, seen := l.m.Online(record.PeerKey); !online || l.m.factsWaiting(record.PeerKey) {
		return ledgerReply{}, &OfflineError{Name: l.m.PeerName(record.PeerKey), Since: seen}
	}
	return l.call(record, method, args)
}

// ownerAway reports whether a ledger call failed only because the owner could
// not be asked now, not because it answered.
func ownerAway(err error) bool {
	return err != nil && (IsOffline(err) || errors.Is(err, context.DeadlineExceeded))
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
	_, _, err := l.fact(record, ledgerRecordRelaunch, ledgerArgs{SessionID: relaunch.SessionID, Relaunch: &relaunch})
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
	// Not kept for an owner that is away: the watcher asks until it is told,
	// and every ask would be kept.
	reply, err := l.callNow(record, ledgerReportAgentEnd, ledgerArgs{SessionID: end.SessionID, End: &end, Plan: &plan})
	if ownerAway(err) {
		return false, nil
	}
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

// queuedFact is a ledger fact of a lent Session that waits for its owner.
type queuedFact struct {
	PeerKey  string          `json:"peer_key"`
	Worker   string          `json:"worker"`
	Method   string          `json:"method"`
	Args     json.RawMessage `json:"args"`
	QueuedAt time.Time       `json:"queued_at"`
}

// maxQueuedFacts bounds what waits for one owner; beyond it the oldest
// running-state facts would be the least useful, but nothing is dropped
// silently: the queue refuses and the watcher sees the error.
const maxQueuedFacts = 5000

func (m *Manager) factsWaiting(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, fact := range m.state.Facts {
		if fact.PeerKey == key {
			return true
		}
	}
	return false
}

func (m *Manager) queueFact(record lentSession, method string, raw json.RawMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.state.Facts) >= maxQueuedFacts {
		return fmt.Errorf("%s: %d facts already wait for it", ledgerUnavailableSentence, len(m.state.Facts))
	}
	m.state.Facts = append(m.state.Facts, queuedFact{PeerKey: record.PeerKey, Worker: record.ID, Method: method, Args: raw, QueuedAt: time.Now().UTC()})
	return saveState(m.dir, m.state)
}

// factLoop tells an owner the facts that wait for it while its channel is
// up: at once when the channel opens, then again every factRetryEvery while
// any wait. A fact also waits when the owner was connected but did not answer
// in time, and every later fact goes behind it, so waiting for the next
// channel would hold that Worker's reports until the link drops.
func (m *Manager) factLoop(ctx context.Context, key string) {
	m.flushFacts(ctx, key)
	go m.resyncLent(key)
	ticker := time.NewTicker(factRetryEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if m.factsWaiting(key) {
			m.flushFacts(ctx, key)
		}
	}
}

// flushFacts tells an owner the facts that waited for it, oldest first, and
// stops at the first it cannot tell. A fact the owner refuses is dropped with
// a log line: its turn moved on there. One the owner applied but answered too
// late is told again, a no-op there: facts carry deterministic ids.
func (m *Manager) flushFacts(ctx context.Context, key string) {
	for ctx.Err() == nil {
		m.mu.Lock()
		if !m.holdsLocked(key) {
			m.mu.Unlock()
			return // they wait for the yes as for the computer
		}
		index := -1
		for i, fact := range m.state.Facts {
			if fact.PeerKey == key {
				index = i
				break
			}
		}
		if index < 0 {
			m.mu.Unlock()
			return
		}
		fact := m.state.Facts[index]
		m.mu.Unlock()
		// Nobody waits on a kept fact, so the owner gets the long deadline:
		// a short one under the load that made it wait would only send it
		// again and again, each time adding to that load.
		callCtx, cancel := context.WithTimeout(ctx, ledgerAdmissionTimeout)
		var reply ledgerReply
		err := m.Call(callCtx, key, methodLedger, ledgerCall{Method: fact.Method, Args: fact.Args}, &reply)
		cancel()
		if err != nil && (ctx.Err() != nil || IsOffline(err) || errors.Is(err, context.DeadlineExceeded)) {
			return
		}
		if err == nil && reply.Fault != "" {
			err = errors.New(reply.Fault)
		}
		if err != nil {
			logger.Warn("computer refused a kept fact of a Worker", applog.Computer(m.PeerName(key)), "method", fact.Method, "worker", fact.Worker, applog.Err(err))
		}
		if reply.Snapshot != nil {
			m.noteSnapshot(fact.Worker, *reply.Snapshot)
		}
		m.mu.Lock()
		for i := range m.state.Facts {
			if m.state.Facts[i].PeerKey == key && m.state.Facts[i].Worker == fact.Worker && m.state.Facts[i].QueuedAt.Equal(fact.QueuedAt) && m.state.Facts[i].Method == fact.Method {
				m.state.Facts = append(m.state.Facts[:i:i], m.state.Facts[i+1:]...)
				break
			}
		}
		m.saveLocked()
		m.mu.Unlock()
	}
}

func (m *Manager) noteSnapshot(worker string, snapshot watcher.TurnSnapshot) {
	m.snapMu.Lock()
	defer m.snapMu.Unlock()
	if m.snapshots == nil {
		m.snapshots = map[string]watcher.TurnSnapshot{}
	}
	m.snapshots[worker] = snapshot
}

func (m *Manager) lastSnapshot(worker string) (watcher.TurnSnapshot, bool) {
	m.snapMu.Lock()
	defer m.snapMu.Unlock()
	snapshot, ok := m.snapshots[worker]
	return snapshot, ok
}
