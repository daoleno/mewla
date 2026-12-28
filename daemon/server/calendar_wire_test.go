package server

import (
	"fmt"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/calendar"
)

// A list or broadcast carries the newest runs with a preview, never a result,
// and never a run's failure as the scheduled item's own.
func TestCalendarItemWireCarriesNewestRunPreviews(t *testing.T) {
	item := calendar.Item{ID: "item", Status: calendar.StatusScheduled, FailureReason: "old run failed"}
	for index := 0; index < calendarWireRuns+5; index++ {
		item.Runs = append(item.Runs, calendar.Run{ID: fmt.Sprintf("run-%02d", index), Status: calendar.StatusCompleted, Result: fmt.Sprintf("## Result %d\n\nbody", index)})
	}
	wire := calendarItemWire(item)
	if len(wire.Runs) != calendarWireRuns || wire.Runs[0].ID != "run-05" || wire.Runs[len(wire.Runs)-1].ID != "run-14" {
		t.Fatalf("runs = %+v", wire.Runs)
	}
	for _, run := range wire.Runs {
		if run.Result != "" || run.ResultPreview == "" {
			t.Fatalf("run %s: result %q preview %q", run.ID, run.Result, run.ResultPreview)
		}
	}
	if wire.FailureReason != "" {
		t.Fatalf("scheduled item carries %q", wire.FailureReason)
	}
	if item.Runs[0].Result == "" {
		t.Fatal("the wire copy changed the stored runs")
	}
}

// An app from before quiet items arms the alarm of any item whose alert has not
// rung yet (client/core/calendar/alerts.ts): a quiet one says it has, on every
// path, and the computer's own copy stays as it is.
func TestAnOlderAppArmsNoAlarmForAQuietItem(t *testing.T) {
	store, err := calendar.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(6 * time.Hour).Truncate(time.Second).UTC()
	quiet, err := store.Create(calendar.Item{Title: "Asleep", Kind: calendar.KindReminder, NotifyAt: &at, Timezone: "UTC", Recurrence: calendar.RecurrenceDaily, Quiet: true})
	if err != nil {
		t.Fatal(err)
	}
	// Snoozed while it still rang, then made quiet.
	snoozed, err := store.Create(calendar.Item{Title: "Tea", Kind: calendar.KindReminder, NotifyAt: &at, Timezone: "UTC", Recurrence: calendar.RecurrenceDaily})
	if err != nil {
		t.Fatal(err)
	}
	if snoozed, err = store.Snooze(snoozed.ID, at.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	snoozed.Quiet = true
	if snoozed, err = store.Update(snoozed, 0); err != nil {
		t.Fatal(err)
	}
	rings, err := store.Create(calendar.Item{Title: "Pills", Kind: calendar.KindReminder, NotifyAt: &at, Timezone: "UTC", Recurrence: calendar.RecurrenceDaily})
	if err != nil {
		t.Fatal(err)
	}
	for name, wire := range map[string]func(calendar.Item) calendar.Item{"listed": calendarItemWire, "opened": silentWhenQuiet} {
		for _, quiet := range []calendar.Item{quiet, snoozed} {
			got := wire(quiet)
			if got.AlertedAt == nil || got.AckedAt == nil || got.AlertedAt.Before(got.NextAt) || got.AckedAt.Before(*got.AlertedAt) || got.SnoozedUntil != nil {
				t.Errorf("%s: an older app would ring %s: alerted %v, answered %v, snoozed until %v", name, got.Title, got.AlertedAt, got.AckedAt, got.SnoozedUntil)
			}
		}
		if got := wire(rings); got.AlertedAt != nil || got.AckedAt != nil {
			t.Errorf("%s: an ordinary reminder lost its alarm", name)
		}
	}
	if kept, _ := store.Get(quiet.ID); kept.AlertedAt != nil {
		t.Error("the computer's copy changed")
	}
}
