//go:build linux || darwin

package watcher

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/gc"
	"github.com/daoleno/mewla/daemon/workerproc"
)

// A Session can end without KillSession: its session host stops or crashes
// (a reboot, an OOM kill, a host that was replaced), and every Session in it
// goes with it. Its lease and scratch then stayed forever, because only
// KillSession released them. releaseGone releases them, but only on positive
// evidence that the Session is gone, never on a short or unreadable inventory.
//
// The evidence for a unit, all of it required:
//   - the unit is on no Session (alive or exited) in two successful
//     inventories at least goneConfirm apart, both from the same connected
//     session host (same pid and start time); a host that changes restarts the
//     count;
//   - the lease is older than goneConfirm and is not a reservation of this
//     process (a Prepare not yet Bound);
//   - none of the processes the lease owns is a direct child of that host,
//     which is what a live pane is (read fresh, just before the release).
const (
	goneScanEvery      = 30 * time.Second
	goneConfirm        = 2 * time.Minute
	trashFinalizeEvery = time.Hour
	roundRetry         = time.Minute
)

type goneEvidence struct {
	host        sessionHostIdentity
	firstAbsent time.Time
	seen        int
}

type goneLeases struct {
	lastScan     time.Time
	lastFinalize time.Time
	absent       map[string]goneEvidence
	releasing    bool
	// passes counts the goroutines releaseGone started that have not ended.
	// releasing is set only while a release is due, so a pass that only runs
	// the collector is not told by it; tests join on this.
	passes sync.WaitGroup
	// round is held while a round runs (collectRound): one can outlast the
	// hour to the next pass.
	round sync.Mutex
	// unread is the last list of t/ items the sweep kept because their file
	// system records no reads; it is logged when it changes.
	unread string
}

// goneCandidates records one inventory's evidence and returns the units whose
// Sessions are proven gone. The caller holds no lock.
func (m *portableDelegatedResourceManager) goneCandidates(windows []sessionPane, host sessionHostIdentity, now time.Time) []workerproc.Lease {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !host.known() || m.gone.releasing {
		return nil
	}
	if !m.gone.lastScan.IsZero() && now.Sub(m.gone.lastScan) < goneScanEvery {
		return nil
	}
	m.gone.lastScan = now
	if m.gone.absent == nil {
		m.gone.absent = map[string]goneEvidence{}
	}
	carried := make(map[string]bool, len(windows))
	for _, window := range windows {
		if window.resourceUnit != "" {
			carried[window.resourceUnit] = true
		}
	}
	leases, err := workerproc.ListLeases(m.leaseDir)
	if err != nil {
		changes.Err(logger, slog.LevelWarn, "read leases", "cannot read the Session leases", err)
		return nil
	}
	if changes.Cleared("read leases") {
		logger.Info("reading the Session leases works again")
	}
	listed := make(map[string]bool, len(leases))
	var due []workerproc.Lease
	for _, lease := range leases {
		unit := lease.ResourceID
		listed[unit] = true
		if !validDelegatedResourceUnit(m.owner, unit) || carried[unit] {
			delete(m.gone.absent, unit)
			continue
		}
		if until, ok := m.reserved[unit]; ok && now.Before(until) {
			continue
		}
		if !lease.StartedAt.IsZero() && now.Sub(lease.StartedAt) < goneConfirm {
			continue
		}
		evidence, ok := m.gone.absent[unit]
		if !ok || evidence.host != host {
			m.gone.absent[unit] = goneEvidence{host: host, firstAbsent: now, seen: 1}
			continue
		}
		evidence.seen++
		m.gone.absent[unit] = evidence
		if evidence.seen >= 2 && now.Sub(evidence.firstAbsent) >= goneConfirm {
			due = append(due, lease)
		}
	}
	for unit := range m.gone.absent {
		if !listed[unit] {
			delete(m.gone.absent, unit)
		}
	}
	sort.Slice(due, func(a, b int) bool { return due[a].ResourceID < due[b].ResourceID })
	if len(due) > 0 {
		m.gone.releasing = true
	}
	return due
}

