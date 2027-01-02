package calendar

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
)

// A scheduled action whose agent is refused by its model provider (a rate
// limit, an overload, a dropped network) has not failed: it is held.
//
//   - Before any work, a transient refusal can move the occurrence to the
//     current Brain executor after the original Session is reclaimed.
//   - Otherwise a live agent continues in its Session once the provider
//     answers or the family's probe is this run's. The agent sees what it
//     already did; nothing is replayed blindly.
//   - If its Session ends while held, the run starts a new agent only when it
//     did no work: every provider Activity the agent ever ran was refused. An
//     agent that had an Activity answered may have acted, so the run fails
//     with that reason instead of running twice.
//   - A held run is made up only within heldRunWindow of its scheduled time,
//     and never past the item's next occurrence: a daily briefing three days
//     late is worthless. After that it fails, saying the provider was
//     unavailable.
//   - Run now on a held run replaces it with a fresh run at once.

// heldRunWindow bounds how late a held scheduled action may still run.
const heldRunWindow = 12 * time.Hour

// RunHold is a run waiting for its agent's model provider to answer.
type RunHold struct {
	// Since is when the provider first refused this run's agent.
	Since time.Time `json:"since"`
	// Provider is the agent family and Kind the refusal in two words
	// (watcher.ProviderOutage).
	Provider string `json:"provider,omitempty"`
	Kind     string `json:"kind,omitempty"`
	// Refused lists the agent's provider Activities that were refused.
	Refused []string `json:"refused,omitempty"`
	// NoWork: every Activity the agent ran was refused, so it did nothing.
	NoWork bool `json:"no_work"`
	// CanSwitch records a structured capacity or transport failure. Account
	// and permission failures must never reach another provider.
	CanSwitch bool `json:"can_switch,omitempty"`
	// Continued is the refused Activity the run was last continued after.
	Continued string `json:"continued,omitempty"`
}

// ProviderRefusal is what a runner observed of a run's agent being refused.
type ProviderRefusal struct {
	ActivityID string
	Provider   string
	Kind       string
	At         time.Time
	// Activities are every settled provider Activity the agent ran.
	Activities   []string
	CanSwitch    bool
	MayHaveActed bool
	Unknown      bool // Session presence or activity could not be established
}

// ActionHolder is implemented by a runner that can tell a run whose agent was
// refused by its model provider, and continue it when the provider answers.
type ActionHolder interface {
	// ScheduledActionRefused reports whether the run's Session lives and
	// whether its agent's current provider Activity was refused (transient).
	ScheduledActionRefused(item Item, run Run) (refusal ProviderRefusal, alive, refused bool)
	// ProviderMayAnswer is true while the family's provider is available, and
	// once per probe interval while it is not (the probe is then this run's).
	ProviderMayAnswer(provider string, now time.Time) bool
	// ContinueScheduledAction asks the run's agent to continue where it stopped.
	ContinueScheduledAction(item Item, run Run) error
}

// heldDeadline is the latest a held run may still run.
func heldDeadline(item Item, run Run) time.Time {
	deadline := run.ScheduledFor.Add(heldRunWindow)
	if item.Recurrence != RecurrenceNone {
		next := cloneItem(item)
		if advanceItem(&next) && next.NextAt.Before(deadline) {
			deadline = next.NextAt
		}
	}
	return deadline
}

func heldFailure(item Item, hold RunHold, deadline time.Time) string {
	loc := mustLocation(item.Timezone)
	kind := hold.Kind
	if kind == "" {
		kind = "unavailable"
	}
	who := "The model provider"
	if hold.Provider != "" {
		who = providerName(hold.Provider) + "'s model provider"
	}
	return fmt.Sprintf("Not run: %s refused requests (%s) from %s until %s, the latest this run could still be useful.",
		who, kind, hold.Since.In(loc).Format("Jan 2 15:04"), deadline.In(loc).Format("Jan 2 15:04"))
}

func providerName(provider string) string {
	switch provider {
	case "claude":
		return "Claude"
	case "codex":
		return "Codex"
	case "pi":
		return "Pi"
	case "opencode":
		return "OpenCode"
	case "":
		return "The agent"
	default:
		return strings.ToUpper(provider[:1]) + provider[1:]
	}
}

