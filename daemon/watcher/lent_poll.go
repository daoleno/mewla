package watcher

import (
	"context"
	"slices"
)

// The Sessions this computer runs for another one have their Work ledger
// there: reading and telling it crosses the network, and an owner that is
// connected but slow answers each call only at its deadline. So the poll,
// which reads this computer's own Sessions, never waits for them: each
// owner's Sessions are read in a pass of their own beside it, one at a time
// per owner. While a pass runs, polls leave its Sessions as they are.

// lentPass is the pass over one owner's Sessions.
type lentPass struct {
	busy bool
	// first closes when the owner's Sessions were first read in full.
	first chan struct{}
	done  bool
}

// lentOwnerLocked names the computer sessionID runs for, "" for this
// computer's own. Callers hold mu.
func (w *Watcher) lentOwnerLocked(sessionID string) string {
	if w.lentTo == nil {
		return ""
	}
	owner, _ := w.lentTo(sessionID)
	return owner
}

// lentBusyLocked reports a pass over sessionID's owner that still runs.
// Callers hold mu.
func (w *Watcher) lentBusyLocked(sessionID string) bool {
	if len(w.lentPasses) == 0 {
		return false
	}
	pass := w.lentPasses[w.lentOwnerLocked(sessionID)]
	return pass != nil && pass.busy
}

// lentPoll is what one poll observed of one owner's Sessions.
type lentPoll struct {
	prepared []preparedPollWorker
	missing  []missingPollWorker
}

// splitLentPoll takes other computers' Sessions out of a poll's observations
// and marks each owner's pass as running.
func (w *Watcher) splitLentPoll(prepared []preparedPollWorker, missing []missingPollWorker) ([]preparedPollWorker, []missingPollWorker, map[string]lentPoll) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.lentTo == nil {
		return prepared, missing, nil
	}
	lent := map[string]lentPoll{}
	prepared = slices.DeleteFunc(prepared, func(item preparedPollWorker) bool {
		owner := w.lentOwnerLocked(item.id)
		if owner != "" {
			group := lent[owner]
			group.prepared = append(group.prepared, item)
			lent[owner] = group
		}
		return owner != ""
	})
	missing = slices.DeleteFunc(missing, func(item missingPollWorker) bool {
		owner := w.lentOwnerLocked(item.id)
		if owner != "" {
			group := lent[owner]
			group.missing = append(group.missing, item)
			lent[owner] = group
		}
		return owner != ""
	})
	for owner := range lent {
		if w.lentPasses == nil {
			w.lentPasses = map[string]*lentPass{}
		}
		if w.lentPasses[owner] == nil {
			w.lentPasses[owner] = &lentPass{first: make(chan struct{})}
		}
		w.lentPasses[owner].busy = true
	}
	return prepared, missing, lent
}

// pollLent reads one owner's Sessions and publishes what it found.
func (w *Watcher) pollLent(owner string, poll lentPoll, processes map[int]processInfo, supervise bool) {
	defer func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		pass := w.lentPasses[owner]
		pass.busy = false
		if !pass.done {
			pass.done = true
			close(pass.first)
		}
	}()
	w.mu.RLock()
	probe, providerProbe := w.activityProbe, w.providerActivityProbe
	w.mu.RUnlock()
	results := w.collectPollEvidence(poll.prepared, processes, probe, providerProbe)
	missing := w.collectMissingPollEvidence(poll.missing, providerProbe)
	w.projectPoll(results, missing)
	w.keepRows()
	if supervise {
		// Not under eventMu, which every Session's events wait for: this asks
		// the owner too.
		w.superviseDelegatedTurns(results)
	}
}

// projectPoll publishes one ordered projection of what a poll or a pass read.
func (w *Watcher) projectPoll(results []probedPollWorker, missing []missingPollWorker) {
	w.eventMu.Lock()
	defer w.eventMu.Unlock()
	w.mu.Lock()
	events := w.projectPollResultsLocked(results)
	events = append(events, w.projectMissingWorkersLocked(missing)...)
	w.compactWorkerOrderLocked()
	w.mu.Unlock()
	w.publish(events...)
}

// WaitForLentSnapshot waits for the first complete look at the Sessions this
// computer runs for owner, so that owner is told how they are and not the
// blank projection of a fresh start.
func (w *Watcher) WaitForLentSnapshot(ctx context.Context, owner string) error {
	if err := w.WaitForSnapshot(ctx); err != nil {
		return err
	}
	w.mu.RLock()
	pass := w.lentPasses[owner]
	w.mu.RUnlock()
	if pass == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-pass.first:
		return nil
	}
}