// releaseGone releases the leases whose Sessions are proven gone, and deletes
// trash past its grace. It runs in its own goroutine so a poll never waits on
// a process stop; one runs at a time.
func (m *portableDelegatedResourceManager) releaseGone(windows []sessionPane, host sessionHostIdentity) {
	now := m.clock()
	due := m.goneCandidates(windows, host, now)
	finalize := m.finalizeDue(now)
	if len(due) == 0 && !finalize {
		return
	}
	m.gone.passes.Add(1)
	go func() {
		defer m.gone.passes.Done()
		if len(due) > 0 {
			defer func() {
				m.mu.Lock()
				m.gone.releasing = false
				m.mu.Unlock()
			}()
			m.releaseDue(due, host)
		}
		if finalize {
			m.collect()
		}
	}()
}

func (m *portableDelegatedResourceManager) finalizeDue(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.gone.lastFinalize.IsZero() && now.Sub(m.gone.lastFinalize) < trashFinalizeEvery {
		return false
	}
	m.gone.lastFinalize = now
	return true
}

func (m *portableDelegatedResourceManager) releaseDue(due []workerproc.Lease, host sessionHostIdentity) {
	records, err := workerproc.Processes(true)
	if err != nil {
		changes.Err(logger, slog.LevelWarn, "read processes", "cannot read the process table before releasing gone Sessions", err)
		return
	}
	if changes.Cleared("read processes") {
		logger.Info("reading the process table works again")
	}
	for _, lease := range due {
		unit := lease.ResourceID
		if pane, ok := livePaneOf(records, lease, host); ok {
			logger.Info("kept lease, its process is a live pane of the session host", "unit", unit, "pid", pane)
			m.forgetGone(unit)
			continue
		}
		m.mu.Lock()
		evidence := m.gone.absent[unit]
		m.mu.Unlock()
		if err := m.releaseUnit(unit, releaseReasonGone); err != nil {
			var inUse *scratchInUseError
			if errors.As(err, &inUse) {
				m.noteScratchKept(unit, inUse)
			} else {
				changes.Err(logger, slog.LevelWarn, "release "+unit, "cannot release the lease of a gone Session", err, "unit", unit)
			}
			continue
		}
		m.forgetGone(unit)
		changes.Cleared("release " + unit)
		logger.Info("released lease, its Session is on no session host inventory", "unit", unit, "absent_since", evidence.firstAbsent.UTC().Format(time.RFC3339), "host_pid", host.PID)
	}
}

func (m *portableDelegatedResourceManager) forgetGone(unit string) {
	m.mu.Lock()
	delete(m.gone.absent, unit)
	m.mu.Unlock()
}

// livePaneOf returns a process the lease owns that is a direct child of the
// session host: a pane. Its Session is not gone, whatever the inventory said.
func livePaneOf(records map[int]workerproc.Process, lease workerproc.Lease, host sessionHostIdentity) (int, bool) {
	if !host.known() {
		return 0, false
	}
	for pid, p := range workerproc.Owned(records, lease) {
		if p.PPID == host.PID {
			return pid, true
		}
	}
	return 0, false
}

