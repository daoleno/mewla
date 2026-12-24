package watcher

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/google/uuid"
)

// A blocking prompt in a delegated Worker's terminal is a fact about its turn,
// not only a colour on its row: nobody sits at that terminal, so Brain must be
// told. The prompt is filed to the ledger as the same blocked progress the
// Worker's own `worker progress --attention user_input` would file, so the
// reducer, the lease and Brain's review all take the one path they already
// have. Clearing it files running again.

// promptGate remembers the prompt filed for one Session, so one prompt is
// filed once and its disappearance is filed once.
type promptGate struct {
	turnID   string
	promptID string
	// filedAt is when the prompt was last filed or its lease renewed.
	filedAt time.Time
	// permission is whether the filed prompt is a tool permission dialog.
	permission bool
	// late marks a prompt filed on a turn opened for it, after the Worker's own
	// turn had settled. Answering it settles that turn again.
	late bool
	// absentSince is when the pane first stopped showing the filed prompt, or
	// zero while it is showing. A redraw or a half-read frame makes a dialog
	// blink out for a poll; only an absence that lasts is an answer.
	absentSince time.Time
	// pendingID is a different prompt id the pane has shown since the filing,
	// and pendingSince when it first did. A dialog whose id churns from poll to
	// poll never settles on one, and so never replaces the filed prompt.
	pendingID    string
	pendingSince time.Time
}

// SessionWorkLedger names the Work a Session can still raise a request on: the
// one its last prompt belonged to, while that Work is not done or cancelled.
type SessionWorkLedger interface {
	ActiveWorkOfSession(sessionID string) (string, bool)
}

const (
	promptGateLeaseSeconds = 900
	// promptGateRenewEvery is how often a prompt still open renews the turn's
	// lease. The lifecycle sweep expires a lease whether or not the turn is
	// blocked and gives up on it after a grace period, so a prompt left
	// unanswered would otherwise decay to a lost turn.
	promptGateRenewEvery  = 5 * time.Minute
	promptGateAnswerLease = 300
	// promptGateClearAfter is how long the pane must stop showing a filed
	// prompt before it counts as answered. Clearing on the first missed poll
	// turned every blink into running then blocked again, and each blocked was
	// a push to the person's phone.
	promptGateClearAfter = 4 * time.Second
)

// ErrPromptGone means the prompt an answer was composed for is no longer the
// one on screen. No key was sent.
var ErrPromptGone = errors.New("the prompt has passed")

// ErrPromptOpen refuses a chat input while the Session's pane shows a prompt:
// the paste and its Enter would answer the prompt with whatever the cursor is
// on. The prompt is answered through its card (AnswerPrompt) instead.
var ErrPromptOpen = errors.New("a prompt is open in this Session; answer it first")

// withChoicePrompt gives an AskUserQuestion signal its structured prompt. The
// pane shows one question at a time, so the other tabs carry only their header
// until the transcript fills them.
func withChoicePrompt(signal classifier.ActivitySignal, pane string) classifier.ActivitySignal {
	if signal.State != classifier.StateBlocked || signal.Source != "claude_pane_choice" {
		return signal
	}
	screen := parseClaudeChoiceScreen(pane)
	if screen.Kind != claudeChoiceScreenQuestion && screen.Kind != claudeChoiceScreenReview {
		return signal
	}
	prompt := classifier.Prompt{Kind: classifier.PromptChoice, Provider: signal.Provider, Title: signal.Summary}
	if screen.Kind == claudeChoiceScreenReview {
		prompt.ID = classifier.PromptID(classifier.PromptChoice, append([]string{"review"}, screen.Tabs...)...)
		for index, header := range screen.Tabs {
			prompt.Questions = append(prompt.Questions, classifier.PromptQuestion{Header: header, Answered: index < len(screen.TabsAnswered) && screen.TabsAnswered[index]})
		}
		signal.Prompt = &prompt
		return signal
	}
	current := classifier.PromptQuestion{Question: firstNonEmptyString(screen.QuestionText, screen.Question)}
	for _, row := range screen.Rows {
		current.MultiSelect = current.MultiSelect || row.HasBox
		current.Options = append(current.Options, classifier.PromptOption{Number: row.Number, Label: row.Text, Selected: row.Checked || row.Cursor})
	}
	if len(screen.Tabs) <= 1 {
		prompt.Questions = []classifier.PromptQuestion{current}
		parts := []string{current.Question}
		for _, option := range current.Options {
			parts = append(parts, option.Label)
		}
		prompt.ID = classifier.PromptID(classifier.PromptChoice, parts...)
	} else {
		for index, header := range screen.Tabs {
			question := classifier.PromptQuestion{Header: header, Answered: index < len(screen.TabsAnswered) && screen.TabsAnswered[index]}
			prompt.Questions = append(prompt.Questions, question)
		}
		// The tab list is stable while the questions are answered one by one.
		prompt.ID = classifier.PromptID(classifier.PromptChoice, screen.Tabs...)
	}
	signal.Prompt = &prompt
	return signal
}

