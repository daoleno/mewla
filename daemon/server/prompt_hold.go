package server

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/push"
	"github.com/daoleno/mewla/daemon/watcher"
)

// A delegated Session's prompt is Brain's first: Brain is told of it and
// answers it, so the person's phone stays quiet. The person is told when
// Brain hands it over (`worker answer -escalate`), when it has stood
// unanswered for BrainAnswerWait, or at once when Brain is not running or the
// prompt is one only the person can answer (a sign-in). The wait survives a
// daemon restart, and a push that outlived its question is withdrawn.

// BrainAnswerWait is how long a delegated Session's prompt is Brain's alone.
// Of Brain's recorded answers about 96% came within 3 minutes (median 23 s,
// 90th percentile 85 s); past that the tail hardly shrinks with more waiting.
const BrainAnswerWait = 3 * time.Minute

const (
	// promptHoldRetry is how soon a due prompt is looked at again when its
	// Session is not listed yet (a daemon that just started), and
	// promptHoldGiveUp how long one wait goes on doing that.
	promptHoldRetry  = 10 * time.Second
	promptHoldGiveUp = 10 * time.Minute
	// promptHoldKept drops records of prompts long over.
	promptHoldKept = 24 * time.Hour
	// pushRestartCheck is how long after a start the pushes sent before it are
	// compared with their Sessions.
	pushRestartCheck = time.Minute

	reasonBrainFirst = "brain_first"
)

// PromptAsk is what the agent's own hook said a permission prompt is for.
type PromptAsk struct {
	// Tool is the tool's name, Target the one line of its input (a command, a
	// path, a URL) and Does the agent's own description of the call.
	Tool   string `json:"tool,omitempty"`
	Target string `json:"target,omitempty"`
	Does   string `json:"does,omitempty"`
}

// promptHold is a delegated Session's open prompt.
type promptHold struct {
	TurnID string `json:"turn_id,omitempty"`
	// Since is when the Session was first seen stopped at it; zero while only
	// the hook has spoken.
	Since time.Time `json:"since,omitzero"`
	// Released says the prompt is the person's now.
	Released bool `json:"released,omitempty"`
	// Basis is why Brain handed it over, in Brain's words.
	Basis string `json:"basis,omitempty"`
	// LeftAt is when the Session moved on from it.
	LeftAt time.Time `json:"left_at,omitzero"`
	Ask    PromptAsk `json:"ask,omitzero"`
}

// workerWithdrawer is a pusher that can take a Worker's notification back.
type workerWithdrawer interface {
	WithdrawWorker(workerID string) error
}

func (s *Server) promptHoldPath() string {
	if s.workerPushPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.workerPushPath), "prompt-holds.json")
}

func (s *Server) promptHoldsLocked() map[string]*promptHold {
	if s.promptHolds != nil {
		return s.promptHolds
	}
	s.promptHolds = map[string]*promptHold{}
	if path := s.promptHoldPath(); path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(raw, &s.promptHolds)
		}
		if s.promptHolds == nil {
			s.promptHolds = map[string]*promptHold{}
		}
	}
	return s.promptHolds
}

func (s *Server) savePromptHoldsLocked() {
	path := s.promptHoldPath()
	if path == "" {
		return
	}
	now := s.workerPushTime()
	for id, hold := range s.promptHolds {
		if !hold.Since.IsZero() && now.Sub(hold.Since) > promptHoldKept {
			delete(s.promptHolds, id)
		}
	}
	raw, err := json.Marshal(s.promptHolds)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	if err := atomicfile.Write(path, raw, 0o600); err != nil {
		pushLogger.Warn("could not keep the prompts Brain holds", applog.Err(err))
	}
}

func (s *Server) after(wait time.Duration, run func()) {
	if s.holdAfter != nil {
		s.holdAfter(wait, run)
		return
	}
	time.AfterFunc(wait, run)
}

// BrainAnswering reports that Brain can be asked about a prompt now.
func (s *Server) BrainAnswering() bool {
	if s.brainAnswers != nil {
		return s.brainAnswers()
	}
	return s.brain != nil && s.brain.Answering()
}

// NotePromptAsk records what a Session's permission hook says it asks for.
func (s *Server) NotePromptAsk(workerID string, ask PromptAsk) {
	s.mu.Lock()
	defer s.mu.Unlock()
	holds := s.promptHoldsLocked()
	hold := holds[workerID]
	if hold == nil || !hold.LeftAt.IsZero() {
		hold = &promptHold{}
		holds[workerID] = hold
	}
	hold.Ask = ask
	s.savePromptHoldsLocked()
}

