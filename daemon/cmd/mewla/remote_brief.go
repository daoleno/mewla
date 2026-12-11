package main

import (
	"context"
	"fmt"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/brain"
)

// A Worker on another computer gets its brief in a second step after it
// starts, over the same channel. On 12-11 that channel dropped every half
// minute at peak hours; six Workers on two Macs came up, their brief's submit
// ended "delivery unknown", and the spawn still said ok: they sat at an empty
// prompt, their Works owned by nobody. A brief now arrives or the spawn fails
// loudly.

// briefSettle is what settling a brief needs, so a test can drive it.
type briefSettle struct {
	// reach says how far a submission got, from this computer's ledger: the
	// other computer types only after it prepared and marked it here.
	// worker names the Worker in the log.
	worker string
	reach  func(turnID string) brain.SubmissionReach
	// idle: the Worker waits at an empty prompt. An error is a look that
	// could not be made: on a link that carries one call in ten (mini-2,
	// 12-11) that is most looks, and it is unknown, not busy.
	idle func() (bool, error)
	// resubmit sends the brief again under a new turn.
	resubmit func() (string, error)
	// steady is how long idle-and-untyped must hold before the brief is sent
	// again: a submit still alive over there would have prepared by then.
	steady time.Duration
	poll   time.Duration
	tries  int
}

// errBriefUnknown is a brief that could neither be confirmed nor safely sent
// again before the spawn's time ran out.
type errBriefUnknown struct{ turnID, why string }

func (e *errBriefUnknown) Error() string {
	return fmt.Sprintf("the Worker started but its brief did not arrive: %s (turn %s)", e.why, e.turnID)
}

// settle resolves an initial submission that ended with delivery unknown.
// nil: the brief was typed (by the first submit or a new one). Each new
// submit retires the last one's unmarked preparation and the Work takes one
// Attempt at a time, so a late first submit cannot type it twice.
func (b briefSettle) settle(ctx context.Context, turnID string, cause error) error {
	if b.poll <= 0 {
		b.poll = 2 * time.Second
	}
	tries := 0
	var steadySince time.Time
	workLogger.Info("a remote Worker's brief ended delivery-unknown; settling it", applog.Session(b.worker), "turn", turnID, applog.Err(cause))
	for {
		switch b.reach(turnID) {
		case brain.SubmissionSent:
			workLogger.Info("a remote Worker's brief arrived", applog.Session(b.worker), "turn", turnID, "resent", tries)
			return nil
		}
		idle, lookErr := b.idle()
		if lookErr == nil && idle {
			if steadySince.IsZero() {
				steadySince = time.Now()
			} else if time.Since(steadySince) >= b.steady && b.reach(turnID) != brain.SubmissionSent {
				if tries >= b.tries {
					return &errBriefUnknown{turnID: turnID, why: fmt.Sprintf("sent %d times, never typed: %v", tries+1, cause)}
				}
				tries++
				workLogger.Info("a remote Worker sits idle without its brief; sending it again", applog.Session(b.worker), "turn", turnID, "try", tries)
				next, err := b.resubmit()
				if err == nil {
					workLogger.Info("a remote Worker's brief arrived", applog.Session(b.worker), "turn", next, "resent", tries)
					return nil
				}
				// Not typed, or unknown again (the link dropped once more):
				// the next round reads where this one got.
				turnID, cause, steadySince = next, err, time.Time{}
				continue
			}
		} else if lookErr == nil {
			// Busy, or typing: the window starts again.
			steadySince = time.Time{}
		}
		select {
		case <-ctx.Done():
			workLogger.Warn("a remote Worker's brief could not be confirmed in time", applog.Session(b.worker), "turn", turnID, "resent", tries)
			return &errBriefUnknown{turnID: turnID, why: fmt.Sprintf("its computer could not confirm it in time: %v", cause)}
		case <-time.After(b.poll):
		}
	}
}
