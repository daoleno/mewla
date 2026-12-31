package watcher

import (
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/classifier"
)

// A Worker says "done" with its last tool call, and its agent goes on until
// its turn really stops: seconds, or minutes. What it is handed in between
// waits in the agent's queue, and what a person writes to it opens no turn at
// all, so the Session's line read the last turn's "Done" as if nothing had
// been sent (31 Dec 2026). handedPrompt is the newest message handed to a
// delegated Session, kept from the moment it is handed over until its own turn
// or the end of the answer to it speaks for the Session.
type handedPrompt struct {
	// TurnID is the turn a delegated prompt opens; a person's message has none.
	TurnID string    `json:"turn_id,omitempty"`
	At     time.Time `json:"at"`
	// TakenAt is when the agent read it: the newest message of its conversation
	// is no longer older than At.
	TakenAt *time.Time `json:"taken_at,omitempty"`
	// SeenAt is when Mewla saw that. A message read out of the queue is stamped
	// with when it was queued, so TakenAt alone does not say which side of a
	// turn's end it was read on.
	SeenAt time.Time `json:"seen_at,omitzero"`
	// NotSent: the agent stopped, or ended, and its conversation holds nothing
	// newer than At.
	NotSent bool `json:"not_sent,omitempty"`
	// Conversation: the agent's conversation was found since. From then on only
	// it says what was read.
	Conversation bool `json:"conversation,omitempty"`
	// Ended: the program it was handed to ended without it. Sent again, it is a
	// record of its own; an agent back without it does not have it.
	Ended bool `json:"ended,omitempty"`
	// command is the one its conversation was found by: an agent that ended, or
	// is being started again, shows none, or its shell's. Never written down.
	command string
}

// readable says an observation is of a conversation that was found.
func readable(seen ProviderActivityObservation) bool {
	return seen.ProbeState == ProbeStateOK && seen.ID != ""
}

// conversation reads what the agent's own conversation holds.
func (h *handedPrompt) conversation(probe ProviderActivityProbe, worker classifier.Worker, now time.Time) ProviderActivityObservation {
	if probe == nil {
		return ProviderActivityObservation{}
	}
	read := probe.ObserveProviderActivity
	if reader, ok := probe.(ProviderTranscriptProbe); ok {
		read = reader.ObserveProviderTranscript
	}
	seen := read(worker, now)
	if readable(seen) {
		h.Conversation, h.command = true, worker.Command
	} else if h.command != "" && h.command != worker.Command {
		worker.Command = h.command
		if seen = read(worker, now); readable(seen) {
			h.Conversation = true
		}
	}
	return seen
}

// deadConversation is what the conversation of an agent that ended holds,
// where it can be read; else provider, the agent's own last word. Claude says
// it has a prompt that only entered its queue, and that ended with it.
func (w *Watcher) deadConversation(item preparedPollWorker, provider ProviderActivityObservation) ProviderActivityObservation {
	w.mu.RLock()
	var record handedPrompt
	if current := w.handed[item.id]; current != nil {
		record = *current
	}
	probe := w.providerActivityProbe
	w.mu.RUnlock()
	if seen := record.conversation(probe, item.workerSnap, item.now); readable(seen) {
		return seen
	}
	return provider
}

// handedSettle is how long an agent must stay stopped before a message its
// conversation does not hold is given up, as for a delegated prompt's fence.
const handedSettle = signalAdmissionStaleAfter

// handedView is what a handed message makes of a Session whose turn is over.
type handedView struct {
	state  classifier.WorkerState
	handed string
	note   string
	since  time.Time
}

// newestPending is the newest prompt the ledger still holds for the Session;
// a Brain-host delivery is its handling claim's.
func newestPending(pending []InputAdmission) (InputAdmission, bool) {
	var newest *InputAdmission
	for index := range pending {
		candidate := &pending[index]
		if candidate.State != InputAdmissionPending || candidate.ClaimToken != "" {
			continue
		}
		if newest == nil || candidate.AcceptedAt.After(newest.AcceptedAt) {
			newest = candidate
		}
	}
	if newest == nil {
		return InputAdmission{}, false
	}
	return *newest, true
}

// pendingStandsIn says turn is no turn of the ledger but the prompt gate's
// stand-in for a prompt still pending (syncPromptGate).
func pendingStandsIn(turn TurnSnapshot, pending []InputAdmission) bool {
	if turn.Status != TurnAdmitted {
		return false
	}
	for index := range pending {
		if pending[index].State == InputAdmissionPending && pending[index].ProposedTurnID == turn.TurnID {
			return true
		}
	}
	return false
}

