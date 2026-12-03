package brain

import (
	"fmt"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug b753ebe68: every projection sync of a Work the lifecycle engine owns
// (a wait, a review, a closed Work) set its updated_at to now, so a daemon
// start made every such Work look just changed. Property: for any Work in any
// state its updates lead to, syncing its projection again later changes
// nothing about the row, updated_at included.
func TestPropProjectionSyncKeepsUpdatedAt(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 11, 19, 9, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return clock }
	serial := 0
	rapid.Check(t, func(t *rapid.T) {
		serial++
		item, err := store.CreateWork(Work{Title: fmt.Sprintf("work %d", serial), Objective: "keep updated_at"})
		if err != nil {
			t.Fatal(err)
		}
		statuses := []WorkStatus{WorkOpen, WorkWaiting, WorkDone, WorkCancelled}
		for step, steps := 0, rapid.IntRange(0, 5).Draw(t, "updates"); step < steps; step++ {
			clock = clock.Add(time.Duration(rapid.IntRange(1, 90).Draw(t, "minutes")) * time.Minute)
			status := rapid.SampledFrom(statuses).Draw(t, "status")
			update := WorkUpdate{Status: &status}
			if status == WorkWaiting {
				waitFor := rapid.SampledFrom([]string{"the owner's answer", "CI on the PR", "the reviewer's delta re-check"}).Draw(t, "wait for")
				update.WaitFor = &waitFor
			}
			if rapid.Bool().Draw(t, "next action") {
				next := fmt.Sprintf("step %d", step)
				update.NextAction = &next
			}
			_, _ = store.UpdateWork(item.ID, update)
		}
		before, err := store.Work(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			clock = clock.Add(time.Duration(rapid.IntRange(1, 600).Draw(t, "later")) * time.Minute)
			if err := store.SyncWorkProjection(item.ID); err != nil {
				t.Fatal(err)
			}
			after, err := store.Work(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !after.UpdatedAt.Equal(before.UpdatedAt) || after.Status != before.Status || after.Revision != before.Revision {
				t.Fatalf("a sync with nothing new moved %s Work %q: updated_at %s -> %s, status %s -> %s",
					before.Status, before.WaitFor, before.UpdatedAt.Format(time.RFC3339), after.UpdatedAt.Format(time.RFC3339), before.Status, after.Status)
			}
		}
	})
}
