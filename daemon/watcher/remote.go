package watcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// A remote Session is one of this computer's Workers that runs on another
// computer (daemon/computers). The other computer's watcher runs it: it
// classifies its screen, reads its agent's transcript and pastes its input,
// because those are files and processes there. This watcher keeps a copy of
// its projection, publishes its events as its own, and hands every action on
// it to the other computer. Brain, the control socket and the app use the
// same methods for it as for a local Session; nothing above the watcher
// knows where a Session runs except by asking WorkerComputer.
//
// A remote Session that cannot be asked (the other computer is asleep or off
// the network) is never reported absent: presence is unknown, input is not
// submitted, and every predicate answers its conservative value.

// RemoteSessions reaches the other computers' Sessions. Invoke runs method on
// the Session there and fills reply; its error is transport only (the
// computer is not connected, the call was refused there): what the method
// itself answered comes back in reply.Fault.
type RemoteSessions interface {
	Owns(sessionID string) bool
	Invoke(sessionID, method string, args RemoteArgs, reply *RemoteReply) error
}

// RemoteCallSent is implemented by a transport error whose call may have
// reached the other computer before the channel dropped: an input it carried
// is then of unknown outcome, never "not submitted".
type RemoteCallSent interface {
	RemoteCallSent() bool
}

// Remote methods. The receiving computer serves exactly these on a Session it
// runs for the caller (ServeRemote).
const (
	RemoteCapture                = "capture"
	RemoteSendKey                = "send_key"
	RemoteSendAction             = "send_action"
	RemoteSendInput              = "send_input"
	RemoteSendInputReceipt       = "send_input_receipt"
	RemoteSendInputReceiptReady  = "send_input_receipt_ready"
	RemoteInputReceipt           = "input_receipt"
	RemoteSendInputReady         = "send_input_ready"
	RemoteSubmitDelegated        = "submit_delegated"
	RemoteSubmitDelegatedReady   = "submit_delegated_ready"
	RemoteSubmitDelegatedWork    = "submit_delegated_work"
	RemoteKill                   = "kill"
	RemoteKillCompleted          = "kill_completed"
	RemoteKillResting            = "kill_resting"
	RemoteReclaimIdle            = "reclaim_idle"
	RemoteProbe                  = "probe"
	RemoteAbsence                = "absence"
	RemoteProviderEvidence       = "provider_evidence"
	RemoteProviderTranscript     = "provider_transcript"
	RemoteOwnedGeneration        = "owned_generation"
	RemoteDelegatedControl       = "delegated_control"
	RemoteReclaimed              = "reclaimed"
	RemoteExited                 = "exited"
	RemoteExitReport             = "exit_report"
	RemoteProgressStatus         = "progress_status"
	RemoteTurnActive             = "turn_active"
	RemoteIdleAtPrompt           = "idle_at_prompt"
	RemoteSettledIdle            = "settled_idle"
	RemoteBackgroundWait         = "background_wait"
	RemoteShowsWorking           = "shows_working"
	RemotePromptFiled            = "prompt_filed"
	RemoteLeftBehind             = "left_behind"
	RemoteCurrentPrompt          = "current_prompt"
	RemoteAnswerPrompt           = "answer_prompt"
	RemoteAnswerPromptText       = "answer_prompt_text"
	RemoteAnswerClaudeChoice     = "answer_claude_choice"
	RemoteOpenPromptTurn         = "open_prompt_turn"
	RemoteRebindProjection       = "rebind_projection"
	RemoteReportProgress         = "report_progress"
	RemoteRewind                 = "rewind"
	RemoteProviderCommand        = "provider_command"
	RemoteWorker                 = "worker"
	RemoteReleaseProcess         = "release_process"
	remoteInputReadyNoBudget     = time.Duration(0)
	remoteSlowCall               = 3 * time.Minute
	remoteQuickCall              = 20 * time.Second
	remoteUnavailableExplanation = "on another computer that is not connected now"
)

