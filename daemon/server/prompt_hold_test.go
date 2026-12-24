package server

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/answered"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/push"
	"github.com/daoleno/mewla/daemon/watcher"
)

const rawCommand = "cd ~/.cache/x && cat > prepare.sh <<'E' #!/bin/bash"

// wordedPusher records what the phone would show and what was taken back.
type wordedPusher struct {
	recordingNotificationPusher
	mu        sync.Mutex
	shown     []string
	withdrawn []string
}

func (p *wordedPusher) NotifyWorker(kind string, notice push.WorkerNotice) error {
	title, body := push.WorkerMessageText(kind, notice)
	p.mu.Lock()
	p.shown = append(p.shown, title+" | "+body)
	p.mu.Unlock()
	return nil
}

func (p *wordedPusher) WithdrawWorker(workerID string) error {
	p.mu.Lock()
	p.withdrawn = append(p.withdrawn, workerID)
	p.mu.Unlock()
	return nil
}

func (p *wordedPusher) pushes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.shown...)
}

// holdClock is the test's time and timers.
type holdClock struct {
	now    time.Time
	timers []holdTimer
}

type holdTimer struct {
	at  time.Time
	run func()
}

func (c *holdClock) after(wait time.Duration, run func()) {
	c.timers = append(c.timers, holdTimer{c.now.Add(wait), run})
}

// advance moves time on, running what comes due in order.
func (c *holdClock) advance(by time.Duration) {
	end := c.now.Add(by)
	for {
		next := -1
		for index, timer := range c.timers {
			if !timer.at.After(end) && (next < 0 || timer.at.Before(c.timers[next].at)) {
				next = index
			}
		}
		if next < 0 {
			break
		}
		timer := c.timers[next]
		c.timers = append(c.timers[:next], c.timers[next+1:]...)
		c.now = timer.at
		timer.run()
	}
	c.now = end
}

type heldRig struct {
	srv    *Server
	pusher *wordedPusher
	clock  *holdClock
	worker *classifier.Worker
	turnID string
}

func newHeldRig(t *testing.T) *heldRig {
	t.Helper()
	srv, turnID := ledgerNotificationServer(t, "agent-1")
	rig := &heldRig{srv: srv, pusher: &wordedPusher{}, clock: &holdClock{now: time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)}, turnID: turnID}
	rig.wire(t, filepath.Join(t.TempDir(), "worker-pushes.json"))
	return rig
}

// wire gives the rig's Server the test's clock, pusher and Session.
func (r *heldRig) wire(t *testing.T, statePath string) {
	t.Helper()
	r.srv.pusher = r.pusher
	r.srv.workerPushPath = statePath
	r.srv.computerName = "Desk"
	r.srv.workerPushNow = func() time.Time { return r.clock.now }
	r.srv.holdAfter = r.clock.after
	r.srv.brainAnswers = func() bool { return true }
	r.srv.getWorkerOverride = func(string) *classifier.Worker { return r.worker }
}

// restart is the same daemon started again on the same state.
func (r *heldRig) restart(t *testing.T) {
	t.Helper()
	old := r.srv
	srv, _ := ledgerNotificationServer(t, "agent-1")
	srv.brain = old.brain
	r.srv = srv
	r.clock.timers = nil
	r.wire(t, old.workerPushPath)
	srv.resumePromptHolds()
}

func (r *heldRig) event(oldState, newState string) watcher.SessionEvent {
	ev := notificationTransition("agent-1", oldState, newState)
	ev.TurnID = r.turnID
	ev.Worker.Name = "0G Settlement"
	ev.Worker.Window = "0G Settlement"
	if newState == "blocked" {
		ev.Worker.Summary = "Waiting on a permission prompt: Bash " + rawCommand
		ev.Worker.Prompt = &classifier.Prompt{ID: "P", Kind: classifier.PromptPermission, Tool: "Bash", Summary: rawCommand}
	}
	r.worker = ev.Worker
	return ev
}

func (r *heldRig) blocked() { r.srv.maybeNotifyForSessionEvent(r.event("running", "blocked")) }
func (r *heldRig) resumed() { r.srv.maybeNotifyForSessionEvent(r.event("blocked", "running")) }

func wantPushes(t *testing.T, rig *heldRig, want ...string) {
	t.Helper()
	got := rig.pusher.pushes()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("phone showed:\n%q\nwant:\n%q", got, want)
	}
}

const (
	neutralPush = "0G Settlement needs your OK | Asks permission to run a command on Desk."
	describedIs = "0G Settlement needs your OK | Asks permission to run a command: Prepare the testnet roll."
)

func TestPromptBrainAnswersInTimeNeverReachesThePhone(t *testing.T) {
	rig := newHeldRig(t)
	rig.blocked()
	rig.clock.advance(BrainAnswerWait - time.Second)
	rig.resumed()
	rig.clock.advance(time.Hour)
	wantPushes(t, rig)
	if len(rig.pusher.withdrawn) != 0 {
		t.Fatalf("withdrew a push that was never sent: %v", rig.pusher.withdrawn)
	}
}