// PromptEnricher completes a prompt from the provider transcript: a choice
// prompt with every question and option, and the tool call behind it; a
// permission prompt with the tool call it asks about. It must keep the
// prompt's ID.
type PromptEnricher func(sessionID string, prompt classifier.Prompt) classifier.Prompt

// promptEnrichment caches one Session's enriched prompt, so the transcript is
// read once per prompt and not on every poll.
type promptEnrichment struct {
	mu      sync.Mutex
	enrich  PromptEnricher
	entries map[string]enrichedPrompt
}

type enrichedPrompt struct {
	promptID  string
	questions []classifier.PromptQuestion
	callID    string
	tool      string
	summary   string
	triedAt   time.Time
}

// promptEnrichRetry spaces the transcript reads for a prompt the transcript
// could not yet complete.
const promptEnrichRetry = 2 * time.Second

// SetPromptEnricher installs where a prompt gets what the pane does not say:
// the questions a choice shows one tab at a time, and the tool call a
// permission prompt asks about.
func (w *Watcher) SetPromptEnricher(enrich PromptEnricher) {
	if w == nil {
		return
	}
	w.promptEnrich.mu.Lock()
	w.promptEnrich.enrich = enrich
	w.promptEnrich.entries = nil
	w.promptEnrich.mu.Unlock()
}

// enrichPrompt gives a choice prompt every question of its tool call, and a
// permission prompt the tool call it asks about. The pane stays the authority
// on which tabs are answered, and on the prompt's identity.
func (w *Watcher) enrichPrompt(sessionID string, signal classifier.ActivitySignal) classifier.ActivitySignal {
	prompt := signal.Prompt
	state := &w.promptEnrich
	if prompt == nil || (prompt.Kind != classifier.PromptChoice && prompt.Kind != classifier.PromptPermission) {
		// The pane shows no such prompt: what was read for the last one is its showing's, not the next's. A question
		// asked again word for word has the same ID (drawn from what it shows), so a kept entry would name the call
		// already answered on the new question.
		state.mu.Lock()
		delete(state.entries, sessionID)
		state.mu.Unlock()
		return signal
	}
	state.mu.Lock()
	enrich := state.enrich
	entry, cached := state.entries[sessionID]
	state.mu.Unlock()
	if enrich == nil {
		return signal
	}
	if !cached || entry.promptID != prompt.ID {
		entry = enrichedPrompt{promptID: prompt.ID}
		cached = false
	}
	if !cached || (entry.callID == "" && time.Since(entry.triedAt) >= promptEnrichRetry) {
		enriched := enrich(sessionID, *prompt)
		entry = enrichedPrompt{promptID: prompt.ID, triedAt: time.Now()}
		if enriched.CallID != "" {
			// Only a prompt tied to its tool call is the transcript's.
			entry.questions, entry.callID = enriched.Questions, enriched.CallID
			entry.tool, entry.summary = enriched.Tool, enriched.Summary
		}
		state.mu.Lock()
		if state.entries == nil {
			state.entries = map[string]enrichedPrompt{}
		}
		state.entries[sessionID] = entry
		state.mu.Unlock()
	}
	if entry.callID == "" {
		return signal
	}
	merged := *prompt
	merged.CallID = entry.callID
	merged.Tool, merged.Summary = entry.tool, entry.summary
	if len(entry.questions) > 0 {
		merged.Questions = make([]classifier.PromptQuestion, len(entry.questions))
		for index, question := range entry.questions {
			if index < len(prompt.Questions) && len(prompt.Questions) > 1 {
				question.Answered = prompt.Questions[index].Answered
			}
			merged.Questions[index] = question
		}
	}
	signal.Prompt = &merged
	return signal
}

// PromptCallID is the tool call a prompt the poll read in a Session's pane was
// tied to, "" when that is not the prompt last read there or it had none.
func (w *Watcher) PromptCallID(sessionID, promptID string) string {
	if w == nil || strings.TrimSpace(promptID) == "" {
		return ""
	}
	w.promptEnrich.mu.Lock()
	defer w.promptEnrich.mu.Unlock()
	if entry, ok := w.promptEnrich.entries[strings.TrimSpace(sessionID)]; ok && entry.promptID == strings.TrimSpace(promptID) {
		return entry.callID
	}
	return ""
}

