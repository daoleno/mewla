package watcher

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// conversationProbe is an agent whose own word (its hooks) and conversation
// (its transcript) a test sets by hand.
type conversationProbe struct {
	mu         sync.Mutex
	hook       ProviderActivityObservation
	transcript ProviderActivityObservation
}

func (p *conversationProbe) set(hook, transcript ProviderActivityObservation) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hook, p.transcript = hook, transcript
}

func (p *conversationProbe) ObserveProviderActivity(classifier.Worker, time.Time) ProviderActivityObservation {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hook
}

func (p *conversationProbe) ObserveProviderTranscript(worker classifier.Worker, _ time.Time) ProviderActivityObservation {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !strings.HasPrefix(worker.Command, "claude") {
		return ProviderActivityObservation{} // no command names the conversation
	}
	return p.transcript
}

func (p *conversationProbe) ForgetProviderActivity(string) {}

// handedRig is a delegated Claude that reported its turn done and whose
// program is still in that turn, which is when Claude queues what it is sent.
type handedRig struct {
	t      *testing.T
	w      *Watcher
	ledger *fakeTurnLedger
	probe  *conversationProbe
	rows   string
	now    time.Time
	start  time.Time
}

const handedSession = "mh-handed"

func newHandedRig(t *testing.T) *handedRig {
	r := &handedRig{t: t, ledger: newFakeTurnLedger(), probe: &conversationProbe{}, now: time.Now().UTC(), rows: filepath.Join(t.TempDir(), "rows.json")}
	r.start = r.now.Add(-10 * time.Minute)
	r.ledger.seed(handedSession, TurnSnapshot{
		SessionID: handedSession, TurnID: "turn:first", Status: TurnDone, SignalProtocol: true,
		AcceptedAt: r.start, UpdatedAt: r.now.Add(-time.Second), Summary: "First task finished",
	})
	r.working()
	r.restart()
	return r
}

// restart is Mewla started (again) on the computer.
func (r *handedRig) restart() {
	r.w = startedDaemon(r.rows, r.ledger, sessionPane{target: handedSession, name: "claude", cwd: "/tmp", command: "claude --session-id s", delegated: true})
	r.w.SetProviderActivityProbe(r.probe)
	r.w.pollNow = func() time.Time { return r.now }
	r.w.targetCommandResolver = func(string) (string, bool) { return "claude", true }
	r.w.targetOwnershipResolver = func(string) (bool, error) { return true, nil }
	owner := newSessionInputOwner(newFakeSessionInputIO())
	owner.ledger = r.ledger
	r.w.sessionInput = owner
	r.poll(0)
	r.w.workers[handedSession].Command = "claude --session-id s"
}

// working: the turn it reported done still runs; settled: it stopped then.
// Either way its conversation's newest message is the one that began it.
func (r *handedRig) working() {
	seen := ProviderActivityObservation{ID: "a1", Status: "running", StartedAt: r.start, ProgressAt: r.now, AdmissionAt: r.start, InputSHA256: "first", Structured: true}
	hook := seen
	hook.AgentReported = true
	r.probe.set(hook, seen)
}

func (r *handedRig) settled() {
	seen := ProviderActivityObservation{ID: "a1", Status: "completed", StartedAt: r.start, SettledAt: r.now, AdmissionAt: r.start, InputSHA256: "first", Structured: true}
	hook := r.probe.hook
	hook.Status, hook.SettledAt = "completed", r.now
	r.probe.set(hook, seen)
}

// queued: Claude runs its UserPromptSubmit hook as the message enters its
// queue; its conversation does not hold it yet.
func (r *handedRig) queued() {
	hook, transcript := r.probe.hook, r.probe.transcript
	hook.ID, hook.StartedAt, hook.AdmissionAt, hook.InputSHA256 = "a2", r.now, r.now, "envelope"
	r.probe.set(hook, transcript)
}

// takenMidTurn: Claude put the queued message into the turn it was in. Only
// the transcript says so; no hook runs.
func (r *handedRig) takenMidTurn() {
	hook, transcript := r.probe.hook, r.probe.transcript
	transcript.AdmissionAt, transcript.InputSHA256 = r.now, "second"
	r.probe.set(hook, transcript)
}

func (r *handedRig) poll(after time.Duration) {
	r.now = r.now.Add(after)
	r.w.poll()
}

func (r *handedRig) delegated(turnID, purpose string) {
	r.t.Helper()
	r.now = r.now.Add(time.Second)
	if _, _, err := r.ledger.PrepareInputAdmission(InputAdmission{
		SessionID: handedSession, ProposedTurnID: turnID, Receipt: turnID, PayloadSHA256: "second",
		SignalProtocol: true, Purpose: purpose, AcceptedAt: r.now,
	}); err != nil {
		r.t.Fatal(err)
	}
	r.now = r.now.Add(500 * time.Millisecond)
	r.queued()
}

