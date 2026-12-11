package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/brain"
)

type fakeSpawnerStore struct {
	works  map[string]brain.Work
	events map[string][]brain.WorkEvent
	active map[string]string // session -> its Work
	host   string
}

func (f *fakeSpawnerStore) HostSessionID() (string, error) { return f.host, nil }

func (f *fakeSpawnerStore) Work(id string) (brain.Work, error) { return f.works[id], nil }
func (f *fakeSpawnerStore) ListWorkEvents(id string) ([]brain.WorkEvent, error) {
	return f.events[id], nil
}
func (f *fakeSpawnerStore) ActiveWorkOfSession(id string) (string, bool) {
	work, ok := f.active[id]
	return work, ok
}

type sent struct{ worker, work, text string }

// A sub-Worker's result reaches the Worker that started it, once, as a
// follow-up of that Worker's own Work; Brain's own spawns and non-results are
// left alone, and what was handed on is kept across a restart.
func TestASubWorkersResultReachesItsSpawner(t *testing.T) {
	store := &fakeSpawnerStore{
		works:  map[string]brain.Work{"w-sub": {ID: "w-sub", Title: "phone checks"}, "w-brain": {ID: "w-brain", Title: "by Brain"}},
		events: map[string][]brain.WorkEvent{},
		// Brain's Session can hold a Work's attempt too (12-11): it is still
		// never a spawner, or its sends to other Works are refused.
		active: map[string]string{"mh-parent": "w-parent", "mh-brainhost": "w-held"},
		host:   "mh-brainhost",
	}
	var got []sent
	send := func(worker, work, text string) error { got = append(got, sent{worker, work, text}); return nil }
	path := filepath.Join(t.TempDir(), "spawned-by.json")
	r := openSpawnerResults(path, store, send)
	r.note("w-sub", "mh-parent")
	r.note("w-brain", "mh-brainhost") // Brain's spawn

	store.events["w-sub"] = []brain.WorkEvent{
		{ID: "e1", Kind: "session.running", Summary: "working"},
		{ID: "e2", Kind: "turn_done", Summary: "469 passed"},
		{ID: "e3", Kind: "session.done", Summary: "469 passed, 0 failed"},
	}
	store.events["w-brain"] = []brain.WorkEvent{{ID: "b1", Kind: "session.done", Summary: "x"}}
	r.check("w-sub")
	r.check("w-brain")
	r.check("w-sub")
	if len(got) != 1 || got[0].worker != "mh-parent" || got[0].work != "w-parent" ||
		!strings.Contains(got[0].text, "469 passed, 0 failed") || !strings.Contains(got[0].text, "Brain has this result too") {
		t.Fatalf("handed on: %+v", got)
	}

	// After a restart the same result is not handed on again; a new one is.
	r = openSpawnerResults(path, store, send)
	store.events["w-sub"] = append(store.events["w-sub"], brain.WorkEvent{ID: "e4", Kind: "session.needs_input", Summary: "which branch?"})
	r.check("w-sub")
	if len(got) != 2 || !strings.Contains(got[1].text, "asks something") {
		t.Fatalf("after restart: %+v", got)
	}

	// A spawner whose own Work is over is not sent to; the result is marked.
	delete(store.active, "mh-parent")
	store.events["w-sub"] = append(store.events["w-sub"], brain.WorkEvent{ID: "e5", Kind: "session.failed", Summary: "x"})
	r.check("w-sub")
	if len(got) != 2 {
		t.Fatalf("sent to a spawner with no Work: %+v", got)
	}
}
