package calendar

import (
	"context"
	"strings"
	"testing"
	"time"
)

// passingStore is a store whose clock the test turns.
func passingStore(t *testing.T, now time.Time) (*Store, *Scheduler, func(time.Time)) {
	t.Helper()
	computer := time.Local
	t.Cleanup(func() { time.Local = computer })
	time.Local, _ = time.LoadLocation("Asia/Shanghai")
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	clock := now
	store.now = func() time.Time { return clock }
	scheduler := NewScheduler(store, nil)
	scheduler.now = store.now
	return store, scheduler, func(to time.Time) { clock = to }
}

func bedtime(t *testing.T, store *Store, at time.Time) Item {
	t.Helper()
	item, err := store.Create(Item{Title: "Asleep by midnight", Kind: KindReminder, NotifyAt: &at, Timezone: "Asia/Shanghai", Recurrence: RecurrenceDaily, Quiet: true})
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// A habit told in chat is one quiet item: brought back with the first message
// near it, once a night, on both sides of midnight, and it never rings.
func TestAQuietItemComesOnceWithAMessageNearIt(t *testing.T) {
	const zone = "Asia/Shanghai"
	loc, _ := time.LoadLocation(zone)
	at := func(day, hour, minute int) time.Time { return time.Date(2030, 3, day, hour, minute, 0, 0, loc) }
	store, scheduler, turn := passingStore(t, at(4, 14, 0))
	rung := make(chan Item, 9)
	scheduler.Alert(func(item Item, _ time.Time) error { rung <- item; return nil })
	bedtime(t, store, at(5, 0, 0))
	ask := func(when time.Time) string {
		t.Helper()
		turn(when)
		scheduler.Tick(context.Background())
		return store.Passing(loc)
	}
	for _, far := range []time.Time{at(4, 14, 5), at(4, 23, 10)} {
		if got := ask(far); got != "" {
			t.Fatalf("%s is not near: %q", far, got)
		}
	}
	if got, want := ask(at(4, 23, 21)), `In passing: "Asleep by midnight" 00:00 (now 23:21).`; got != want {
		t.Fatalf("got %q", got)
	}
	for _, later := range []time.Time{at(4, 23, 22), at(4, 23, 59), at(5, 0, 0), at(5, 0, 40), at(5, 1, 50), at(5, 12, 0)} {
		if got := ask(later); got != "" {
			t.Fatalf("said again at %s: %q", later, got)
		}
	}
	// The next night the first message comes only after midnight.
	if got := ask(at(6, 0, 20)); !strings.Contains(got, "00:00 (now 00:20)") {
		t.Fatalf("just passed: %q", got)
	}
	if got := ask(at(7, 2, 30)); got != "" {
		t.Fatalf("stale: %q", got)
	}
	select {
	case item := <-rung:
		t.Fatalf("a quiet item rang: %v", item.Title)
	default:
	}
}

// It holds over a restart: what was said is on the item.
func TestWhatWasSaidOutlivesTheDaemon(t *testing.T) {
	now := time.Date(2030, 3, 4, 14, 0, 0, 0, time.UTC)
	store, _, turn := passingStore(t, now)
	loc, _ := time.LoadLocation("Asia/Shanghai")
	bedtime(t, store, time.Date(2030, 3, 5, 0, 0, 0, 0, loc))
	turn(now.Add(90 * time.Minute))
	if store.Passing(time.UTC) != "" {
		t.Fatal("it is 15:30 where the person is")
	}
	if store.Passing(loc) == "" {
		t.Fatal("nothing said")
	}
	again, err := NewStore(strings.TrimSuffix(store.Path(), "/calendar.db"))
	if err != nil {
		t.Fatal(err)
	}
	again.now = store.now
	if got := again.Passing(loc); got != "" {
		t.Fatalf("said again after a restart: %q", got)
	}
}

// A habit follows the person: midnight is midnight where they are.
func TestAHabitFollowsThePersonsZone(t *testing.T) {
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	store, _, turn := passingStore(t, time.Date(2030, 3, 4, 14, 0, 0, 0, shanghai))
	bedtime(t, store, time.Date(2030, 3, 5, 0, 0, 0, 0, shanghai))
	turn(time.Date(2030, 3, 4, 23, 30, 0, 0, tokyo))
	if got := store.Passing(nil); got != "" {
		t.Fatalf("no phone said where they are, so it is 22:30: %q", got)
	}
	if got := store.Passing(tokyo); !strings.Contains(got, "00:00 (now 23:30 in Asia/Tokyo)") {
		t.Fatalf("%q", got)
	}
}

func TestAWeekdayHabitRestsAtTheWeekend(t *testing.T) {
	store, _, turn := passingStore(t, time.Date(2030, 3, 7, 12, 0, 0, 0, time.UTC)) // Thursday
	at := time.Date(2030, 3, 7, 18, 0, 0, 0, time.UTC)
	if _, err := store.Create(Item{Title: "Gym", Kind: KindReminder, NotifyAt: &at, Timezone: "UTC", Recurrence: RecurrenceWeekdays, Quiet: true}); err != nil {
		t.Fatal(err)
	}
	for day, want := range map[int]bool{8: true, 9: false, 10: false, 11: true} {
		turn(time.Date(2030, 3, day, 17, 30, 0, 0, time.UTC))
		if got := store.Passing(time.UTC); (got != "") != want {
			t.Errorf("March %d: %q", day, got)
		}
		store.PassingFailed()
	}
}

// What rings rings, told in passing or not: an answer may lie unread. It is told
// once, before it rings.
func TestAnAlertRingsWhetherOrNotItWasTold(t *testing.T) {
	noon := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name          string
		write, failed bool
		notes         int
	}{
		{"nobody writes", false, false, 0},
		{"told", true, false, 1},
		{"the answer failed", true, true, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, scheduler, turn := passingStore(t, noon)
			rung := make(chan time.Time, 9)
			scheduler.Alert(func(_ Item, at time.Time) error { rung <- at; return nil })
			start, end := noon.Add(time.Hour), noon.Add(2*time.Hour)
			item, err := store.Create(Item{Title: "Design review", Kind: KindEvent, StartAt: &start, EndAt: &end, Timezone: "UTC", Recurrence: RecurrenceNone})
			if err != nil {
				t.Fatal(err)
			}
			notes := 0
			for minute := 35; minute < 60; minute++ {
				turn(noon.Add(time.Duration(minute) * time.Minute))
				scheduler.Tick(context.Background())
				if !test.write || store.Passing(time.UTC) == "" {
					continue
				}
				if minute < 40 || minute >= 50 {
					t.Fatalf("told at minute %d", minute)
				}
				if notes++; test.failed && notes == 1 {
					store.PassingFailed()
				}
			}
			if notes != test.notes {
				t.Fatalf("%d notes, want %d", notes, test.notes)
			}
			select {
			case at := <-rung:
				if !at.Equal(noon.Add(50 * time.Minute)) {
					t.Fatalf("rang for %s", at)
				}
			case <-time.After(time.Second):
				t.Fatal("never rang")
			}
			if got, _ := store.Get(item.ID); len(rung) > 0 || !got.AlertOpen() {
				t.Fatal("rang twice, or the app does not show its alert")
			}
			if _, err := store.Snooze(item.ID, noon.Add(62*time.Minute)); err != nil {
				t.Fatal(err)
			}
			if got := store.Passing(time.UTC); got != "" {
				t.Fatalf("said after it rang: %q", got)
			}
		})
	}
}

