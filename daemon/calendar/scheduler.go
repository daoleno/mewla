package calendar

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/logonce"
)

const DefaultMissedActionWindow = 15 * time.Minute

type ActionResult struct {
	WorkID, WorkerSession string
	Launched              bool
}
type ActionRunner interface {
	RunScheduledAction(context.Context, Item, Run) (ActionResult, error)
}

// ActionInspector reconciles a launched calendar run with its canonical Work
// item/Worker lifecycle. A false known result means the linked execution can no
// longer be observed and must never be relaunched implicitly.
type ActionInspector interface {
	InspectScheduledAction(context.Context, Item, Run) (status Status, result, failure string, known bool)
}

// ActionWorkWatcher is implemented by a runner that can tell when the Work
// Brain keeps for a run was closed while the run still goes.
type ActionWorkWatcher interface {
	ScheduledActionWorkClosed(Item, Run) (why string, closed bool)
}

// ActionStopper is implemented by a runner that can end a run's agent, working
// or not, when the run is over or cancelled.
type ActionStopper interface {
	StopScheduledAction(Item, Run) error
}

// ActionOutcomeReader is implemented by a runner whose agent may state how a
// completed run went (Run.Outcome): read when the run completes.
type ActionOutcomeReader interface {
	ScheduledActionOutcome(Item, Run) string
}

// ActionWaker is implemented by a runner that can say when a launched action
// may have made progress (its Work item changed). The scheduler reconciles
// running actions on that signal instead of re-reading them on a timer. The
// returned stop func ends the subscription.
type ActionWaker interface {
	ScheduledActionProgress() (progress <-chan struct{}, stop func())
}

// OwnerDuty is what an owner does when an item it owns is due. Fire gets the
// instant the occurrence was due. An occurrence more than Window late is
// skipped, not fired: the daemon was down and the moment has passed. A failed
// Fire is tried again until then.
type OwnerDuty struct {
	Window time.Duration
	Fire   func(item Item, due time.Time) error
}

// ownerRetry spaces the attempts after a failed Fire.
const ownerRetry = time.Minute

// Alerter tells the user an event, reminder or deadline is near: it sends the
// push for the alert due at alertAt. The scheduler has already recorded the
// alert as fired, so an error is retried only while AlertWindow lasts and
// ErrNoAlertTarget (nobody to tell) is not retried at all.
type Alerter func(item Item, alertAt time.Time) error

// ErrNoAlertTarget is what an Alerter returns when no phone could be told.
var ErrNoAlertTarget = errors.New("no device to alert")

// maxAlertRetries is how many times a failed alert is sent again.
const maxAlertRetries = 3

type alertRetry struct {
	at   time.Time
	next time.Time
	left int
}

type Scheduler struct {
	store        *Store
	dutiesMu     sync.Mutex
	duties       map[string]OwnerDuty
	retryAt      map[string]time.Time
	alerter      Alerter
	waits        func(Item) bool
	alertRetries map[string]alertRetry
	runner       ActionRunner
	now          func() time.Time
	newTimer     func(time.Duration) wakeTimer
	missedWindow time.Duration
	launchMu     sync.Mutex
	launching    map[string]struct{}
	failures     logonce.Log
	wake         chan struct{}
	workerWake   chan struct{}
	passes       atomic.Int64
}

// safetyNet bounds how long the scheduler goes without looking at the store.
// Every wake point is derived from the store and the clock, so this is not what
// makes reminders fire. It covers a clock that jumped, a suspended machine
// (timers do not count suspended time) and a write that failed and is retried.
const safetyNet = time.Minute

type wakeTimer interface {
	C() <-chan time.Time
	Stop() bool
}

type realTimer struct{ *time.Timer }

func (t realTimer) C() <-chan time.Time { return t.Timer.C }

func newRealTimer(d time.Duration) wakeTimer { return realTimer{time.NewTimer(d)} }

// note reports a failed store write once per distinct cause and operation, so
// a completion that cannot be persisted is visible without a line every pass.
// A later success clears the scope. ErrClaimed is the benign loss of a launch
// race, not a failure.
func (s *Scheduler) note(scope string, err error) {
	if errors.Is(err, ErrClaimed) {
		err = nil
	}
	s.failures.Note(scope, err)
}

func NewScheduler(store *Store, runner ActionRunner) *Scheduler {
	return &Scheduler{store: store, runner: runner, now: time.Now, newTimer: newRealTimer, wake: make(chan struct{}, 1), workerWake: make(chan struct{}, 1), missedWindow: DefaultMissedActionWindow, launching: map[string]struct{}{}}
}

