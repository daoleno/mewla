package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/daoleno/mewla/daemon/calendar"
	"github.com/daoleno/mewla/daemon/feed"
)

type countedRuns struct {
	store *calendar.Store
	count int
	fails bool
}

func (r *countedRuns) RunScheduledAction(_ context.Context, item calendar.Item, run calendar.Run) (calendar.ActionResult, error) {
	r.count++
	failure := ""
	if r.fails {
		failure = "it broke"
	}
	_, err := r.store.FinishRunWithOutcome(item.ID, run.ID, "Kettle 4 is out", failure, "")
	return calendar.ActionResult{}, err
}

// An action that gathers for the feed every day is a whole Session each time:
// it rests too while the person is away, a month and a restart a day long.
func TestAnActionForTheFeedRunsAtMostOnceInAMonthAway(t *testing.T) {
	for name, c := range map[string]struct{ fails, chat bool }{"its results wait": {}, "it fails": {fails: true}, "for the chat it runs": {chat: true}} {
		t.Run(name, func(t *testing.T) {
			// Outside the bubble: what serves a database outlives the test.
			store, err := calendar.NewStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			kept := feed.NewStore(t.TempDir())
			synctest.Test(t, func(t *testing.T) {
				if err := kept.SetEnabled(true); err != nil {
					t.Fatal(err)
				}
				store.FeedTakes(kept.Enabled)
				runs := &countedRuns{store: store, fails: c.fails}
				var of personsFeed
				var scheduler *calendar.Scheduler
				start := func() {
					of = personsFeed{Maker: &feed.Maker{Store: kept}}
					scheduler = calendar.NewScheduler(store, runs)
					scheduler.FeedWaits(of.Waits)
				}
				start()
				due := time.Now().UTC().Add(time.Hour)
				item := calendar.Item{Title: "Digest", Kind: calendar.KindScheduledAction, DueAt: &due, Timezone: "UTC", Recurrence: calendar.RecurrenceDaily, ActionInstruction: "Read", SourceThreadID: "thread", Results: calendar.ResultsFeed}
				if c.chat {
					item.Results = ""
				}
				if _, err := store.Create(item); err != nil {
					t.Fatal(err)
				}
				of.Here()
				month := func(days int) {
					for range days {
						time.Sleep(61 * time.Minute)
						scheduler.Tick(t.Context())
						synctest.Wait()
						time.Sleep(24*time.Hour - 61*time.Minute)
						start()
					}
				}
				month(31)
				if want := map[bool]int{true: 31, false: 1}[c.chat]; runs.count != want {
					t.Errorf("it ran %d times", runs.count)
				}
				of.Here()
				before := runs.count
				month(1)
				if runs.count != before+1 {
					t.Error("it does not go on when they are back")
				}
			})
		})
	}
}
