package brain

import (
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
)

// checkInCase is one delegated Worker's live turn, told what the Worker's
// computer tells this one.
type checkInCase struct {
	t       *testing.T
	store   *Store
	service *Service
	work    Work
	start   time.Time
	facts   int
}

func newCheckInCase(t *testing.T) *checkInCase {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession("host", "codex"); err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateWork(Work{Title: "events", Objective: "ship the filings"})
	if err != nil {
		t.Fatal(err)
	}
	fw := &fakeWatcher{turnStore: store, outcomes: map[string]watcher.InputOutcome{}, sessions: map[string]*classifier.Worker{
		"host":   {ID: "host", Hidden: true, State: classifier.StateDone},
		"worker": {ID: "worker", Delegated: true, State: classifier.StateRunning},
	}}
	c := &checkInCase{t: t, store: store, service: newTestService(t, store, fw, nil), work: item, start: time.Now().UTC()}
	if _, err := fw.SubmitDelegatedWorkInput("worker", "ship the filings", item.ID, "turn:first", "", "", c.start); err != nil {
		t.Fatal(err)
	}
	return c
}

// report is one `mewla worker progress` of the Worker.
func (c *checkInCase) report(after time.Duration, kind, phase string, lease int) {
	c.t.Helper()
	c.facts++
	if _, err := c.service.ApplyDelegatedTurnProgress(watcher.TurnFact{
		SessionID: "worker", TurnID: "turn:first", Class: watcher.EvidenceControl, Kind: kind, Phase: phase,
		SourceID: "report-" + string(rune('a'+c.facts)), Summary: "Both drafts wait for the train", LeaseSeconds: lease, At: c.start.Add(after),
	}); err != nil {
		c.t.Fatal(err)
	}
}

// providerDone is the provider's turn end as its computer reads it for a
// follow-up: without a binding to the turn.
func (c *checkInCase) providerDone(after time.Duration, source string) {
	c.t.Helper()
	if _, _, err := c.store.ApplyTurnFact(watcher.TurnFact{
		SessionID: "worker", TurnID: "turn:first", Class: watcher.EvidenceProvider, Kind: "done", SourceID: source,
		At: c.start.Add(after), SettledAt: c.start.Add(after),
	}); err != nil {
		c.t.Fatal(err)
	}
}

// stopped is the stall supervisor of the Worker's computer finding it idle.
func (c *checkInCase) stopped(after time.Duration) {
	c.t.Helper()
	if err := c.service.EscalateStalledTurn(watcher.TurnStall{
		WorkID: c.work.ID, SessionID: "worker", TurnID: "turn:first", Reason: "stopped",
		Summary: "Worker's turn ended without a progress report; review the result", At: c.start.Add(after),
	}); err != nil {
		c.t.Fatal(err)
	}
}

// told is what reached Brain: the open review's reason and the events that ask
// for it.
func (c *checkInCase) told() (string, int) {
	c.t.Helper()
	state, _ := c.store.FSM().State(lifecycle.WorkID(c.work.ID))
	reason := ""
	if state.Review != nil {
		reason = state.Review.Reason
	}
	actionable := 0
	for _, event := range mustWorkEvents(c.t, c.store, c.work.ID) {
		if event.Actionable {
			actionable++
		}
	}
	return reason, actionable
}

// Work 092dc7eb, 30 December 2026 (UTC): the Worker reported "running" with a
// 12 h check-in at 16:31:38 and ended its turn. Claude compacted the idle
// conversation at 17:26. At 18:14:48 the Worker's computer updated Mewla and
// restarted, which emptied the check-in it held in memory, read the old turn
// end again at 18:16:11, and called the turn stopped at 18:21:19. Brain was
// woken over nothing.
func TestARestartDoesNotLoseTheCheckInTheWorkerDeclared(t *testing.T) {
	c := newCheckInCase(t)
	reported := 69*time.Minute + 51*time.Second
	c.report(reported, "running", "working", 43200)
	c.providerDone(reported+18*time.Second, "turn-end")
	before, _ := c.store.Work(c.work.ID)

	c.providerDone(reported+104*time.Minute+33*time.Second, "turn-end-read-again")
	c.stopped(reported + 109*time.Minute + 41*time.Second)

	if reason, actionable := c.told(); reason != "" || actionable != 0 {
		t.Fatalf("Brain was told inside the declared check-in: review=%q actionable=%d", reason, actionable)
	}
	after, _ := c.store.Work(c.work.ID)
	if after.Status != before.Status || after.WaitFor != before.WaitFor || after.NextAction != before.NextAction {
		t.Fatalf("the Work changed: %s %q %q, was %s %q %q", after.Status, after.WaitFor, after.NextAction, before.Status, before.WaitFor, before.NextAction)
	}
	if turn, _, _ := c.store.Turn("worker"); turn.Summary != "Both drafts wait for the train" {
		t.Fatalf("the Worker's report is no longer the turn's last word: %q", turn.Summary)
	}

	// The check-in the Worker declared still ends: then Brain hears, once.
	c.stopped(reported + 12*time.Hour + time.Second)
	if reason, actionable := c.told(); reason != "turn_lost" || actionable != 1 {
		t.Fatalf("after the check-in ran out: review=%q actionable=%d", reason, actionable)
	}
}

func TestAStoppedTurnWithNoStandingCheckInReachesBrainAtOnce(t *testing.T) {
	cases := map[string]func(*checkInCase){
		"no report": func(c *checkInCase) {},
		"report without a lease": func(c *checkInCase) {
			c.report(time.Minute, "running", "working", 0)
		},
		"asked and answered": func(c *checkInCase) {
			c.report(time.Minute, "running", "working", 43200)
			c.report(2*time.Minute, "attention", "working", 0)
			c.report(3*time.Minute, "running", "working", 0)
		},
		"a later report in another phase declares none": func(c *checkInCase) {
			c.report(time.Minute, "running", "working", 43200)
			c.report(2*time.Minute, "running", "reporting", 0)
		},
		"the latest lease ran out": func(c *checkInCase) {
			c.report(time.Minute, "running", "working", 43200)
			c.report(2*time.Minute, "running", "working", 60)
		},
	}
	for name, reports := range cases {
		t.Run(name, func(t *testing.T) {
			c := newCheckInCase(t)
			reports(c)
			c.providerDone(4*time.Minute, "turn-end")
			c.stopped(6 * time.Minute)
			if reason, actionable := c.told(); reason != "turn_lost" || actionable != 1 {
				t.Fatalf("review=%q actionable=%d, want the stopped turn told once", reason, actionable)
			}
		})
	}
}

// A report that only checks in, in the same phase, leaves a running lease
// standing (classifier.ApplyProgress), here as on the Worker's computer.
func TestACheckInWithoutALeaseKeepsTheRunningOne(t *testing.T) {
	c := newCheckInCase(t)
	c.report(time.Minute, "running", "working", 43200)
	c.report(2*time.Minute, "running", "working", 0)
	c.providerDone(3*time.Minute, "turn-end")
	c.stopped(10 * time.Minute)
	if reason, actionable := c.told(); reason != "" || actionable != 0 {
		t.Fatalf("Brain was told inside the declared check-in: review=%q actionable=%d", reason, actionable)
	}
}