// RemoteArgs carries one method's arguments; each method reads its own.
type RemoteArgs struct {
	Command    string                     `json:"command,omitempty"`
	Text       string                     `json:"text,omitempty"`
	Receipt    string                     `json:"receipt,omitempty"`
	Generation string                     `json:"generation,omitempty"`
	Key        string                     `json:"key,omitempty"`
	Action     string                     `json:"action,omitempty"`
	WorkID     string                     `json:"work_id,omitempty"`
	TurnID     string                     `json:"turn_id,omitempty"`
	PromptID   string                     `json:"prompt_id,omitempty"`
	Purpose    string                     `json:"purpose,omitempty"`
	PurposeID  string                     `json:"purpose_id,omitempty"`
	Number     int                        `json:"number,omitempty"`
	PID        int                        `json:"pid,omitempty"`
	At         time.Time                  `json:"at,omitempty"`
	Budget     time.Duration              `json:"budget,omitempty"`
	Questions  []ClaudeChoiceQuestion     `json:"questions,omitempty"`
	Answers    []ClaudeChoiceAnswer       `json:"answers,omitempty"`
	Rewind     *MessageRewindRequest      `json:"rewind,omitempty"`
	Progress   *classifier.WorkerProgress `json:"progress,omitempty"`
}

// RemoteReply carries one method's answer.
type RemoteReply struct {
	Fault       *RemoteFault                 `json:"fault,omitempty"`
	OK          bool                         `json:"ok,omitempty"`
	Text        string                       `json:"text,omitempty"`
	At          time.Time                    `json:"at,omitempty"`
	Input       *InputResult                 `json:"input,omitempty"`
	Generation  *OwnedGeneration             `json:"generation,omitempty"`
	Presence    SessionPresence              `json:"presence,omitempty"`
	Observation *ProviderActivityObservation `json:"observation,omitempty"`
	Worker      *classifier.Worker           `json:"worker,omitempty"`
	Prompt      *classifier.Prompt           `json:"prompt,omitempty"`
	Exit        *SessionExit                 `json:"exit,omitempty"`
}

// RemoteFault is an error the method answered with, kept recognizable: the
// sentinel it wraps and, for input, its submission outcome.
type RemoteFault struct {
	Message  string       `json:"message"`
	Sentinel string       `json:"sentinel,omitempty"`
	Input    *InputResult `json:"input,omitempty"`
}

// remoteSentinels are the errors callers test with errors.Is; a remote
// answer keeps them.
var remoteSentinels = map[string]error{
	"prompt_gone":             ErrPromptGone,
	"prompt_open":             ErrPromptOpen,
	"session_host_gone":       ErrSessionHostGone,
	"session_not_idle":        ErrSessionNotIdle,
	"admission_unavailable":   ErrDelegatedInputAdmissionUnavailable,
	"receipt_other_input":     ErrReceiptBelongsToDifferentInput,
	"input_not_ready":         ErrWorkerInputNotReady,
	"ownership_probe":         ErrOwnershipProbeUnavailable,
	"unowned":                 ErrUnownedSession,
	"reclaimed":               ErrSessionReclaimed,
	"ended":                   ErrSessionEnded,
	"not_owned_delegated":     ErrNotOwnedDelegatedWorker,
	"generation_mismatch":     ErrOwnedGenerationMismatch,
	"claude_choice_gone":      ErrClaudeChoiceGone,
	"claude_choice_refused":   ErrClaudeChoiceRefused,
	"completed_generation":    ErrCompletedSessionGenerationChanged,
	"provider_command":        ErrProviderCommandRefused,
	"rewind_refused":          ErrMessageRewindRefused,
	"rewind_input_not_clean":  ErrMessageRewindInputNotClean,
	"delegated_resource_left": ErrDelegatedResourceRelease,
}

// remoteSentinelOrder checks the more specific sentinels first.
var remoteSentinelOrder = []string{
	"claude_choice_gone", "prompt_gone", "prompt_open", "session_host_gone", "session_not_idle",
	"admission_unavailable", "receipt_other_input", "input_not_ready", "ownership_probe", "unowned",
	"reclaimed", "ended", "not_owned_delegated", "generation_mismatch", "claude_choice_refused",
	"completed_generation", "provider_command", "rewind_input_not_clean", "rewind_refused",
	"delegated_resource_left",
}