// HandOverPrompt makes a Session's prompt the person's now: Brain escalated it
// (basis is why) or cannot answer it.
func (s *Server) HandOverPrompt(workerID, basis string) {
	s.mu.Lock()
	holds := s.promptHoldsLocked()
	hold := holds[workerID]
	if hold == nil || !hold.LeftAt.IsZero() {
		hold = &promptHold{}
		holds[workerID] = hold
	}
	hold.Released = true
	if basis != "" {
		hold.Basis = basis
	}
	seen := !hold.Since.IsZero()
	s.savePromptHoldsLocked()
	s.mu.Unlock()
	// Not seen stopped yet: its blocked event finds it handed over.
	if seen {
		s.tellPerson(workerID)
	}
}

// holdForBrain reports whether the push for a delegated Session's blocked
// event waits for Brain, and starts the wait for a prompt not seen before.
func (s *Server) holdForBrain(ev watcher.SessionEvent) bool {
	if prompt := promptOf(ev.Worker); prompt != nil && prompt.Kind == classifier.PromptSignIn {
		return false
	}
	answering := s.BrainAnswering()
	s.mu.Lock()
	var since time.Time
	if hold := s.promptHoldsLocked()[ev.WorkerID]; hold != nil {
		since = hold.Since
	}
	s.mu.Unlock()
	answeredAfter := !since.IsZero() && answeredSince(s.answered, ev.WorkerID, since)

	s.mu.Lock()
	holds := s.promptHoldsLocked()
	now := s.workerPushTime()
	hold := holds[ev.WorkerID]
	over := hold != nil && !hold.Since.IsZero() && (hold.TurnID != ev.TurnID || answeredAfter ||
		!hold.LeftAt.IsZero() && now.Sub(hold.LeftAt) >= workerPushMovedOn)
	if hold == nil || over {
		hold = &promptHold{}
		holds[ev.WorkerID] = hold
	}
	started := hold.Since.IsZero()
	if started {
		hold.TurnID, hold.Since = ev.TurnID, now
		hold.Released = hold.Released || !answering
	}
	hold.LeftAt = time.Time{}
	if !hold.Released && !now.Before(hold.Since.Add(BrainAnswerWait)) {
		hold.Released = true
	}
	released, began := hold.Released, hold.Since
	s.savePromptHoldsLocked()
	s.mu.Unlock()
	if started && !released {
		until := began.Add(BrainAnswerWait + promptHoldGiveUp)
		s.after(BrainAnswerWait, func() { s.promptDue(ev.WorkerID, began, until) })
	}
	return !released
}

// promptDue hands over a prompt that has stood unanswered for BrainAnswerWait.
// Its Session is waited for until until.
func (s *Server) promptDue(workerID string, since, until time.Time) {
	listed := s.lookupWorker(workerID) != nil
	s.mu.Lock()
	hold := s.promptHoldsLocked()[workerID]
	if hold == nil || !hold.Since.Equal(since) || hold.Released || !hold.LeftAt.IsZero() {
		s.mu.Unlock()
		return
	}
	now := s.workerPushTime()
	due := since.Add(BrainAnswerWait)
	switch {
	case now.Before(due):
		s.mu.Unlock()
		s.after(due.Sub(now), func() { s.promptDue(workerID, since, until) })
		return
	case !listed && now.Before(until):
		s.mu.Unlock()
		s.after(promptHoldRetry, func() { s.promptDue(workerID, since, until) })
		return
	}
	hold.Released = true
	s.savePromptHoldsLocked()
	s.mu.Unlock()
	s.tellPerson(workerID)
}

// tellPerson sends what a prompt that is now the person's earns, if the
// Session is still stopped at it.
func (s *Server) tellPerson(workerID string) {
	worker := s.lookupWorker(workerID)
	s.mu.Lock()
	var turnID string
	if hold := s.promptHoldsLocked()[workerID]; hold != nil {
		turnID = hold.TurnID
	}
	s.mu.Unlock()
	if worker == nil || worker.State != classifier.StateBlocked || turnID == "" {
		return
	}
	s.WorkerApprovalsChanged(workerID)
	s.maybeNotifyForSessionEvent(watcher.SessionEvent{
		Type: "worker_state_change", WorkerID: workerID, TurnID: turnID,
		OldState: string(classifier.StateRunning), NewState: string(classifier.StateBlocked), Worker: worker,
	})
	if s.brain != nil {
		s.observeLiveSessions()
	}
}