// Own registers what happens when an item owned by owner is due. Until it is
// registered such an item is left alone.
func (s *Scheduler) Own(owner string, duty OwnerDuty) {
	s.dutiesMu.Lock()
	defer s.dutiesMu.Unlock()
	if s.duties == nil {
		s.duties = map[string]OwnerDuty{}
	}
	s.duties[owner] = duty
	s.Wake()
}

// FeedWaits registers what says that an item made for the feed waits for the
// person: its last result was not looked at, or they were not there since it
// last ran. A repeating item then lets its occurrences pass, and Run now still
// runs it.
func (s *Scheduler) FeedWaits(waits func(Item) bool) {
	s.dutiesMu.Lock()
	s.waits = waits
	s.dutiesMu.Unlock()
}

func (s *Scheduler) waitsForThem(item Item) bool {
	s.dutiesMu.Lock()
	waits := s.waits
	s.dutiesMu.Unlock()
	return waits != nil && item.Results == ResultsFeed && item.Recurrence != RecurrenceNone && waits(item)
}

// Alert registers what tells the user an item is near. Until it is set no
// alert fires and none is recorded.
func (s *Scheduler) Alert(alerter Alerter) {
	s.dutiesMu.Lock()
	s.alerter = alerter
	s.dutiesMu.Unlock()
	s.Wake()
}

// tickAlert fires the alert an item owes once its instant has come. The fired
// alert is recorded before it is sent, so a daemon that restarts or reloads
// never sends it twice; the cost is that a send lost to a crash is not
// retried, and the phone's own alarm is what covers it.
func (s *Scheduler) tickAlert(item Item, now time.Time, next *wakePoints) {
	s.dutiesMu.Lock()
	alerter := s.alerter
	retry, retrying := s.alertRetries[item.ID]
	s.dutiesMu.Unlock()
	if alerter == nil {
		return
	}
	if retrying {
		if now.Sub(retry.at) > AlertWindow || retry.left <= 0 {
			s.clearAlertRetry(item.ID)
		} else if !retry.next.After(now) {
			s.dutiesMu.Lock()
			retry.next = now.Add(ownerRetry)
			s.alertRetries[item.ID] = retry
			s.dutiesMu.Unlock()
			s.sendAlert(alerter, item, retry.at)
		} else {
			next.consider(retry.next)
		}
	}
	at, owed := item.AlertPending()
	if !owed {
		return
	}
	if item.Kind == KindEvent && item.EndAt != nil && !item.EndAt.After(now) {
		return
	}
	if at.After(now) {
		next.consider(at)
		return
	}
	if now.Sub(at) > AlertWindow {
		return
	}
	marked, fired, err := s.store.MarkAlerted(item.ID, at)
	s.note("calendar mark-alerted "+item.ID, err)
	if err != nil || !fired {
		return
	}
	s.sendAlert(alerter, marked, at)
}

func (s *Scheduler) sendAlert(alerter Alerter, item Item, at time.Time) {
	go func() {
		err := alerter(item, at)
		if err == nil || errors.Is(err, ErrNoAlertTarget) {
			s.clearAlertRetry(item.ID)
			return
		}
		logger.Warn("cannot deliver calendar alert", applog.Err(err), "item", item.ID)
		s.dutiesMu.Lock()
		if s.alertRetries == nil {
			s.alertRetries = map[string]alertRetry{}
		}
		previous, again := s.alertRetries[item.ID]
		left := maxAlertRetries
		if again && previous.at.Equal(at) {
			left = previous.left
		}
		s.alertRetries[item.ID] = alertRetry{at: at, next: s.now().Add(ownerRetry), left: left - 1}
		s.dutiesMu.Unlock()
		s.Wake()
	}()
}

func (s *Scheduler) clearAlertRetry(id string) {
	s.dutiesMu.Lock()
	delete(s.alertRetries, id)
	s.dutiesMu.Unlock()
}

// WorkerChanged tells Run that a Worker changed state or went away, which may
// end a launched action. Only running actions are re-checked. It never blocks
// and is safe on a nil Scheduler.
func (s *Scheduler) WorkerChanged() {
	if s == nil {
		return
	}
	select {
	case s.workerWake <- struct{}{}:
	default:
	}
}