// EncodeRemoteFault keeps what a caller needs of err across the channel.
func EncodeRemoteFault(err error) *RemoteFault {
	if err == nil {
		return nil
	}
	fault := &RemoteFault{Message: err.Error()}
	for _, name := range remoteSentinelOrder {
		if errors.Is(err, remoteSentinels[name]) {
			fault.Sentinel = name
			break
		}
	}
	var submission *InputSubmissionError
	if errors.As(err, &submission) {
		result := submission.Result
		fault.Input = &result
	}
	return fault
}

// remoteError is a method's error answered by the other computer.
type remoteError struct {
	message  string
	sentinel error
	input    *InputSubmissionError
}

func (e *remoteError) Error() string { return e.message }

func (e *remoteError) Unwrap() []error {
	var out []error
	if e.sentinel != nil {
		out = append(out, e.sentinel)
	}
	if e.input != nil {
		out = append(out, e.input)
	}
	return out
}

// Err turns a fault back into an error that matches what the method returned
// there.
func (f *RemoteFault) Err() error {
	if f == nil {
		return nil
	}
	out := &remoteError{message: f.Message, sentinel: remoteSentinels[f.Sentinel]}
	if f.Input != nil {
		out.input = &InputSubmissionError{Result: *f.Input, Cause: errors.New(f.Message)}
	}
	return out
}

// SetRemoteSessions lets this watcher run Sessions on other computers.
func (w *Watcher) SetRemoteSessions(remote RemoteSessions) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.remote = remote
	if w.remoteWorkers == nil {
		w.remoteWorkers = map[string]*classifier.Worker{}
	}
}

// remoteFor returns the transport for a Session on another computer.
func (w *Watcher) remoteFor(sessionID string) (RemoteSessions, bool) {
	if w == nil {
		return nil, false
	}
	w.mu.RLock()
	remote := w.remote
	w.mu.RUnlock()
	sessionID = strings.TrimSpace(sessionID)
	if remote == nil || sessionID == "" || !remote.Owns(sessionID) {
		return nil, false
	}
	return remote, true
}

// IsRemote reports whether sessionID runs on another computer.
func (w *Watcher) IsRemote(sessionID string) bool {
	_, ok := w.remoteFor(sessionID)
	return ok
}

// invokeRemote runs one method there; a transport failure becomes err, a
// method error becomes reply.Fault's error.
func (w *Watcher) invokeRemote(remote RemoteSessions, sessionID, method string, args RemoteArgs) (RemoteReply, error) {
	var reply RemoteReply
	if err := remote.Invoke(strings.TrimSpace(sessionID), method, args, &reply); err != nil {
		return RemoteReply{}, err
	}
	return reply, reply.Fault.Err()
}

// remoteInputError says what an input that could not be handed over is: not
// submitted when it never left this computer, of unknown outcome when the
// channel dropped after it did.
func remoteInputError(receipt string, err error) (InputResult, error) {
	var sent RemoteCallSent
	if errors.As(err, &sent) && sent.RemoteCallSent() {
		result := InputResult{Outcome: InputAmbiguous, Receipt: receipt}
		return result, &InputSubmissionError{Result: result, Cause: err}
	}
	result := InputResult{Outcome: InputNotSubmitted, Receipt: receipt}
	return result, &InputSubmissionError{Result: result, Cause: err}
}

// remoteInput runs an input method there.
func (w *Watcher) remoteInput(remote RemoteSessions, sessionID, method, receipt string, args RemoteArgs) (InputResult, error) {
	var reply RemoteReply
	if err := remote.Invoke(strings.TrimSpace(sessionID), method, args, &reply); err != nil {
		return remoteInputError(receipt, err)
	}
	result := InputResult{Outcome: InputNotSubmitted, Receipt: receipt}
	if reply.Input != nil {
		result = *reply.Input
	} else if reply.Fault == nil {
		result.Outcome = InputAccepted
	}
	return result, reply.Fault.Err()
}

func (w *Watcher) remoteBool(remote RemoteSessions, sessionID, method string, args RemoteArgs, offline bool) bool {
	reply, err := w.invokeRemote(remote, sessionID, method, args)
	if err != nil {
		return offline
	}
	return reply.OK
}

