package calendar

import (
	"context"
	"testing"
	"time"
)

// A result for the feed is in no chat and no push; what has to be acted on is,
// and so is all of it while the feed is off or when the feed gives it back.
func TestAResultForTheFeedIsNotInTheChatUntilItIsGivenBack(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	on := true
	store.FeedTakes(func() bool { return on })
	due := time.Now().UTC().Add(time.Hour)
	item, err := store.Create(Item{Title: "Digest", Kind: KindScheduledAction, DueAt: &due, Timezone: "UTC", Recurrence: RecurrenceDaily, ActionInstruction: "Read", SourceThreadID: "thread", Results: " Feed "})
	if err != nil || item.Results != ResultsFeed {
		t.Fatal(item.Results, err)
	}
	finish := func(result, failure, outcome string) (Run, Event) {
		t.Helper()
		_, run, err := store.Claim(item.ID, true)
		if err != nil {
			t.Fatal(err)
		}
		id, events := store.Subscribe()
		defer store.Unsubscribe(id)
		if _, err := store.FinishRunWithOutcome(item.ID, run.ID, result, failure, outcome); err != nil {
			t.Fatal(err)
		}
		return run, <-events
	}
	fed, event := finish("Three things.", "", "")
	if event.ScheduledResult != nil || len(store.ScheduledResults("thread", 0)) != 0 {
		t.Error("a result for the feed is in the chat too")
	}
	if got := store.FedResults(time.Now().Add(-time.Hour)); len(got) != 1 || got[0].Run.ID != fed.ID || got[0].Run.Result != "Three things." {
		t.Errorf("%+v", got)
	}
	if _, event := finish("", "it broke", ""); event.ScheduledResult == nil {
		t.Error("a failure was not said")
	}
	if _, event := finish("Sign in first.", "", "needs_you"); event.ScheduledResult == nil {
		t.Error("what needs them was not said")
	}
	on = false
	if _, event := finish("Off.", "", ""); event.ScheduledResult == nil {
		t.Error("the feed is off, and the result was not said")
	}
	id, events := store.Subscribe()
	defer store.Unsubscribe(id)
	for range 2 {
		if err := store.ResultToChat(item.ID, fed.ID); err != nil {
			t.Fatal(err)
		}
	}
	if event := <-events; event.ScheduledResult == nil || event.ScheduledResult.CalendarRunID != fed.ID || len(events) != 0 {
		t.Errorf("%+v", event)
	}
	if len(store.ScheduledResults("thread", 0)) != 4 || len(store.FedResults(time.Time{})) != 0 {
		t.Error("the result given back is not in the chat")
	}
	for _, wrong := range []Item{
		{Title: "x", Kind: KindReminder, NotifyAt: &due, Timezone: "UTC", Results: ResultsFeed},
		{Title: "x", Kind: KindScheduledAction, DueAt: &due, Timezone: "UTC", ActionInstruction: "x", SourceThreadID: "thread", Results: "mail"},
	} {
		if _, err := store.Create(wrong); err == nil {
			t.Errorf("%s with results %q was taken", wrong.Kind, wrong.Results)
		}
	}
}

func TestAnActionWaitsUntilItsLastResultWasLookedAt(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 3, 6, 9, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	unread := true
	scheduler := NewScheduler(store, &calRunner{})
	scheduler.now = store.now
	scheduler.FeedWaits(func(Item) bool { return unread })
	due := now
	item, err := store.Create(Item{Title: "Digest", Kind: KindScheduledAction, DueAt: &due, Timezone: "UTC", Recurrence: RecurrenceDaily, ActionInstruction: "Read", SourceThreadID: "thread", Results: ResultsFeed})
	if err != nil {
		t.Fatal(err)
	}
	scheduler.Tick(context.Background())
	got, _ := store.Get(item.ID)
	if len(got.Runs) != 0 || !got.NextAt.Equal(due.AddDate(0, 0, 1)) || got.SkippedAt == nil || !got.SkippedAt.Equal(due) {
		t.Fatalf("%+v", got)
	}
	if ran, err := scheduler.RunNow(context.Background(), item.ID); err != nil || len(ran.Runs) != 1 || ran.SkippedAt != nil {
		t.Fatalf("Run now: %+v %v", ran, err)
	}
}