// Wake asks Run to look at the store again. It never blocks and is safe on a
// nil Scheduler.
func (s *Scheduler) Wake() {
	if s == nil {
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Scheduler) duty(owner string) (OwnerDuty, bool) {
	s.dutiesMu.Lock()
	defer s.dutiesMu.Unlock()
	duty, ok := s.duties[owner]
	return duty, ok && duty.Fire != nil
}

// wakePoints collects the earliest future instant at which a pass has
// something to do. Instants that are not in the future are ignored: a pass
// that could not act on an item yet (launching, backing off) is woken by the
// change that unblocks it, not by a past time.
type wakePoints struct {
	now time.Time
	at  time.Time
}

func (w *wakePoints) consider(t time.Time) {
	if t.After(w.now) && (w.at.IsZero() || t.Before(w.at)) {
		w.at = t
	}
}

// tickOwned acts on an owned reminder. Its owner acts instead of the
// reminder notification; it never waits for the user.
func (s *Scheduler) tickOwned(item Item, now time.Time, next *wakePoints) {
	duty, ok := s.duty(item.Owner)
	if !ok || item.Status != StatusScheduled {
		return
	}
	if item.NextAt.After(now) {
		next.consider(item.NextAt)
		return
	}
	if s.isLaunching(item.ID) {
		return
	}
	if now.Sub(item.NextAt) > duty.Window {
		_, _, err := s.store.CompleteOccurrence(item.ID, item.NextAt)
		s.note("calendar skip-missed "+item.ID, err)
		return
	}
	s.dutiesMu.Lock()
	wait := s.retryAt[item.ID]
	s.dutiesMu.Unlock()
	if wait.After(now) {
		next.consider(wait)
		return
	}
	if !s.beginLaunch(item.ID) {
		return
	}
	go func() {
		defer s.endLaunch(item.ID)
		if err := duty.Fire(item, item.NextAt); err != nil {
			logger.Warn("scheduled duty failed", applog.Err(err), "owner", item.Owner, "item", item.ID)
			s.dutiesMu.Lock()
			if s.retryAt == nil {
				s.retryAt = map[string]time.Time{}
			}
			s.retryAt[item.ID] = now.Add(ownerRetry)
			s.dutiesMu.Unlock()
			s.Wake() // the retry time is a new wake point
			return
		}
		_, _, err := s.store.CompleteOccurrence(item.ID, item.NextAt)
		s.note("calendar complete-occurrence "+item.ID, err)
	}()
}

// Run acts on due items until ctx ends. It sleeps on one timer armed for the
// earliest instant anything is due and looks again when the store changes, an
// owner registers, a launched action's Work progresses, or the safety net
// elapses; an idle scheduler does no work.
func (s *Scheduler) Run(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	var progress <-chan struct{}
	if waker, ok := s.runner.(ActionWaker); ok {
		var stop func()
		progress, stop = waker.ScheduledActionProgress()
		defer stop()
	}
	changed := s.store.Changed()
	newTimer := s.newTimer
	if newTimer == nil {
		newTimer = newRealTimer
	}
	// Whatever changed before this point is seen by the first pass; only what
	// changes after it needs a wake.
	drain(changed)
	drain(s.wake)
	next := s.tick(ctx)
	for {
		wait := safetyNet
		if !next.IsZero() {
			wait = min(wait, next.Sub(s.now()))
		}
		timer := newTimer(max(wait, time.Millisecond))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C():
			next = s.tick(ctx)
		case <-changed:
			next = s.tick(ctx)
		case <-s.wake:
			next = s.tick(ctx)
		case <-s.workerWake:
			s.reconcileRunning(ctx)
		case _, ok := <-progress:
			if !ok {
				progress = nil // the subscription ended; never spin on a closed channel
			} else {
				s.reconcileRunning(ctx)
			}
		}
		timer.Stop()
	}
}

func drain(ch <-chan struct{}) {
	select {
	case <-ch:
	default:
	}
}

// Tick runs one full pass over every item.
func (s *Scheduler) Tick(ctx context.Context) {
	s.tick(ctx)
}