// collect is the hourly pass of the collector: keeps past their date end,
// trash past its grace is deleted, and, where processes' use of paths can be
// read (Linux), unmarked t/ items are swept and the cache is brought under
// its budget.
func (m *portableDelegatedResourceManager) collect() {
	root, now := m.stateRoot(), m.clock()
	ended, err := gc.ExpireKeeps(root, now)
	if err != nil {
		logger.Warn("cannot expire kept files", applog.Err(err))
	}
	for _, k := range ended {
		logger.Info("kept file ended", "keep", k.ID, "path", k.Path, "until", k.Until.Format(time.RFC3339))
	}
	deleted, needRoot, err := gc.Finalize(root, now)
	if err != nil {
		changes.Err(logger, slog.LevelWarn, "empty trash", "cannot empty the trash", err)
	} else {
		changes.Cleared("empty trash")
	}
	for _, item := range needRoot {
		logger.Warn("deleted a trashed item but for what belongs to another user; the command deletes the rest",
			"item", item.ID, "path", item.Original, "left", strings.Join(item.NeedsRoot, ", "), "command", item.RootCommand())
	}
	for _, item := range deleted {
		logger.Info("deleted trashed item", "item", item.ID, "path", item.Original, "trashed", item.TrashedAt.Format(time.RFC3339))
	}
	if measured, err := gc.RecordSizes(root, now); err != nil {
		logger.Warn("cannot measure sizes", applog.Err(err))
	} else if measured {
		logger.Info("measured today's sizes for the collector's ledger")
	}
	m.collectRound(root, now)
	usage, ok := gc.ReadUsage()
	if !ok {
		return
	}
	swept, unproven, err := gc.SweepUnmarked(root, usage, now)
	if err != nil {
		logger.Warn("cannot sweep unmarked items", applog.Err(err))
	} else {
		// Where reads leave no trace the sweep takes nothing it cannot prove
		// unread; what it found goes to review, and Brain is asked about it
		// (daemon/brain/t_review.go).
		gc.SyncReviews(root, unproven, now)
	}
	unread := make([]string, 0, len(unproven))
	for _, u := range unproven {
		unread = append(unread, u.Path)
	}
	for _, item := range swept {
		logger.Info("moved item to the trash", "path", item.Original, "item", item.ID, "reason", item.Reason)
	}
	held := strings.Join(unread, ", ")
	m.mu.Lock()
	changed := held != m.gone.unread
	m.gone.unread = held
	m.mu.Unlock()
	if changed && held != "" {
		logger.Info("unmarked items are put to review because reads leave no trace on this mount", "count", len(unread), "paths", held)
	}
	evicted, err := gc.EvictCache(root, gc.CacheBudget, usage)
	if err != nil {
		logger.Warn("cannot bring the cache under its budget", applog.Err(err))
	}
	for _, e := range evicted {
		logger.Info("deleted cache entry over the budget", "path", e.Path, "mb", e.Bytes>>20, "changed", e.Changed.Format(time.RFC3339))
	}
}

// collectRound runs the collector's round when one is due: finished worktrees
// go to the trash and build folders over their limit are cleared (gc.Collect).
// It needs the live Sessions, so only the daemon the state root belongs to
// runs it (Watcher.CollectRounds).
func (m *portableDelegatedResourceManager) collectRound(root string, now time.Time) {
	m.mu.Lock()
	sessions := m.roundSessions
	m.mu.Unlock()
	if sessions == nil || !gc.RoundDue(root, now) || !m.gone.round.TryLock() {
		return
	}
	defer m.gone.round.Unlock()
	if _, err := sessions(); err != nil {
		// The first pass after a start runs before the Sessions are listed:
		// the next one comes soon, not in an hour.
		m.mu.Lock()
		m.gone.lastFinalize = now.Add(roundRetry - trashFinalizeEvery)
		m.mu.Unlock()
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		logger.Warn("cannot look at the worktrees and build folders", applog.Err(err))
		return
	}
	round, err := gc.Collect(context.Background(), gc.Look{Root: root, Home: home, Sessions: sessions, Now: m.clock})
	if err != nil {
		logger.Warn("cannot collect every worktree and build folder", applog.Err(err))
	}
	for _, v := range round.Worktrees {
		if v.Takes {
			logger.Info("moved worktree to the trash", "path", v.Path, "mb", v.Bytes>>20, "reason", v.Why)
		}
	}
	for _, v := range round.Builds {
		if v.Takes {
			logger.Info("cleared build folder", "path", v.Path, "mb", v.Bytes>>20, "reason", v.Why)
		}
	}
	logger.Info("looked at the worktrees and build folders", "worktrees", len(round.Worktrees), "builds", len(round.Builds), "took", m.clock().Sub(now).Round(time.Second).String())
}

func (m *portableDelegatedResourceManager) setRoundSessions(sessions func() ([]gc.SessionPlace, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.roundSessions = sessions
}
