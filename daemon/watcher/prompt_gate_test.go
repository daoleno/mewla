package watcher

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

const subAgentGatePane = "Claude Code\n● Agent(recon)\n────────────\n Bash command · from the general-purpose agent\n │ cd /x && sed -i s/a/b/ y\n │ Compound command contains cd with write operation - manual approval required\n\n Do you want to proceed?\n ❯ 1. Yes\n   2. No\n\n Esc to cancel · Tab to amend · ctrl+x ctrl+k twice to stop background agents\n"

// A delegated Worker blocked on a prompt nobody sits at must tell Brain: the
// prompt is filed to its turn once, with its options, and filed again as
// running when it goes away. The sub-agent compound-cd permission prompt of
// 2026-10-29 sat unseen for 30 minutes because the pane gate was only a colour.
func TestPromptGateFilesBlockedWithOptionsAndClears(t *testing.T) {
	w := New(0)
	sessionID := "mewla-worker-gate:@1"
	worker := classifier.Worker{ID: sessionID, Delegated: true, State: classifier.StateRunning, Command: "claude"}
	w.workers[sessionID] = &worker
	w.workerOrder = append(w.workerOrder, sessionID)
	ledger := newFakeTurnLedger()
	turn := TurnSnapshot{SessionID: sessionID, TurnID: "turn:gate", Status: TurnRunning, SignalProtocol: true}
	ledger.seed(sessionID, turn)
	w.SetTurnLedger(ledger)

	adapter := classifier.NewClaudeActivityAdapter()
	open := adapter.Infer(classifier.ActivityInput{Worker: worker, Capture: &classifier.CaptureInfo{Exact: true, Origin: "mewla-origin 00112233445566778899aabb"}, PaneContent: subAgentGatePane})
	if open.Prompt == nil {
		t.Fatalf("fixture has no structured prompt: %+v", open)
	}

	turn, _ = w.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
	if turn.Status != TurnBlocked || turn.Attention != "user_input" {
		t.Fatalf("turn not blocked: %+v", turn)
	}
	if len(ledger.applied) != 1 || ledger.applied[0].Kind != "attention" || ledger.applied[0].Class != EvidenceControl {
		t.Fatalf("applied: %+v", ledger.applied)
	}
	var details struct {
		Event      string            `json:"event"`
		Prompt     classifier.Prompt `json:"prompt"`
		AnswerWith string            `json:"answer_with"`
	}
	if err := json.Unmarshal([]byte(ledger.applied[0].DetailsJSON), &details); err != nil {
		t.Fatal(err)
	}
	if details.Event != "prompt_blocked" || details.Prompt.ID != open.Prompt.ID || len(details.Prompt.Options) != 2 ||
		!strings.Contains(details.AnswerWith, "worker answer -id "+sessionID+" -prompt "+open.Prompt.ID) {
		t.Fatalf("Brain would not learn the question and options: %+v", details)
	}

	// The same prompt on the next poll is not filed again.
	w.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
	if len(ledger.applied) != 1 {
		t.Fatalf("the same prompt was filed twice: %+v", ledger.applied)
	}

	// Answered: the pane no longer shows it.
	syncAnswered(w, sessionID, worker, turn)
	if len(ledger.applied) != 2 || ledger.applied[1].Kind != "running" || ledger.applied[1].Attention != "none" {
		t.Fatalf("the answered prompt was not cleared: %+v", ledger.applied)
	}
}