// A failed answer puts back only what went with that message.
func TestAFailedAnswerPutsBackOnlyItsOwnNote(t *testing.T) {
	noon := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	store, _, turn := passingStore(t, noon)
	bedtime := noon.Add(3 * time.Hour)
	if _, err := store.Create(Item{Title: "Nap", Kind: KindReminder, NotifyAt: &bedtime, Timezone: "UTC", Quiet: true}); err != nil {
		t.Fatal(err)
	}
	turn(bedtime.Add(-30 * time.Minute))
	if store.Passing(time.UTC) == "" {
		t.Fatal("not told")
	}
	if got := store.Passing(time.UTC); got != "" {
		t.Fatalf("twice: %q", got)
	}
	store.PassingFailed()
	if got := store.Passing(time.UTC); got != "" {
		t.Fatalf("the next message's failure brought it back: %q", got)
	}
}

// Once it rang they know; just set, they know too; and nobody is told of what
// Mewla does by itself.
func TestNothingIsSaidThatThePersonKnows(t *testing.T) {
	noon := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	store, scheduler, turn := passingStore(t, noon)
	scheduler.Alert(func(Item, time.Time) error { return nil })
	soon := noon.Add(8 * time.Minute)
	for _, item := range []Item{
		{Title: "Tea", Kind: KindReminder, NotifyAt: &soon, Timezone: "UTC"},
		{Title: "Quiet tea", Kind: KindReminder, NotifyAt: &soon, Timezone: "UTC", Quiet: true},
		{Title: "Report", Kind: KindScheduledAction, DueAt: &soon, Timezone: "UTC", ActionInstruction: "write it", SourceThreadID: "chat"},
	} {
		if _, err := store.Create(item); err != nil {
			t.Fatal(err)
		}
	}
	for minute := range 30 {
		turn(noon.Add(time.Duration(minute) * time.Minute))
		if got := store.Passing(time.UTC); got != "" {
			t.Fatalf("minute %d: %q", minute, got)
		}
		for _, item := range store.List() {
			if at, owed := item.AlertPending(); owed && !at.After(store.now()) {
				_, _, _ = store.MarkAlerted(item.ID, at)
			}
		}
	}
}

