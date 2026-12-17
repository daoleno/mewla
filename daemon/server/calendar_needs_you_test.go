package server

import (
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/calendar"
)

// A run that needs the person reads that on every client only while the Work
// Brain keeps for it is open: closing the Work turns the row Done, and the
// item is re-sent when the Work changes.
func TestCalendarRunNeedsYouFollowsItsWork(t *testing.T) {
	store, err := brain.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetChatState(brain.ChatState{ThreadID: "thread-a"}); err != nil {
		t.Fatal(err)
	}
	cal, err := calendar.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service := brain.NewService(store, nil, nil)
	srv := &Server{brain: service, calendar: cal}

	due := time.Now().Add(-time.Hour).UTC()
	created, err := cal.Create(calendar.Item{
		ID: "item-1", Title: "Crawler tick", Kind: calendar.KindScheduledAction, DueAt: &due, Timezone: "UTC",
		Recurrence: calendar.RecurrenceNone, ActionInstruction: "Run", SourceThreadID: "thread-a",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := cal.Claim(created.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	finished, err := cal.FinishRunWithOutcome(created.ID, run.ID, "A source lost its login.", "", calendar.RunOutcomeNeedsYou)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.RouteCalendarEvent(calendar.Event{Item: finished}); err != nil {
		t.Fatal(err)
	}

	outcome := func(item calendar.Item) string { return item.Runs[len(item.Runs)-1].Outcome }
	if got := outcome(srv.calendarForClients(finished)); got != calendar.RunOutcomeNeedsYou {
		t.Fatalf("an open Work: outcome %q, want needs_you", got)
	}
	if shown, ok := srv.calendarItemForWorkChange(brainCalendarWorkID(t, store)); !ok || outcome(shown) != calendar.RunOutcomeNeedsYou {
		t.Fatalf("a Work change re-sends the open item: %v %q", ok, outcome(shown))
	}

	// Brain moves the question to its own Work and closes this one.
	workID := brainCalendarWorkID(t, store)
	done := brain.WorkDone
	if _, err := service.UpdateWork(workID, brain.WorkUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	if got := outcome(srv.calendarForClients(finished)); got != "" {
		t.Fatalf("a closed Work: outcome %q, want none (Done)", got)
	}
	if shown, ok := srv.calendarItemForWorkChange(workID); !ok || outcome(shown) != "" {
		t.Fatalf("closing the Work re-sends the item as Done: %v %q", ok, outcome(shown))
	}
	stored, err := cal.Get(created.ID)
	if err != nil || outcome(stored) != calendar.RunOutcomeNeedsYou {
		t.Fatalf("the stored outcome is the agent's word and is not rewritten: %q, %v", outcome(stored), err)
	}
}

func brainCalendarWorkID(t *testing.T, store *brain.Store) string {
	t.Helper()
	works, err := store.ListWork()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range works {
		if len(item.ID) > 9 && item.ID[:9] == "calendar-" {
			return item.ID
		}
	}
	t.Fatal("no Calendar Work")
	return ""
}
