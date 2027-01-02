package calendar

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/logonce"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

type WorkRunner struct {
	Store    *work.Store
	Launcher *work.Launcher
	Watcher  interface {
		GetWorker(string) *classifier.Worker
		HasSession(string) bool
	}
	Brain interface {
		HasChatThread(string) (bool, error)
		// HostExecutorID runs a scheduled_action that names no executor and
		// finds none in routing.md: the one the user runs Brain on.
		HostExecutorID() string
	}
	// RoutingPath is the Brain workspace's routing.md, whose "Scheduled
	// action" row is the choice of an item that names none. Empty reads none.
	RoutingPath  string
	routingNotes logonce.Log
	// Now reads the clock; empty reads time.Now.
	Now func() time.Time
}

const (
	scheduledDeliverableStart       = "<!-- mewla:scheduled-deliverable:start -->"
	scheduledDeliverableEnd         = "<!-- mewla:scheduled-deliverable:end -->"
	scheduledDeliverablePlaceholder = "Replace this line with the complete user-facing deliverable."
	maxScheduledDeliverableBytes    = 256 * 1024
)

var errScheduledWorkIdentity = errors.New("linked scheduled Work identity mismatch")

// ScheduledActionProgress signals when a Work file of a scheduled action
// changes, so a finished action is noticed as soon as its agent writes the
// deliverable instead of on the next poll.
func (r *WorkRunner) ScheduledActionProgress() (<-chan struct{}, func()) {
	out := make(chan struct{}, 1)
	if r == nil || r.Store == nil {
		return out, func() {}
	}
	dir := filepath.Join(r.Store.Root, "calendar")
	id, events := r.Store.Subscribe()
	done := make(chan struct{})
	var once sync.Once
	go func() {
		for {
			select {
			case <-done:
				return
			case event, ok := <-events:
				if !ok {
					close(out) // the Work store closed; the scheduler stops listening
					return
				}
				if filepath.Dir(event.Path) != dir {
					continue
				}
				select {
				case out <- struct{}{}:
				default:
				}
			}
		}
	}()
	return out, func() {
		once.Do(func() {
			close(done)
			r.Store.Unsubscribe(id)
		})
	}
}

func (r *WorkRunner) InspectScheduledAction(_ context.Context, item Item, run Run) (Status, string, string, bool) {
	if r == nil || r.Store == nil || strings.TrimSpace(run.WorkID) == "" {
		return StatusRunning, "", "", false
	}
	linked, readErr := r.readCurrentScheduledWork(item, run)
	if errors.Is(readErr, errScheduledWorkIdentity) {
		return StatusFailed, "", "Linked scheduled Work does not belong to this Calendar occurrence.", true
	}
	if readErr == nil {
		status := strings.ToLower(strings.TrimSpace(linked.Frontmatter.Status))
		if linked.Frontmatter.Done != nil && status == "failed" {
			return StatusFailed, "", "Linked scheduled Work has conflicting done and failed state.", true
		}
		if linked.Frontmatter.Done != nil || status == "done" {
			deliverable, err := extractScheduledDeliverable(linked.Body)
			if err != nil {
				return StatusFailed, "", compactFailure("Linked scheduled Work deliverable is invalid: " + err.Error()), true
			}
			return StatusCompleted, deliverable, "", true
		}
		if status == "failed" {
			return StatusFailed, "", "Linked scheduled Work reported failure.", true
		}
	}
	if r.Watcher == nil {
		if readErr == nil {
			return StatusRunning, "", "", true
		}
		return StatusRunning, "", "", false
	}
	workerSession := strings.TrimSpace(run.WorkerSession)
	if workerSession == "" {
		return StatusRunning, "", "", false
	}
	// Right after a restart the Watcher lists no Session yet: that says nothing
	// about this one, and a live run must not be failed as lost.
	if ready, ok := r.Watcher.(snapshotReadiness); ok && !ready.SnapshotReady() {
		return StatusRunning, "", "", true
	}
	worker := r.Watcher.GetWorker(workerSession)
	if worker == nil {
		if r.sessionMayExist(workerSession) {
			return StatusRunning, "", "", true
		}
		return StatusRunning, "", "", false
	}
	switch worker.State {
	case classifier.StateDone:
		if readErr != nil {
			return StatusFailed, "", "Linked agent completed, but its current scheduled Work is unavailable or invalid.", true
		}
		return StatusFailed, "", "The agent finished without writing its result.", true
	case classifier.StateFailed, classifier.StateRemoved:
		failure := compactFailure(worker.Summary)
		if failure == "" {
			failure = "The agent stopped before writing its result."
		}
		return StatusFailed, "", failure, true
	default:
		if failure := r.restedWithoutResult(workerSession); failure != "" {
			return StatusFailed, "", failure, true
		}
		return StatusRunning, "", "", true
	}
}

