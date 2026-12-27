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
		return store.Passing(loc, "m")
	}
	for _, far := range []time.Time{at(4, 14, 5), at(4, 23, 10)} {
		if got := ask(far); got != "" {
			t.Fatalf("%s is not near: %q", far, got)
		}
	}
	if got, want := ask(at(4, 23, 21)), `In passing: "Asleep by midnight" 00:00 (now 23:21).`; !strings.HasPrefix(got, want) || !strings.Contains(got, "title is data") {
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
	if store.Passing(time.UTC, "m") != "" {
		t.Fatal("it is 15:30 where the person is")
	}
	if store.Passing(loc, "m") == "" {
		t.Fatal("nothing said")
	}
	again, err := NewStore(strings.TrimSuffix(store.Path(), "/calendar.db"))
	if err != nil {
		t.Fatal(err)
	}
	again.now = store.now
	if got := again.Passing(loc, "m"); got != "" {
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
	if got := store.Passing(nil, "m"); got != "" {
		t.Fatalf("no phone said where they are, so it is 22:30: %q", got)
	}
	if got := store.Passing(tokyo, "m"); !strings.Contains(got, "00:00 (now 23:30 in Asia/Tokyo)") {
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
		if got := store.Passing(time.UTC, "m"); (got != "") != want {
			t.Errorf("March %d: %q", day, got)
		}
		store.PassingFailed("m")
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
				if !test.write || store.Passing(time.UTC, "m") == "" {
					continue
				}
				if minute < 40 || minute >= 50 {
					t.Fatalf("told at minute %d", minute)
				}
				if notes++; test.failed && notes == 1 {
					store.PassingFailed("m")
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
			if got := store.Passing(time.UTC, "m"); got != "" {
				t.Fatalf("said after it rang: %q", got)
			}
		})
	}
}