// syncHandedLocked brings the Session's handed message up to the ledger: a
// prompt still pending there is one handed over, and a turn begun with it or
// after it speaks for the Session from then on. So does the turn it was read
// in, once that one is over. Callers hold mu.
func (w *Watcher) syncHandedLocked(id string, turn TurnSnapshot, hasTurn bool, pending []InputAdmission) *handedPrompt {
	record := w.handed[id]
	if prompt, ok := newestPending(pending); ok && (record == nil || record.TurnID != prompt.ProposedTurnID && prompt.AcceptedAt.After(record.At)) {
		record = &handedPrompt{TurnID: prompt.ProposedTurnID, At: prompt.AcceptedAt}
		w.setHandedLocked(id, record)
	}
	if record == nil {
		return nil
	}
	if hasTurn && !pendingStandsIn(turn, pending) && (turn.TurnID == record.TurnID || turn.AcceptedAt.After(record.At)) {
		w.setHandedLocked(id, nil)
		return nil
	}
	if hasTurn && record.TurnID == "" && record.TakenAt != nil && TurnTerminal(turn.Status) && turn.SettledAt != nil && !turn.SettledAt.Before(record.SeenAt) {
		w.setHandedLocked(id, nil)
		return nil
	}
	return record
}

// noteHandedOverLocked keeps that a finished turn's own state, already told,
// gives its place to a handed message: told is the state shown until now.
// Callers hold mu.
func (w *Watcher) noteHandedOverLocked(id string, told classifier.WorkerState, turnID string) {
	if turnID == "" || told != classifier.StateDone && told != classifier.StateFailed {
		return
	}
	if w.handedOver == nil {
		w.handedOver = map[string]string{}
	}
	w.handedOver[id] = turnID
}

func (w *Watcher) setHandedLocked(id string, record *handedPrompt) {
	if record == nil {
		delete(w.handed, id)
		return
	}
	if w.handed == nil {
		w.handed = map[string]*handedPrompt{}
	}
	w.handed[id] = record
}

// handedViewLocked is the one rule for a Session with a handed message, used
// by the poll, a progress report and the rebind after a send: a turn still in
// progress speaks for itself; one that is over does not, while a newer message
// waits, is being answered, or was lost. Callers hold mu.
func (w *Watcher) handedViewLocked(id string, turn TurnSnapshot, hasTurn bool, pending []InputAdmission) (handedView, bool) {
	record := w.syncHandedLocked(id, turn, hasTurn, pending)
	if hasTurn && !TurnTerminal(turn.Status) && !pendingStandsIn(turn, pending) {
		return handedView{}, false
	}
	switch {
	case record == nil && len(pending) == 0:
		return handedView{}, false
	case record == nil:
		return handedView{state: classifier.StateRunning, note: "Delegated input is awaiting provider admission"}, true
	case record.NotSent:
		return handedView{state: classifier.StateUnknown, handed: classifier.HandedNotSent, note: "Delegated input was not read: its agent stopped without it"}, true
	case record.TakenAt != nil:
		return handedView{state: classifier.StateRunning, note: "Delegated input was read; its agent is on it", since: record.At}, true
	default:
		return handedView{state: classifier.StateRunning, handed: classifier.HandedWaiting, note: "Delegated input is awaiting provider admission", since: record.At}, true
	}
}

// apply writes the view onto the Session's line, with nothing of the turn that
// is over.
func (v handedView) apply(worker *classifier.Worker) {
	clearStaleAttemptMetadata(worker)
	worker.Attention, worker.NeedsAttention = "none", false
	worker.State, worker.Handed = v.state, v.handed
	worker.SetSummary(v.note, "")
	worker.RunningSince = nil
	if v.state == classifier.StateRunning && !v.since.IsZero() {
		since := v.since
		worker.RunningSince = &since
	}
}

