package brain

import (
	"errors"
	"fmt"
	"strings"
)

// ErrStandingWork says a terminal transition was refused because a Trigger's
// firings land on the Work: closing it would drop every later firing without
// anyone being told (12-08: Brain resolved a firing "complete" and two
// Triggers fired into closed Works for up to two days).
var ErrStandingWork = errors.New("Work belongs to a Trigger")

// SetStandingWork names the Works that stand open by design: a Trigger's
// Work receives its firings for as long as the Trigger exists, so the
// closure judge never settles it, and nobody (Brain, the person, the runtime)
// can close it while the Trigger exists.
func (s *Store) SetStandingWork(standing func(workID string) bool) {
	if s != nil {
		s.standingWork.Store(standing)
	}
}

func (s *Store) isStandingWork(workID string) bool {
	standing, _ := s.standingWork.Load().(func(string) bool)
	return standing != nil && standing(workID)
}

// refuseStandingClose is the one guard of every terminal transition: a close,
// a done|cancelled update, a complete|cancel disposition. A Trigger deleted
// first closes its own Work (it no longer stands).
func (s *Store) refuseStandingClose(workID, how string) error {
	if !s.isStandingWork(workID) {
		return nil
	}
	return fmt.Errorf("%w: %s refused, Work %s receives a Trigger's firings and closing it would drop them silently. "+
		"Handle a firing with the disposition continue (or wait); to stop watching run `mewla trigger delete -id <trigger>` "+
		"(`mewla trigger list` shows which), which closes the Work with it", ErrStandingWork, how, workID)
}

// RefuseStandingWorker is the guard of every Worker attach (spawn -work,
// worker send -work-id, a retried continuation): a Worker's turn owns its
// Work, and a Work a Worker owns cannot take a firing, so the Trigger would
// hold every one back until the turn ended (12-08: a Worker on the release
// watch's Work ended "uncertain" and the watch went quiet around it).
func (s *Store) RefuseStandingWorker(workID string) error {
	if s == nil || !s.isStandingWork(strings.TrimSpace(workID)) {
		return nil
	}
	return fmt.Errorf("%w: a Worker cannot be attached to Work %s, which receives a Trigger's firings; "+
		"give the Worker its own Work (spawn without -work, or -work of another Work)", ErrStandingWork, workID)
}