// syncPromptGate files the prompt open in a delegated Worker's pane to its
// turn, and files its disappearance. A Worker can reach a prompt before its
// first progress report has admitted its turn; the pending prompt-carried turn
// is then promoted by this very fact, as it is by the Worker's own report. It
// returns the turn as the ledger now holds it.
func (w *Watcher) syncPromptGate(id string, worker classifier.Worker, alive bool, activity classifier.ActivitySignal, turn TurnSnapshot, hasTurn bool, pending []InputAdmission) (TurnSnapshot, bool) {
	if !worker.Delegated || worker.Hidden || !alive {
		return turn, hasTurn
	}
	turnID := ""
	if hasTurn && turn.SignalProtocol && !TurnTerminal(turn.Status) {
		turnID = turn.TurnID
	} else {
		var newest *InputAdmission
		for index := range pending {
			candidate := pending[index]
			if candidate.State == InputAdmissionPending && candidate.SignalProtocol && candidate.ClaimToken == "" && candidate.Purpose == "" &&
				(newest == nil || candidate.AcceptedAt.After(newest.AcceptedAt)) {
				newest = &pending[index]
			}
		}
		if newest != nil {
			turnID = newest.ProposedTurnID
			turn = TurnSnapshot{SessionID: id, TurnID: turnID, Status: TurnAdmitted, SignalProtocol: true}
		}
	}
	open := activity.State == classifier.StateBlocked
	late := false
	if turnID == "" {
		if open && activity.Prompt != nil && !w.hookHoldsPrompt(id, activity.Prompt) {
			// The Worker has no live turn: it reported done and stopped, and a
			// background result woke it into a dialog. Once the dialog has
			// stood a moment it reaches Brain, on a turn opened for it.
			if w.latePromptStands(id, activity.Prompt.ID) {
				if opened, ok := w.openLatePromptTurn(id); ok {
					turnID, late = opened, true
					turn = TurnSnapshot{SessionID: id, TurnID: turnID, Status: TurnAdmitted, SignalProtocol: true}
				}
			}
		} else {
			w.forgetLatePrompt(id)
		}
	}
	if turnID == "" {
		return turn, hasTurn
	}
	w.mu.RLock()
	gate, filed := w.gates[id]
	w.mu.RUnlock()
	if !filed {
		// The gate is kept in memory: a daemon started again while its prompt
		// was filed finds the turn Blocked by it and takes the gate back, so the
		// answer clears it as it would have.
		if rebuilt, ok := w.rebuiltPromptGate(id, turn, turnID, activity); ok {
			w.mu.Lock()
			if _, raced := w.gates[id]; !raced {
				w.gates[id] = rebuilt
			}
			gate, filed = w.gates[id], true
			w.mu.Unlock()
		}
	}
	promptID := ""
	if activity.Prompt != nil {
		promptID = activity.Prompt.ID
	}
	renewing := false
	if filed && gate.turnID == turnID && !open {
		// The prompt may only have blinked: wait out the absence.
		now := time.Now()
		w.mu.Lock()
		current := w.gates[id]
		if current.absentSince.IsZero() {
			current.absentSince = now
			w.gates[id] = current
		}
		w.mu.Unlock()
		if now.Sub(current.absentSince) < promptGateClearAfter {
			return turn, hasTurn
		}
	}
	if filed && gate.turnID == turnID && open && gate.promptID != promptID {
		// Another prompt id on the same open dialog. A new dialog holds its id;
		// one that changes every poll is the same dialog being read differently
		// (the 2026-10-30 permission prompt refiled 83 times in 82 seconds, each
		// refile an answered-then-blocked pair and a push). Replace the filed
		// prompt only once the new id has stood still.
		now := time.Now()
		w.mu.Lock()
		current := w.gates[id]
		if current.pendingID != promptID {
			current.pendingID, current.pendingSince = promptID, now
		}
		current.absentSince = time.Time{}
		w.gates[id] = current
		w.mu.Unlock()
		if now.Sub(current.pendingSince) < promptGateClearAfter {
			return turn, hasTurn
		}
	}
	if filed && gate.turnID == turnID && open && gate.promptID == promptID {
		if !gate.absentSince.IsZero() || gate.pendingID != "" {
			w.mu.Lock()
			if current, ok := w.gates[id]; ok {
				current.absentSince = time.Time{}
				current.pendingID, current.pendingSince = "", time.Time{}
				w.gates[id] = current
			}
			w.mu.Unlock()
		}
		if time.Since(gate.filedAt) < promptGateRenewEvery {
			return turn, hasTurn
		}
		// Still the same prompt: renew the lease below. The filed gate stays
		// in place so the prompt is not read as new.
		filed, renewing = false, true
	}
	refresh := func() {
		if refreshed, ok, err := w.ledgerTurnAuthoritative(id, time.Now().UTC()); ok && err == nil && refreshed.TurnID == turnID {
			turn, hasTurn = refreshed, true
		}
	}
	if filed {
		w.mu.Lock()
		delete(w.gates, id)
		w.mu.Unlock()
		if gate.turnID == turnID && turn.Status == TurnBlocked {
			cleared := classifier.WorkerProgress{
				TurnID: turnID, Status: "running", Phase: "working", Attention: "none",
				Summary: "The prompt was answered", EventKind: "progress", LeaseSeconds: promptGateAnswerLease,
				ProgressEventID: fmt.Sprintf("pane-gate-clear:%s:%s:%d", turnID, gate.promptID, time.Now().UnixNano()),
			}
			if gate.late {
				// The turn was opened for this prompt alone: settling it hands
				// Brain the result the Worker had reported, which the prompt's
				// blocked review took the place of.
				cleared.Status, cleared.Phase, cleared.Attention, cleared.EventKind = "done", "reporting", "done", "done"
				cleared.Summary, cleared.LeaseSeconds = "The prompt was answered; the Worker had already reported done", 0
			}
			if _, err := w.UpdateWorkerProgress(id, cleared); err != nil {
				return turn, hasTurn
			}
			refresh()
		}
	}
	// A turn already blocked by the Worker's own report or the permission hook
	// has told Brain; this prompt is that one. A permission dialog whose hook
	// holds the decision is the hook's to report. A lease renewal of an
	// identified prompt goes on; one of an unidentified dialog the hook has since
	// claimed must not replace the hook's event.
	if !open || (turn.Status == TurnBlocked && !renewing) || (w.hookHoldsDialog(id, activity) && (!renewing || activity.Prompt == nil)) {
		return turn, hasTurn
	}
	summary := activity.Summary
	if prompt := activity.Prompt; prompt != nil && prompt.Title != "" && prompt.Title != summary {
		summary = summary + ": " + prompt.Title
	}
	details := PromptEventDetails(id, activity.Prompt)
	if activity.Prompt == nil {
		details["prompt_unidentified"] = unidentifiedReason(activity)
		details["next"] = unidentifiedNext(id)
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return turn, hasTurn
	}
	filedLate := late || gate.late && gate.turnID == turnID
	if _, err := w.UpdateWorkerProgress(id, classifier.WorkerProgress{
		TurnID: turnID, Status: "blocked", Phase: "working", Attention: "user_input",
		Summary: summary, EventKind: "needs_judgment", DetailsJSON: string(raw), LeaseSeconds: promptGateLeaseSeconds,
		ProgressEventID: paneGateEventID(turnID, promptID, filedLate),
	}); err != nil {
		return turn, hasTurn
	}
	w.mu.Lock()
	w.gates[id] = promptGate{turnID: turnID, promptID: promptID, filedAt: time.Now(), permission: activity.Prompt != nil && activity.Prompt.Kind == classifier.PromptPermission,
		late: filedLate}
	w.mu.Unlock()
	refresh()
	return turn, hasTurn
}

