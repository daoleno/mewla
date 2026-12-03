package calendar

import (
	"context"
	"errors"
	"testing"
	"time"
)

// CAL-SPENT in spec/INVARIANTS.md: seen reading Update against Claim's
// once-per-occurrence rule; the calendar state machine (calendar_model_test.go)
// finds it within a few cases without the fix. Each occurrence runs at most once
// (docs/calendar.md), so a Claim of an occurrence that already has a run is
// refused. Update put every edited item back to scheduled at its trigger time,
// so editing a one-off action whose run had failed, without moving its time
// (fixing its instructions), left it "scheduled" at a past instant that Claim
// refuses forever: it never ran, never failed as missed and never left the
// state.
func TestEditingAnActionWithoutMovingItsTimeNeverLeavesASpentOccurrenceScheduled(t *testing.T) {
	for _, tc := range []struct {
		name       string
		recurrence Recurrence
		lateBy     time.Duration // when the scheduler looks after the edit
	}{
		{"one-off, looked at within the missed window", RecurrenceNone, time.Minute},
		{"one-off, looked at past the missed window", RecurrenceNone, time.Hour},
		{"daily, edited back onto the occurrence that ran", RecurrenceDaily, time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := NewStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			due := localTime(t, "America/New_York", 2026, time.July, 14, 9, 0)
			now := due
			store.now = func() time.Time { return now }
			created, err := store.Create(Item{Title: "Report", Kind: KindScheduledAction, DueAt: &due,
				Timezone: "America/New_York", Recurrence: tc.recurrence, ActionInstruction: "Write it", SourceThreadID: "thread-1"})
			if err != nil {
				t.Fatal(err)
			}
			_, run, err := store.Claim(created.ID, false)
			if err != nil {
				t.Fatal(err)
			}
			now = due.Add(5 * time.Minute)
			if _, err := store.FinishRun(created.ID, run.ID, "", "The agent could not log in."); err != nil {
				t.Fatal(err)
			}
			current, _ := store.Get(created.ID)

			// The person fixes the instructions; the client sends the time back
			// unchanged (for the daily series: the occurrence that already ran).
			edited := current
			edited.ActionInstruction = "Write it, after logging in"
			edited.DueAt = &due
			now = due.Add(10 * time.Minute)
			if _, err := store.Update(edited, current.Revision); err != nil {
				t.Fatal(err)
			}

			runner := &fakeRunner{}
			scheduler := NewScheduler(store, runner)
			now = due.Add(10*time.Minute + tc.lateBy)
			scheduler.now = func() time.Time { return now }
			scheduler.Tick(context.Background())
			waitIdle(t, scheduler, created.ID)

			got, _ := store.Get(created.ID)
			if got.Status == StatusScheduled && !got.NextAt.After(now) {
				t.Fatalf("CAL-SPENT: item left scheduled at %s, an occurrence that already ran (runs=%d, runner calls=%d)",
					got.NextAt, len(got.Runs), runner.calls)
			}
			if runner.calls != 0 {
				t.Fatalf("the occurrence at %s ran a second time", due)
			}
			if tc.recurrence == RecurrenceNone && (got.Status != StatusFailed || got.FailureReason == "") {
				t.Fatalf("one-off whose run failed: status=%s reason=%q, want failed with the run's reason", got.Status, got.FailureReason)
			}
			if tc.recurrence != RecurrenceNone && (got.Status != StatusScheduled || !got.NextAt.After(due)) {
				t.Fatalf("series: status=%s next=%s, want scheduled after %s", got.Status, got.NextAt, due)
			}
		})
	}
}

// waitIdle waits for the launches a Tick started in the background.
func waitIdle(t *testing.T, s *Scheduler, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for s.isLaunching(id) {
		if time.Now().After(deadline) {
			t.Fatal("launch did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}

// CAL-NO-EARLY-RUN, found by TLC on spec/tla/CalendarOccurrence.tla (trace:
// Edit, TickLaunch, Edit, Claim). tick reads a due item and starts its launch
// in a goroutine; an edit that lands before that goroutine's Claim moves the
// item to a later time, and Claim took whatever occurrence the item was on,
// so tomorrow's occurrence started now and was spent. A scheduled Claim takes
// only a due occurrence of a scheduled item; Run now (manual) is unaffected.
func TestAScheduledClaimTakesOnlyADueOccurrence(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := localTime(t, "America/New_York", 2026, time.July, 14, 9, 0)
	store.now = func() time.Time { return now }
	due := now
	item, err := store.Create(Item{Title: "Report", Kind: KindScheduledAction, DueAt: &due,
		Timezone: "America/New_York", Recurrence: RecurrenceDaily, ActionInstruction: "Write it", SourceThreadID: "thread-1"})
	if err != nil {
		t.Fatal(err)
	}
	// The tick saw it due; before its goroutine claims, the person moves it to
	// tomorrow.
	tomorrow := due.AddDate(0, 0, 1)
	edited := item
	edited.DueAt = &tomorrow
	if item, err = store.Update(edited, item.Revision); err != nil {
		t.Fatal(err)
	}
	if _, run, err := store.Claim(item.ID, false); !errors.Is(err, ErrClaimed) {
		t.Fatalf("CAL-NO-EARLY-RUN: claimed %s at %s (err=%v)", run.ScheduledFor, now, err)
	}
	got, _ := store.Get(item.ID)
	if got.Status != StatusScheduled || !got.NextAt.Equal(tomorrow) || len(got.Runs) != 0 {
		t.Fatalf("refused claim changed the item: status=%s next=%s runs=%d", got.Status, got.NextAt, len(got.Runs))
	}
	if _, _, err := store.Claim(item.ID, true); err != nil {
		t.Fatalf("Run now must still run it: %v", err)
	}
}