func (r *handedRig) person(text string) {
	r.t.Helper()
	r.now = r.now.Add(time.Second)
	if _, err := r.w.SendInputWithReceiptResult(handedSession, text, "request-"+text); err != nil {
		r.t.Fatal(err)
	}
	r.now = r.now.Add(500 * time.Millisecond)
	r.queued()
}

// want checks what the daemon tells every app: the Session's status and the
// mark of the message handed to it.
func (r *handedRig) want(when, status, handed string) {
	r.t.Helper()
	raw, err := json.Marshal(r.w.GetWorker(handedSession))
	if err != nil {
		r.t.Fatal(err)
	}
	var told struct {
		Status  string `json:"status"`
		Handed  string `json:"handed"`
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal(raw, &told); err != nil {
		r.t.Fatal(err)
	}
	if told.Status != status || told.Handed != handed {
		r.t.Errorf("%s: told status %q handed %q, want %q %q", when, told.Status, told.Handed, status, handed)
	}
	if told.Status != "done" && told.Summary == "First task finished" {
		r.t.Errorf("%s: the last turn's result stands as this one's line", when)
	}
}

// A Session that said "Done" goes on working until its agent really stops, and
// Claude queues what it is handed in between. All that while it read "Done"
// (or "Idle"), as if nobody had written (31 Dec 2026, 45 of 548 prompts).
func TestAHandedPromptIsNeverShownAsTheLastTurnsDone(t *testing.T) {
	for name, purpose := range map[string]string{"a follow-up": "", "a review follow-up": "review"} {
		t.Run(name, func(t *testing.T) {
			r := newHandedRig(t)
			r.want("before", "done", "")
			r.delegated("turn:second", purpose)
			r.poll(2 * time.Second)
			r.want("queued", "running", "waiting")
			r.poll(4 * time.Minute)
			r.want("still queued", "running", "waiting")
			r.takenMidTurn()
			r.poll(2 * time.Second)
			r.want("taken, not reported on", "running", "")
			accepted := r.now
			r.ledger.mu.Lock()
			r.ledger.submissions = map[string]InputAdmission{}
			r.ledger.mu.Unlock()
			r.ledger.seed(handedSession, TurnSnapshot{SessionID: handedSession, TurnID: "turn:second", Status: TurnRunning, SignalProtocol: true, AcceptedAt: accepted, Summary: "On the second"})
			r.poll(3 * time.Second)
			r.want("acknowledged", "running", "")
			r.ledger.seed(handedSession, TurnSnapshot{SessionID: handedSession, TurnID: "turn:second", Status: TurnDone, SignalProtocol: true, AcceptedAt: accepted, Summary: "Second task finished"})
			r.poll(3 * time.Second)
			r.want("done with it", "done", "")
		})
	}
}

func TestAPersonsMessageToASessionThatSaidDone(t *testing.T) {
	r := newHandedRig(t)
	r.person("and the tests?")
	r.want("the moment it is sent", "running", "waiting")
	r.poll(2 * time.Second)
	r.want("queued", "running", "waiting")
	r.takenMidTurn()
	r.poll(2 * time.Second)
	r.want("taken", "running", "")
	r.poll(time.Minute)
	r.want("being answered", "running", "")
	taken := r.probe.transcript
	r.now = r.now.Add(time.Second)
	r.settled()
	hook := r.probe.hook
	taken.Status, taken.SettledAt = "completed", r.now
	r.probe.set(hook, taken)
	r.poll(time.Second)
	r.want("answered", "done", "")
}

// Written while it still worked, and queued when it said it was done.
func TestAMessageSentJustBeforeTheSessionSaidDone(t *testing.T) {
	r := newHandedRig(t)
	done := r.ledger.snapshot(handedSession)
	running := done
	running.Status, running.Summary = TurnRunning, "On the first"
	r.ledger.seed(handedSession, running)
	r.poll(3 * time.Second)
	r.person("one more thing")
	r.poll(2 * time.Second)
	r.want("at work", "running", "")
	r.ledger.seed(handedSession, done)
	r.poll(3 * time.Second)
	r.want("said done over a queued message", "running", "waiting")
}

func TestALostPromptIsShownAsNotSent(t *testing.T) {
	hand := map[string]func(r *handedRig){
		"delegated": func(r *handedRig) { r.delegated("turn:second", "") },
		"a person":  func(r *handedRig) { r.person("and the tests?") },
	}
	for name, give := range hand {
		t.Run(name, func(t *testing.T) {
			r := newHandedRig(t)
			give(r)
			r.poll(2 * time.Second)
			r.want("queued", "running", "waiting")
			r.settled()
			r.poll(10 * time.Second)
			r.want("its agent just stopped", "running", "waiting")
			r.poll(50 * time.Second)
			// The Work's fence is released as delivery-unknown, as before.
			r.ledger.mu.Lock()
			r.ledger.submissions = map[string]InputAdmission{}
			r.ledger.mu.Unlock()
			r.poll(3 * time.Second)
			r.want("its agent stopped without it", "unknown", "not_sent")
			r.poll(time.Hour)
			r.want("an hour later", "unknown", "not_sent")
			r.restart()
			r.poll(3 * time.Second)
			r.want("after Mewla started again", "unknown", "not_sent")
			r.person("again")
			r.want("sent again", "running", "waiting")
		})
	}
}

// Nothing is called lost without the conversation to say so.
func TestAPromptWhoseConversationCannotBeReadIsNotCalledLost(t *testing.T) {
	r := newHandedRig(t)
	r.person("and the tests?")
	r.probe.set(ProviderActivityObservation{ProbeState: ProbeStateUnlocatable}, ProviderActivityObservation{ProbeState: ProbeStateUnlocatable})
	r.poll(2 * time.Second)
	r.want("just sent", "running", "waiting")
	r.poll(2 * time.Minute)
	r.want("nothing known", "done", "")
}

// Coming back to the last turn's "Done" is no news: nobody is told twice.
func TestTheLastTurnsDoneIsNotToldAgain(t *testing.T) {
	r := newHandedRig(t)
	drainWatcherEvents(r.w)
	r.person("and the tests?")
	r.now = r.now.Add(time.Second)
	r.takenMidTurn()
	r.poll(2 * time.Second)
	hook, taken := r.probe.hook, r.probe.transcript
	r.now = r.now.Add(time.Second)
	hook.Status, hook.SettledAt = "completed", r.now
	taken.Status, taken.SettledAt = "completed", r.now
	r.probe.set(hook, taken)
	r.poll(time.Second)
	r.want("answered", "done", "")
	changes := 0
	for len(r.w.events) > 0 {
		event := <-r.w.events
		if event.Type != "worker_state_change" {
			continue
		}
		changes++
		if event.TurnID != "" {
			t.Errorf("%s -> %s is told as turn %s", event.OldState, event.NewState, event.TurnID)
		}
	}
	if changes != 2 {
		t.Errorf("%d changes told, want its start and its end", changes)
	}
}

// ambiguityLedger keeps why prompts were released.
type ambiguityLedger struct {
	*fakeTurnLedger
	mu      sync.Mutex
	reasons map[string]string
}

func (l *ambiguityLedger) MarkInputAdmissionAmbiguous(_, turnID, reason string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reasons[turnID] = reason
	return nil
}

// A Session closed over a queued prompt leaves the list; its Work's card is
// told that the prompt was never read, so it does not go on saying "Done".
func TestAPromptQueuedInASessionThatIsGoneIsReleasedAsUnread(t *testing.T) {
	for name, want := range map[string]string{"unread": UnreadAdmissionReason, "taken": ""} {
		t.Run(name, func(t *testing.T) {
			r := newHandedRig(t)
			ledger := &ambiguityLedger{fakeTurnLedger: r.ledger, reasons: map[string]string{}}
			r.w.SetTurnLedger(ledger)
			r.delegated("turn:second", "")
			r.poll(2 * time.Second)
			if name == "taken" {
				r.takenMidTurn()
			}
			backend := useFakeSessionBackend(r.w, newFakeSessionBackend())
			backend.panes = nil
			r.w.targetOwnershipResolver = func(string) (bool, error) { return false, nil }
			r.poll(2 * time.Second)
			if r.w.GetWorker(handedSession) != nil {
				t.Fatal("the Session is still listed")
			}
			if got := ledger.reasons["turn:second"]; got != want {
				t.Errorf("released as %q, want %q", got, want)
			}
		})
	}
}

// A Session lent to another computer's Brain is watched here, against that
// computer's ledger, and tells it the same.
func TestALentSessionTellsOfItsQueuedPrompt(t *testing.T) {
	r := newHandedRig(t)
	r.w.SetLentOwner(func(string) (string, string) { return "brain", "rw-handed" })
	r.delegated("turn:second", "")
	r.poll(2 * time.Second)
	deadline := time.Now().Add(5 * time.Second)
	for r.w.GetWorker(handedSession).Handed == "" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	r.want("lent, queued", "running", "waiting")
}

// Its program ended with a person's message in its queue. Mewla starts it again
// in the same conversation, which never held the message: nobody sends it again.
func TestAPersonsMessageLostInARestartIsShownAsNotSent(t *testing.T) {
	r := newHandedRig(t)
	r.person("and the tests?")
	r.poll(2 * time.Second)
	ended := preparedPollWorker{id: handedSession, now: r.now, workerSnap: classifier.Worker{ID: handedSession, Delegated: true}}
	r.w.observeHanded(ended, true, classifier.ActivitySignal{}, r.ledger.snapshot(handedSession), true, nil, r.probe.hook, r.probe)
	next := r.w.handed[handedSession]
	seen := handedEvidence{now: r.now, held: true, provider: r.probe.hook, transcript: r.probe.transcript}
	if next == nil || !next.NotSent {
		t.Fatalf("its agent ended without it: %+v", next)
	}
	if own := nextHanded(handedPrompt{TurnID: "turn:second", At: next.At}, seen); own == nil || own.NotSent {
		t.Errorf("a delegated prompt a restart may send again is given up: %+v", own)
	}
	// Its shell stands in the pane until it is back; the hook ran long ago.
	r.w.workers[handedSession].Command = "zsh"
	r.w.agentRelaunch().setLine(handedSession, agentRelaunchLine{kind: agentLineRestarted, text: "Restarted after a crash", until: r.now.Add(time.Hour)})
	r.settled()
	r.poll(2 * time.Second)
	r.want("started again", "unknown", "not_sent")
	if relaunch := r.w.GetWorker(handedSession).Relaunch; relaunch != nil {
		t.Errorf("%q stands over the lost message", relaunch.Line)
	}
}

// doneTold counts the times the first turn's Done is told as that turn's.
func (r *handedRig) doneTold() (told int, others []string) {
	r.t.Helper()
	for len(r.w.events) > 0 {
		event := <-r.w.events
		switch {
		case event.Type != "worker_state_change":
		case event.NewState == "done" && event.TurnID == "turn:first":
			told++
		case event.TurnID != "":
			others = append(others, event.OldState+">"+event.NewState+" "+event.TurnID)
		}
	}
	return told, others
}

// A message written into a turn at work belongs to that turn once it is read:
// the turn's own Done ends both, at once, and is told as ever.
func TestAMessageReadInATurnAtWorkDoesNotHoldBackItsDone(t *testing.T) {
	for _, read := range []bool{true, false} {
		r := newHandedRig(t)
		done := r.ledger.snapshot(handedSession)
		running := done
		running.Status, running.Summary = TurnRunning, "On the first"
		r.ledger.seed(handedSession, running)
		r.poll(3 * time.Second)
		drainWatcherEvents(r.w)
		r.person("one more thing")
		r.poll(2 * time.Second)
		r.want("at work", "running", "")
		if read {
			r.takenMidTurn()
			r.poll(2 * time.Second)
			r.now = r.now.Add(time.Second)
		}
		settled := r.now
		done.UpdatedAt, done.SettledAt = settled, &settled
		r.ledger.seed(handedSession, done)
		r.poll(3 * time.Second)
		if read {
			r.want("its turn is done, its program still in it", "done", "")
		} else {
			r.want("done before it was read", "running", "waiting")
			r.takenMidTurn()
			r.poll(2 * time.Second)
			r.now = r.now.Add(time.Second)
			hook, taken := r.probe.hook, r.probe.transcript
			hook.Status, hook.SettledAt, taken.Status, taken.SettledAt = "completed", r.now, "completed", r.now
			r.probe.set(hook, taken)
			r.poll(time.Second)
			r.want("answered", "done", "")
		}
		if told, others := r.doneTold(); told != 1 || len(others) > 0 {
			t.Errorf("read=%v: its Done was told %d times, want once; also told %v", read, told, others)
		}
	}
}

// Its program ended with a delegated prompt in its queue, and nothing sent it
// again: it does not wait for ever on a turn the ended program never finished.
func TestADelegatedPromptARestartDidNotSendAgainIsNotSent(t *testing.T) {
	r := newHandedRig(t)
	r.delegated("turn:second", "review")
	r.poll(2 * time.Second)
	r.want("queued", "running", "waiting")
	pending, _ := r.ledger.PendingInputAdmissions(handedSession)
	ended := preparedPollWorker{id: handedSession, now: r.now, workerSnap: classifier.Worker{ID: handedSession, Delegated: true}}
	r.w.observeHanded(ended, true, classifier.ActivitySignal{}, r.ledger.snapshot(handedSession), true, pending, r.probe.hook, r.probe)
	r.poll(2 * time.Second)
	r.want("started again without it", "unknown", "not_sent")
}