// asksPerson is asksOwner less what Brain still holds: the phone's live
// surfaces ask the person when the push does, not before.
func (s *Server) asksPerson(worker *classifier.Worker, approvals int) bool {
	return asksOwner(worker, approvals) && !s.heldForBrain(worker.ID)
}

// heldForBrain reports that a Session's prompt is still Brain's alone.
func (s *Server) heldForBrain(workerID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	hold := s.promptHoldsLocked()[workerID]
	return hold != nil && !hold.Released && !hold.Since.IsZero() && hold.LeftAt.IsZero() &&
		s.workerPushTime().Before(hold.Since.Add(BrainAnswerWait))
}

func (s *Server) promptHoldOf(workerID string) promptHold {
	s.mu.Lock()
	defer s.mu.Unlock()
	if hold := s.promptHoldsLocked()[workerID]; hold != nil {
		return *hold
	}
	return promptHold{}
}

// noteWorkerMoved hears that a Worker's state is no longer the one it was
// pushed or held for: newState is what it is now, "" once it is gone. A
// blocked push whose question stays over is withdrawn.
func (s *Server) noteWorkerMoved(workerID, newState string) {
	s.mu.Lock()
	now := s.workerPushTime()
	if hold := s.promptHoldsLocked()[workerID]; hold != nil && !hold.Since.IsZero() && hold.LeftAt.IsZero() {
		hold.LeftAt = now
		s.savePromptHoldsLocked()
	}
	record := s.workerPushesLocked()[workerID]
	if kind, ok := workerNotificationKind(newState); record == nil || ok && kind == record.Kind {
		s.mu.Unlock()
		return
	}
	if record.LeftAt.IsZero() {
		record.LeftAt = now
	}
	blocked, sent := record.Kind == push.KindWorkerBlocked, record.SentAt
	s.mu.Unlock()
	if blocked {
		s.after(workerPushMovedOn, func() { s.withdrawBlockedPush(workerID, sent) })
	}
}

// withdrawBlockedPush takes back the blocked push sent at sent once its
// Session has stayed off the question.
func (s *Server) withdrawBlockedPush(workerID string, sent time.Time) {
	if worker := s.lookupWorker(workerID); worker != nil && worker.State == classifier.StateBlocked {
		return
	}
	s.mu.Lock()
	record := s.workerPushesLocked()[workerID]
	if record == nil || record.Kind != push.KindWorkerBlocked || !record.SentAt.Equal(sent) ||
		record.LeftAt.IsZero() || s.workerPushTime().Sub(record.LeftAt) < workerPushMovedOn {
		s.mu.Unlock()
		return
	}
	delete(s.workerPushed, workerID)
	s.saveWorkerPushesLocked()
	s.mu.Unlock()
	withdrawer, ok := s.pusher.(workerWithdrawer)
	if !ok {
		return
	}
	s.sendPush(func() error { return withdrawer.WithdrawWorker(workerID) }, func(err error) {
		if !errors.Is(err, push.ErrNoRegistration) {
			logPushFailure("withdraw", "worker="+workerID, err)
		}
	})
}

// resumePromptHolds takes up the waits and the sent pushes a restart left.
func (s *Server) resumePromptHolds() {
	type waiting struct {
		id    string
		since time.Time
		wait  time.Duration
	}
	type pushed struct {
		id   string
		sent time.Time
	}
	s.mu.Lock()
	now := s.workerPushTime()
	var waits []waiting
	for id, hold := range s.promptHoldsLocked() {
		if !hold.Since.IsZero() && !hold.Released && hold.LeftAt.IsZero() {
			waits = append(waits, waiting{id, hold.Since, max(hold.Since.Add(BrainAnswerWait).Sub(now), promptHoldRetry)})
		}
	}
	var sent []pushed
	for id, record := range s.workerPushesLocked() {
		if record.Kind == push.KindWorkerBlocked {
			sent = append(sent, pushed{id, record.SentAt})
		}
	}
	s.mu.Unlock()
	for _, item := range waits {
		until := now.Add(item.wait + promptHoldGiveUp)
		s.after(item.wait, func() { s.promptDue(item.id, item.since, until) })
	}
	for _, item := range sent {
		// Answered while the daemon was away: no state change will say so.
		s.after(pushRestartCheck, func() {
			if worker := s.lookupWorker(item.id); worker != nil && worker.State != classifier.StateBlocked {
				s.noteWorkerMoved(item.id, string(worker.State))
			}
		})
	}
}
