package calendar

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// A scheduled action's run can stop making progress without any state saying
// so: its agent's turn ended at an API error (or just ended) and the Session
// sits at its prompt, or Brain closed the Work waiting for it. Each of these
// must end the run, name the cause, and let a recurring item go on. Live
// 2026-12-11/12: two daily items stayed "running" for days and could neither
// be cancelled nor finished.

// stuckWatcher is a Watcher that answers every optional question the runner
// asks of the real one.
type stuckWatcher struct {
	mu        sync.Mutex
	worker    *classifier.Worker
	presence  watcher.SessionPresence
	probeErr  error
	notReady  bool
	resting   bool
	restSince time.Time
	evidence  *watcher.ProviderActivityObservation
	killed    []string
}

func (w *stuckWatcher) GetWorker(string) *classifier.Worker {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.worker
}
func (w *stuckWatcher) HasSession(string) bool { return false }
func (w *stuckWatcher) ProbeSession(string) (watcher.SessionPresence, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.presence, w.probeErr
}
func (w *stuckWatcher) SnapshotReady() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.notReady
}
func (w *stuckWatcher) SessionRestingSince(string, time.Time) (time.Time, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.restSince, w.resting
}
func (w *stuckWatcher) ProbeProviderEvidence(string) (watcher.ProviderActivityObservation, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.evidence == nil {
		return watcher.ProviderActivityObservation{}, false, nil
	}
	return *w.evidence, true, nil
}
func (w *stuckWatcher) KillSession(id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.killed = append(w.killed, id)
	return nil
}
func (w *stuckWatcher) killedSessions() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.killed...)
}

// closableBrain is Brain's registry with the Work it keeps for each run.
type closableBrain struct {
	scheduledActionThreadRegistry
	mu     sync.Mutex
	closed bool
}

func (b *closableBrain) CalendarRunWorkClosed(string, string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed, nil
}
func (b *closableBrain) closeWork() {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
}

type stuckRun struct {
	t         *testing.T
	root      string
	now       time.Time
	clock     *time.Time
	store     *Store
	scheduler *Scheduler
	runner    *WorkRunner
	watcher   *stuckWatcher
	brain     *closableBrain
	item      Item
	run       Run
}

func (f *stuckRun) advance(d time.Duration) {
	*f.clock = f.clock.Add(d)
}

