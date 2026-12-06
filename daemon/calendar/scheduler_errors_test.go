package calendar

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/applog/applogtest"
)

func captureLog(t *testing.T) *applogtest.Buffer {
	t.Helper()
	return applogtest.Capture(t)
}

// A due reminder whose status change cannot be persisted must be visible, and
// a repeat of the same failure must not write a line per pass.
func TestSchedulerReportsAStatusChangeThatCannotBePersistedOnce(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := localTime(t, "America/New_York", 2026, time.July, 14, 9, 0)
	store.now = func() time.Time { return now }
	at := now.Add(time.Minute)
	item, err := store.Create(reminder(at))
	if err != nil {
		t.Fatal(err)
	}
	failWrites(t, store)
	out := captureLog(t)
	scheduler := NewScheduler(store, nil)
	scheduler.now = func() time.Time { return at.Add(time.Second) }
	for range 3 {
		scheduler.Tick(context.Background())
	}
	lines := strings.Count(out.String(), "WARN  calendar set-status "+item.ID)
	if lines != 1 {
		t.Fatalf("expected the failure once, got %d:\n%s", lines, out.String())
	}
}

func TestSchedulerReportsATerminalRunThatCannotBePersisted(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := localTime(t, "America/New_York", 2026, time.July, 14, 10, 0)
	store.now = func() time.Time { return now }
	due := now.Add(time.Hour)
	item, err := store.Create(Item{Title: "Report", Kind: KindScheduledAction, DueAt: &due, Timezone: "America/New_York", Recurrence: RecurrenceNone, ActionInstruction: "Run it", SourceThreadID: "thread-1"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, run, err := store.Claim(item.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	failWrites(t, store)
	out := captureLog(t)
	scheduler := NewScheduler(store, nil)
	scheduler.finish(claimed, run, "done", "")
	scheduler.finish(claimed, run, "done", "")
	if n := strings.Count(out.String(), "WARN  calendar finish-run "+item.ID); n != 1 {
		t.Fatalf("expected the failure once, got %d:\n%s", n, out.String())
	}
}

func TestSchedulerStaysQuietWhenALaunchRaceIsLost(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out := captureLog(t)
	scheduler := NewScheduler(store, nil)
	scheduler.note("calendar run x", ErrClaimed)
	if out.String() != "" {
		t.Fatalf("ErrClaimed is a lost race, not a failure:\n%s", out.String())
	}
}