// nextHold folds one refusal into the run's hold.
func nextHold(previous *RunHold, refusal ProviderRefusal) RunHold {
	hold := RunHold{Since: refusal.At, Provider: refusal.Provider, Kind: refusal.Kind, NoWork: true}
	if previous != nil {
		hold = *previous
		hold.Refused = slices.Clone(previous.Refused)
		hold.Provider, hold.Kind = refusal.Provider, refusal.Kind
		if refusal.At.Before(hold.Since) || hold.Since.IsZero() {
			hold.Since = refusal.At
		}
	}
	// A persisted hold from before CanSwitch existed can be verified again
	// from its one live refusal. Never infer switch permission from Kind.
	hold.CanSwitch = refusal.CanSwitch && (previous == nil || previous.CanSwitch ||
		len(previous.Refused) == 1 && previous.Refused[0] == refusal.ActivityID)
	if refusal.MayHaveActed || refusal.ActivityID == "" || !slices.Contains(refusal.Activities, refusal.ActivityID) {
		hold.NoWork = false
	}
	if refusal.ActivityID != "" && !slices.Contains(hold.Refused, refusal.ActivityID) {
		hold.Refused = append(hold.Refused, refusal.ActivityID)
	}
	if hold.NoWork {
		for _, activity := range refusal.Activities {
			if !slices.Contains(hold.Refused, activity) {
				hold.NoWork = false // an Activity was answered: the agent may have acted
				break
			}
		}
	}
	return hold
}

func sameHold(a, b *RunHold) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Since.Equal(b.Since) && a.Provider == b.Provider && a.Kind == b.Kind && a.NoWork == b.NoWork &&
		a.CanSwitch == b.CanSwitch && a.Continued == b.Continued && slices.Equal(a.Refused, b.Refused)
}

// reconcileHeld handles a running action whose agent is or was refused by its
// provider. It reports whether it decided the run's state for this pass.
func (s *Scheduler) reconcileHeld(ctx context.Context, holder ActionHolder, item Item, run Run) bool {
	now := s.now()
	refusal, alive, refused := holder.ScheduledActionRefused(item, run)
	switch {
	case refusal.Unknown:
		if run.Held == nil {
			return false
		}
		s.endOverdueRun(item, run)
		return true
	case alive && !refused:
		if run.Held != nil {
			// The provider answered the agent: it is running again.
			_, err := s.store.SetRunHold(item.ID, run.ID, nil)
			s.note("calendar clear-hold "+item.ID, err)
		}
		return false
	case !alive && run.Held == nil:
		return false
	}
	hold := RunHold{}
	if run.Held != nil {
		hold = *run.Held
	}
	if refused {
		hold = nextHold(run.Held, refusal)
	}
	if !s.beginLaunch(item.ID) {
		return true
	}
	defer s.endLaunch(item.ID)
	// A cancellation or manual run may have won while we were inspecting.
	if current, err := s.store.Get(item.ID); err != nil || current.Revision != item.Revision {
		return true
	}
	if deadline := heldDeadline(item, run); !now.Before(deadline) {
		s.stopRun(item, run)
		s.finish(item, run, "", heldFailure(item, hold, deadline))
		return true
	}
	if watcher, ok := s.runner.(ActionWorkWatcher); ok {
		if why, closed := watcher.ScheduledActionWorkClosed(item, run); closed {
			s.stopRun(item, run)
			s.finish(item, run, "", why)
			return true
		}
	}
	if refused {
		if !sameHold(run.Held, &hold) {
			if run.Held == nil {
				logger.Info("scheduled item held after its provider refused the agent", "item", item.ID, "reason", hold.Kind)
			}
			if _, err := s.store.SetRunHold(item.ID, run.ID, &hold); err != nil {
				s.note("calendar set-hold "+item.ID, err)
				return true
			}
		}
		if hold.Continued == refusal.ActivityID {
			return true
		}
	}
	// A submitted continuation may already have acted even if its Activity
	// had not yet appeared when the Session disappeared.
	if !alive && (!hold.NoWork || hold.Continued != "") {
		s.finish(item, run, "", "Its agent's Session ended while its model provider was refusing requests, after the agent had started working. It was not started again, so it would not run twice.")
		return true
	}
	run.Held = &hold
	if replacer, ok := holder.(interface {
		replacementRoute(string) (ActionRoute, bool)
		reclaimRefused(string) error
	}); ok && hold.NoWork && hold.CanSwitch {
		if route, available := replacer.replacementRoute(hold.Provider); available {
			if alive {
				if err := replacer.reclaimRefused(run.WorkerSession); err != nil {
					s.note("calendar reclaim-refused "+item.ID, err)
					return true
				}
			}
			// Only this launch changes. The series keeps the person's choice.
			item.ActionExecutor, item.ActionModel, item.ActionReasoning = route.Executor, route.Model, route.Reasoning
			s.relaunchHeld(ctx, item, run)
			return true
		}
	}
	if !holder.ProviderMayAnswer(hold.Provider, now) {
		return true
	}
	if alive {
		if err := holder.ContinueScheduledAction(item, run); err != nil {
			logger.Warn("cannot continue held scheduled item", applog.Err(err), "item", item.ID)
			return true
		}
		hold.Continued = refusal.ActivityID
		_, err := s.store.SetRunHold(item.ID, run.ID, &hold)
		s.note("calendar set-hold "+item.ID, err)
		return true
	}
	hold.CanSwitch = false // a probe belongs only to the original provider
	s.relaunchHeld(ctx, item, run)
	return true
}