// sessionMayExist is false only when the host says the Session is absent. A
// probe that could not answer is not absence.
func (r *WorkRunner) sessionMayExist(sessionID string) bool {
	if prober, ok := r.Watcher.(sessionProber); ok {
		presence, err := prober.ProbeSession(sessionID)
		return err != nil || presence != watcher.SessionPresenceAbsent
	}
	return r.Watcher.HasSession(sessionID)
}

type snapshotReadiness interface{ SnapshotReady() bool }

type sessionProber interface {
	ProbeSession(string) (watcher.SessionPresence, error)
}

type sessionRester interface {
	SessionRestingSince(sessionID string, now time.Time) (time.Time, bool)
}

type sessionKiller interface{ KillSession(string) error }

const (
	// endedTurnGrace is how long a run's agent may sit at its prompt, its turn
	// ended and no result written, before the run is over. An agent may end its
	// turn while it waits on a Worker it started, so this is generous; a Session
	// with background work of its own is never at rest (watcher.restOf).
	endedTurnGrace = 15 * time.Minute
	// erroredTurnGrace is the same after a turn the model provider ended with an
	// error the agent cannot get past: nothing is coming, and the error is the
	// cause worth showing.
	erroredTurnGrace = 2 * time.Minute
)

// restedWithoutResult is the failure of a run whose agent's turn ended without
// the agent writing its result, when the Session has sat at rest long enough
// that it will not: the Session is alive, so nothing else would ever end the
// run. A turn the provider refused for a transient reason is the run's hold
// (held.go), not a failure.
func (r *WorkRunner) restedWithoutResult(sessionID string) string {
	rester, ok := r.Watcher.(sessionRester)
	if !ok {
		return ""
	}
	now := r.now()
	since, resting := rester.SessionRestingSince(sessionID, now)
	if !resting {
		return ""
	}
	if probe, ok := r.Watcher.(providerEvidence); ok {
		observation, _, err := probe.ProbeProviderEvidence(sessionID)
		if err == nil && observation.ProbeState == watcher.ProbeStateOK && observation.Error != nil && !observation.SettledAt.IsZero() &&
			!r.holdRefusal(r.Watcher.GetWorker(sessionID), *observation.Error) {
			if now.Sub(since) < erroredTurnGrace {
				return ""
			}
			return compactFailure("Its agent stopped on a model provider error and wrote no result: " + providerErrorText(*observation.Error))
		}
	}
	if now.Sub(since) < endedTurnGrace {
		return ""
	}
	return "Its agent ended its turn without writing its result, and nothing was running in its Session."
}

func providerErrorText(failure watcher.ProviderActivityError) string {
	text := strings.TrimSpace(failure.Message)
	if text == "" {
		text = strings.TrimSpace(failure.Code)
	}
	if text == "" {
		text = "error"
	}
	if failure.HTTPStatus != 0 {
		text = fmt.Sprintf("%s (HTTP %d)", text, failure.HTTPStatus)
	}
	return text
}