// One a message, and no more than passingMost in passingSpan: the rest ring or
// stay quiet.
func TestNotesStayFew(t *testing.T) {
	noon := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	store, _, turn := passingStore(t, noon)
	at := noon.Add(3 * time.Hour)
	for range passingMost + 3 {
		if _, err := store.Create(Item{Title: "Call", Kind: KindReminder, NotifyAt: &at, Timezone: "UTC", Quiet: true}); err != nil {
			t.Fatal(err)
		}
	}
	turn(at.Add(-30 * time.Minute))
	said := 0
	for range 20 {
		if note := store.Passing(time.UTC); note != "" {
			if strings.Count(note, "Call") != 1 {
				t.Fatalf("more than one: %q", note)
			}
			said++
		}
	}
	if said != passingMost {
		t.Fatalf("%d notes", said)
	}
}

// Unsaid, a one-off is over two hours after its time; a quiet one cannot run
// work or be snoozed.
func TestAQuietOneOffEnds(t *testing.T) {
	noon := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	store, scheduler, turn := passingStore(t, noon)
	at := noon.Add(6 * time.Hour)
	lead := 180
	item, err := store.Create(Item{Title: "Call mother", Kind: KindReminder, NotifyAt: &at, Timezone: "UTC", Quiet: true, AlertLeadMinutes: &lead})
	if err != nil {
		t.Fatal(err)
	}
	turn(noon.Add(3*time.Hour + time.Minute))
	if store.Passing(time.UTC) == "" {
		t.Fatal("its own lead is not used")
	}
	store.PassingFailed()
	if _, err := store.Snooze(item.ID, at); err == nil {
		t.Fatal("snoozed a quiet item")
	}
	for _, step := range []struct {
		hours time.Duration
		want  Status
	}{{7, StatusScheduled}, {9, StatusCompleted}} {
		turn(noon.Add(step.hours * time.Hour))
		scheduler.Tick(context.Background())
		if got, _ := store.Get(item.ID); got.Status != step.want {
			t.Fatalf("after %d h: %s", step.hours, got.Status)
		}
	}
	bad := Item{Title: "x", Kind: KindScheduledAction, DueAt: &at, Timezone: "UTC", ActionInstruction: "x", SourceThreadID: "chat", Quiet: true}
	if bad.Validate() == nil {
		t.Fatal("a quiet scheduled action")
	}
}
