package brain

import (
	"fmt"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
)

// A Trigger's firings must reach Brain or say loudly why not. Closing its
// Work is refused (standing_guard.go); the two ways a firing can still go
// unread are listed here, on Brain's no-owner list, instead of staying a
// counter on the Trigger:
//
//   - NoOwnerTriggerClosed: the Work is closed (an older daemon let Brain
//     resolve a firing "complete"; the Work was deleted or cancelled behind the
//     Trigger). Every firing is recorded as history and never opens a Review.
//   - NoOwnerTriggerHeld: the Work is open but has refused the firing for
//     triggerHeldAfter (Brain has another event it never finished, or a Worker
//     owns the Work).
//
// A third is a firing Brain read and left:
//
//   - NoOwnerTriggerUnsettled: Brain read the firing and a day later has said
//     nothing of what came of it. The Work page has it under Stuck by then.
const (
	NoOwnerTriggerClosed    = "trigger_closed"
	NoOwnerTriggerHeld      = "trigger_held"
	NoOwnerTriggerUnsettled = "trigger_unsettled"

	triggerHeldAfter = time.Hour
)

// TriggerWatch is what the Brain service knows of one Trigger: where its
// firings land and the oldest firing that has not reached Brain.
type TriggerWatch struct {
	ID     string
	Title  string
	WorkID string
	Paused bool
	// HeldSince is when the oldest firing Brain was never handed fired; zero
	// when none waits. HeldTries counts the refused deliveries.
	HeldSince time.Time
	HeldTries int
}

// SetTriggerWatches gives the no-owner list the Triggers and their held
// firings.
func (s *Service) SetTriggerWatches(watches func() []TriggerWatch) {
	if s != nil {
		s.triggerWatches.Store(watches)
	}
}

func (s *Service) triggerWatchOf(workID string) (TriggerWatch, bool) {
	watches, _ := s.triggerWatches.Load().(func() []TriggerWatch)
	if watches == nil {
		return TriggerWatch{}, false
	}
	for _, watch := range watches() {
		if watch.WorkID == workID {
			return watch, true
		}
	}
	return TriggerWatch{}, false
}

// triggerEntry is the Trigger's Work as the no-owner list hands it to Brain.
// It carries revision 0, so it comes back once a day however the Work's
// lifecycle moves (a Worker's heartbeats must not relist it) until it is
// resolved.
func (s *Service) triggerEntry(item Work, now time.Time) (OwnerlessWork, bool) {
	watch, ok := s.triggerWatchOf(item.ID)
	if !ok {
		return OwnerlessWork{}, false
	}
	held := ""
	if !watch.HeldSince.IsZero() {
		held = fmt.Sprintf("its oldest firing has waited since %s (%d tries)", watch.HeldSince.UTC().Format("01-02 15:04Z"), watch.HeldTries)
	}
	entry := OwnerlessWork{WorkID: item.ID, Title: judgeClip(item.Title, 80), Status: item.Status, TriggerID: watch.ID}
	switch {
	case item.Status == WorkDone || item.Status == WorkCancelled:
		entry.Why = NoOwnerTriggerClosed
		entry.Since = firstTime(watch.HeldSince, item.UpdatedAt)
		unmet := fmt.Sprintf("Trigger %q fires into this closed Work: none of its firings reaches you", watch.Title)
		if held != "" {
			unmet += "; " + held
		}
		entry.Unmet = []string{unmet}
	case !watch.Paused && !watch.HeldSince.IsZero() && now.Sub(watch.HeldSince) >= triggerHeldAfter:
		entry.Why = NoOwnerTriggerHeld
		entry.Since = watch.HeldSince
		entry.Unmet = []string{fmt.Sprintf("Trigger %q: %s; the Work cannot take it: %s", watch.Title, held, s.workRefusalReason(item.ID))}
	default:
		since := s.store.workListFacts(item).ReviewSince
		if watch.Paused || since == nil || now.Sub(*since) < StuckAfter {
			return OwnerlessWork{}, false
		}
		entry.Why, entry.Since = NoOwnerTriggerUnsettled, *since
		entry.Unmet = []string{fmt.Sprintf("Trigger %q fired %s and nothing says what came of it", watch.Title, since.UTC().Format("01-02 15:04Z"))}
	}
	return entry, true
}

func firstTime(times ...time.Time) time.Time {
	for _, at := range times {
		if !at.IsZero() {
			return at
		}
	}
	return time.Time{}
}

// workRefusalReason says why an open Work takes no new Review.
func (s *Service) workRefusalReason(workID string) string {
	st, err := s.store.fsmState(workID)
	switch {
	case err != nil || st == nil:
		return "it has no lifecycle state"
	case st.Review != nil:
		return fmt.Sprintf("Brain still has an earlier event of it to resolve (%s)", st.Review.EventID)
	case st.Attempt != nil:
		return "a Worker's turn owns it"
	case st.Wake != nil:
		return fmt.Sprintf("it waits on its %s wake (%s)", st.Wake.Kind, st.Wake.Ref)
	case st.Status == lifecycle.StatusBlocked:
		return "it is blocked"
	}
	return "it cannot take a Review now"
}

// triggerNext is what Brain does with a Trigger on the list.
const triggerNext = "For one listed as trigger_closed or trigger_held (a Trigger's firings do not reach you): a closed Work cannot be reopened, so run `mewla trigger delete -id <trigger_id>` and, if it should keep watching, `mewla trigger create` it again (same -check, -every and -instruction); for trigger_held resolve the earlier event of the Work with continue, or end the Worker's turn on it. Handle a firing with continue, never complete: " + "completing the Work ends the Trigger's delivery. For one listed as trigger_unsettled (you read a firing and left it): act on it if it still needs that, then say what came of it: mewla brain work update -id <id> -status waiting -wait-for \"the next firing\" -next-action \"<what came of it>\"."