// handOver submits a message to a Session and keeps that it was handed over,
// from before it is sent: the poll must not tell the last turn's "Done" while
// it is on its way. One that provably was not sent leaves no trace.
func (w *Watcher) handOver(id, turnID string, submit func() (InputResult, error)) (InputResult, error) {
	id = strings.TrimSpace(id)
	w.mu.Lock()
	worker := w.workers[id]
	if worker == nil || !worker.Delegated || worker.Hidden {
		w.mu.Unlock()
		return submit()
	}
	before := w.handed[id]
	record := &handedPrompt{TurnID: strings.TrimSpace(turnID), At: w.pollNowValue(), command: worker.Command}
	w.setHandedLocked(id, record)
	w.mu.Unlock()

	result, err := submit()
	outcome := result.Outcome
	if err != nil {
		outcome = InputOutcomeFromError(err)
	}
	if outcome == InputNotSubmitted {
		w.mu.Lock()
		if w.handed[id] == record {
			w.setHandedLocked(id, before)
		}
		w.mu.Unlock()
		return result, err
	}
	w.showHanded(id)
	return result, err
}

// handOverMessage hands over what a person, or Brain with no turn of its own,
// writes. An agent's own command ("/compact", "!ls") is no message: its
// conversation never holds it as one.
func (w *Watcher) handOverMessage(id, text string, submit func() (InputResult, error)) (InputResult, error) {
	if text = strings.TrimSpace(text); strings.HasPrefix(text, "/") || strings.HasPrefix(text, "!") {
		return submit()
	}
	return w.handOver(id, "", submit)
}

// showHanded tells the apps at once, not at the next poll, that a Session
// whose turn is over has a message waiting.
func (w *Watcher) showHanded(id string) {
	pending, err := w.pendingInputAdmissions(id)
	if err != nil {
		return
	}
	now := w.pollNowValue()
	w.eventMu.Lock()
	defer w.eventMu.Unlock()
	w.mu.Lock()
	worker := w.workers[id]
	turn, hasTurn := w.ledgerTurns[id]
	if worker == nil || !hasTurn || worker.State == classifier.StateBlocked {
		w.mu.Unlock()
		return
	}
	view, ok := w.handedViewLocked(id, turn, hasTurn, pending)
	if !ok {
		w.mu.Unlock()
		return
	}
	old, oldHanded := worker.State, worker.Handed
	w.nextEpoch++
	w.workerEpoch[id] = w.nextEpoch
	if TurnTerminal(turn.Status) {
		w.noteHandedOverLocked(id, old, turn.TurnID)
	}
	view.apply(worker)
	worker.UpdatedAt = now
	event := SessionEvent{Type: "worker_metadata_change", WorkerID: id, Worker: cloneWorker(worker)}
	if old != worker.State {
		event.Type, event.OldState, event.NewState = "worker_state_change", string(old), string(worker.State)
	}
	changed := old != worker.State || oldHanded != worker.Handed
	w.mu.Unlock()
	if changed {
		w.publish(event)
	}
	w.keepRows()
}

// observeHanded reads, for a Session with a handed message, whether its agent
// has it by now, is done with it, or stopped without it. It reports whether the
// message still has something to say.
func (w *Watcher) observeHanded(item preparedPollWorker, held bool, activity classifier.ActivitySignal, turn TurnSnapshot, hasTurn bool, pending []InputAdmission, provider ProviderActivityObservation, probe ProviderActivityProbe) bool {
	w.mu.Lock()
	current := w.syncHandedLocked(item.id, turn, hasTurn, pending)
	if current == nil {
		w.mu.Unlock()
		return false
	}
	record := *current
	w.mu.Unlock()

	if provider.ID == "" && provider.ProbeState == ProbeStateOK && probe != nil {
		provider = probe.ObserveProviderActivity(item.workerSnap, item.now)
	}
	transcript := record.conversation(probe, item.workerSnap, item.now)
	next := nextHanded(record, handedEvidence{
		now: item.now, alive: item.alive, held: held, pending: len(pending) > 0,
		busy:     activity.State == classifier.StateRunning || classifier.AgentWorkingOnScreen(item.content),
		provider: provider, transcript: transcript,
	})
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.handed[item.id] == current {
		w.setHandedLocked(item.id, next)
	}
	return w.handed[item.id] != nil
}

// handedUnread says the delegated prompt turnID was handed to the Session and
// its agent stopped or ended without it.
func (w *Watcher) handedUnread(id, turnID string) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	record := w.handed[id]
	return record != nil && record.NotSent && record.TurnID == turnID
}