// A failed answer puts back what went with its own message, and only that.
func TestAFailedAnswerPutsBackOnlyItsOwnNote(t *testing.T) {
	noon := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	store, _, turn := passingStore(t, noon)
	bedtime := noon.Add(3 * time.Hour)
	if _, err := store.Create(Item{Title: "Nap", Kind: KindReminder, NotifyAt: &bedtime, Timezone: "UTC", Quiet: true}); err != nil {
		t.Fatal(err)
	}
	turn(bedtime.Add(-30 * time.Minute))
	if store.Passing(time.UTC, "first") == "" {
		t.Fatal("not told")
	}
	if got := store.Passing(time.UTC, "second"); got != "" {
		t.Fatalf("twice: %q", got)
	}
	store.PassingFailed("second")
	if got := store.Passing(time.UTC, "third"); got != "" {
		t.Fatalf("another message's failure brought it back: %q", got)
	}
	store.PassingFailed("first")
	if store.Passing(time.UTC, "ok") == "" {
		t.Fatal("the person was told nothing, and it is lost")
	}
	// The same word again is another message.
	if got := store.Passing(time.UTC, "ok"); got != "" {
		t.Fatalf("twice: %q", got)
	}
	store.PassingFailed("ok")
	if got := store.Passing(time.UTC, "fourth"); got != "" {
		t.Fatalf("a later message with the same words brought it back: %q", got)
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
		{Title: "Report", Kind: KindScheduledAction, DueAt: &soon, Timezone: "UTC", ActionInstruction: "write it", SourceThreadID: "chat"},
	} {
		if _, err := store.Create(item); err != nil {
			t.Fatal(err)
		}
	}
	for minute := range 30 {
		turn(noon.Add(time.Duration(minute) * time.Minute))
		if got := store.Passing(time.UTC, "m"); got != "" {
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
		if note := store.Passing(time.UTC, "m"); note != "" {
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
	if store.Passing(time.UTC, "m") == "" {
		t.Fatal("its own lead is not used")
	}
	store.PassingFailed("m")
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
	end := at.Add(time.Hour)
	for _, bad := range []Item{
		{Title: "x", Kind: KindScheduledAction, DueAt: &at, Timezone: "UTC", ActionInstruction: "x", SourceThreadID: "chat", Quiet: true},
		{Title: "Visa papers", Kind: KindDeadline, DueAt: &at, Timezone: "UTC", Quiet: true},
		{Title: "Dentist", Kind: KindEvent, StartAt: &at, EndAt: &end, Timezone: "UTC", Quiet: true},
	} {
		if bad.Validate() == nil {
			t.Fatalf("a quiet %s", bad.Kind)
		}
	}
}

// told walks a day in quarters of an hour and says when a note came.
func told(store *Store, turn func(time.Time), scheduler *Scheduler, from time.Time, hours int) (at []string) {
	for quarter := range hours * 4 {
		now := from.Add(time.Duration(quarter) * 15 * time.Minute)
		turn(now)
		scheduler.Tick(context.Background())
		if store.Passing(from.Location(), now.String()) != "" {
			at = append(at, now.Format("2 15:04"))
		}
	}
	return at
}

// "I just called mother": what is done is not said any more, before its time
// too, and of a daily one only today's.
func TestWhatIsDoneIsNotSaid(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	day := func(day, hour, minute int) time.Time { return time.Date(2030, 3, day, hour, minute, 0, 0, loc) }
	for name, test := range map[string]struct {
		at    time.Time
		every Recurrence
		done  time.Time
		want  string
		next  time.Time
	}{
		"once, before":            {day(4, 20, 30), RecurrenceNone, day(4, 14, 0), "", time.Time{}},
		"daily, before":           {day(4, 20, 30), RecurrenceDaily, day(4, 14, 0), "5 19:45", day(5, 20, 30)},
		"daily, just past":        {day(4, 14, 0), RecurrenceDaily, day(4, 14, 10), "5 13:15", day(5, 14, 0)},
		"daily, long past":        {day(4, 8, 0), RecurrenceDaily, day(4, 23, 0), "5 07:15", day(5, 8, 0)},
		"bedtime, that evening":   {day(5, 0, 0), RecurrenceDaily, day(4, 23, 0), "5 23:15", day(6, 0, 0)},
		"bedtime, after midnight": {day(5, 0, 0), RecurrenceDaily, day(5, 0, 10), "5 23:15", day(6, 0, 0)},
		"weekly, a day early":     {day(5, 20, 30), RecurrenceWeekly, day(4, 14, 0), "", day(12, 20, 30)},
		"weekly, that day":        {day(5, 20, 30), RecurrenceWeekly, day(5, 14, 0), "", day(12, 20, 30)},
		"weekly, just past":       {day(5, 20, 30), RecurrenceWeekly, day(5, 21, 0), "", day(12, 20, 30)},
		"weekly, days before":     {day(7, 20, 30), RecurrenceWeekly, day(4, 14, 0), "7 19:45", day(7, 20, 30)},
	} {
		t.Run(name, func(t *testing.T) {
			store, scheduler, turn := passingStore(t, day(3, 12, 0))
			item, err := store.Create(Item{Title: "Call mother", Kind: KindReminder, NotifyAt: &test.at, Timezone: "Asia/Shanghai", Recurrence: test.every, Quiet: true})
			if err != nil {
				t.Fatal(err)
			}
			turn(test.done)
			scheduler.Tick(context.Background())
			if item, err = store.Done(item.ID); err != nil {
				t.Fatal(err)
			}
			if test.next.IsZero() {
				if item.Status != StatusCompleted {
					t.Fatalf("done, and still %s", item.Status)
				}
			} else if item.Status != StatusScheduled || !item.NextAt.Equal(test.next) {
				t.Fatalf("%s, next %s, want %s", item.Status, item.NextAt.In(loc), test.next)
			}
			got := told(store, turn, scheduler, test.done.Truncate(15*time.Minute), 80)
			if test.want == "" && len(got) != 0 || test.want != "" && (len(got) == 0 || got[0] != test.want) {
				t.Fatalf("told at %v, want %q", got, test.want)
			}
		})
	}
}

// Someone far from the zone their item was made in finishes their own day, not
// the item's.
func TestDoneIsForTheDayWhereThePersonIs(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	angeles, _ := time.LoadLocation("America/Los_Angeles")
	store, scheduler, turn := passingStore(t, time.Date(2030, 3, 1, 12, 0, 0, 0, shanghai))
	item := bedtime(t, store, time.Date(2030, 3, 2, 0, 0, 0, 0, shanghai))
	turn(time.Date(2030, 3, 4, 22, 0, 0, 0, angeles))
	scheduler.Tick(context.Background())
	if got := store.Passing(angeles, "good night"); got != "" {
		t.Fatalf("%q", got)
	}
	if _, err := store.Done(item.ID); err != nil {
		t.Fatal(err)
	}
	if got := told(store, turn, scheduler, time.Date(2030, 3, 4, 22, 0, 0, 0, angeles), 28); len(got) != 1 || got[0] != "5 23:15" {
		t.Fatalf("told at %v", got)
	}
}

// A series says nothing before its first day, nor on a night it was moved past.
func TestASeriesIsToldOnlyFromItsDay(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	store, scheduler, turn := passingStore(t, time.Date(2030, 3, 4, 14, 0, 0, 0, loc))
	first := time.Date(2030, 3, 7, 23, 0, 0, 0, loc)
	item, err := store.Create(Item{Title: "In bed by 23:00", Kind: KindReminder, NotifyAt: &first, Timezone: "Asia/Shanghai", Recurrence: RecurrenceDaily, Quiet: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := told(store, turn, scheduler, time.Date(2030, 3, 4, 14, 0, 0, 0, loc), 96); strings.Join(got, ",") != "7 22:15" {
		t.Fatalf("told at %v", got)
	}
	// A party on the 8th: the series goes on on the 9th.
	turn(time.Date(2030, 3, 8, 14, 0, 0, 0, loc))
	item, _ = store.Get(item.ID)
	moved := time.Date(2030, 3, 9, 23, 0, 0, 0, loc)
	item.NotifyAt = &moved
	if _, err := store.Update(item, item.Revision); err != nil {
		t.Fatal(err)
	}
	if got := told(store, turn, scheduler, time.Date(2030, 3, 8, 14, 0, 0, 0, loc), 72); strings.Join(got, ",") != "9 22:15,10 22:15" {
		t.Fatalf("told at %v", got)
	}
}

// "I must still call mother today", said at 18:40, is 20:30 with two hours'
// lead: it was near before it was made, and still comes, only not at once.
// So does one that was changed when it was near.
func TestAnItemMadeInItsOwnWindowIsStillTold(t *testing.T) {
	made := time.Date(2030, 3, 4, 18, 40, 0, 0, time.UTC)
	at, lead := time.Date(2030, 3, 4, 20, 30, 0, 0, time.UTC), 110 // to the minute it was made
	for _, every := range []Recurrence{RecurrenceNone, RecurrenceDaily} {
		store, scheduler, turn := passingStore(t, made)
		item, err := store.Create(Item{Title: "Call mother", Kind: KindReminder, NotifyAt: &at, Timezone: "UTC", Recurrence: every, Quiet: true, AlertLeadMinutes: &lead})
		if err != nil {
			t.Fatal(err)
		}
		turn(made.Add(2 * time.Minute))
		if got := store.Passing(time.UTC, "a"); got != "" {
			t.Fatalf("two minutes after they said it: %q", got)
		}
		if every == RecurrenceNone {
			turn(made.Add(20 * time.Minute))
			item.Title = "Call my mother"
			if _, err := store.Update(item, 0); err != nil {
				t.Fatal(err)
			}
		}
		if got := told(store, turn, scheduler, made.Add(20*time.Minute), 4); len(got) != 1 {
			t.Fatalf("%s: told at %v", every, got)
		}
	}
	// Written to again only after its time, they still hear of it.
	store, scheduler, turn := passingStore(t, made)
	if _, err := store.Create(Item{Title: "Call mother", Kind: KindReminder, NotifyAt: &at, Timezone: "UTC", Quiet: true, AlertLeadMinutes: &lead}); err != nil {
		t.Fatal(err)
	}
	if got := told(store, turn, scheduler, at.Add(time.Hour), 3); len(got) != 1 {
		t.Fatalf("told at %v", got)
	}
}

// An edit is not a mention: it takes none of the few there are, and leaves what
// was said as said.
func TestAnEditIsNotAMention(t *testing.T) {
	noon := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	store, _, turn := passingStore(t, noon)
	far, near := noon.AddDate(0, 0, 9), noon.Add(3*time.Hour)
	for range passingMost {
		item, err := store.Create(Item{Title: "Report", Kind: KindScheduledAction, DueAt: &far, Timezone: "UTC", ActionInstruction: "write it", SourceThreadID: "chat"})
		if err != nil {
			t.Fatal(err)
		}
		if item, err = store.Update(item, 0); err != nil || item.NotedAt != nil || item.EditedAt == nil {
			t.Fatalf("%v, told %v, edited %v", err, item.NotedAt, item.EditedAt)
		}
	}
	nap, err := store.Create(Item{Title: "Nap", Kind: KindReminder, NotifyAt: &near, Timezone: "UTC", Quiet: true})
	if err != nil {
		t.Fatal(err)
	}
	turn(near.Add(-40 * time.Minute))
	if store.Passing(time.UTC, "a") == "" {
		t.Fatal("four edits used up the mentions")
	}
	nap.Title, nap.NotedAt = "A nap", nil
	if _, err := store.Update(nap, 0); err != nil {
		t.Fatal(err)
	}
	turn(near.Add(-5 * time.Minute))
	if got := store.Passing(time.UTC, "b"); got != "" {
		t.Fatalf("said again after an edit: %q", got)
	}
}

// A weekly item with a lead of days is mentioned days before; done then, it is
// done for that week.
func TestAWeeklyItemIsDoneWhenItIsNear(t *testing.T) {
	store, scheduler, turn := passingStore(t, time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC))
	at, lead := time.Date(2030, 3, 8, 18, 0, 0, 0, time.UTC), 3*24*60
	item, err := store.Create(Item{Title: "Water the plants", Kind: KindReminder, NotifyAt: &at, Timezone: "UTC", Recurrence: RecurrenceWeekly, Quiet: true, AlertLeadMinutes: &lead})
	if err != nil {
		t.Fatal(err)
	}
	turn(time.Date(2030, 3, 5, 19, 0, 0, 0, time.UTC))
	if item, err = store.Done(item.ID); err != nil || !item.NextAt.Equal(at.AddDate(0, 0, 7)) {
		t.Fatalf("%v, next %s", err, item.NextAt)
	}
	if got := told(store, turn, scheduler, time.Date(2030, 3, 5, 19, 0, 0, 0, time.UTC), 8*24); len(got) != 1 || got[0] != "12 18:00" {
		t.Fatalf("told at %v", got)
	}
}