// tick acts on everything due and returns the earliest future instant that
// needs another pass, or the zero time when nothing is waiting on the clock.
func (s *Scheduler) tick(ctx context.Context) time.Time {
	if s == nil || s.store == nil {
		return time.Time{}
	}
	s.passes.Add(1)
	now := s.now()
	next := &wakePoints{now: now}
	for _, item := range s.store.List() {
		if item.Kind == KindScheduledAction && item.Status == StatusRunning {
			if !s.isLaunching(item.ID) {
				s.reconcile(ctx, item)
			}
			continue
		}
		if item.Status == StatusCancelled || item.Status == StatusCompleted || item.Status == StatusFailed {
			continue
		}
		s.tickAlert(item, now, next)
		switch item.Kind {
		case KindReminder, KindDeadline:
			if item.Owner != "" {
				s.tickOwned(item, now, next)
				continue
			}
			if item.Status != StatusScheduled {
				continue
			}
			due := item.NextAt
			if item.Quiet && item.Recurrence == RecurrenceNone {
				due = due.Add(passingStale)
			}
			if due.After(now) {
				next.consider(due)
				continue
			}
			status := StatusWaiting
			if item.Recurrence != RecurrenceNone || item.Quiet {
				status = StatusCompleted
			}
			s.setStatus(item.ID, status)
		case KindEvent:
			if item.EndAt != nil {
				if !item.EndAt.After(now) {
					s.setStatus(item.ID, StatusCompleted)
					continue
				}
				next.consider(*item.EndAt)
			}
			if item.Status != StatusScheduled {
				continue
			}
			if item.NextAt.After(now) {
				next.consider(item.NextAt)
			} else {
				s.setStatus(item.ID, StatusRunning)
			}
		case KindScheduledAction:
			if item.Status != StatusScheduled {
				continue
			}
			if item.NextAt.After(now) {
				next.consider(item.NextAt)
				continue
			}
			if s.isLaunching(item.ID) {
				continue
			}
			if now.Sub(item.NextAt) > s.missedWindow {
				reason := fmt.Sprintf("Missed while daemon was offline (more than %s late); use Run now to start it explicitly.", s.missedWindow)
				s.failOccurrence(ctx, item.ID, reason)
				continue
			}
			if s.waitsForThem(item) {
				_, _, err := s.store.SkipOccurrence(item.ID, item.NextAt)
				s.note("calendar skip-waiting "+item.ID, err)
				continue
			}
			go func(id string) {
				_, err := s.run(ctx, id, false)
				s.note("calendar run "+id, err)
			}(item.ID)
		}
	}
	return next.at
}

// reconcileRunning re-checks launched actions against their Work. It runs when
// that Work may have progressed, without a pass over unrelated items.
func (s *Scheduler) reconcileRunning(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	for _, item := range s.store.Running() {
		if !s.isLaunching(item.ID) {
			s.reconcile(ctx, item)
		}
	}
}

func (s *Scheduler) RunNow(ctx context.Context, id string) (Item, error) {
	return s.run(ctx, id, true)
}

func (s *Scheduler) run(ctx context.Context, id string, manual bool) (Item, error) {
	if s == nil || s.store == nil {
		return Item{}, fmt.Errorf("calendar scheduler is not configured")
	}
	if !s.beginLaunch(id) {
		return Item{}, ErrClaimed
	}
	defer s.endLaunch(id)

	if manual {
		// Run now on a run held for its provider replaces it with a fresh one.
		if current, err := s.store.Get(id); err == nil {
			if held, ok := heldActive(current); ok {
				if _, err := s.store.FinishRun(id, held.ID, "", "Replaced by Run now while its model provider was refusing requests."); err != nil {
					return Item{}, err
				}
			}
		}
	}
	item, run, err := s.store.Claim(id, manual)
	if err != nil {
		return Item{}, err
	}
	if s.runner == nil {
		return s.store.FinishRun(id, run.ID, "", "scheduled action runner is not configured")
	}
	result, runErr := s.runner.RunScheduledAction(ctx, item, run)
	if runErr != nil {
		if result.Launched {
			return s.store.RecordLaunch(id, run.ID, result.WorkID, result.WorkerSession)
		}
		return s.complete(item, run, "", strings.TrimSpace(runErr.Error()))
	}
	// Launching visible Work is not task completion. Persist the link and leave
	// both the item and run running until reconciliation observes a terminal Work state.
	return s.store.RecordLaunch(id, run.ID, result.WorkID, result.WorkerSession)
}

func (s *Scheduler) failOccurrence(ctx context.Context, id, failure string) {
	item, run, err := s.store.Claim(id, false)
	if err != nil {
		s.note("calendar claim-missed "+id, err)
		return
	}
	s.finish(item, run, "", failure)
}

// setStatus moves an item and reports a failed write.
func (s *Scheduler) setStatus(id string, status Status) {
	_, err := s.store.SetStatus(id, status, "")
	s.note("calendar set-status "+id, err)
}

// finish ends a run and reports a terminal state that could not be persisted.
func (s *Scheduler) finish(item Item, run Run, result, failure string) {
	_, err := s.complete(item, run, result, failure)
	s.note("calendar finish-run "+item.ID, err)
}

func (s *Scheduler) complete(item Item, run Run, result, failure string) (Item, error) {
	return s.store.FinishRun(item.ID, run.ID, result, failure)
}

