package main

import (
	"errors"
	"github.com/daoleno/mewla/daemon/brain"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

func TestSpawnPendingSuccessThenPaneGoneCanRespawnSameWork(t *testing.T) {
	store := newControlBrainStore(t)
	fw := newFakeControlWatcher()
	fw.turnStore = store
	fw.sendErr = &watcher.InputSubmissionError{Result: watcher.InputResult{Outcome: watcher.InputAmbiguous}, Cause: errors.New("provider admission pending")}
	app := &controlApp{watcher: fw, brainStore: store, execs: work.NewExecutorConfig(map[string]work.Executor{"codex": {Name: "codex", Command: "codex"}})}
	first := app.HandleControlRequest(control.Request{Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"}, Name: "first", Cwd: "/repo", Prompt: "brief"})
	if !first.OK || first.Confirmation == "" || first.BrainWork == nil {
		t.Fatalf("first spawn: %+v", first)
	}
	// Exactly the incident: success was returned while admission remained
	// prepared, then the provider pane disappeared before its first signal.
	delete(fw.workers, first.Worker.ID)
	fw.sendErr = nil
	// A Work there already is keeps its thing: naming one with it is refused, not dropped.
	if both := app.HandleControlRequest(control.Request{Type: "worker_spawn", Thing: brain.ThingRef{Name: "Another"}, Name: "next", Cwd: "/repo", WorkID: first.BrainWork.ID, Prompt: "x"}); both.OK || both.Error == nil || both.Error.Code != "thing_kept" || !strings.Contains(both.Error.Message, "mewla brain thing move -work "+first.BrainWork.ID) {
		t.Fatalf("-work with -new-thing = %+v", both)
	}
	next := app.HandleControlRequest(control.Request{Type: "worker_spawn", Name: "next", Cwd: "/repo", WorkID: first.BrainWork.ID, Prompt: "explicit replacement"})
	if !next.OK {
		t.Fatalf("successful-then-lost spawn stranded Work: %+v", next.Error)
	}
	st, _ := store.FSM().State(lifecycle.WorkID(first.BrainWork.ID))
	if st.Attempt == nil || st.Attempt.SessionID != next.Worker.ID {
		t.Fatal("replacement is not the sole owner")
	}
	for _, a := range st.Admissions {
		if a.SessionID == first.Worker.ID && a.Status != lifecycle.AdmissionRetired {
			t.Fatal("lost preparation retained authority")
		}
	}
}

func TestSpawnSuccessfulTransportThenPaneVanishes(t *testing.T) {
	fw := newFakeControlWatcher()
	fw.dropWorkerOnSend = true
	app := &controlApp{watcher: fw, brainStore: newControlBrainStore(t), execs: work.NewExecutorConfig(map[string]work.Executor{"codex": {Name: "codex", Command: "codex"}})}
	resp := app.HandleControlRequest(control.Request{Type: "worker_spawn", Thing: brain.ThingRef{Name: "A thing"}, Name: "vanishes", Cwd: "/repo", Prompt: "brief"})
	if resp.OK || resp.Error == nil {
		t.Fatal("spawn fabricated success for a vanished provider pane")
	}
}
