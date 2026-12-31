package watcher

import (
	"errors"
	"strings"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/gc"
)

// GCWhyLookup is where mewla gc why reads on this daemon: its state root and
// its live Sessions by resource unit. ok is false before the resource
// manager has a state root.
func (w *Watcher) GCWhyLookup() (gc.WhyLookup, bool) {
	manager := w.resourceManager()
	rooted, ok := manager.(interface{ stateRoot() string })
	if !ok || rooted.stateRoot() == "" {
		return gc.WhyLookup{}, false
	}
	session := func(match func(*classifier.Worker) bool) (gc.WhySession, bool) {
		for _, worker := range w.Workers() {
			if worker == nil || !match(worker) {
				continue
			}
			name := strings.TrimSuffix(worker.Name, " ("+worker.ID+")")
			if worker.Hidden {
				name = "Brain"
			}
			return gc.WhySession{ID: worker.ID, Name: name, State: string(worker.State), Brain: worker.Hidden}, true
		}
		return gc.WhySession{}, false
	}
	return gc.WhyLookup{
		Root: rooted.stateRoot(),
		Session: func(unit string) (gc.WhySession, bool) {
			return session(func(worker *classifier.Worker) bool { return manager.UnitForTarget(worker.ID) == unit })
		},
		Pane: func(pid int) (gc.WhySession, bool) {
			target, ok := w.screens.targetOfPane(pid)
			if !ok {
				return gc.WhySession{}, false
			}
			return session(func(worker *classifier.Worker) bool { return worker.ID == target })
		},
	}, true
}

// GCCollects reports whether this daemon's collector runs: it measures sizes
// and moves items to the trash. Windows' resource manager has no collector.
func (w *Watcher) GCCollects() bool {
	_, ok := w.resourceManager().(interface{ collect() })
	return ok
}

// CollectRounds lets this daemon's collector take finished worktrees and
// overgrown build folders. Those rules need to know every live Session of the
// state root, so only the daemon it belongs to may call this: a daemon
// started with only its own --state-dir still has the root's t/ and trash.
func (w *Watcher) CollectRounds() {
	if m, ok := w.resourceManager().(interface {
		setRoundSessions(func() ([]gc.SessionPlace, error))
	}); ok {
		m.setRoundSessions(w.sessionPlaces)
	}
}

// sessionPlaces lists the Sessions on this computer and where each works. An
// ended one stays listed for as long as it can be started again.
func (w *Watcher) sessionPlaces() ([]gc.SessionPlace, error) {
	w.mu.RLock()
	ready := w.snapshotReady
	w.mu.RUnlock()
	if !ready {
		return nil, errors.New("the Sessions are not listed yet")
	}
	var places []gc.SessionPlace
	for _, worker := range w.Workers() {
		if worker == nil || worker.Computer != "" {
			continue // on another computer
		}
		places = append(places, gc.SessionPlace{ID: worker.ID, Name: strings.TrimSuffix(worker.Name, " ("+worker.ID+")"), Cwd: worker.Cwd, Brain: worker.Hidden})
	}
	return places, nil
}