// paneGateEventID names the gate's blocked report:
// "pane-gate:<turn>:<prompt or unidentified>:<nanos>", with ":late" for a
// prompt filed on a turn opened for it. The turn keeps it as BlockedBy, which
// is how a daemon started again knows the gate was its own (rebuiltPromptGate).
func paneGateEventID(turnID, promptID string, late bool) string {
	id := fmt.Sprintf("pane-gate:%s:%s:%d", turnID, firstNonEmptyString(promptID, "unidentified"), time.Now().UnixNano())
	if late {
		id += ":late"
	}
	return id
}

// paneGateSummaries are the summaries the gate filed a blocked turn with
// before turns recorded BlockedBy (it adds ": <prompt title>" when the title
// differs). Only a Blocked turn with no BlockedBy is read by them.
var paneGateSummaries = []string{"Waiting for your choice", "Waiting for plan approval", "Waiting for Claude permission", "Waiting for Codex approval"}

// rebuiltPromptGate is the gate a daemon that started again had filed for a
// Session's turn, or false. The turn must be Blocked by the gate's report
// (BlockedBy names it). A turn Blocked before BlockedBy was recorded is the
// gate's when the pane still shows a prompt the permission hook does not hold
// (that prompt is what it waits on), or when it waits on the person with a
// summary only the gate writes. A Worker's own blocked report is never taken.
func (w *Watcher) rebuiltPromptGate(id string, turn TurnSnapshot, turnID string, activity classifier.ActivitySignal) (promptGate, bool) {
	if turn.Status != TurnBlocked || turn.TurnID != turnID {
		return promptGate{}, false
	}
	open := activity.State == classifier.StateBlocked
	// Taken back now: its lease is renewed on the gate's usual schedule from
	// here, not refiled at once (a refile is another blocked report).
	now := time.Now()
	if rest, ok := strings.CutPrefix(turn.BlockedBy, "pane-gate:"+turnID+":"); ok {
		parts := strings.Split(rest, ":")
		promptID := parts[0]
		if promptID == "unidentified" {
			promptID = ""
		}
		late := len(parts) > 2 && parts[len(parts)-1] == "late"
		permission := open && activity.Prompt != nil && activity.Prompt.ID == promptID && activity.Prompt.Kind == classifier.PromptPermission
		return promptGate{turnID: turnID, promptID: promptID, filedAt: now, permission: permission, late: late}, true
	}
	if turn.BlockedBy != "" || turn.Attention != "user_input" {
		return promptGate{}, false
	}
	if open && activity.Prompt != nil && !w.hookHoldsDialog(id, activity) {
		return promptGate{turnID: turnID, promptID: activity.Prompt.ID, filedAt: now, permission: activity.Prompt.Kind == classifier.PromptPermission}, true
	}
	if !open {
		// A sub-agent's permission dialog is not drawn in the pane: while a hook
		// holds a decision for the Session, the turn may be waiting on that.
		w.mu.RLock()
		holds := w.approvalHolds
		w.mu.RUnlock()
		if holds != nil && holds(id) {
			return promptGate{}, false
		}
		for _, summary := range paneGateSummaries {
			if turn.Summary == summary || strings.HasPrefix(turn.Summary, summary+": ") {
				return promptGate{turnID: turnID, filedAt: now}, true
			}
		}
	}
	return promptGate{}, false
}