func (s *Scheduler) reconcile(ctx context.Context, item Item) {
	var active *Run
	for idx := len(item.Runs) - 1; idx >= 0; idx-- {
		if item.Runs[idx].Status == StatusRunning {
			active = &item.Runs[idx]
			break
		}
	}
	if active == nil {
		_, err := s.store.SetStatus(item.ID, StatusFailed, "Running calendar item has no durable run record.")
		s.note("calendar set-status "+item.ID, err)
		return
	}
	inspector, ok := s.runner.(ActionInspector)
	if !ok {
		return
	} // Explicitly remain running when this architecture cannot prove a terminal state.
	status, result, failure, known := inspector.InspectScheduledAction(ctx, item, *active)
	if status != StatusCompleted {
		// A run whose agent the provider refused is held, not failed (held.go).
		if holder, ok := s.runner.(ActionHolder); ok && s.reconcileHeld(ctx, holder, item, *active) {
			return
		}
	}
	if !known {
		s.finish(item, *active, "", "Its agent's Session is gone and it had not written its result. It was not started again, so it would not run twice.")
		return
	}
	switch status {
	case StatusRunning:
		s.endOverdueRun(item, *active)
	case StatusCompleted:
		outcome := ""
		if reader, ok := s.runner.(ActionOutcomeReader); ok {
			outcome = reader.ScheduledActionOutcome(item, *active)
		}
		_, err := s.store.FinishRunWithOutcome(item.ID, active.ID, result, "", outcome)
		s.note("calendar finish-run "+item.ID, err)
	case StatusFailed:
		if strings.TrimSpace(failure) == "" {
			failure = "Linked Work/agent failed."
		}
		s.finish(item, *active, "", failure)
	}
}

// endOverdueRun ends a run that nothing is waiting on any more though its agent
// lives: its Work was closed under it, or it has run past the latest it could
// still be useful (heldDeadline). Its Session is stopped, which the run's
// agent cannot be left to do, and the run fails saying why, which Chat shows.
func (s *Scheduler) endOverdueRun(item Item, run Run) {
	failure := ""
	if watcher, ok := s.runner.(ActionWorkWatcher); ok {
		if why, closed := watcher.ScheduledActionWorkClosed(item, run); closed {
			failure = why
		}
	}
	if failure == "" {
		deadline := heldDeadline(item, run)
		if s.now().Before(deadline) {
			return
		}
		failure = fmt.Sprintf("Still running at %s, the latest this run could still be useful, so it was stopped.",
			deadline.In(mustLocation(item.Timezone)).Format("Jan 2 15:04"))
	}
	s.stopRun(item, run)
	s.finish(item, run, "", failure)
}

// stopRun ends the run's agent Session, reporting one that would not stop.
func (s *Scheduler) stopRun(item Item, run Run) {
	stopper, ok := s.runner.(ActionStopper)
	if !ok {
		return
	}
	err := stopper.StopScheduledAction(item, run)
	s.note("calendar stop-run "+item.ID, err)
}

// Cancel cancels an item. A scheduled action that is running is stopped first:
// its agent's Session ends and its run fails as cancelled, so a run stuck
// running can always be cancelled.
func (s *Scheduler) Cancel(id string, expectedRevision int64) (Item, error) {
	if s == nil || s.store == nil {
		return Item{}, fmt.Errorf("calendar scheduler is not configured")
	}
	id = strings.TrimSpace(id)
	if !s.beginLaunch(id) {
		return Item{}, fmt.Errorf("the scheduled action is starting; try again in a moment")
	}
	defer s.endLaunch(id)
	if item, err := s.store.Get(id); err == nil && item.Kind == KindScheduledAction && item.Status == StatusRunning &&
		(expectedRevision <= 0 || item.Revision == expectedRevision) {
		for idx := len(item.Runs) - 1; idx >= 0; idx-- {
			if item.Runs[idx].Status == StatusRunning {
				s.stopRun(item, item.Runs[idx])
				break
			}
		}
	}
	return s.store.Cancel(id, expectedRevision)
}

func (s *Scheduler) beginLaunch(id string) bool {
	if s == nil {
		return false
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	if s.launching == nil {
		s.launching = map[string]struct{}{}
	}
	if _, exists := s.launching[id]; exists {
		return false
	}
	s.launching[id] = struct{}{}
	return true
}

func (s *Scheduler) endLaunch(id string) {
	if s == nil {
		return
	}
	s.launchMu.Lock()
	delete(s.launching, strings.TrimSpace(id))
	s.launchMu.Unlock()
}

func (s *Scheduler) isLaunching(id string) bool {
	if s == nil {
		return false
	}
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	_, exists := s.launching[strings.TrimSpace(id)]
	return exists
}