func TestPromptBrainLeavesUnansweredIsPushedOnceAfterTheWait(t *testing.T) {
	rig := newHeldRig(t)
	rig.srv.NotePromptAsk("agent-1", PromptAsk{Tool: "Bash", Target: rawCommand, Does: "Prepare the testnet roll"})
	rig.blocked()
	rig.clock.advance(BrainAnswerWait - time.Second)
	rig.blocked() // a lease renewal or a redraw
	wantPushes(t, rig)
	rig.clock.advance(time.Second)
	wantPushes(t, rig, describedIs)
	rig.blocked()
	rig.clock.advance(time.Hour)
	wantPushes(t, rig, describedIs)
}

func TestPromptEscalatedByBrainIsPushedAtOnceWithItsReason(t *testing.T) {
	rig := newHeldRig(t)
	rig.blocked()
	wantPushes(t, rig)
	rig.srv.HandOverPrompt("agent-1", "It deletes files the brief does not name")
	want := neutralPush + " Brain: It deletes files the brief does not name."
	wantPushes(t, rig, want)
	// The gate's own timeout hands over again: one push.
	rig.srv.HandOverPrompt("agent-1", "")
	rig.clock.advance(time.Hour)
	wantPushes(t, rig, want)
}

func TestPromptEscalatedBeforeTheSessionShowsItIsStillPushedAtOnce(t *testing.T) {
	rig := newHeldRig(t)
	rig.srv.HandOverPrompt("agent-1", "Outside the brief")
	wantPushes(t, rig)
	rig.blocked()
	wantPushes(t, rig, neutralPush+" Brain: Outside the brief.")
}

func TestPromptIsPushedAtOnceWhenBrainIsNotRunning(t *testing.T) {
	rig := newHeldRig(t)
	rig.srv.brainAnswers = func() bool { return false }
	rig.blocked()
	wantPushes(t, rig, neutralPush)
}

func TestSignInIsThePersonsAtOnce(t *testing.T) {
	rig := newHeldRig(t)
	ev := rig.event("running", "blocked")
	ev.Worker.Prompt = &classifier.Prompt{ID: "S", Kind: classifier.PromptSignIn}
	rig.srv.maybeNotifyForSessionEvent(ev)
	wantPushes(t, rig, "0G Settlement needs you to sign in | Cannot go on until you sign in on Desk.")
}

func TestPromptWaitSurvivesARestartAndIsNotDoubled(t *testing.T) {
	rig := newHeldRig(t)
	rig.blocked()
	rig.clock.advance(time.Minute)
	rig.restart(t)
	rig.clock.advance(BrainAnswerWait - time.Minute - time.Second)
	wantPushes(t, rig)
	rig.clock.advance(time.Second)
	wantPushes(t, rig, neutralPush)
	// Rediscovered, then another restart: the person has heard it.
	rig.blocked()
	rig.restart(t)
	rig.blocked()
	rig.clock.advance(time.Hour)
	wantPushes(t, rig, neutralPush)
}

// A daemon that stops while a hook waits records that ask as passed with no
// answer (seen on the 12-24 walk). That is no answer: the wait is not started
// again, and a push already sent is not sent again.
func TestARecordThatNobodyAnsweredNeitherRestartsTheWaitNorRepeatsThePush(t *testing.T) {
	rig := newHeldRig(t)
	ledger, err := answered.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	passed := func(id string) {
		if _, _, err := ledger.Record(answered.Request{ID: id, Kind: answered.KindApproval, SessionID: "agent-1",
			Outcome: answered.OutcomeNotAnswered, By: answered.Answerer{Kind: answered.ByTimeout}, AnsweredAt: rig.clock.now}); err != nil {
			t.Fatal(err)
		}
	}
	rig.srv.answered = ledger
	rig.blocked()
	rig.clock.advance(time.Minute)
	passed("approval:1")
	rig.restart(t)
	rig.srv.answered = ledger
	rig.blocked()
	rig.clock.advance(BrainAnswerWait - time.Minute)
	wantPushes(t, rig, neutralPush)
	passed("approval:2")
	rig.restart(t)
	rig.srv.answered = ledger
	rig.blocked()
	rig.clock.advance(time.Hour)
	wantPushes(t, rig, neutralPush)
}

func TestPromptDueDuringADowntimeIsPushedOnceTheSessionIsListed(t *testing.T) {
	rig := newHeldRig(t)
	rig.blocked()
	worker := rig.worker
	rig.clock.now = rig.clock.now.Add(time.Hour)
	rig.restart(t)
	rig.worker = nil // not discovered yet
	rig.clock.advance(promptHoldRetry)
	wantPushes(t, rig)
	rig.worker = worker
	rig.clock.advance(promptHoldRetry)
	wantPushes(t, rig, neutralPush)
}