func (s *Scheduler) relaunchHeld(ctx context.Context, item Item, run Run) {
	// Consume the durable permission to replay before starting anything.
	// If linking the new Worker fails or the daemon exits during launch, a
	// stale hold must not trigger another attempt.
	if _, err := s.store.SetRunHold(item.ID, run.ID, nil); err != nil {
		s.note("calendar consume-hold "+item.ID, err)
		return
	}
	if deadline := heldDeadline(item, run); !s.now().Before(deadline) {
		s.finish(item, run, "", heldFailure(item, *run.Held, deadline))
		return
	}
	result, err := s.runner.RunScheduledAction(ctx, item, run)
	if err != nil && !result.Launched {
		s.finish(item, run, "", err.Error())
		return
	}
	if _, err := s.store.RecordLaunch(item.ID, run.ID, result.WorkID, result.WorkerSession); err != nil {
		s.note("calendar record-relaunch "+item.ID, err)
		return
	}
	logger.Info("held scheduled item started again, its first agent was refused before doing any work", "item", item.ID, applog.Session(result.WorkerSession))
}

// heldActive returns the running run of a running item when it is held.
func heldActive(item Item) (Run, bool) {
	if item.Status != StatusRunning {
		return Run{}, false
	}
	for index := len(item.Runs) - 1; index >= 0; index-- {
		if item.Runs[index].Status == StatusRunning {
			return item.Runs[index], item.Runs[index].Held != nil
		}
	}
	return Run{}, false
}

// providerEvidence, providerAvailability and sessionInput are the watcher's
// capabilities a WorkRunner uses for held runs when its Watcher has them.
type providerEvidence interface {
	ProbeProviderEvidence(sessionID string) (watcher.ProviderActivityObservation, bool, error)
}

type providerAvailability interface {
	ProviderOutage(provider string) (watcher.ProviderOutage, bool)
	ProviderProbe(provider string, now time.Time) (bool, time.Time)
}

type sessionInput interface {
	SendInput(sessionID, text string) error
}

func (r *WorkRunner) holdRefusal(worker *classifier.Worker, failure watcher.ProviderActivityError) bool {
	availability, ok := r.Watcher.(providerAvailability)
	down := false
	if ok && worker != nil {
		_, down = availability.ProviderOutage(watcher.ProviderFamily(worker.Command))
	}
	return watcher.ProviderCanSwitch(failure) || watcher.HoldProviderError(failure, down)
}