// PromptEventDetails is what Brain reads in a Worker's needs_input for a
// blocking prompt, whichever path caught it: the pane gate or the permission
// hook. Both name the same event, carry the same structured prompt, and end in
// the one command that answers it.
func PromptEventDetails(sessionID string, prompt *classifier.Prompt) map[string]any {
	details := map[string]any{"event": "prompt_blocked"}
	if prompt == nil {
		return details
	}
	details["prompt"] = prompt
	details["answer_with"] = answerWith(sessionID, prompt)
	if prompt.Kind == classifier.PromptPermission {
		details["policy"] = permissionPolicy
	}
	return details
}

// unidentifiedNext is what Brain reads when a dialog is open and the screen
// gives it no id. The progress event id of the event is not a prompt id; the
// approval a permission hook holds for it is, and answering that sends no key.
func unidentifiedNext(sessionID string) string {
	return fmt.Sprintf("The screen gives this dialog no prompt id, so no key is sent for it. If a permission hook holds the decision, `mewla worker approvals -id %[1]s` lists it with the exact request, and `mewla worker answer -id %[1]s -prompt <its approval id> -choice <option number> -basis \"<the sentence of the brief that authorizes it>\"` answers it through the hook. Otherwise ask the user to answer it in the app, or have the Worker stop and run a shorter command.", strings.TrimSpace(sessionID))
}

const permissionPolicy = "Choose Allow only for what the Work's brief already authorizes, and quote that sentence as -basis. Use -escalate for anything the brief does not cover (other people's data, money, accounts or credentials, outside messages, irreversible deletion): the user is then told at once, and reads your -basis on their phone, so write it as one plain sentence with no command. Choose Deny to refuse it, with -basis saying why. If you do not answer within 3 minutes, the user is told."

// answerWith is the command Brain answers a prompt with.
func answerWith(sessionID string, prompt *classifier.Prompt) string {
	switch prompt.Kind {
	case classifier.PromptChoice:
		return fmt.Sprintf(`mewla worker answer -id %s -prompt %s -answers '<one {"selected":[<option number>],"other":"<text>"} per question, as a JSON array>'`, sessionID, prompt.ID)
	case classifier.PromptPermission:
		return fmt.Sprintf(`mewla worker answer -id %s -prompt %s -choice <option number> -basis "<the sentence of the brief that authorizes it>"  (or -escalate -basis "<why, one plain sentence>" to hand it to the user)`, sessionID, prompt.ID)
	case classifier.PromptSignIn:
		return "Signing in is the user's: it needs their account. Ask the user to answer it in the app."
	default:
		return fmt.Sprintf("mewla worker answer -id %s -prompt %s -choice <option number>", sessionID, prompt.ID)
	}
}

// OpenPromptTurn gives a blocking prompt a turn of its own when the Worker has
// none live: its last turn settled (a Worker reports done and stops while a
// background sub-agent keeps running) or never gained an Attempt. A settled
// turn is immutable, so a request raised after it cannot be filed on it, and
// Brain would never hear about it. The turn is a prepared signal admission for
// the Work, sent to nobody: the fact that files the prompt promotes it, the same
// way the Worker's own first report promotes its prompt-carried turn. The
// returned id is the turn that fact must name.
func (w *Watcher) OpenPromptTurn(sessionID, workID string) (string, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		reply, err := w.invokeRemote(remote, sessionID, RemoteOpenPromptTurn, RemoteArgs{WorkID: workID})
		return reply.Text, err
	}
	sessionID = strings.TrimSpace(sessionID)
	owner := w.sessionInputOwner()
	if owner == nil {
		return "", fmt.Errorf("the session input owner is unavailable")
	}
	identity, known := w.targetForSession(sessionID)
	if !known {
		return "", fmt.Errorf("target provider could not be proven")
	}
	turnID := "turn:" + uuid.NewString()
	digest := sha256.Sum256([]byte("prompt-turn\x00" + turnID))
	_, created, err := owner.prepareInputAdmission(InputAdmission{
		WorkID: strings.TrimSpace(workID), SessionID: sessionID, ProposedTurnID: turnID, Receipt: turnID,
		PayloadSHA256: hex.EncodeToString(digest[:]), ProcessIdentity: delegatedTurnIdentity(identity),
		PaneGeneration: w.currentPaneGeneration(sessionID), AcceptedAt: time.Now().UTC(),
		Mode: InputAdmissionFresh, SignalProtocol: true,
	})
	if err != nil {
		return "", fmt.Errorf("open a turn for the prompt: %w", err)
	}
	if !created {
		return "", fmt.Errorf("open a turn for the prompt: the turn already existed")
	}
	return turnID, nil
}

// latePromptSettle is how long a dialog must stay on a Worker with no live turn
// before a turn is opened for it. A dialog a permission hook just had answered
// is still on screen for a moment, and must not read as a new one.
var latePromptSettle = 3 * time.Second

type latePrompt struct {
	promptID string
	since    time.Time
}

// latePromptStands reports whether the same dialog has been open on the Worker
// for the settle time.
func (w *Watcher) latePromptStands(id, promptID string) bool {
	now := time.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.latePrompts == nil {
		w.latePrompts = map[string]latePrompt{}
	}
	seen, ok := w.latePrompts[id]
	if !ok || seen.promptID != promptID {
		seen = latePrompt{promptID: promptID, since: now}
		w.latePrompts[id] = seen
	}
	return now.Sub(seen.since) >= latePromptSettle
}

