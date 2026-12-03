package brain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFinishedWorksListsDoneWorkWithItsPicturesThatStillExist(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service := newTestService(t, store, &fakeWatcher{}, nil)
	dir := t.TempDir()
	kept := filepath.Join(dir, "heron.png")
	if err := os.WriteFile(kept, []byte("png bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	drawing := filepath.Join(dir, "heron-line.svg")
	if err := os.WriteFile(drawing, []byte("<svg/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(dir, "deleted.png")

	before := time.Now().UTC().Add(-time.Second)
	done, err := store.CreateWork(Work{Title: "Heron drawing", Objective: "draw a heron"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.AppendWorkEvent(WorkEvent{WorkID: done.ID, Kind: "worker.result", DedupeKey: "r1",
		Summary: "Drew it: " + kept + ", a line version " + drawing + " and an earlier try " + gone + "."}); err != nil {
		t.Fatal(err)
	}
	cancelled, err := store.CreateWork(Work{Title: "Abandoned", Objective: "x"})
	if err != nil {
		t.Fatal(err)
	}
	open, err := store.CreateWork(Work{Title: "Still going", Objective: "y"})
	if err != nil {
		t.Fatal(err)
	}
	for _, close := range []struct {
		item   Work
		status WorkStatus
	}{{done, WorkDone}, {cancelled, WorkCancelled}} {
		item, _ := store.Work(close.item.ID)
		if _, err := service.CloseWork(WorkCloseRequest{WorkID: item.ID, ExpectedRevision: item.Revision, Status: close.status, Actor: "brain", Reason: "test"}); err != nil {
			t.Fatal(err)
		}
	}

	works, err := service.FinishedWorks(before)
	if err != nil {
		t.Fatal(err)
	}
	if len(works) != 1 || works[0].ID != done.ID {
		t.Fatalf("finished = %+v (open %s)", works, open.ID)
	}
	work := works[0]
	if work.ClosedAt.Before(before) || !strings.Contains(work.Context, "draw a heron") || !strings.Contains(work.Context, "Drew it") {
		t.Fatalf("work = %+v", work)
	}
	if len(work.Media) != 2 || work.Media[0] != kept || work.Media[1] != drawing {
		t.Fatalf("media = %v", work.Media)
	}
	if later, _ := service.FinishedWorks(time.Now().UTC().Add(time.Minute)); len(later) != 0 {
		t.Fatalf("since after the close still lists %d", len(later))
	}
}