// ScheduledActionRefused implements ActionHolder from the agent's own
// structured provider record: its current Activity settled with a transient
// provider error (watcher.ClassifyProviderError).
func (r *WorkRunner) ScheduledActionRefused(item Item, run Run) (ProviderRefusal, bool, bool) {
	session := strings.TrimSpace(run.WorkerSession)
	if r == nil || r.Watcher == nil || session == "" {
		return ProviderRefusal{}, false, false
	}
	if ready, ok := r.Watcher.(snapshotReadiness); ok && !ready.SnapshotReady() {
		return ProviderRefusal{Unknown: true}, true, false
	}
	worker := r.Watcher.GetWorker(session)
	if worker == nil {
		mayExist := r.sessionMayExist(session)
		return ProviderRefusal{Unknown: mayExist}, mayExist, false
	}
	probe, ok := r.Watcher.(providerEvidence)
	if !ok {
		return ProviderRefusal{}, true, false
	}
	observation, found, err := probe.ProbeProviderEvidence(session)
	if err != nil || !found || observation.ProbeState != watcher.ProbeStateOK {
		return ProviderRefusal{Unknown: true}, true, false
	}
	if observation.Error == nil || observation.SettledAt.IsZero() {
		return ProviderRefusal{}, true, false
	}
	// An answer in a different Session releases this run's continuation.
	// The refusal it was held on is still its latest Activity until then.
	held := run.Held != nil && slices.Contains(run.Held.Refused, strings.TrimSpace(observation.ID))
	if !held && !r.holdRefusal(worker, *observation.Error) {
		return ProviderRefusal{}, true, false
	}
	refusal := ProviderRefusal{
		ActivityID: strings.TrimSpace(observation.ID),
		Provider:   watcher.ProviderFamily(worker.Command),
		Kind:       watcher.ProviderRefusalKind(*observation.Error),
		At:         observation.SettledAt,
		CanSwitch:  watcher.ProviderCanSwitch(*observation.Error),
	}
	if answers, ok := r.Watcher.(interface {
		SessionMayHaveActed(classifier.Worker, watcher.ProviderActivityObservation) bool
	}); ok {
		refusal.MayHaveActed = answers.SessionMayHaveActed(*worker, observation)
	}
	if r.Store != nil && !r.untouchedScheduledWork(item, run) {
		refusal.MayHaveActed = true
	}
	for _, activity := range observation.TerminalActivities {
		if id := strings.TrimSpace(activity.ID); id != "" {
			refusal.Activities = append(refusal.Activities, id)
		}
	}
	return refusal, true, true
}

// ReclaimIdleSession serializes against pending input and refuses a busy,
// hidden or unowned Session. Wait on any uncertain presence after reclaim.
func (r *WorkRunner) reclaimRefused(session string) error {
	reclaimer, ok := r.Watcher.(interface{ ReclaimIdleSession(string) error })
	if !ok {
		return fmt.Errorf("cannot reclaim the refused Session")
	}
	if err := reclaimer.ReclaimIdleSession(session); err != nil {
		return err
	}
	if r.sessionMayExist(session) {
		return fmt.Errorf("the refused Session is still present")
	}
	return nil
}

// ProviderMayAnswer implements ActionHolder.
func (r *WorkRunner) ProviderMayAnswer(provider string, now time.Time) bool {
	availability, ok := r.Watcher.(providerAvailability)
	if !ok {
		return true
	}
	granted, _ := availability.ProviderProbe(provider, now)
	return granted
}

// ContinueScheduledAction implements ActionHolder: the agent's own
// continuation prompt, submitted in its live Session (the trailing newline is
// the submit; without it the prompt is only typed).
func (r *WorkRunner) ContinueScheduledAction(_ Item, run Run) error {
	session := strings.TrimSpace(run.WorkerSession)
	input, ok := r.Watcher.(sessionInput)
	if !ok || session == "" {
		return fmt.Errorf("this Watcher cannot type into a Session")
	}
	worker := r.Watcher.GetWorker(session)
	if worker == nil {
		return fmt.Errorf("Session %s is gone", session)
	}
	return input.SendInput(session, watcher.TurnContinuationPrompt+"\n")
}
