package brain

import (
	"errors"
	"fmt"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
)

// A look at Brain's state several times a second must not copy its whole
// history: on a Brain of 6,800 Works each copy was 43 MB, and reads made more
// of them than writes did.
func TestReadersDoNotCopyTheHistory(t *testing.T) {
	store, service, item := endedHandlingFixture(t, &fakeJudge{})
	service.waitBackground()
	sessionID := ""
	for _, turn := range store.presentation.BrainTurns {
		if turn.WorkID == item.ID && !isHostHandlingTurn(turn) {
			sessionID = turn.SessionID
		}
	}
	if sessionID == "" {
		t.Fatal("the fixture's Work has no Session")
	}

	// A second Work a Worker is on now.
	running, err := store.CreateWork(Work{Title: "Running", Objective: "A Worker is on it"})
	if err != nil {
		t.Fatal(err)
	}
	fake := service.watcher.(*fakeWatcher)
	fake.sessions["worker-2"] = &classifier.Worker{ID: "worker-2", Delegated: true, State: classifier.StateRunning}
	if _, err := fake.SubmitDelegatedWorkInput("worker-2", "go", running.ID, "turn:running", "", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	service.waitBackground()

	// A long history of ended Work, in memory only.
	const works, events, turns = 4000, 20000, 5000
	store.mu.Lock()
	image := shallowClonePresentation(store.presentation)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range works {
		image.BrainWork = append(image.BrainWork, Work{ID: fmt.Sprintf("old-%d", i), Status: WorkDone, Revision: 1, CreatedAt: at, UpdatedAt: at})
	}
	for i := range events {
		image.BrainWorkEvents = append(image.BrainWorkEvents, WorkEvent{ID: fmt.Sprintf("old-event-%d", i), WorkID: fmt.Sprintf("old-%d", i%works), Kind: "note", CreatedAt: at})
	}
	for i := range turns {
		image.BrainTurns = append(image.BrainTurns, TurnRecord{SessionID: fmt.Sprintf("old-session-%d", i%100), TurnID: fmt.Sprintf("old-turn-%d", i), WorkID: fmt.Sprintf("old-%d", i%works), Status: watcher.TurnDone, AcceptedAt: at})
	}
	store.presentation = image
	store.aliasSnapshotSet = false
	store.mu.Unlock()
	copied := works*unsafe.Sizeof(Work{}) + events*unsafe.Sizeof(WorkEvent{}) + turns*unsafe.Sizeof(TurnRecord{})
	limit := uint64(copied) / 8

	result := WorkEvent{ID: "card", WorkID: item.ID, Kind: "session.done", Summary: "Done.", CreatedAt: at}
	for _, reader := range []struct {
		name string
		read func() error
	}{
		{"WorkByAttemptSession", func() error { _, _, err := store.WorkByAttemptSession(sessionID); return err }},
		{"SweepLifecycle", store.SweepLifecycle},
		{"workThreadSourcesOf", func() error { _, err := store.workThreadSourcesOf(item.ID); return err }},
		{"TurnRecoveries", func() error {
			_, _, live, err := store.TurnRecoveries("worker-2", "turn:running")
			if err == nil && !live {
				err = errors.New("the running turn was not found")
			}
			return err
		}},
		{"LiveReviewHandlings", func() error { _, _, err := store.LiveReviewHandlings(8); return err }},
		{"LiveReviewHandling", func() error { _, _, err := store.LiveReviewHandling(item.ID); return err }},
		{"agentRelaunches", func() error { _, _, err := store.agentRelaunches(item.ID, sessionID); return err }},
		{"ResourceWorkContext", func() error { _, _, _, err := service.ResourceWorkContext(nil); return err }},
		{"settleCandidates", func() error { _, err := service.settleCandidates(); return err }},
		{"syncWorkCardLocked", func() error {
			store.mu.Lock()
			defer store.mu.Unlock()
			_, _, err := store.syncWorkCardLocked(item.ID, &result)
			return err
		}},
	} {
		least := ^uint64(0)
		for range 3 { // the least of three: something else may allocate meanwhile
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			if err := reader.read(); err != nil {
				t.Fatalf("%s: %v", reader.name, err)
			}
			runtime.ReadMemStats(&after)
			least = min(least, after.TotalAlloc-before.TotalAlloc)
		}
		t.Logf("%-22s %7d KB of %d KB", reader.name, least>>10, copied>>10)
		if least > limit {
			t.Errorf("%s allocated %d KB to read one thing; the whole history is %d KB", reader.name, least>>10, copied>>10)
		}
	}
}

func TestListOpenWorkIsListWorkWithoutTheEnded(t *testing.T) {
	store, _, item := endedHandlingFixture(t, &fakeJudge{})
	if _, err := store.CreateWork(Work{Title: "Other", Objective: "Stays open", Status: WorkOpen, CompletionPolicy: CompletionBounded}); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		all, err := store.ListWork()
		if err != nil {
			t.Fatal(err)
		}
		open, err := store.ListOpenWork()
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, work := range all {
			if work.Status != WorkDone && work.Status != WorkCancelled {
				ids = append(ids, work.ID)
			}
		}
		if len(open) != want || len(ids) != want {
			t.Fatalf("open = %d, open in ListWork = %d, want %d", len(open), len(ids), want)
		}
		for index := range open {
			if open[index].ID != ids[index] {
				t.Fatalf("order differs at %d: %s, %s", index, open[index].ID, ids[index])
			}
		}
	}
	check(2)
	current, err := store.Work(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CloseWork(WorkCloseRequest{WorkID: item.ID, ExpectedRevision: current.Revision, Status: WorkDone, Actor: WorkUserActor, Reason: "Done."}); err != nil {
		t.Fatal(err)
	}
	check(1)
}