// ApplyRemoteEvent takes an event of a remote Session (its id already this
// computer's) into the projection and publishes it as this watcher's own.
func (w *Watcher) ApplyRemoteEvent(event SessionEvent) {
	id := strings.TrimSpace(event.WorkerID)
	if id == "" {
		return
	}
	w.eventMu.Lock()
	defer w.eventMu.Unlock()
	w.mu.Lock()
	if w.remoteWorkers == nil {
		w.remoteWorkers = map[string]*classifier.Worker{}
	}
	switch {
	case event.Type == "worker_removed":
		if event.Worker == nil {
			// As last known: what is told to apps and Brain names it by this.
			event.Worker = cloneWorker(w.remoteWorkers[id])
		}
		delete(w.remoteWorkers, id)
	case event.Worker != nil:
		worker := cloneWorker(event.Worker)
		worker.ID = id
		if worker.Note == "" {
			// A computer from before Note sends its runtime note as the summary.
			worker.SetSummary(worker.Summary, "")
		}
		w.remoteWorkers[id] = worker
		event.Worker = cloneWorker(worker)
	}
	w.mu.Unlock()
	w.publish(event)
}

// ForgetRemote drops a remote Session from the projection, as when its
// computer is removed.
func (w *Watcher) ForgetRemote(sessionID string) {
	w.ApplyRemoteEvent(SessionEvent{Type: "worker_removed", WorkerID: sessionID})
}

// remoteWorker returns the projection of a remote Session.
func (w *Watcher) remoteWorkerLocked(id string) (*classifier.Worker, bool) {
	worker, ok := w.remoteWorkers[id]
	return worker, ok
}

// ServeRemote runs method for another computer on a Session this watcher
// runs (sessionID is this computer's own id). Its errors are the method's own
// and travel in the reply.
func (w *Watcher) ServeRemote(sessionID, method string, raw json.RawMessage) RemoteReply {
	var args RemoteArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return RemoteReply{Fault: &RemoteFault{Message: "damaged request: " + err.Error()}}
		}
	}
	reply, err := w.serveRemote(sessionID, method, args)
	if err != nil {
		reply.Fault = EncodeRemoteFault(err)
	}
	return reply
}