func (w *Watcher) forgetLatePrompt(id string) {
	w.mu.Lock()
	delete(w.latePrompts, id)
	w.mu.Unlock()
}

// openLatePromptTurn opens a turn for a prompt on a Worker with no live turn,
// on the Work its last prompt belonged to.
func (w *Watcher) openLatePromptTurn(id string) (string, bool) {
	w.mu.RLock()
	ledger, ok := w.turnLedger.(SessionWorkLedger)
	w.mu.RUnlock()
	if !ok {
		return "", false
	}
	workID, found := ledger.ActiveWorkOfSession(id)
	if !found {
		return "", false
	}
	turnID, err := w.OpenPromptTurn(id, workID)
	if err != nil {
		logger.Warn("prompt gate could not open a turn for a prompt", applog.Err(err), applog.Session(id))
		return "", false
	}
	return turnID, true
}

// SetApprovalHold installs how the gate learns that a permission hook holds
// the decision of a Session's dialog, so one dialog is reported once.
func (w *Watcher) SetApprovalHold(holds func(sessionID string) bool) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.approvalHolds = holds
	w.mu.Unlock()
}

// hookHoldsDialog is hookHoldsPrompt for the dialog an activity signal reports,
// whether or not the pane could identify it: a Claude permission dialog the
// screen cannot identify (a request taller than the pane scrolls its start
// away) still has the exact request in the hook's decision, which is the one
// Brain answers.
func (w *Watcher) hookHoldsDialog(sessionID string, activity classifier.ActivitySignal) bool {
	if activity.Prompt != nil {
		return w.hookHoldsPrompt(sessionID, activity.Prompt)
	}
	if activity.Source != "claude_pane_blocked" {
		return false
	}
	w.mu.RLock()
	holds := w.approvalHolds
	w.mu.RUnlock()
	return holds != nil && holds(sessionID)
}

func (w *Watcher) hookHoldsPrompt(sessionID string, prompt *classifier.Prompt) bool {
	if prompt == nil || prompt.Kind != classifier.PromptPermission {
		return false
	}
	w.mu.RLock()
	holds := w.approvalHolds
	w.mu.RUnlock()
	return holds != nil && holds(sessionID)
}

// PanePromptFiled reports whether the pane gate has already told Brain about
// the permission dialog open in a Session, so the hook that holds its decision
// does not tell Brain again.
func (w *Watcher) PanePromptFiled(sessionID string) bool {
	if remote, ok := w.remoteFor(sessionID); ok {
		return w.remoteBool(remote, sessionID, RemotePromptFiled, RemoteArgs{}, false)
	}
	w.mu.RLock()
	gate, filed := w.gates[sessionID]
	w.mu.RUnlock()
	return filed && gate.permission
}