// releaseUnreadPrompt tells the ledger, of a Session that is gone, that the
// prompt it was last handed was never read: its Work must not go on saying the
// turn before it was the last.
func (w *Watcher) releaseUnreadPrompt(item missingPollWorker, probe ProviderActivityProbe) {
	w.mu.RLock()
	current := w.handed[item.id]
	w.mu.RUnlock()
	ledger, ok := w.turnLedger.(InputAdmissionAmbiguityLedger)
	if !ok || current == nil || current.TurnID == "" || current.TakenAt != nil || probe == nil {
		return
	}
	record := *current
	at := item.workerSnap.LastSeenAt
	seen, transcript := probe.ObserveProviderActivity(item.workerSnap, at), record.conversation(probe, item.workerSnap, at)
	next := nextHanded(record, handedEvidence{now: w.pollNowValue(), provider: seen, transcript: transcript})
	if next == nil || !next.NotSent {
		return
	}
	if err := ledger.MarkInputAdmissionAmbiguous(item.id, current.TurnID, UnreadAdmissionReason); err != nil {
		logger.Warn("cannot release the unread prompt of a Session that is gone", applog.Err(err), applog.Session(item.id), "admission", current.TurnID)
	}
}

type handedEvidence struct {
	now time.Time
	// alive is the agent's program; held says Mewla is starting it again, and
	// may send the prompt again.
	alive, held bool
	// pending: the ledger still waits for a delegated prompt's own turn.
	pending bool
	// busy: the agent's own screen shows it at work.
	busy                 bool
	provider, transcript ProviderActivityObservation
}

// record is the source that says what the agent has read: its conversation,
// else its own word. Claude's UserPromptSubmit hook runs when a message enters
// its queue (2.1.358), so a hook alone does not say that it was read.
func (e handedEvidence) record(known bool) ProviderActivityObservation {
	if readable(e.transcript) {
		return e.transcript
	}
	if known {
		return ProviderActivityObservation{}
	}
	return e.provider
}

// nextHanded is a handed message after one look at its agent; nil once it has
// nothing more to say about the Session.
func nextHanded(record handedPrompt, seen handedEvidence) *handedPrompt {
	conversation := seen.record(record.Conversation)
	if at := latestInput(conversation); record.TakenAt == nil && at.After(record.At) {
		record.TakenAt, record.SeenAt, record.NotSent = &at, seen.now, false
	}
	unread := record.TakenAt == nil && readable(seen.transcript) && !latestInput(seen.transcript).IsZero()
	if seen.held && (seen.alive || record.TurnID != "") {
		// Started again, it is sent its delegated prompt again; a person's
		// message was in the queue that ended with the program.
		record.Ended = record.Ended || !seen.alive && unread
		return &record
	}
	stoppedAt := time.Time{}
	for _, source := range []ProviderActivityObservation{seen.provider, seen.transcript} {
		if providerActivityTerminal(source.Status) && source.SettledAt.After(stoppedAt) {
			stoppedAt = source.SettledAt
		}
	}
	stopped := !seen.busy && providerIdle(conversation)
	if record.TakenAt != nil {
		switch {
		case !seen.alive:
			return nil
		case seen.pending:
			// Its own turn, or the release of its fence, is still to come.
			return &record
		case stopped && !stoppedAt.IsZero() && !stoppedAt.Before(*record.TakenAt),
			stopped && seen.now.Sub(*record.TakenAt) >= handedSettle:
			return nil
		}
		return &record
	}
	if seen.alive && !(record.Ended && unread) {
		if !stopped || !providerIdle(seen.provider) {
			return &record
		}
		since := record.At
		if stoppedAt.After(since) {
			since = stoppedAt
		}
		if seen.now.Sub(since) < handedSettle {
			return &record
		}
	}
	// The agent stopped, or ended, without it. Only its conversation can say
	// so; without one nothing is known, and nothing is claimed.
	if record.NotSent {
		return &record
	}
	if unread {
		record.NotSent = true
		return &record
	}
	if seen.pending {
		return &record
	}
	return nil
}

// latestInput is when the newest message a provider record holds was given to
// the agent: the message itself, or the start of the turn it is in.
func latestInput(provider ProviderActivityObservation) time.Time {
	if provider.StartedAt.After(provider.AdmissionAt) {
		return provider.StartedAt
	}
	return provider.AdmissionAt
}

// providerIdle says no record of the agent shows a turn in progress.
func providerIdle(provider ProviderActivityObservation) bool {
	return strings.TrimSpace(provider.Status) == "" || providerActivityTerminal(provider.Status)
}