func (r *WorkRunner) now() time.Time {
	if r != nil && r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// ScheduledActionWorkClosed implements ActionWorkWatcher: Brain closed the
// Work it opened for this occurrence (done or cancelled) while the run was
// still going, so no one is waiting for what it would write.
func (r *WorkRunner) ScheduledActionWorkClosed(item Item, run Run) (string, bool) {
	if r == nil || r.Brain == nil {
		return "", false
	}
	closer, ok := r.Brain.(interface {
		CalendarRunWorkClosed(itemID, runID string) (bool, error)
	})
	if !ok {
		return "", false
	}
	closed, err := closer.CalendarRunWorkClosed(item.ID, run.ID)
	r.routingNotes.Note("calendar work closed", err)
	if err != nil || !closed {
		return "", false
	}
	return "Brain closed this occurrence's Work while its agent was still running, so the run was stopped.", true
}

// StopScheduledAction implements ActionStopper: it ends the run's agent
// Session, working or not. A Session already gone is stopped.
func (r *WorkRunner) StopScheduledAction(_ Item, run Run) error {
	session := strings.TrimSpace(run.WorkerSession)
	if r == nil || r.Watcher == nil || session == "" {
		return nil
	}
	killer, ok := r.Watcher.(sessionKiller)
	if !ok {
		return nil
	}
	if worker := r.Watcher.GetWorker(session); worker != nil && (worker.Hidden || !worker.Delegated) {
		return fmt.Errorf("Session %s is not a Worker Mewla started for this run", session)
	}
	return killer.KillSession(session)
}

// ScheduledActionOutcome is the outcome the run's agent wrote in its Work's
// front matter (`run_outcome:`), or "" when it wrote none.
func (r *WorkRunner) ScheduledActionOutcome(item Item, run Run) string {
	if r == nil || r.Store == nil {
		return ""
	}
	linked, err := r.readCurrentScheduledWork(item, run)
	if err != nil {
		return ""
	}
	value, _ := linked.Frontmatter.Extra["run_outcome"].(string)
	return NormalizeRunOutcome(value)
}

func (r *WorkRunner) readCurrentScheduledWork(item Item, run Run) (*work.Item, error) {
	itemID := strings.TrimSpace(item.ID)
	runID := strings.TrimSpace(run.ID)
	workID := strings.TrimSpace(run.WorkID)
	if itemID == "" || runID == "" || workID == "" || workID != runID {
		return nil, errScheduledWorkIdentity
	}
	path := filepath.Join(r.Store.Root, "calendar", itemID+"-"+runID+".md")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read linked scheduled Work: %w", err)
	}
	linked, err := work.ParseFile(path, raw, time.Time{})
	if err != nil {
		return nil, fmt.Errorf("parse linked scheduled Work: %w", err)
	}
	calendarItemID, itemOK := scheduledWorkMetadata(linked.Frontmatter.Extra, "calendar_item_id")
	calendarRunID, runOK := scheduledWorkMetadata(linked.Frontmatter.Extra, "calendar_run_id")
	if strings.TrimSpace(linked.ID) != runID || strings.TrimSpace(linked.Frontmatter.Kind) != "calendar_action" ||
		!itemOK || calendarItemID != itemID || !runOK || calendarRunID != runID {
		return nil, errScheduledWorkIdentity
	}
	return linked, nil
}

func scheduledWorkMetadata(extra map[string]interface{}, key string) (string, bool) {
	value, ok := extra[key].(string)
	if !ok {
		return "", false
	}
	value = strings.TrimSpace(value)
	return value, value != ""
}