// AnswerPrompt presses the option Number of the numbered menu open in a
// Session's pane, after proving the menu is still the prompt the answer was
// composed for. A choice prompt (AskUserQuestion) is answered through
// AnswerClaudeChoice instead.
func (w *Watcher) AnswerPrompt(sessionID, promptID string, number int) error {
	if remote, ok := w.remoteFor(sessionID); ok {
		_, err := w.invokeRemote(remote, sessionID, RemoteAnswerPrompt, RemoteArgs{PromptID: promptID, Number: number})
		return err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || strings.TrimSpace(promptID) == "" {
		return refusePrompt("name the Session and the prompt")
	}
	identity, known := w.targetForSession(sessionID)
	if !known {
		return refusePrompt("target provider could not be proven; no key was sent")
	}
	pane := &sessionClaudeChoicePane{watcher: w, sessionID: sessionID, identity: identity}
	return w.promptAnswered(sessionID, w.sessionInputOwner().serialized(sessionID, func() error {
		return w.answerPrompt(pane, sessionID, promptID, number)
	}))
}

// answerPrompt is AnswerPrompt on a pane, inside the Session's serialized input.
func (w *Watcher) answerPrompt(pane claudeChoicePane, sessionID, promptID string, number int) error {
	prompt, err := w.currentPrompt(pane, sessionID)
	if err != nil {
		return err
	}
	if prompt == nil || prompt.ID != promptID {
		return fmt.Errorf("%w: %w", ErrPromptGone, ErrClaudeChoiceRefused)
	}
	if prompt.Kind == classifier.PromptChoice {
		return refusePrompt("a question is answered with its answers, not one option")
	}
	var chosen *classifier.PromptOption
	for index := range prompt.Options {
		if prompt.Options[index].Number == number {
			chosen = &prompt.Options[index]
		}
	}
	if chosen == nil || number < 1 || number > 9 {
		return refusePrompt("the prompt has no option %d", number)
	}
	if chosen.Key != "" {
		// The screen names the key ("Press Enter to continue", "Esc to cancel").
		if err := pane.sendKey(chosen.Key); err != nil {
			return err
		}
	} else if prompt.Unnumbered {
		// A menu without numbers ignores a typed one: move its cursor, then Enter.
		if err := w.moveMenuCursor(pane, sessionID, *prompt, number); err != nil {
			return err
		}
		if err := pane.sendKey("Enter"); err != nil {
			return err
		}
	} else if err := pane.sendKey(fmt.Sprint(number)); err != nil {
		return err
	}
	deadline := time.Now().Add(claudeChoiceStepTimeout)
	for {
		time.Sleep(claudeChoicePollInterval)
		after, err := w.currentPrompt(pane, sessionID)
		if err != nil {
			return err
		}
		if after == nil || after.ID != promptID {
			return nil
		}
		if !time.Now().Before(deadline) {
			return refusePrompt("the prompt did not take option %d", number)
		}
	}
}

// promptTextMax bounds an answer typed into a prompt (a sign-in code).
const promptTextMax = 4096

// AnswerPromptText answers a prompt that takes text (a sign-in screen's code)
// with text, then Enter. The text is a credential: it is never logged.
func (w *Watcher) AnswerPromptText(sessionID, promptID, text string) error {
	if remote, ok := w.remoteFor(sessionID); ok {
		_, err := w.invokeRemote(remote, sessionID, RemoteAnswerPromptText, RemoteArgs{PromptID: promptID, Text: text})
		return err
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || strings.TrimSpace(promptID) == "" {
		return refusePrompt("name the Session and the prompt")
	}
	identity, known := w.targetForSession(sessionID)
	if !known {
		return refusePrompt("target provider could not be proven; no key was sent")
	}
	pane := &sessionClaudeChoicePane{watcher: w, sessionID: sessionID, identity: identity}
	return w.promptAnswered(sessionID, w.sessionInputOwner().serialized(sessionID, func() error {
		return w.answerPromptText(pane, sessionID, promptID, text)
	}))
}

func (w *Watcher) answerPromptText(pane claudeChoicePane, sessionID, promptID, text string) error {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > promptTextMax || strings.IndexFunc(text, func(r rune) bool { return r < ' ' || r == 0x7f }) >= 0 {
		return refusePrompt("the answer must be one line of text")
	}
	prompt, err := w.currentPrompt(pane, sessionID)
	if err != nil {
		return err
	}
	if prompt == nil || prompt.ID != promptID {
		return fmt.Errorf("%w: %w", ErrPromptGone, ErrClaudeChoiceRefused)
	}
	if prompt.Input == "" {
		return refusePrompt("this prompt is answered with an option, not text")
	}
	if err := pane.sendText(text); err != nil {
		return err
	}
	if err := pane.sendKey("Enter"); err != nil {
		return err
	}
	deadline := time.Now().Add(claudeChoiceStepTimeout)
	for {
		time.Sleep(claudeChoicePollInterval)
		after, err := w.currentPrompt(pane, sessionID)
		if err != nil {
			return err
		}
		if after == nil || after.ID != promptID {
			return nil
		}
		if !time.Now().Before(deadline) {
			return refusePrompt("the prompt did not take the text")
		}
	}
}

// moveMenuCursor brings the cursor of an unnumbered menu to option number,
// one arrow at a time. The menu is read again after every key: a different
// menu, or a cursor that does not move, stops it before anything is picked.
func (w *Watcher) moveMenuCursor(pane claudeChoicePane, sessionID string, prompt classifier.Prompt, number int) error {
	for steps := 0; ; steps++ {
		at := selectedOption(prompt)
		if at == number {
			return nil
		}
		if at == 0 || steps >= len(prompt.Options) {
			return refusePrompt("the menu's cursor could not be brought to option %d", number)
		}
		key := "Down"
		if number < at {
			key = "Up"
		}
		if err := pane.sendKey(key); err != nil {
			return err
		}
		deadline := time.Now().Add(claudeChoiceStepTimeout)
		for {
			time.Sleep(claudeChoicePollInterval)
			current, err := w.currentPrompt(pane, sessionID)
			if err != nil {
				return err
			}
			if current == nil || current.ID != prompt.ID {
				return fmt.Errorf("%w: %w", ErrPromptGone, ErrClaudeChoiceRefused)
			}
			if selectedOption(*current) != at {
				prompt = *current
				break
			}
			if !time.Now().Before(deadline) {
				return refusePrompt("the menu's cursor did not move")
			}
		}
	}
}

// selectedOption is the number of the option behind the cursor, 0 for none.
func selectedOption(prompt classifier.Prompt) int {
	for _, option := range prompt.Options {
		if option.Selected {
			return option.Number
		}
	}
	return 0
}

// refuseInputUnderPrompt is ErrPromptOpen, as definitely not submitted, when
// the pane shows a prompt; nil when it shows none or cannot be read (the send
// keeps its own guards then).
func (w *Watcher) refuseInputUnderPrompt(pane claudeChoicePane, sessionID, receipt string) error {
	prompt, err := w.currentPrompt(pane, sessionID)
	if err == nil && prompt != nil {
		return definitelyNotSubmitted(receipt, fmt.Errorf("%w (%s)", ErrPromptOpen, prompt.Title))
	}
	if title, open := w.unreadPromptOpen(pane, sessionID); open {
		return definitelyNotSubmitted(receipt, fmt.Errorf("%w (%s)", ErrPromptOpen, title))
	}
	return nil
}

// unreadPromptOpen reports a Claude prompt open in the pane that Mewla cannot
// read as one: a question taller than the pane, a permission it cannot
// identify, or a menu drawn in a layout it does not know yet (Claude Code
// 2.1.347 redrew the question). Text typed there fills the question's free-text
// row and Enter answers it (12-15: a person's chat messages became a question's
// "Other" answer), so a chat send is refused instead.
func (w *Watcher) unreadPromptOpen(pane claudeChoicePane, sessionID string) (string, bool) {
	worker := w.GetWorker(sessionID)
	if worker == nil {
		return "", false
	}
	content, err := pane.capture()
	if err != nil {
		return "", false
	}
	signal := w.activitySignal(*worker, content)
	if signal.State == classifier.StateBlocked && (signal.Source == "claude_pane_choice" || signal.Source == "claude_pane_blocked") {
		return signal.Summary, true
	}
	if signal.Provider == "claude" && classifier.ClaudeMenuOpen(content) {
		return "Waiting for your choice", true
	}
	return "", false
}

func refusePrompt(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrClaudeChoiceRefused, fmt.Sprintf(format, args...))
}

// CurrentPrompt reads the prompt open in a Session's pane right now.
func (w *Watcher) CurrentPrompt(sessionID string) (*classifier.Prompt, error) {
	if remote, ok := w.remoteFor(sessionID); ok {
		reply, err := w.invokeRemote(remote, sessionID, RemoteCurrentPrompt, RemoteArgs{})
		return reply.Prompt, err
	}
	sessionID = strings.TrimSpace(sessionID)
	identity, known := w.targetForSession(sessionID)
	if !known {
		return nil, refusePrompt("target provider could not be proven")
	}
	pane := &sessionClaudeChoicePane{watcher: w, sessionID: sessionID, identity: identity}
	prompt, err := w.currentPrompt(pane, sessionID)
	if prompt != nil || err != nil {
		return prompt, err
	}
	// A choice prompt taller than the pane is open but unreadable: say so
	// rather than report that it has passed.
	if content, captureErr := pane.capture(); captureErr == nil && parseClaudeChoiceScreen(content).Kind == claudeChoiceScreenClipped {
		return nil, refusePrompt(claudeChoiceClippedReason)
	}
	return nil, nil
}

func (w *Watcher) currentPrompt(pane claudeChoicePane, sessionID string) (*classifier.Prompt, error) {
	content, err := pane.capture()
	if err != nil {
		return nil, err
	}
	worker := w.GetWorker(sessionID)
	if worker == nil {
		return nil, refusePrompt("unknown Session")
	}
	signal := withChoicePrompt(w.activitySignal(*worker, content), content)
	if signal.State != classifier.StateBlocked {
		return nil, nil
	}
	if commandDialogSource(signal.Source) {
		dialogs, ok := pane.(interface {
			captureDialog() (string, classifier.CaptureInfo, error)
		})
		if !ok {
			return nil, nil
		}
		text, info, err := dialogs.captureDialog()
		if err != nil {
			return nil, err
		}
		signal = w.activitySignalCaptured(*worker, text, &info)
		if signal.State != classifier.StateBlocked {
			return nil, nil
		}
		if signal.Prompt == nil {
			return nil, refusePrompt("this dialog cannot be identified exactly (%s); no key was sent", unidentifiedReason(signal))
		}
	}
	if signal.Prompt != nil && signal.Prompt.Kind == classifier.PromptPermission {
		// The tool call it asks about, as the poll already named it (cached per
		// prompt): the record of the answer says what was approved.
		signal = w.enrichPrompt(sessionID, signal)
	}
	return signal.Prompt, nil
}

// unidentifiedReason says why a command dialog that is open has no id.
func unidentifiedReason(signal classifier.ActivitySignal) string {
	if signal.Unidentified != "" {
		return signal.Unidentified
	}
	return "the capture does not prove its first lines are present, the request is cut to fit the screen, or it has blank rows or painted trailing blanks the screen cannot tell from padding"
}

// commandDialogSource reports whether an activity signal is a Claude permission
// or Codex approval dialog: one that asks to run something, whose id must rest
// on an exact capture (capturePaneDialog).
func commandDialogSource(source string) bool {
	return source == "claude_pane_blocked" || source == "codex_pane_blocked"
}

// withDialogCapture gives a command dialog its prompt: the activity from the
// plain poll capture reports the dialog but carries no prompt, because that
// capture says nothing about what it holds. The dialog is read again from an
// exact capture of the whole scrollback.
func (w *Watcher) withDialogCapture(sessionID string, worker classifier.Worker, signal classifier.ActivitySignal) classifier.ActivitySignal {
	if signal.State != classifier.StateBlocked || !commandDialogSource(signal.Source) {
		return signal
	}
	text, info, err := w.sessions().captureDialog(sessionID)
	if err != nil {
		return signal
	}
	if captured := w.activitySignalCaptured(worker, text, &info); captured.State == classifier.StateBlocked {
		return captured
	}
	return signal
}
