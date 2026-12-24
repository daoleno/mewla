package brain

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/lifecycle"
)

// A Work is on the board only while something owns it (no_owner.go). Brain's
// named wait (-wait-for) and the closure judge's keep have no producer, so each
// carries an end: -until, else WaitDefaultEnd from when it was set. Nothing
// happens to a Work at its end: it goes on Brain's no-owner list, once, and
// Brain closes it, does the step, or sets a new wait with a time. Trigger Works
// are watchers and never listed; a question waits on the person's reply, which
// the runtime delivers, and has no end.
const (
	// WaitDefaultEnd is the end of a wait set without -until and of every keep
	// verdict: the judge's own rejudge interval.
	WaitDefaultEnd = 24 * time.Hour
	// noOwnerTick is how often the runtime looks for Works with no owner.
	noOwnerTick = time.Minute
)

// withWaitEnd gives a named wait its end: until when given (it must be in the
// future), else the default end from now. Any other kind has a producer that
// ends it and takes no end.
func withWaitEnd(wake *WorkWake, until *time.Time, now time.Time) (*WorkWake, error) {
	if wake == nil {
		return nil, nil
	}
	out := cloneWorkWake(wake)
	if out.Kind != WorkWakeNamed {
		if until != nil {
			return nil, fmt.Errorf("%w: only a named wait (-wait-for) has an end; a %s wait ends when its producer answers", ErrWorkConflict, out.Kind)
		}
		out.Until = nil
		return out, nil
	}
	if until != nil {
		if !until.After(now) {
			return nil, fmt.Errorf("%w: -until %s is not in the future", ErrWorkConflict, until.Format(time.RFC3339))
		}
		at := until.UTC()
		out.Until = &at
		return out, nil
	}
	at := now.Add(WaitDefaultEnd).UTC()
	out.Until = &at
	return out, nil
}

// nextKept is a keep verdict at revision: judged again at the same revision it
// keeps its first time and its end; a new revision starts a new wait.
func nextKept(prior *WorkKept, reason string, revision uint64, at time.Time) *WorkKept {
	since, until := at, at.Add(WaitDefaultEnd)
	if prior != nil && prior.Revision == revision {
		if prior.Since != nil {
			since = *prior.Since
		} else {
			since = prior.At
		}
		if prior.Until != nil {
			until = *prior.Until
		}
	}
	return &WorkKept{Reason: reason, Revision: revision, At: at, Since: &since, Until: &until}
}

func waitAge(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 48*time.Hour {
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// RunWaitEnds gives waits that predate their ends the default end once, then
// looks each minute for Works with no owner (no_owner.go) until ctx ends.
func (s *Service) RunWaitEnds(ctx context.Context) {
	if err := s.backfillWaitEnds(); err != nil {
		logger.Warn("wait ends backfill failed", applog.Err(err))
	}
	go s.runGrantAnswers(ctx)
	ticker := time.NewTicker(noOwnerTick)
	defer ticker.Stop()
	for {
		if err := s.raiseNoOwner(); err != nil {
			passChanges.Err(logger, slog.LevelWarn, "no owner", "no-owner list pass failed", err)
		} else if passChanges.Cleared("no owner") {
			logger.Info("no-owner list pass recovered")
		}
		if err := s.askToSort(); err != nil {
			passChanges.Err(logger, slog.LevelWarn, "unsorted", "sorting Works into things failed", err)
		} else if passChanges.Cleared("unsorted") {
			logger.Info("sorting Works into things recovered")
		}
		s.raiseNoteCompactionsDue()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// backfillWaitEnds gives every open wait without an end (set before ends
// existed) the default end from now. It writes the end, so a later start finds
// it set and changes nothing: the upgrade raises no event of its own.
func (s *Service) backfillWaitEnds() error {
	items, err := s.store.ListWork()
	if err != nil {
		return err
	}
	now := s.nowUTC()
	until := now.Add(WaitDefaultEnd)
	for _, item := range items {
		if item.Status == WorkDone || item.Status == WorkCancelled || (s.standing != nil && s.standing(item.ID)) {
			continue
		}
		st, err := s.store.fsmState(item.ID)
		if err != nil || st == nil || st.Status.Terminal() {
			continue
		}
		if wake := st.Wake; wake != nil && wake.Kind == lifecycle.WakeNamed && wake.Until == nil && st.Attempt == nil {
			if _, err := s.store.fsm.SetWaitUntil(st.ID, wake.Kind, wake.Ref, &until); err != nil {
				return fmt.Errorf("Work %s: %w", item.ID, err)
			}
			if err := s.store.SyncWorkProjection(item.ID); err != nil {
				return err
			}
		}
		if kept := item.Kept; kept != nil && kept.Until == nil && kept.Revision == st.Revision {
			if err := s.store.setKeptEnd(item.ID, kept.Revision, until); err != nil {
				return err
			}
		}
	}
	return nil
}

// setKeptEnd gives a keep verdict that predates ends its end, keeping its time.
func (s *Store) setKeptEnd(workID string, revision uint64, until time.Time) error {
	return s.updateWorkProgressLocked(workID, func(item *Work) (*WorkEvent, bool) {
		kept := item.Kept
		if kept == nil || kept.Revision != revision || kept.Until != nil {
			return nil, false
		}
		next := *cloneWorkKept(kept)
		since := next.At
		next.Since, next.Until = &since, &until
		item.Kept = &next
		return nil, true
	})
}