func TestPushedPromptAnsweredLaterIsWithdrawn(t *testing.T) {
	rig := newHeldRig(t)
	rig.blocked()
	rig.clock.advance(BrainAnswerWait)
	wantPushes(t, rig, neutralPush)

	// A blink of the dialog is not an answer.
	rig.resumed()
	rig.clock.advance(time.Second)
	rig.blocked()
	rig.clock.advance(time.Minute)
	if len(rig.pusher.withdrawn) != 0 {
		t.Fatalf("a blink withdrew the push: %v", rig.pusher.withdrawn)
	}

	rig.resumed()
	rig.clock.advance(workerPushMovedOn)
	if got := rig.pusher.withdrawn; len(got) != 1 || got[0] != "agent-1" {
		t.Fatalf("withdrawn = %v, want the answered Session once", got)
	}
}

func TestPushedPromptAnsweredWhileTheDaemonWasAwayIsWithdrawn(t *testing.T) {
	rig := newHeldRig(t)
	rig.blocked()
	rig.clock.advance(BrainAnswerWait)
	rig.event("blocked", "running")
	rig.restart(t)
	rig.clock.advance(pushRestartCheck + workerPushMovedOn)
	if got := rig.pusher.withdrawn; len(got) != 1 {
		t.Fatalf("withdrawn = %v, want one", got)
	}
}

// The live notification and widgets ask the person when the push does, not
// before; a Session the person started themselves asks at once.
func TestLiveSurfacesAskOnlyForThePersonsPrompts(t *testing.T) {
	rig := newHeldRig(t)
	rig.blocked()
	if rig.srv.asksPerson(rig.worker, 0) {
		t.Fatal("a prompt Brain holds asks the person")
	}
	rig.clock.advance(BrainAnswerWait)
	if !rig.srv.asksPerson(rig.worker, 0) {
		t.Fatal("a prompt past Brain's wait does not ask the person")
	}
	own := newHeldRig(t)
	ev := own.event("running", "blocked")
	ev.Worker.Delegated, ev.Worker.NeedsAttention = false, true
	own.srv.maybeNotifyForSessionEvent(ev)
	if !own.srv.asksPerson(ev.Worker, 0) {
		t.Fatal("the person's own Session does not ask at once")
	}
	// As before this change, it sends the phone no alert push.
	wantPushes(t, own)
}

func TestPermissionSentence(t *testing.T) {
	long := strings.Repeat("and then another step ", 12)
	for _, tc := range []struct {
		ask   PromptAsk
		basis string
		want  string
	}{
		{PromptAsk{Tool: "Bash", Target: rawCommand}, "", "Asks permission to run a command on Desk."},
		{PromptAsk{Tool: "Bash", Does: "Push the release branch."}, "", "Asks permission to run a command: Push the release branch."},
		{PromptAsk{Tool: "Edit", Target: "/srv/app/config.toml"}, "", "Asks permission to change config.toml on Desk."},
		{PromptAsk{Tool: "WebFetch", Target: "https://example.org/a/b?c=1"}, "", "Asks permission to open example.org."},
		{PromptAsk{Tool: "mcp__github__create_issue"}, "", "Asks permission to use github on Desk."},
		{PromptAsk{}, "Spends money", "Asks permission to go on with its work on Desk. Brain: Spends money."},
	} {
		if got := permissionSentence(tc.ask, "Desk", tc.basis); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.ask, got, tc.want)
		}
	}
	if got := permissionSentence(PromptAsk{Tool: "Bash", Does: long}, "Desk", ""); len([]rune(got)) > 200 || !strings.HasSuffix(got, "…") {
		t.Errorf("a long description is not cut at a word: %q", got)
	}
}

// The app's card reads the same sentence off the wire.
func TestWorkerWireCarriesThePlainAsk(t *testing.T) {
	rig := newHeldRig(t)
	rig.blocked()
	raw, err := json.Marshal(rig.srv.workerSessionWire(rig.worker))
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Asking string `json:"asking"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil || wire.Asking != "Asks permission to run a command on Desk." {
		t.Fatalf("asking = %q (%v)", wire.Asking, err)
	}
}

// A Session the person started, asking through its agent: the card gets the
// sentence too, in the agent's own words for the call.
func TestAPersonsOwnApprovalIsAskedInWords(t *testing.T) {
	rig := newHeldRig(t)
	rig.srv.SetAgentApprovals(fakeApprovals{"own": {{ID: "a", Tool: "Bash", Summary: "git push origin main", Does: "Push the release branch"}}})
	own := &classifier.Worker{ID: "own", State: classifier.StateRunning}
	if got := rig.srv.askingLine(own); got != "Asks permission to run a command: Push the release branch." {
		t.Fatalf("asking = %q", got)
	}
	if got := rig.srv.askingLine(&classifier.Worker{ID: "other", State: classifier.StateRunning}); got != "" {
		t.Fatalf("asking = %q", got)
	}
}