func (w *Watcher) serveRemote(id, method string, a RemoteArgs) (RemoteReply, error) {
	var r RemoteReply
	var err error
	input := func(result InputResult, e error) (RemoteReply, error) {
		r.Input = &result
		return r, e
	}
	switch method {
	case RemoteCapture:
		r.Text, err = w.CapturePaneContent(id)
	case RemoteSendKey:
		err = w.SendKey(id, a.Key)
	case RemoteSendAction:
		err = w.SendAction(id, a.Action)
	case RemoteSendInput:
		err = w.SendInput(id, a.Text)
	case RemoteSendInputReceipt:
		return input(w.SendInputWithReceiptResult(id, a.Text, a.Receipt))
	case RemoteSendInputReceiptReady:
		var owned OwnedGeneration
		var result InputResult
		result, owned, err = w.SendInputWithReceiptWhenReadyResult(id, a.Command, a.Text, func(g OwnedGeneration) string {
			if a.Generation != "" && g.PaneGeneration != a.Generation {
				return ""
			}
			return a.Receipt
		})
		r.Input, r.Generation = &result, &owned
	case RemoteInputReceipt:
		var result InputResult
		result, r.OK, err = w.InputReceiptResult(id, a.Receipt)
		r.Input = &result
	case RemoteSendInputReady:
		if a.Budget > remoteInputReadyNoBudget {
			err = w.SendInputWhenReadyBudgeted(id, a.Command, a.Text, a.Budget)
		} else {
			err = w.SendInputWhenReady(id, a.Command, a.Text)
		}
	case RemoteSubmitDelegated:
		return input(w.SubmitDelegatedInput(id, a.Text, a.TurnID, a.At))
	case RemoteSubmitDelegatedReady:
		if a.Budget > remoteInputReadyNoBudget {
			return input(w.SubmitDelegatedInputWhenReadyBudgeted(id, a.Command, a.Text, a.WorkID, a.TurnID, a.At, a.Budget))
		}
		return input(w.SubmitDelegatedInputWhenReady(id, a.Command, a.Text, a.WorkID, a.TurnID, a.At))
	case RemoteSubmitDelegatedWork:
		return input(w.SubmitDelegatedWorkInput(id, a.Text, a.WorkID, a.TurnID, a.Purpose, a.PurposeID, a.At))
	case RemoteKill:
		err = w.KillSession(id)
	case RemoteKillCompleted:
		err = w.KillCompletedSession(id, a.TurnID)
	case RemoteKillResting:
		err = w.KillRestingSession(id, a.TurnID)
	case RemoteReclaimIdle:
		err = w.ReclaimIdleSession(id)
	case RemoteProbe:
		r.Presence, err = w.ProbeSession(id)
	case RemoteAbsence:
		r.OK, err = w.ResolveDelegatedAbsence(id)
	case RemoteProviderEvidence:
		var observation ProviderActivityObservation
		observation, r.OK, err = w.ProbeProviderEvidence(id)
		r.Observation = &observation
	case RemoteProviderTranscript:
		var observation ProviderActivityObservation
		observation, r.OK = w.ProbeProviderTranscript(id)
		r.Observation = &observation
	case RemoteOwnedGeneration, RemoteDelegatedControl:
		var owned OwnedGeneration
		if method == RemoteOwnedGeneration {
			owned, err = w.ResolveOwnedGeneration(id)
		} else {
			owned, err = w.ResolveDelegatedControl(id)
		}
		r.Generation = &owned
	case RemoteReclaimed:
		r.OK = w.SessionReclaimed(id)
	case RemoteExited:
		r.OK = w.SessionExited(id)
	case RemoteExitReport:
		var exit SessionExit
		exit, r.OK = w.SessionExitReport(id)
		r.Exit = &exit
	case RemoteProgressStatus:
		r.Text, r.At, r.OK = w.SessionProgressStatus(id)
	case RemoteTurnActive:
		r.OK = w.WorkerTurnActive(id)
	case RemoteIdleAtPrompt:
		r.OK = w.SessionIdleAtPrompt(id)
	case RemoteSettledIdle:
		r.OK = w.SessionSettledIdle(id, a.At)
	case RemoteBackgroundWait:
		r.OK = w.WorkerWaitingOnBackgroundWork(id)
	case RemoteShowsWorking:
		r.OK = w.WorkerShowsAgentWorking(id)
	case RemotePromptFiled:
		r.OK = w.PanePromptFiled(id)
	case RemoteLeftBehind:
		r.Text = w.LeftBehindDetails(id)
	case RemoteCurrentPrompt:
		r.Prompt, err = w.CurrentPrompt(id)
	case RemoteAnswerPrompt:
		err = w.AnswerPrompt(id, a.PromptID, a.Number)
	case RemoteAnswerPromptText:
		err = w.AnswerPromptText(id, a.PromptID, a.Text)
	case RemoteAnswerClaudeChoice:
		err = w.AnswerClaudeChoice(id, a.Questions, a.Answers)
	case RemoteReleaseProcess:
		err = w.ReleaseProcess(id, a.PID, a.Generation)
	case RemoteOpenPromptTurn:
		r.Text, err = w.OpenPromptTurn(id, a.WorkID)
	case RemoteRebindProjection:
		r.Worker, err = w.RebindDelegatedTurnProjection(id)
	case RemoteReportProgress:
		if a.Progress == nil {
			return r, fmt.Errorf("progress is missing")
		}
		r.Worker, r.Text, err = w.ReportWorkerProgress(id, *a.Progress)
	case RemoteRewind:
		if a.Rewind == nil {
			return r, fmt.Errorf("rewind request is missing")
		}
		err = w.RewindMessage(id, *a.Rewind)
	case RemoteProviderCommand:
		err = w.SendProviderCommand(id, a.Text)
	case RemoteWorker:
		r.Worker = w.GetWorker(id)
		r.OK = r.Worker != nil
	default:
		return r, fmt.Errorf("unknown Session method %q", method)
	}
	return r, err
}