// A Worker can reach a prompt before its first progress report admitted its
// turn (the ledger holds only the prepared prompt). The prompt must still reach
// Brain: the gate's fact promotes the pending turn, as the Worker's own would.
func TestPromptGateReachesBrainBeforeTheTurnIsAdmitted(t *testing.T) {
	w := New(0)
	sessionID := "mewla-worker-early:@1"
	worker := classifier.Worker{ID: sessionID, Delegated: true, State: classifier.StateRunning, Command: "claude"}
	w.workers[sessionID] = &worker
	w.workerOrder = append(w.workerOrder, sessionID)
	ledger := newFakeTurnLedger()
	w.SetTurnLedger(ledger)
	pending, _, err := ledger.PrepareInputAdmission(InputAdmission{
		WorkID: "work", SessionID: sessionID, ProposedTurnID: "turn:early", SignalProtocol: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	open := classifier.NewClaudeActivityAdapter().Infer(classifier.ActivityInput{Worker: worker, Capture: &classifier.CaptureInfo{Exact: true, Origin: "mewla-origin 00112233445566778899aabb"}, PaneContent: subAgentGatePane})

	turn, has := w.syncPromptGate(sessionID, worker, true, open, TurnSnapshot{}, false, []InputAdmission{pending})
	if !has || turn.TurnID != "turn:early" || turn.Status != TurnBlocked {
		t.Fatalf("the pending turn was not promoted and blocked: %+v has=%v", turn, has)
	}
	if len(ledger.applied) != 1 || ledger.applied[0].TurnID != "turn:early" || ledger.applied[0].Kind != "attention" {
		t.Fatalf("applied: %+v", ledger.applied)
	}
}

// The lifecycle sweep expires a lease whether or not the turn is blocked and
// gives up on it after a grace period; a prompt left unanswered must keep its
// turn alive by renewing the lease while the same prompt stays open.
func TestPromptGateRenewsTheLeaseWhileThePromptStaysOpen(t *testing.T) {
	w := New(0)
	sessionID := "mewla-worker-renew:@1"
	worker := classifier.Worker{ID: sessionID, Delegated: true, State: classifier.StateRunning, Command: "claude"}
	w.workers[sessionID] = &worker
	w.workerOrder = append(w.workerOrder, sessionID)
	ledger := newFakeTurnLedger()
	turn := TurnSnapshot{SessionID: sessionID, TurnID: "turn:renew", Status: TurnRunning, SignalProtocol: true}
	ledger.seed(sessionID, turn)
	w.SetTurnLedger(ledger)
	open := classifier.NewClaudeActivityAdapter().Infer(classifier.ActivityInput{Worker: worker, Capture: &classifier.CaptureInfo{Exact: true, Origin: "mewla-origin 00112233445566778899aabb"}, PaneContent: subAgentGatePane})

	turn, _ = w.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
	w.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
	if len(ledger.applied) != 1 {
		t.Fatalf("renewed before it was due: %+v", ledger.applied)
	}

	w.mu.Lock()
	gate := w.gates[sessionID]
	gate.filedAt = time.Now().Add(-promptGateRenewEvery - time.Second)
	w.gates[sessionID] = gate
	w.mu.Unlock()
	w.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
	if len(ledger.applied) != 2 || ledger.applied[1].Kind != "attention" || ledger.applied[1].LeaseSeconds != promptGateLeaseSeconds {
		t.Fatalf("the lease was not renewed: %+v", ledger.applied)
	}
	w.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
	if len(ledger.applied) != 2 {
		t.Fatalf("renewed again immediately: %+v", ledger.applied)
	}
}

// A permission dialog whose hook holds the decision is the hook's to report:
// the pane gate files nothing, so Brain hears of one dialog once. Once the
// pane gate has filed it (it got there first), the hook is told so.
func TestPromptGateLeavesAHookHeldPermissionToTheHook(t *testing.T) {
	w := New(0)
	sessionID := "mewla-worker-hold:@1"
	worker := classifier.Worker{ID: sessionID, Delegated: true, State: classifier.StateRunning, Command: "claude"}
	w.workers[sessionID] = &worker
	w.workerOrder = append(w.workerOrder, sessionID)
	ledger := newFakeTurnLedger()
	turn := TurnSnapshot{SessionID: sessionID, TurnID: "turn:hold", Status: TurnRunning, SignalProtocol: true}
	ledger.seed(sessionID, turn)
	w.SetTurnLedger(ledger)
	open := classifier.NewClaudeActivityAdapter().Infer(classifier.ActivityInput{Worker: worker, Capture: &classifier.CaptureInfo{Exact: true, Origin: "mewla-origin 00112233445566778899aabb"}, PaneContent: subAgentGatePane})
	if open.Prompt == nil || open.Prompt.Kind != classifier.PromptPermission {
		t.Fatalf("fixture is not a permission dialog: %+v", open.Prompt)
	}

	held := true
	w.SetApprovalHold(func(string) bool { return held })
	w.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
	if len(ledger.applied) != 0 || w.PanePromptFiled(sessionID) {
		t.Fatalf("the pane gate reported a dialog its hook holds: %+v", ledger.applied)
	}

	// Hook not holding it (none installed, or already answered): the gate files.
	held = false
	turn, _ = w.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
	if len(ledger.applied) != 1 || !w.PanePromptFiled(sessionID) {
		t.Fatalf("the pane gate did not report the dialog: %+v", ledger.applied)
	}
	// The hook then takes it over: no second event, and the clear still happens.
	held = true
	turn, _ = w.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
	if len(ledger.applied) != 1 {
		t.Fatalf("the dialog was reported twice: %+v", ledger.applied)
	}
	syncAnswered(w, sessionID, worker, turn)
	if len(ledger.applied) != 2 || ledger.applied[1].Kind != "running" || w.PanePromptFiled(sessionID) {
		t.Fatalf("the answered dialog was not cleared: %+v", ledger.applied)
	}
}

// Whichever path catches a prompt, Brain reads the same event.
func TestPromptEventDetailsAreTheOneShape(t *testing.T) {
	prompt := &classifier.Prompt{ID: "abc", Kind: classifier.PromptPermission, Options: []classifier.PromptOption{{Number: 1, Label: "Yes"}, {Number: 2, Label: "No"}}}
	details := PromptEventDetails("%7", prompt)
	answer, _ := details["answer_with"].(string)
	if details["event"] != "prompt_blocked" || details["prompt"] != prompt ||
		!strings.Contains(answer, "mewla worker answer -id %7 -prompt abc -choice") || !strings.Contains(answer, "-basis") || !strings.Contains(answer, "-escalate") {
		t.Fatalf("details = %+v", details)
	}
	if plain := PromptEventDetails("%7", &classifier.Prompt{ID: "p", Kind: classifier.PromptPlan}); strings.Contains(plain["answer_with"].(string), "-basis") {
		t.Fatalf("a plan prompt asks for a basis: %+v", plain)
	}
}

// A Worker whose turn settled (it reported done and stopped while a background
// sub-agent keeps running) is asked a question by that sub-agent. The settled
// turn is immutable, so the question gets a turn of its own: a prepared signal
// admission for the Work, bound to the live process and pane, that no input was
// sent for.
func TestOpenPromptTurnPreparesASignalTurnForTheWork(t *testing.T) {
	w := New(0)
	sessionID := "mewla-worker-late:@1"
	identity := testSessionInputIdentity("claude")
	w.workers[sessionID] = &classifier.Worker{ID: sessionID, Delegated: true, State: classifier.StateDone, Command: "claude"}
	w.workerOrder = append(w.workerOrder, sessionID)
	w.targetOwnershipResolver = func(string) (bool, error) { return true, nil }
	w.targetProcessResolver = fixedSessionInputResolver(identity)
	input := newFakeSessionInputIO()
	input.paneValue.generation = "pane-now"
	w.sessionInput = newSessionInputOwner(input)
	ledger := newFakeTurnLedger()
	w.SetTurnLedger(ledger)

	turnID, err := w.OpenPromptTurn(sessionID, "work-1")
	if err != nil || !strings.HasPrefix(turnID, "turn:") {
		t.Fatalf("OpenPromptTurn = %q, %v", turnID, err)
	}
	pending, err := ledger.PendingInputAdmissions(sessionID)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending admissions: %+v %v", pending, err)
	}
	got := pending[0]
	if got.ProposedTurnID != turnID || got.WorkID != "work-1" || !got.SignalProtocol || got.ClaimToken != "" || got.Purpose != "" ||
		got.ProcessIdentity != delegatedTurnIdentity(identity) || got.PaneGeneration != "pane-now" {
		t.Fatalf("prepared admission: %+v", got)
	}
	if len(input.queues) != 0 {
		t.Fatalf("a turn opened for a prompt sent input to the Worker: %+v", input.queues)
	}

	// An unproven target gets no turn.
	w.targetProcessResolver = func(string) (targetProcessIdentity, bool) { return targetProcessIdentity{}, false }
	if _, err := w.OpenPromptTurn(sessionID, "work-1"); err == nil {
		t.Fatal("a turn was opened for a target that could not be proven")
	}
}

type workLedger struct {
	*fakeTurnLedger
	active map[string]string
}

func (l workLedger) ActiveWorkOfSession(sessionID string) (string, bool) {
	workID, ok := l.active[sessionID]
	return workID, ok
}

// A Worker reported done and stopped; a background result wakes it into a
// permission dialog. The settled turn takes nothing, so the dialog is filed on a
// turn opened for it, and answering it settles that turn again.
func TestPromptGateOpensATurnForADialogAfterTheWorkersTurnSettled(t *testing.T) {
	window := latePromptSettle
	latePromptSettle = 0
	t.Cleanup(func() { latePromptSettle = window })
	w := New(0)
	sessionID := "mewla-worker-woken:@1"
	worker := classifier.Worker{ID: sessionID, Delegated: true, State: classifier.StateDone, Command: "claude"}
	w.workers[sessionID] = &worker
	w.workerOrder = append(w.workerOrder, sessionID)
	w.targetOwnershipResolver = func(string) (bool, error) { return true, nil }
	w.targetProcessResolver = fixedSessionInputResolver(testSessionInputIdentity("claude"))
	w.sessionInput = newSessionInputOwner(newFakeSessionInputIO())
	ledger := workLedger{fakeTurnLedger: newFakeTurnLedger(), active: map[string]string{sessionID: "work-1"}}
	settled := TurnSnapshot{SessionID: sessionID, TurnID: "turn:settled", Status: TurnDone, SignalProtocol: true}
	ledger.seed(sessionID, settled)
	w.SetTurnLedger(ledger)
	open := classifier.NewClaudeActivityAdapter().Infer(classifier.ActivityInput{Worker: worker, Capture: &classifier.CaptureInfo{Exact: true, Origin: "mewla-origin 00112233445566778899aabb"}, PaneContent: subAgentGatePane})
	if open.Prompt == nil {
		t.Fatalf("fixture has no structured prompt: %+v", open)
	}

	turn, _ := w.syncPromptGate(sessionID, worker, true, open, settled, true, nil)
	if turn.Status != TurnBlocked || turn.TurnID == "turn:settled" {
		t.Fatalf("the dialog was not filed on a turn of its own: %+v", turn)
	}
	if len(ledger.applied) != 1 || ledger.applied[0].TurnID != turn.TurnID || ledger.applied[0].Kind != "attention" {
		t.Fatalf("applied: %+v", ledger.applied)
	}
	prepared, found, _ := ledger.InputAdmission(sessionID, turn.TurnID)
	if !found || prepared.WorkID != "work-1" || !prepared.SignalProtocol {
		t.Fatalf("the opened turn belongs to the wrong Work: %+v found=%v", prepared, found)
	}

	// The same dialog on the next poll opens nothing more.
	w.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
	if len(ledger.applied) != 1 {
		t.Fatalf("the same dialog was filed twice: %+v", ledger.applied)
	}

	// Answered: the opened turn settles as done, not running, so Brain reviews
	// the result the Worker had reported.
	syncAnswered(w, sessionID, worker, turn)
	if len(ledger.applied) != 2 || ledger.applied[1].TurnID != turn.TurnID || ledger.applied[1].Kind != "done" {
		t.Fatalf("the answered dialog did not settle its turn: %+v", ledger.applied)
	}
}

func TestPromptGateOpensNoTurnWhenItShouldNot(t *testing.T) {
	window := latePromptSettle
	t.Cleanup(func() { latePromptSettle = window })
	setup := func(active map[string]string) (*Watcher, classifier.Worker, workLedger, classifier.ActivitySignal, TurnSnapshot) {
		w := New(0)
		sessionID := "mewla-worker-quiet:@1"
		worker := classifier.Worker{ID: sessionID, Delegated: true, State: classifier.StateDone, Command: "claude"}
		w.workers[sessionID] = &worker
		w.workerOrder = append(w.workerOrder, sessionID)
		w.targetOwnershipResolver = func(string) (bool, error) { return true, nil }
		w.targetProcessResolver = fixedSessionInputResolver(testSessionInputIdentity("claude"))
		w.sessionInput = newSessionInputOwner(newFakeSessionInputIO())
		ledger := workLedger{fakeTurnLedger: newFakeTurnLedger(), active: active}
		settled := TurnSnapshot{SessionID: sessionID, TurnID: "turn:settled", Status: TurnDone, SignalProtocol: true}
		ledger.seed(sessionID, settled)
		w.SetTurnLedger(ledger)
		open := classifier.NewClaudeActivityAdapter().Infer(classifier.ActivityInput{Worker: worker, Capture: &classifier.CaptureInfo{Exact: true, Origin: "mewla-origin 00112233445566778899aabb"}, PaneContent: subAgentGatePane})
		return w, worker, ledger, open, settled
	}
	// A dialog that has only just appeared (or a hook has just had answered).
	latePromptSettle = time.Hour
	w, worker, ledger, open, settled := setup(map[string]string{"mewla-worker-quiet:@1": "work-1"})
	w.syncPromptGate(worker.ID, worker, true, open, settled, true, nil)
	if pending, _ := ledger.PendingInputAdmissions(worker.ID); len(pending) != 0 || len(ledger.applied) != 0 {
		t.Fatalf("a dialog that had not stood a moment opened a turn: %+v %+v", pending, ledger.applied)
	}
	// A Work that is done or unknown to the Session.
	latePromptSettle = 0
	w, worker, ledger, open, settled = setup(map[string]string{})
	w.syncPromptGate(worker.ID, worker, true, open, settled, true, nil)
	if pending, _ := ledger.PendingInputAdmissions(worker.ID); len(pending) != 0 || len(ledger.applied) != 0 {
		t.Fatalf("a turn was opened with no Work to raise it on: %+v %+v", pending, ledger.applied)
	}
	// A dialog a permission hook holds is the hook's to report.
	w, worker, ledger, open, settled = setup(map[string]string{"mewla-worker-quiet:@1": "work-1"})
	w.SetApprovalHold(func(string) bool { return true })
	w.syncPromptGate(worker.ID, worker, true, open, settled, true, nil)
	if pending, _ := ledger.PendingInputAdmissions(worker.ID); len(pending) != 0 || len(ledger.applied) != 0 {
		t.Fatalf("the gate opened a turn for a dialog its hook holds: %+v %+v", pending, ledger.applied)
	}
}

// The settle window is measured across polls: the dialog is noted on the first
// poll that sees it and opens a turn on the first poll after the window.
func TestPromptGateOpensTheTurnOnceTheDialogHasStoodForTheWindow(t *testing.T) {
	window := latePromptSettle
	latePromptSettle = 40 * time.Millisecond
	t.Cleanup(func() { latePromptSettle = window })
	w := New(0)
	sessionID := "mewla-worker-stands:@1"
	worker := classifier.Worker{ID: sessionID, Delegated: true, State: classifier.StateDone, Command: "claude"}
	w.workers[sessionID] = &worker
	w.workerOrder = append(w.workerOrder, sessionID)
	w.targetOwnershipResolver = func(string) (bool, error) { return true, nil }
	w.targetProcessResolver = fixedSessionInputResolver(testSessionInputIdentity("claude"))
	w.sessionInput = newSessionInputOwner(newFakeSessionInputIO())
	ledger := workLedger{fakeTurnLedger: newFakeTurnLedger(), active: map[string]string{sessionID: "work-1"}}
	settled := TurnSnapshot{SessionID: sessionID, TurnID: "turn:settled", Status: TurnDone, SignalProtocol: true}
	ledger.seed(sessionID, settled)
	w.SetTurnLedger(ledger)
	open := classifier.NewClaudeActivityAdapter().Infer(classifier.ActivityInput{Worker: worker, Capture: &classifier.CaptureInfo{Exact: true, Origin: "mewla-origin 00112233445566778899aabb"}, PaneContent: subAgentGatePane})

	w.syncPromptGate(sessionID, worker, true, open, settled, true, nil)
	if len(ledger.applied) != 0 {
		t.Fatalf("a dialog that had not stood the window opened a turn: %+v", ledger.applied)
	}
	// Polled again inside the window: still the same dialog, still waiting.
	w.syncPromptGate(sessionID, worker, true, open, settled, true, nil)
	if len(ledger.applied) != 0 {
		t.Fatalf("a second poll inside the window opened a turn: %+v", ledger.applied)
	}
	time.Sleep(60 * time.Millisecond)
	w.syncPromptGate(sessionID, worker, true, open, settled, true, nil)
	if len(ledger.applied) != 1 || ledger.applied[0].Kind != "attention" {
		t.Fatalf("the dialog that stood the window was not filed: %+v", ledger.applied)
	}

	// A dialog that went away starts the window over.
	w2 := w
	w2.forgetLatePrompt(sessionID)
	if _, seen := w2.latePrompts[sessionID]; seen {
		t.Fatal("the window survived forgetting the dialog")
	}
}

// syncAnswered polls a Session whose pane has stopped showing its filed
// prompt, once to start the absence and again after the absence has lasted.
func syncAnswered(w *Watcher, sessionID string, worker classifier.Worker, turn TurnSnapshot) {
	w.syncPromptGate(sessionID, worker, true, classifier.ActivitySignal{}, turn, true, nil)
	w.mu.Lock()
	if gate, ok := w.gates[sessionID]; ok && !gate.absentSince.IsZero() {
		gate.absentSince = time.Now().Add(-promptGateClearAfter - time.Second)
		w.gates[sessionID] = gate
	}
	w.mu.Unlock()
	w.syncPromptGate(sessionID, worker, true, classifier.ActivitySignal{}, turn, true, nil)
}

// A dialog that blinks out of one poll (a redraw, a half-read frame) is still
// the same dialog. Filing it answered and then blocked again made one pane
// state change per blink, and each blocked pushed to the person's phone: about
// 100 identical "needs input" pushes in two minutes on 2026-10-30.
func TestPromptGateSurvivesABlinkingDialog(t *testing.T) {
	w := New(0)
	sessionID := "mewla-worker-blink:@1"
	worker := classifier.Worker{ID: sessionID, Delegated: true, State: classifier.StateRunning, Command: "claude"}
	w.workers[sessionID] = &worker
	w.workerOrder = append(w.workerOrder, sessionID)
	ledger := newFakeTurnLedger()
	turn := TurnSnapshot{SessionID: sessionID, TurnID: "turn:blink", Status: TurnRunning, SignalProtocol: true}
	ledger.seed(sessionID, turn)
	w.SetTurnLedger(ledger)
	open := classifier.NewClaudeActivityAdapter().Infer(classifier.ActivityInput{Worker: worker, Capture: &classifier.CaptureInfo{Exact: true, Origin: "mewla-origin 00112233445566778899aabb"}, PaneContent: subAgentGatePane})

	turn, _ = w.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
	for range 20 {
		turn, _ = w.syncPromptGate(sessionID, worker, true, classifier.ActivitySignal{}, turn, true, nil)
		turn, _ = w.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
	}
	if len(ledger.applied) != 1 {
		t.Fatalf("a blinking dialog was filed %d times, want once: %+v", len(ledger.applied), ledger.applied)
	}
	// Answered for real: gone for longer than a blink.
	syncAnswered(w, sessionID, worker, turn)
	if len(ledger.applied) != 2 || ledger.applied[1].Kind != "running" {
		t.Fatalf("the answered dialog was not cleared: %+v", ledger.applied)
	}
}

// The real incident (2026-10-30, turn 5b78e865 on %763): the open permission
// dialog read as a different prompt on every poll, so the gate filed it
// answered then blocked 83 times in 82 seconds (clear and refile 40ms apart,
// polls 0.7-1.6s apart), and each blocked was a push. A dialog whose id churns
// is filed once; a new dialog that holds its id still replaces the old one.
func TestPromptGateFilesAChurningPromptIdOnce(t *testing.T) {
	w := New(0)
	sessionID := "mewla-worker-churn:@1"
	worker := classifier.Worker{ID: sessionID, Delegated: true, State: classifier.StateRunning, Command: "claude"}
	w.workers[sessionID] = &worker
	w.workerOrder = append(w.workerOrder, sessionID)
	ledger := newFakeTurnLedger()
	turn := TurnSnapshot{SessionID: sessionID, TurnID: "turn:churn", Status: TurnRunning, SignalProtocol: true}
	ledger.seed(sessionID, turn)
	w.SetTurnLedger(ledger)
	open := classifier.NewClaudeActivityAdapter().Infer(classifier.ActivityInput{Worker: worker, Capture: &classifier.CaptureInfo{Exact: true, Origin: "mewla-origin 00112233445566778899aabb"}, PaneContent: subAgentGatePane})
	withID := func(id string) classifier.ActivitySignal {
		signal := open
		prompt := *open.Prompt
		prompt.ID = id
		signal.Prompt = &prompt
		return signal
	}

	turn, _ = w.syncPromptGate(sessionID, worker, true, withID("id-0"), turn, true, nil)
	for i := 1; i <= 83; i++ {
		turn, _ = w.syncPromptGate(sessionID, worker, true, withID("id-"+strings.Repeat("x", i)), turn, true, nil)
	}
	if len(ledger.applied) != 1 {
		t.Fatalf("a churning prompt id was filed %d times, want once", len(ledger.applied))
	}

	// A different dialog that holds its id replaces it, once it has stood still.
	w.syncPromptGate(sessionID, worker, true, withID("next"), turn, true, nil)
	w.mu.Lock()
	gate := w.gates[sessionID]
	gate.pendingSince = time.Now().Add(-promptGateClearAfter - time.Second)
	w.gates[sessionID] = gate
	w.mu.Unlock()
	w.syncPromptGate(sessionID, worker, true, withID("next"), turn, true, nil)
	if len(ledger.applied) != 3 || ledger.applied[1].Kind != "running" || ledger.applied[2].Kind != "attention" {
		t.Fatalf("a new dialog did not replace the old one: %d facts", len(ledger.applied))
	}
}

// restartedWatcher is a daemon started again over the same ledger: its gates
// (kept in memory) are gone, the ledger's turn is not.
func restartedWatcher(sessionID string, worker classifier.Worker, ledger *fakeTurnLedger) *Watcher {
	w := New(0)
	w.workers[sessionID] = &worker
	w.workerOrder = append(w.workerOrder, sessionID)
	w.SetTurnLedger(ledger)
	return w
}

// 12-08: the dev daemon reloaded while a Worker's question was filed. The
// question was answered after the reload, the Worker went on working, and its
// turn stayed Blocked "Waiting for your choice": the new daemon had no gate to
// clear. The gate is taken back from the turn the ledger keeps.
func TestPromptGateIsTakenBackAfterADaemonRestart(t *testing.T) {
	sessionID := "mewla-worker-restart:@1"
	worker := classifier.Worker{ID: sessionID, Delegated: true, State: classifier.StateRunning, Command: "claude"}
	open := classifier.NewClaudeActivityAdapter().Infer(classifier.ActivityInput{Worker: worker, Capture: &classifier.CaptureInfo{Exact: true, Origin: "mewla-origin 00112233445566778899aabb"}, PaneContent: subAgentGatePane})
	if open.Prompt == nil {
		t.Fatalf("fixture has no structured prompt: %+v", open)
	}
	file := func() (*fakeTurnLedger, TurnSnapshot) {
		ledger := newFakeTurnLedger()
		turn := TurnSnapshot{SessionID: sessionID, TurnID: "turn:restart", Status: TurnRunning, SignalProtocol: true}
		ledger.seed(sessionID, turn)
		before := restartedWatcher(sessionID, worker, ledger)
		turn, _ = before.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
		if turn.Status != TurnBlocked || !strings.HasPrefix(turn.BlockedBy, "pane-gate:turn:restart:"+open.Prompt.ID+":") {
			t.Fatalf("filed turn: %+v", turn)
		}
		return ledger, turn
	}

	t.Run("answered after the restart", func(t *testing.T) {
		ledger, turn := file()
		w := restartedWatcher(sessionID, worker, ledger)
		// Still open: taken back, not filed again (no second push).
		w.syncPromptGate(sessionID, worker, true, open, turn, true, nil)
		if len(ledger.applied) != 1 {
			t.Fatalf("the open prompt was filed again: %+v", ledger.applied)
		}
		syncAnswered(w, sessionID, worker, turn)
		if len(ledger.applied) != 2 || ledger.applied[1].Kind != "running" || ledger.snapshot(sessionID).Status != TurnRunning {
			t.Fatalf("the answered prompt was not cleared: %+v", ledger.applied)
		}
	})
	t.Run("answered while the daemon was down", func(t *testing.T) {
		ledger, turn := file()
		w := restartedWatcher(sessionID, worker, ledger)
		syncAnswered(w, sessionID, worker, turn)
		if len(ledger.applied) != 2 || ledger.applied[1].Kind != "running" || ledger.snapshot(sessionID).Status != TurnRunning {
			t.Fatalf("the answered prompt was not cleared: %+v", ledger.applied)
		}
	})
	t.Run("a turn blocked before BlockedBy was kept", func(t *testing.T) {
		for _, summary := range []string{"Waiting for your choice", "Waiting for Claude permission: Bash command"} {
			ledger := newFakeTurnLedger()
			turn := TurnSnapshot{SessionID: sessionID, TurnID: "turn:old", Status: TurnBlocked, Attention: "user_input", Summary: summary, SignalProtocol: true}
			ledger.seed(sessionID, turn)
			syncAnswered(restartedWatcher(sessionID, worker, ledger), sessionID, worker, turn)
			if len(ledger.applied) != 1 || ledger.applied[0].Kind != "running" {
				t.Fatalf("%q: the old gate's turn was not cleared: %+v", summary, ledger.applied)
			}
		}
	})
	t.Run("an old turn waits on a decision a hook holds", func(t *testing.T) {
		ledger := newFakeTurnLedger()
		turn := TurnSnapshot{SessionID: sessionID, TurnID: "turn:held", Status: TurnBlocked, Attention: "user_input", Summary: "Waiting for Claude permission: Bash command", SignalProtocol: true}
		ledger.seed(sessionID, turn)
		w := restartedWatcher(sessionID, worker, ledger)
		w.SetApprovalHold(func(string) bool { return true })
		syncAnswered(w, sessionID, worker, turn)
		if len(ledger.applied) != 0 || ledger.snapshot(sessionID).Status != TurnBlocked {
			t.Fatalf("a held decision's turn was cleared: %+v", ledger.applied)
		}
	})
	t.Run("a Worker's own blocked report is never taken", func(t *testing.T) {
		for _, turn := range []TurnSnapshot{
			{SessionID: sessionID, TurnID: "turn:own", Status: TurnBlocked, Attention: "user_input", Summary: "Need the owner's call on the schema", BlockedBy: "c0ffee", SignalProtocol: true},
			{SessionID: sessionID, TurnID: "turn:own", Status: TurnBlocked, Attention: "user_input", Summary: "Waiting for your choice", BlockedBy: "c0ffee", SignalProtocol: true},
			{SessionID: sessionID, TurnID: "turn:own", Status: TurnBlocked, Attention: "user_input", Summary: "Need the owner's call on the schema", SignalProtocol: true},
		} {
			ledger := newFakeTurnLedger()
			ledger.seed(sessionID, turn)
			syncAnswered(restartedWatcher(sessionID, worker, ledger), sessionID, worker, turn)
			if len(ledger.applied) != 0 || ledger.snapshot(sessionID).Status != TurnBlocked {
				t.Fatalf("%+v: the Worker's report was cleared: %+v", turn, ledger.applied)
			}
		}
	})
}