func (r *WorkRunner) RunScheduledAction(_ context.Context, item Item, run Run) (ActionResult, error) {
	if r == nil || r.Store == nil || r.Launcher == nil {
		return ActionResult{}, fmt.Errorf("work execution is not configured")
	}
	if r.Brain == nil {
		return ActionResult{}, fmt.Errorf("Brain thread registry is not configured")
	}
	known, err := r.Brain.HasChatThread(run.SourceThreadID)
	if err != nil {
		return ActionResult{}, fmt.Errorf("validate Brain result thread: %w", err)
	}
	if !known {
		return ActionResult{}, fmt.Errorf("%w: %s", ErrInvalidDeliveryTarget, strings.TrimSpace(run.SourceThreadID))
	}
	cwd := strings.TrimSpace(item.ActionCwd)
	if cwd == "" {
		var err error
		cwd, err = os.UserHomeDir()
		if err != nil {
			return ActionResult{}, err
		}
	}
	// The choice is resolved before the Work file exists: one that cannot
	// launch fails the run with its cause and leaves nothing behind.
	executor, model, reasoning := r.actionChoice(item)
	command, err := r.Launcher.ScheduledCommand(executor, model, reasoning)
	if err != nil {
		return ActionResult{}, fmt.Errorf("scheduled action cannot launch (%s): %w", describeActionChoice(executor, model, reasoning), err)
	}
	provider := watcher.ProviderFamily(command)
	if run.Held != nil {
		// The old agent must not have written anything while its Session
		// was being reclaimed. Never overwrite a changed Work file.
		if !r.untouchedScheduledWork(item, run) {
			return ActionResult{}, fmt.Errorf("the scheduled Work changed during a provider outage, so it was not started again")
		}
		if provider != run.Held.Provider && !run.Held.CanSwitch {
			return ActionResult{}, fmt.Errorf("cannot switch providers after this refusal")
		}
	} else if availability, ok := r.Watcher.(providerAvailability); ok && provider != "" {
		if outage, down := availability.ProviderOutage(provider); down && outage.CanSwitch {
			if route, ok := r.replacementRoute(provider); ok {
				executor, model, reasoning = route.Executor, route.Model, route.Reasoning
			}
		}
	}
	path := filepath.Join(r.Store.Root, "calendar", item.ID+"-"+run.ID+".md")
	body := scheduledWorkBody(item, run)
	created, err := r.Store.Write(&work.Item{Path: path, Project: "calendar", Body: body, Frontmatter: work.Frontmatter{ID: run.ID, Kind: "calendar_action", Created: time.Now().UTC(), Title: run.Title, Extra: map[string]interface{}{"calendar_item_id": item.ID, "calendar_run_id": run.ID}}}, time.Time{})
	if err != nil {
		return ActionResult{}, fmt.Errorf("create visible Work item: %w", err)
	}
	started, err := r.Launcher.StartDedicatedWith(created, cwd, executor, model, reasoning)
	if err != nil {
		return ActionResult{WorkID: created.ID}, fmt.Errorf("start visible Work item: %w", err)
	}
	written, err := r.Store.Write(started, time.Time{})
	if err != nil {
		return ActionResult{WorkID: created.ID, WorkerSession: started.Frontmatter.WorkerSession, Launched: true}, fmt.Errorf("persist started Work item: %w", err)
	}
	return ActionResult{WorkID: written.ID, WorkerSession: written.Frontmatter.WorkerSession, Launched: true}, nil
}

// actionChoice is the executor, model and reasoning a scheduled action starts
// with: the item's own; else the "Scheduled action" row of routing.md; else the
// executor Brain runs on with its own model. An item that names anything is
// never completed from the row, and an executor left out is Brain's, as for a
// spawn.
func (r *WorkRunner) actionChoice(item Item) (executor, model, reasoning string) {
	if item.HasActionChoice() {
		executor, model, reasoning = item.ActionExecutor, item.ActionModel, item.ActionReasoning
	} else {
		row, err := ReadScheduledActionRoute(r.RoutingPath)
		r.routingNotes.Note("calendar routing", err)
		executor, model, reasoning = row.Executor, row.Model, row.Reasoning
	}
	executor, model, reasoning = strings.TrimSpace(executor), strings.TrimSpace(model), strings.TrimSpace(reasoning)
	if executor == "" {
		if model == "" && reasoning == "" {
			return r.brainChoice()
		}
		executor = strings.TrimSpace(r.Brain.HostExecutorID())
	}
	return executor, model, reasoning
}

func (r *WorkRunner) brainChoice() (executor, model, reasoning string) {
	executor = strings.TrimSpace(r.Brain.HostExecutorID())
	if choices, ok := r.Brain.(interface{ HostModelAndEffort(string) (string, string) }); ok {
		model, reasoning = choices.HostModelAndEffort(executor)
	}
	return executor, model, reasoning
}