// remoteSendInputReceiptReady resolves the receipt here (its authority is this
// computer's ledger) for the generation the other computer reports, and has
// it submitted there only while that generation still holds.
func (w *Watcher) remoteSendInputReceiptReady(remote RemoteSessions, sessionID, command, payload string, receiptFor InputReceiptForGeneration) (InputResult, OwnedGeneration, error) {
	if receiptFor == nil {
		err := definitelyNotSubmitted("", fmt.Errorf("input receipt authority is required"))
		return InputResult{Outcome: InputNotSubmitted}, OwnedGeneration{}, err
	}
	owned, err := w.remoteGeneration(remote, sessionID, RemoteOwnedGeneration)
	if err != nil {
		return InputResult{Outcome: InputNotSubmitted}, OwnedGeneration{}, definitelyNotSubmitted("", err)
	}
	receipt := strings.TrimSpace(receiptFor(owned))
	if receipt == "" {
		err := definitelyNotSubmitted("", fmt.Errorf("input receipt authority returned an empty receipt"))
		return InputResult{Outcome: InputNotSubmitted}, OwnedGeneration{}, err
	}
	result, err := w.remoteInput(remote, sessionID, RemoteSendInputReceiptReady, receipt, RemoteArgs{
		Command: command, Text: payload, Receipt: receipt, Generation: owned.PaneGeneration,
	})
	return result, owned, err
}

// remoteGeneration resolves a remote Session's owned generation. An
// unreachable computer is "ownership cannot be proven now", never "unowned".
func (w *Watcher) remoteGeneration(remote RemoteSessions, sessionID, method string) (OwnedGeneration, error) {
	reply, err := w.invokeRemote(remote, sessionID, method, RemoteArgs{})
	if err != nil {
		if reply.Fault == nil {
			return OwnedGeneration{}, fmt.Errorf("%w: %s %s: %v", ErrOwnershipProbeUnavailable, sessionID, remoteUnavailableExplanation, err)
		}
		return OwnedGeneration{}, err
	}
	if reply.Generation == nil {
		return OwnedGeneration{}, fmt.Errorf("%w: %s", ErrOwnershipProbeUnavailable, sessionID)
	}
	owned := *reply.Generation
	owned.SessionID = strings.TrimSpace(sessionID)
	return owned, nil
}

// remoteProjection keeps a projection the other computer answered with and
// returns this computer's copy.
func (w *Watcher) remoteProjection(id string, worker *classifier.Worker) *classifier.Worker {
	if worker == nil {
		return w.GetWorker(id)
	}
	// What a reply's JSON leaves out stays as the last event said.
	if previous := w.GetWorker(id); previous != nil {
		worker.Window, worker.PaneAlive = previous.Window, previous.PaneAlive
		worker.Computer, worker.ComputerID, worker.ComputerQuietSince = previous.Computer, previous.ComputerID, previous.ComputerQuietSince
		worker.LentTo, worker.LentID = "", ""
	}
	w.ApplyRemoteEvent(SessionEvent{Type: "worker_metadata_change", WorkerID: id, Worker: worker})
	return w.GetWorker(id)
}

// SetLentOwner tells the watcher which of its Sessions it runs for another
// computer's Brain, so every view of them names their owner.
func (w *Watcher) SetLentOwner(owner func(sessionID string) (owner, sharedID string)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lentTo = owner
}

// lentLabel names the owner on a snapshot of a lent Session. Callers hold mu
// (read) or nothing; lentTo takes no watcher lock.
func (w *Watcher) lentLabel(worker *classifier.Worker) *classifier.Worker {
	if worker == nil || w.lentTo == nil || worker.Computer != "" {
		return worker
	}
	worker.LentTo, worker.LentID = w.lentTo(worker.ID)
	return worker
}

// ReleaseProcess releases one process tree a delegated Worker owns, on the
// computer it runs on (mewla worker release).
func (w *Watcher) ReleaseProcess(sessionID string, pid int, start string) error {
	if remote, ok := w.remoteFor(sessionID); ok {
		_, err := w.invokeRemote(remote, sessionID, RemoteReleaseProcess, RemoteArgs{PID: pid, Generation: start})
		return err
	}
	return w.releaseLocalProcess(sessionID, pid, start)
}