// newStuckRun launches a daily action due at 09:00 UTC on 2026-12-11 whose
// agent has written nothing (the Work file keeps its placeholder, done: null),
// and moves the clock `late` past the launch.
func newStuckRun(t *testing.T, late time.Duration) *stuckRun {
	t.Helper()
	launchedAt := time.Date(2026, time.December, 11, 9, 0, 0, 0, time.UTC)
	clock := launchedAt
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	store.now = func() time.Time { return clock }
	due := launchedAt
	item, err := store.Create(Item{
		ID: "daily-check", Title: "Daily check", Kind: KindScheduledAction,
		DueAt: &due, Timezone: "UTC", Recurrence: RecurrenceDaily,
		ActionInstruction: "Check", SourceThreadID: "thread-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := store.Claim(item.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordLaunch(item.ID, run.ID, run.ID, "agent-1"); err != nil {
		t.Fatal(err)
	}
	workStore, err := work.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workStore.Write(&work.Item{
		Path: workStore.Root + "/calendar/" + item.ID + "-" + run.ID + ".md",
		Body: scheduledDeliverableBody(scheduledDeliverablePlaceholder),
		Frontmatter: work.Frontmatter{
			ID: run.ID, Kind: "calendar_action", Created: launchedAt,
			Extra: map[string]interface{}{"calendar_item_id": item.ID, "calendar_run_id": run.ID},
		},
	}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	fixture := &stuckRun{t: t, root: root, now: launchedAt, clock: &clock, store: store}
	fixture.watcher = &stuckWatcher{
		worker:   &classifier.Worker{ID: "agent-1", State: classifier.StateUnknown, Delegated: true, Summary: "bypass permissions on"},
		presence: watcher.SessionPresencePresent,
	}
	fixture.brain = &closableBrain{scheduledActionThreadRegistry: scheduledActionThreadRegistry{known: true}}
	fixture.runner = &WorkRunner{Store: workStore, Watcher: fixture.watcher, Brain: fixture.brain, Now: func() time.Time { return clock }}
	fixture.scheduler = NewScheduler(store, fixture.runner)
	fixture.scheduler.now = func() time.Time { return clock }
	fixture.advance(late)
	fixture.item, fixture.run = item, run
	return fixture
}

func (f *stuckRun) get() Item {
	f.t.Helper()
	item, err := f.store.Get(f.item.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return item
}

func (f *stuckRun) tick() { f.scheduler.Tick(context.Background()) }

func (f *stuckRun) assertRunning() {
	f.t.Helper()
	item := f.get()
	if item.Status != StatusRunning || item.Runs[0].Status != StatusRunning {
		f.t.Fatalf("run ended: item %q run %q (%q)", item.Status, item.Runs[0].Status, item.Runs[0].FailureReason)
	}
}

// assertEnded checks the run failed with a reason naming want, that the daily
// item is scheduled again at a future time, and that no failure was added.
func (f *stuckRun) assertEnded(want string) Item {
	f.t.Helper()
	item := f.get()
	if item.Runs[0].Status != StatusFailed || !strings.Contains(item.Runs[0].FailureReason, want) {
		f.t.Fatalf("run = %q %q, want failed naming %q", item.Runs[0].Status, item.Runs[0].FailureReason, want)
	}
	if item.Status != StatusScheduled || !item.NextAt.After(*f.clock) {
		f.t.Fatalf("item = %q next %v, want scheduled in the future of %v", item.Status, item.NextAt, *f.clock)
	}
	if len(item.Runs) != 1 {
		f.t.Fatalf("runs = %d, want the one run only", len(item.Runs))
	}
	results := f.store.ScheduledResults("thread-1", 0)
	if len(results) != 1 || results[0].Status != StatusFailed || !strings.Contains(results[0].Body, want) {
		f.t.Fatalf("Chat results = %#v, want one failure naming %q", results, want)
	}
	return item
}

// Brain closed the occurrence's Work while the run was going: nobody waits on
// it. The run ends, its agent is stopped, the daily item goes on.
func TestRunEndsWhenBrainClosesItsWork(t *testing.T) {
	f := newStuckRun(t, time.Hour)
	f.tick()
	f.assertRunning()
	f.brain.closeWork()
	f.tick()
	f.assertEnded("Brain closed this occurrence's Work")
	if killed := f.watcher.killedSessions(); len(killed) != 1 || killed[0] != "agent-1" {
		t.Fatalf("stopped Sessions = %v, want agent-1", killed)
	}
}

// The agent's turn ended at an error the provider will not get past. After a
// short grace the run fails with the provider's own words, not a vague stop.
func TestRunFailsWithTheProvidersErrorWhenItsAgentStoppedOnIt(t *testing.T) {
	f := newStuckRun(t, 0)
	f.watcher.resting, f.watcher.restSince = true, f.now.Add(time.Minute)
	f.watcher.evidence = &watcher.ProviderActivityObservation{
		ProbeState: watcher.ProbeStateOK, SettledAt: f.now.Add(time.Minute), Status: "failed",
		Error: &watcher.ProviderActivityError{Code: "invalid_request", HTTPStatus: 400, Message: "Sonnet 5.5's safeguards flagged this message"},
	}
	f.advance(time.Minute + erroredTurnGrace - time.Second)
	f.tick()
	f.assertRunning()
	f.advance(2 * time.Second)
	f.tick()
	f.assertEnded("safeguards flagged this message (HTTP 400)")
}

// A refusal the provider will recover from is the run's hold, never a failure,
// however long the agent has rested.
func TestRunKeepsAHeldRunWhoseAgentRestsAtATransientError(t *testing.T) {
	f := newStuckRun(t, time.Hour)
	f.watcher.resting, f.watcher.restSince = true, f.now.Add(time.Minute)
	f.watcher.evidence = &watcher.ProviderActivityObservation{
		ProbeState: watcher.ProbeStateOK, SettledAt: f.now.Add(time.Minute), Status: "failed",
		Error: &watcher.ProviderActivityError{Code: "overloaded_error", HTTPStatus: 529, Message: "Overloaded"},
	}
	f.tick()
	f.assertRunning()
}

// The agent ended its turn with no result and the Session sits at its prompt:
// the case of the Play check that waited on a watcher which was then killed.
func TestRunFailsWhenItsAgentRestsWithoutAResult(t *testing.T) {
	f := newStuckRun(t, 0)
	f.watcher.resting, f.watcher.restSince = true, f.now.Add(time.Minute)
	f.advance(time.Minute + endedTurnGrace - time.Second)
	f.tick()
	f.assertRunning() // an agent waiting on a Worker it started gets its grace
	f.advance(2 * time.Second)
	f.tick()
	f.assertEnded("ended its turn without writing its result")
}

// An agent still at work is not rested, however late.
func TestRunKeepsAWorkingAgentUntilTheLatestItCouldStillBeUseful(t *testing.T) {
	f := newStuckRun(t, heldRunWindow-time.Minute)
	f.tick()
	f.assertRunning()
	f.advance(2 * time.Minute)
	f.tick()
	f.assertEnded("the latest this run could still be useful")
	if killed := f.watcher.killedSessions(); len(killed) != 1 {
		t.Fatalf("a working agent past its deadline must be stopped; stopped = %v", killed)
	}
}

// The run's Session is gone from the host: the run fails. A probe that could
// not answer says nothing about the Session.
func TestRunFailsWhenItsSessionIsLostButNotWhenTheHostDidNotAnswer(t *testing.T) {
	f := newStuckRun(t, time.Hour)
	f.watcher.worker, f.watcher.presence, f.watcher.probeErr = nil, watcher.SessionPresenceUnknown, errors.New("host busy")
	f.tick()
	f.assertRunning()
	f.watcher.probeErr, f.watcher.presence = nil, watcher.SessionPresenceAbsent
	f.tick()
	f.assertEnded("Session is gone")
}

// After a daemon restart: before the Watcher has listed Sessions nothing is
// concluded about a live run; once it has, a Session that rested through the
// restart ends the run (its agent's record of the turn's end survives), and
// the next daemon does not end it twice.
func TestRunAfterARestartIsNotFailedBeforeTheWatcherIsReadyThenSettles(t *testing.T) {
	f := newStuckRun(t, 0)
	f.watcher.resting, f.watcher.restSince = true, f.now.Add(time.Minute)
	f.advance(endedTurnGrace + time.Hour) // the daemon was down for a while
	// A new daemon: the Calendar reopened from its database, nothing in memory.
	reopened, err := NewStore(f.root)
	if err != nil {
		t.Fatal(err)
	}
	reopened.now = func() time.Time { return *f.clock }
	f.store = reopened
	f.scheduler = NewScheduler(reopened, f.runner)
	f.scheduler.now = func() time.Time { return *f.clock }
	f.watcher.worker, f.watcher.notReady = nil, true
	f.tick()
	f.assertRunning()
	f.watcher.worker, f.watcher.notReady = &classifier.Worker{ID: "agent-1", State: classifier.StateUnknown, Delegated: true}, false
	f.tick()
	item := f.assertEnded("ended its turn without writing its result")
	f.tick()
	if again := f.get(); again.Revision != item.Revision {
		t.Fatalf("a second pass changed the settled item: %d -> %d", item.Revision, again.Revision)
	}
}

// A run found days late after a long outage ends once, and the daily item
// moves to the next occurrence still to come: no run of "missed" failures for
// the days in between.
func TestRunFoundDaysLateEndsOnceAndMovesToTheNextOccurrenceToCome(t *testing.T) {
	f := newStuckRun(t, 3*24*time.Hour+time.Hour)
	f.tick()
	item := f.assertEnded("the latest this run could still be useful")
	if want := time.Date(2026, time.December, 15, 9, 0, 0, 0, time.UTC); !item.NextAt.Equal(want) {
		t.Fatalf("next = %v, want %v", item.NextAt, want)
	}
	f.tick()
	if again := f.get(); again.Revision != item.Revision || len(again.Runs) != 1 {
		t.Fatalf("a second pass changed the settled item: revision %d -> %d, %d runs", item.Revision, again.Revision, len(again.Runs))
	}
}

// A running action can be cancelled: its agent is stopped, the run fails as
// cancelled (Chat shows it), and the item is cancelled.
func TestCancelStopsAndEndsARunningAction(t *testing.T) {
	f := newStuckRun(t, time.Hour)
	item, err := f.scheduler.Cancel(f.item.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if item.Status != StatusCancelled || item.Runs[0].Status != StatusFailed || !strings.Contains(item.Runs[0].FailureReason, "Cancelled while it was running") {
		t.Fatalf("cancelled item = %q, run %q %q", item.Status, item.Runs[0].Status, item.Runs[0].FailureReason)
	}
	if killed := f.watcher.killedSessions(); len(killed) != 1 || killed[0] != "agent-1" {
		t.Fatalf("stopped Sessions = %v, want agent-1", killed)
	}
	if results := f.store.ScheduledResults("thread-1", 0); len(results) != 1 || results[0].Status != StatusFailed {
		t.Fatalf("Chat results = %#v, want the one cancelled run", results)
	}
	f.advance(48 * time.Hour)
	f.tick()
	if later := f.get(); later.Status != StatusCancelled || len(later.Runs) != 1 {
		t.Fatalf("a cancelled item moved: %q with %d runs", later.Status, len(later.Runs))
	}
}

// A cancel that names a stale revision changes nothing, and stops nothing.
func TestCancelWithAStaleRevisionStopsNothing(t *testing.T) {
	f := newStuckRun(t, time.Hour)
	if _, err := f.scheduler.Cancel(f.item.ID, f.get().Revision-1); !errors.Is(err, ErrConflict) {
		t.Fatalf("cancel with a stale revision = %v, want ErrConflict", err)
	}
	if killed := f.watcher.killedSessions(); len(killed) != 0 {
		t.Fatalf("stopped Sessions = %v, want none", killed)
	}
	f.assertRunning()
}