// replacementRoute uses the current Brain selection, without carrying the
// failed executor's flags across clients. Never pick a third executor or send
// a fresh agent to the same unavailable provider through a different alias.
func (r *WorkRunner) replacementRoute(provider string) (ActionRoute, bool) {
	if provider == "" || r.Brain == nil || r.Launcher == nil {
		return ActionRoute{}, false
	}
	executor, model, reasoning := r.brainChoice()
	command, err := r.Launcher.ScheduledCommand(executor, model, reasoning)
	family := watcher.ProviderFamily(command)
	if err != nil || family == "" || family == provider {
		return ActionRoute{}, false
	}
	if availability, ok := r.Watcher.(providerAvailability); ok {
		if _, down := availability.ProviderOutage(family); down {
			return ActionRoute{}, false
		}
		if outage, down := availability.ProviderOutage(provider); down && !outage.CanSwitch {
			return ActionRoute{}, false
		}
	}
	return ActionRoute{Executor: executor, Model: model, Reasoning: reasoning}, true
}

func (r *WorkRunner) untouchedScheduledWork(item Item, run Run) bool {
	linked, err := r.readCurrentScheduledWork(item, run)
	return err == nil && linked.Frontmatter.WorkerSession == run.WorkerSession &&
		linked.Frontmatter.Done == nil && linked.Frontmatter.Status == "" &&
		len(linked.Frontmatter.Extra) == 2 && linked.Body == scheduledWorkBody(item, run)
}

// CheckActionChoice refuses an item whose own executor, model or reasoning
// cannot launch, with the error a Worker spawn gives for the same choice. An
// item that names none is fine: its choice comes from routing.md at run time.
func (r *WorkRunner) CheckActionChoice(item Item) error {
	if r == nil || r.Launcher == nil || r.Brain == nil || !item.HasActionChoice() {
		return nil
	}
	executor, model, reasoning := r.actionChoice(item)
	_, err := r.Launcher.ScheduledCommand(executor, model, reasoning)
	return err
}

func describeActionChoice(executor, model, reasoning string) string {
	parts := []string{"executor " + executor}
	if model != "" {
		parts = append(parts, "model "+model)
	}
	if reasoning != "" {
		parts = append(parts, "reasoning "+reasoning)
	}
	return strings.Join(parts, ", ")
}

func scheduledWorkBody(item Item, run Run) string {
	return fmt.Sprintf(`# %s

## Instructions

%s

## User-facing deliverable

Write the complete result for the user between the markers below. Replace the
placeholder entirely. Preserve useful paragraphs, lists, links, and citations;
do not put execution notes or Calendar metadata in this section. Keep the
deliverable at or below 256 KiB.

When you write the result, also set `+"`run_outcome:`"+` in this file's front matter to
how the task went: `+"`succeeded`"+`; `+"`failed`"+` (it did not do what it is for, such
as a check that could not run); or `+"`needs_you`"+` (the user has to act before it
can). The Calendar shows the run that way.

%s
%s
%s

## Calendar metadata

Calendar item: `+"`%s`"+`
Scheduled for: %s (%s)
`, run.Title, strings.TrimSpace(item.ActionInstruction), scheduledDeliverableStart, scheduledDeliverablePlaceholder, scheduledDeliverableEnd, item.ID, run.ScheduledFor.In(mustLocation(item.Timezone)).Format("2006-01-02 15:04:05 MST"), item.Timezone)
}

func extractScheduledDeliverable(body string) (string, error) {
	startCount := strings.Count(body, scheduledDeliverableStart)
	if startCount != 1 {
		return "", fmt.Errorf("expected exactly one start marker, got %d", startCount)
	}
	endCount := strings.Count(body, scheduledDeliverableEnd)
	if endCount != 1 {
		return "", fmt.Errorf("expected exactly one end marker, got %d", endCount)
	}
	start := strings.Index(body, scheduledDeliverableStart) + len(scheduledDeliverableStart)
	end := strings.Index(body, scheduledDeliverableEnd)
	if end < start {
		return "", fmt.Errorf("end marker precedes start marker")
	}
	return normalizeScheduledResult(body[start:end])
}

func normalizeScheduledResult(value string) (string, error) {
	if !utf8.ValidString(value) {
		return "", fmt.Errorf("result must be valid UTF-8")
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("result must be nonempty")
	}
	if value == scheduledDeliverablePlaceholder {
		return "", fmt.Errorf("result still contains the placeholder")
	}
	if len(value) > maxScheduledDeliverableBytes {
		return "", fmt.Errorf("result exceeds %d bytes", maxScheduledDeliverableBytes)
	}
	return value, nil
}

func mustLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}
