package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/control"
)

// A Worker that starts a Worker of its own (a sub-Worker) is the one waiting
// for its result, so the result is handed to it as well: the sub-Worker's
// done, failed or question is sent into the spawning Worker's Session, as a
// follow-up of the spawner's own Work. Brain still gets the result as it
// always does and still accepts it; the spawner gets a copy, without Brain
// having to pass it on (owner and Brain, 2026-12-11).

// spawnerResultKinds are the Work events handed to the spawner.
var spawnerResultKinds = map[string]string{
	"session.done":        "finished",
	"session.failed":      "failed",
	"session.needs_input": "asks something",
}

// spawnerResultsRescan is how often every spawned Work is looked at again,
// in case a change was missed (the Work change feed drops when full).
var spawnerResultsRescan = 30 * time.Second

const spawnerResultKeep = 7 * 24 * time.Hour

type spawnedWork struct {
	Spawner   string    `json:"spawner"`
	At        time.Time `json:"at"`
	Forwarded []string  `json:"forwarded,omitempty"`
}

type spawnerStore interface {
	Work(workID string) (brain.Work, error)
	ListWorkEvents(workID string) ([]brain.WorkEvent, error)
	ActiveWorkOfSession(sessionID string) (string, bool)
}

type spawnerResults struct {
	mu    sync.Mutex
	path  string
	works map[string]*spawnedWork
	store spawnerStore
	// send hands text to a Worker as a follow-up of its Work.
	send func(workerID, workID, text string) error
	now  func() time.Time
}

// openSpawnerResults keeps who started which Work in path (Brain's state
// directory, next to brain.db).
func openSpawnerResults(path string, store spawnerStore, send func(workerID, workID, text string) error) *spawnerResults {
	r := &spawnerResults{
		path:  path,
		works: map[string]*spawnedWork{},
		store: store,
		send:  send,
		now:   time.Now,
	}
	if raw, err := os.ReadFile(r.path); err == nil {
		_ = json.Unmarshal(raw, &r.works)
	}
	return r
}

// note records that spawner started the Worker of workID. Brain's own
// spawns are not noted: the Brain host has no Work of its own as a Worker.
func (r *spawnerResults) note(workID, spawner string) {
	workID, spawner = strings.TrimSpace(workID), strings.TrimSpace(spawner)
	if r == nil || workID == "" || spawner == "" {
		return
	}
	if _, worker := r.store.ActiveWorkOfSession(spawner); !worker {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, known := r.works[workID]; known {
		return
	}
	r.works[workID] = &spawnedWork{Spawner: spawner, At: r.now().UTC()}
	r.saveLocked()
}

// check hands the spawner of workID the results it has not had yet.
func (r *spawnerResults) check(workID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	entry, ok := r.works[workID]
	var spawner string
	forwarded := map[string]bool{}
	if ok {
		spawner = entry.Spawner
		for _, id := range entry.Forwarded {
			forwarded[id] = true
		}
	}
	r.mu.Unlock()
	if !ok {
		return
	}
	events, err := r.store.ListWorkEvents(workID)
	if err != nil {
		return
	}
	work, err := r.store.Work(workID)
	if err != nil {
		return
	}
	for _, event := range events {
		what, result := spawnerResultKinds[strings.TrimSpace(event.Kind)]
		if !result || forwarded[event.ID] {
			continue
		}
		// A spawner whose own Work is over has nobody to hand it to; Brain
		// has it. It is marked handed so it is not tried again.
		if spawnerWork, live := r.store.ActiveWorkOfSession(spawner); live {
			if err := r.send(spawner, spawnerWork, spawnerResultText(work, event, what)); err != nil {
				workLogger.Warn("could not hand a sub-Worker's result to the Worker that started it", applog.Work(workID), "spawner", spawner, applog.Err(err))
				return
			}
		}
		r.mu.Lock()
		if entry := r.works[workID]; entry != nil {
			entry.Forwarded = append(entry.Forwarded, event.ID)
			r.saveLocked()
		}
		r.mu.Unlock()
	}
}

func spawnerResultText(work brain.Work, event brain.WorkEvent, what string) string {
	report := strings.TrimSpace(event.Result)
	if report == "" {
		report = strings.TrimSpace(event.Summary)
	}
	if runes := []rune(report); len(runes) > 2000 {
		report = string(runes[:2000]) + " …"
	}
	return fmt.Sprintf("Your sub-Worker %q %s (Work %s):\n%s\n\nBrain has this result too and accepts it; use it for your own task.", work.Title, what, work.ID, report)
}

// run checks a spawned Work when it changes, and all of them every
// spawnerResultsRescan; entries older than a week are dropped.
func (r *spawnerResults) run(changes <-chan brain.WorkChange, stop <-chan struct{}) {
	ticker := time.NewTicker(spawnerResultsRescan)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case change, ok := <-changes:
			if !ok {
				changes = nil
				continue
			}
			r.check(change.WorkID)
		case <-ticker.C:
			for _, id := range r.ids() {
				r.check(id)
			}
		}
	}
}

func (r *spawnerResults) ids() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	cutoff := r.now().Add(-spawnerResultKeep)
	var ids []string
	dropped := false
	for id, entry := range r.works {
		if entry.At.Before(cutoff) {
			delete(r.works, id)
			dropped = true
			continue
		}
		ids = append(ids, id)
	}
	if dropped {
		r.saveLocked()
	}
	return ids
}

func (r *spawnerResults) saveLocked() {
	raw, err := json.Marshal(r.works)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		return
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, r.path)
}

// spawnerOf is the Worker that asked for a spawn, when one did.
func spawnerOf(req control.Request) string {
	if id := strings.TrimSpace(req.WorkerID); id != "" {
		return id
	}
	if caller := strings.TrimSpace(req.Caller); strings.HasPrefix(caller, control.SessionCallerPrefix) {
		return strings.TrimPrefix(caller, control.SessionCallerPrefix)
	}
	return strings.TrimSpace(req.CallerSession)
}
