package brain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func mustWorkIn(t *testing.T, store *Store, title string, ref ThingRef) Work {
	t.Helper()
	item, err := store.CreateWorkIn(Work{Title: title, Objective: title}, ref)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func mustThings(t *testing.T, store *Store) []Thing {
	t.Helper()
	things, err := store.Things()
	if err != nil {
		t.Fatal(err)
	}
	return things
}

// Brain hands no Work out without saying which thing it belongs to: nothing
// is created, and the refusal lists the open things to choose from.
func TestAWorkIsHandedOutIntoAThing(t *testing.T) {
	store, service, _ := waitEndFixture(t)
	first := mustWorkIn(t, store, "Book the flights", ThingRef{Name: "  Trip to   Kyoto "})
	thing := mustThings(t, store)[0]
	if thing.Name != "Trip to Kyoto" || len(thing.Works) != 1 || thing.Works[0].ID != first.ID {
		t.Fatalf("thing = %+v", thing)
	}
	for name, ref := range map[string]ThingRef{"none": {}, "both": {ID: thing.ID, Name: "Kyoto"}, "unknown": {ID: "t-nope"}} {
		_, err := store.CreateWorkIn(Work{Title: "x", Objective: "x"}, ref)
		if !errors.Is(err, ErrThingRequired) || !strings.Contains(err.Error(), thing.ID+"  Trip to Kyoto") {
			t.Fatalf("%s: err = %v, want a refusal listing the open things", name, err)
		}
	}
	if items, _ := store.ListWork(); len(items) != 1 {
		t.Fatalf("a refused Work was created: %d", len(items))
	}
	second := mustWorkIn(t, store, "Check the bookings", ThingRef{ID: thing.ID})
	if got := mustThings(t, store); len(got) != 1 || len(got[0].Works) != 2 || got[0].Works[1].ID != second.ID {
		t.Fatalf("things = %+v", got)
	}

	// Every Work of it closed, the thing is not: Brain is told, once a day.
	done := WorkDone
	for _, id := range []string{first.ID, second.ID} {
		if _, err := service.BrainUpdateWork(id, WorkUpdate{Status: &done}); err != nil {
			t.Fatal(err)
		}
	}
	if left, ok := store.ThingLeftOpenBy(second.ID); !ok || left.ID != thing.ID {
		t.Fatalf("left open = %+v %v", left, ok)
	}
	if _, err := store.CloseThing(thing.ID); err != nil {
		t.Fatal(err)
	}
	if open, _ := store.OpenThings(); len(open) != 0 {
		t.Fatalf("a closed thing is open: %+v", open)
	}
	// Its next Work opens it again.
	third := mustWorkIn(t, store, "Send the itinerary", ThingRef{ID: thing.ID})
	if open, _ := store.OpenThings(); len(open) != 1 || strings.Join(open[0].Open, ",") != third.ID {
		t.Fatalf("open = %+v", open)
	}
	if _, err := store.CloseThing(thing.ID); !errors.Is(err, ErrThingOpen) {
		t.Fatalf("closed over an open Work: %v", err)
	}
	// It outlives a restart.
	again, err := NewStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustThings(t, again); len(got) != 1 || len(got[0].Works) != 3 {
		t.Fatalf("after a restart: %+v", got)
	}
}

func TestAThingWithNoOpenWorkReachesBrain(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	one := mustWorkIn(t, store, "Draft", ThingRef{Name: "The leaflet"})
	id := mustThings(t, store)[0].ID
	two := mustWorkIn(t, store, "Proofread", ThingRef{ID: id})
	alone := mustWorkIn(t, store, "Buy stamps", ThingRef{Name: "Stamps"})
	done := WorkDone
	for _, item := range []Work{one, two, alone} {
		if _, err := service.BrainUpdateWork(item.ID, WorkUpdate{Status: &done}); err != nil {
			t.Fatal(err)
		}
	}
	raiseNoOwner(t, service)
	if got := len(noOwnerLists(t, store)); got != 0 {
		t.Fatalf("listed at once: %d", got)
	}
	clock.advance(thingOpenAfter + time.Minute)
	raiseNoOwner(t, service)
	raiseNoOwner(t, service)
	lists := noOwnerLists(t, store)
	if len(lists) != 1 {
		t.Fatalf("lists = %d", len(lists))
	}
	listed := listedOn(t, store, lists[0])
	if len(listed) != 1 || listed[two.ID].Why != NoOwnerThingOpen && listed[one.ID].Why != NoOwnerThingOpen {
		t.Fatalf("listed = %+v; a thing of one Work ends with it", listed)
	}
	for _, entry := range listed {
		if entry.ThingID != id || entry.Title != "The leaflet" {
			t.Fatalf("entry = %+v", entry)
		}
	}
}

// What the person set stays: Brain neither moves that Work nor renames.
func TestWhatThePersonSetBrainLeaves(t *testing.T) {
	store, service, _ := waitEndFixture(t)
	a := mustWorkIn(t, store, "Paint the door", ThingRef{Name: "The door"})
	b := mustWorkIn(t, store, "Order hinges", ThingRef{Name: "Hinges"})
	door := mustThings(t, store)[0].ID
	if _, err := service.SetWorkShown(b.ID, ShownWith, a.ID); err != nil {
		t.Fatal(err)
	}
	if got := mustThings(t, store); len(got) != 1 || len(got[0].Works) != 2 {
		t.Fatalf("moved by the person: %+v", got)
	}
	if _, err := store.MoveWork(b.ID, ThingRef{Name: "Elsewhere"}, false); !errors.Is(err, ErrThingByPerson) {
		t.Fatalf("Brain moved it back: %v", err)
	}
	if _, err := store.MoveWork(a.ID, ThingRef{Name: "Paint"}, false); err != nil {
		t.Fatalf("Brain cannot move what it placed: %v", err)
	}
	if _, err := store.RenameThing(door, "Front door", true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RenameThing(door, "Door", false); !errors.Is(err, ErrThingByPerson) {
		t.Fatalf("Brain renamed it: %v", err)
	}
	if _, err := service.SetWorkShown(b.ID, ShownWith, ""); err != nil {
		t.Fatal(err)
	}
	things := mustThings(t, store)
	if at := thingOf(things, b.ID); things[at].ID == door || len(things[at].Works) != 1 {
		t.Fatalf("not on its own: %+v", things)
	}
	if _, err := service.SetWorkShown(a.ID, ShownWith, a.ID); err == nil {
		t.Fatal("a Work into itself")
	}
	// The title they give a Work alone in its row is the row's.
	if _, err := service.SetWorkShown(a.ID, ShownTitle, "Blue door"); err != nil {
		t.Fatal(err)
	}
	of := func(id string) Thing {
		things := mustThings(t, store)
		return things[thingOf(things, id)]
	}
	if thing := of(a.ID); thing.Name != "Blue door" || !thing.NameByPerson {
		t.Fatalf("thing = %+v", thing)
	}
	// Cleared, it is Brain's again: the name it had before theirs, and Brain
	// may rename it. Two names of theirs in a row keep Brain's, not the first.
	for _, title := range []string{"The blue door", ""} {
		if _, err := service.SetWorkShown(a.ID, ShownTitle, title); err != nil {
			t.Fatal(err)
		}
	}
	if thing := of(a.ID); thing.Name != "Paint" || thing.NameByPerson {
		t.Fatalf("cleared: %+v", thing)
	}
	if thing, err := store.RenameThing(of(a.ID).ID, "Door paint", false); err != nil || thing.Name != "Door paint" {
		t.Fatalf("Brain renames what it was given back: %+v %v", thing, err)
	}
	// The same from the thing's own page.
	if _, err := service.SetWorkShown(a.ID, ShownThingName, "Ours"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetWorkShown(a.ID, ShownThingName, " "); err != nil {
		t.Fatal(err)
	}
	if thing := of(a.ID); thing.Name != "Door paint" || thing.NameByPerson {
		t.Fatalf("cleared: %+v", thing)
	}
	if _, err := store.RenameThing(of(a.ID).ID, "", false); !errors.Is(err, ErrThingRequired) {
		t.Fatalf("Brain gave no name: %v", err)
	}
}

// Who closes the last open Work decides: the person's close ends the thing,
// Brain's leaves it for Brain to finish. A Work that was called off never
// made a thing one of several.
func TestThePersonsLastCloseEndsTheThing(t *testing.T) {
	for _, kind := range []WorkUserActionKind{WorkUserClose, WorkUserDismiss} {
		store, service, _ := waitEndFixture(t)
		one := mustWorkIn(t, store, "Draft", ThingRef{Name: "The leaflet"})
		id := mustThings(t, store)[0].ID
		two := mustWorkIn(t, store, "Proofread", ThingRef{ID: id})
		three := mustWorkIn(t, store, "Print", ThingRef{ID: id})
		done := WorkDone
		if _, err := service.BrainUpdateWork(one.ID, WorkUpdate{Status: &done}); err != nil {
			t.Fatal(err)
		}
		for index, item := range []Work{two, three} {
			if _, err := service.ActOnWork(WorkUserActionRequest{WorkID: item.ID, Kind: kind}); err != nil {
				t.Fatal(err)
			}
			if open, _ := store.OpenThings(); len(open) != 1-index {
				t.Fatalf("%s: after close %d: %+v", kind, index, open)
			}
		}
	}
	store, service, _ := waitEndFixture(t)
	mustWorkIn(t, store, "Draft", ThingRef{Name: "The leaflet"})
	failed := mustWorkIn(t, store, "Draft again", ThingRef{ID: mustThings(t, store)[0].ID})
	cancelled, done := WorkCancelled, WorkDone
	if _, err := service.BrainUpdateWork(failed.ID, WorkUpdate{Status: &cancelled}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.BrainUpdateWork(mustThings(t, store)[0].Works[0].ID, WorkUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	if open, _ := store.OpenThings(); len(open) != 0 {
		t.Fatalf("one Work and one that never started: %+v", open)
	}
}

// Works from before things are Brain's to sort, asked once and again a day
// later while any is left; what the person had merged is kept as theirs.
// Mewla's own Works are never asked about.
func TestBrainSortsTheWorksFromBeforeThings(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	var ids []string
	for _, title := range []string{"One", "Two", "Three"} {
		item, err := store.CreateWork(Work{Title: title, Objective: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, item.ID)
	}
	if _, _, err := store.EnsureWork(Work{ID: calendarWorkPrefix + "x", Title: "Run", Objective: "run"}); err != nil {
		t.Fatal(err)
	}
	if err := store.updateWorkProgressLocked(ids[1], func(item *Work) (*WorkEvent, bool) {
		item.Shown = &WorkShown{MergedInto: ids[0]}
		return nil, false
	}); err != nil {
		t.Fatal(err)
	}
	asks := func() (out []WorkEvent) {
		items, _ := store.ListWork()
		for _, item := range items {
			if strings.HasPrefix(item.ID, unsortedWorkPrefix) {
				out = append(out, mustWorkEvents(t, store, item.ID)[0])
			}
		}
		return out
	}
	for range 2 {
		if err := service.askToSort(); err != nil {
			t.Fatal(err)
		}
	}
	things := mustThings(t, store)
	if len(things) != 1 || len(things[0].Works) != 2 || !things[0].Works[1].ByPerson {
		t.Fatalf("what the person merged = %+v", things)
	}
	if got := asks(); len(got) != 1 || !strings.HasPrefix(got[0].Summary, "1 open Works belong") || !strings.Contains(got[0].Summary, "mewla brain thing move") {
		t.Fatalf("asked = %+v", got)
	}
	list, err := store.ThingList()
	if err != nil || len(list.Things) != 1 || len(list.Unsorted) != 1 || list.Unsorted[0].WorkID != ids[2] {
		t.Fatalf("list = %+v (%v)", list, err)
	}
	if _, err := store.MoveWork(calendarWorkPrefix+"x", ThingRef{Name: "x"}, false); err == nil {
		t.Fatal("a scheduled run's Work was put in a thing")
	}
	if _, err := store.MoveWork(ids[2], ThingRef{Name: "Third"}, false); err != nil {
		t.Fatal(err)
	}
	clock.advance(48 * time.Hour)
	if err := service.askToSort(); err != nil {
		t.Fatal(err)
	}
	if got := asks(); len(got) != 1 {
		t.Fatalf("asked again with nothing unsorted: %d", len(got))
	}
}

// However Works are grouped, the page has each open one exactly once.
func TestGroupingLosesNoWork(t *testing.T) {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	statuses := []WorkStatus{WorkRunning, WorkWaiting, WorkNeedsInput, WorkOpen}
	for things := 1; things <= 9; things++ {
		snapshot := Snapshot{HeardUntil: now}
		for index := range 24 {
			id := string(rune('a' + index))
			since := now.Add(-time.Duration(index*3) * time.Hour)
			snapshot.CurrentWork = append(snapshot.CurrentWork, CurrentWork{ID: id, Title: id, Status: statuses[index%len(statuses)], AttentionSince: &since})
			if at := index % (things + 1); at < things { // the rest are in none
				for len(snapshot.Things) <= at {
					snapshot.Things = append(snapshot.Things, Thing{ID: "t" + string(rune('0'+len(snapshot.Things))), Name: "thing"})
				}
				snapshot.Things[at].Works = append(snapshot.Things[at].Works, ThingWork{ID: id})
			}
		}
		list := NewWorkList(snapshot, now)
		seen := map[string]int{}
		rows := 0
		for _, section := range [][]WorkRow{list.Needs, list.Fresh, list.Progress, list.Stuck, list.Waiting} {
			for _, row := range section {
				rows++
				if len(row.Works) == 0 {
					seen[row.ID]++
				}
				for _, part := range row.Parts {
					seen[part.ID]++
				}
			}
		}
		if len(seen) != 24 {
			t.Fatalf("%d things: %d of 24 Works on the page", things, len(seen))
		}
		for id, n := range seen {
			if n != 1 {
				t.Fatalf("%d things: Work %s is on the page %d times", things, id, n)
			}
		}
		if alone := 24 / (things + 1); rows != things+alone {
			t.Fatalf("%d things: %d rows, want %d", things, rows, things+alone)
		}
	}
}

// The whole thing's words stand until one of its open Works moves.
func TestAThingsWordsAreOfItsStanding(t *testing.T) {
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	works := []CurrentWork{
		{ID: "a", Status: WorkRunning, WorkerSessions: []WorkWorkerSession{{SessionID: "s", Live: true}}, Shown: &WorkShown{Title: "Walls", Line: "Painting the hall", State: "Painting"}},
		{ID: "b", Status: WorkWaiting, Shown: &WorkShown{Title: "Tiles", Line: "Waiting for the tiles", State: "Waiting"}},
	}
	said := &ThingSaid{Line: "The hall is half painted; the tiles come next", State: "Painting", Of: thingStanding(map[string]WorkStatus{"a": WorkRunning, "b": WorkWaiting})}
	snapshot := Snapshot{Workers: []WorkerRef{{ID: "s", Status: "running", Updated: now}}, CurrentWork: works, HeardUntil: now, Things: []Thing{{ID: "t-1", Name: "The flat", Works: []ThingWork{{ID: "a"}, {ID: "b"}}, Said: said}}}
	if row := NewWorkList(snapshot, now).Progress[0]; row.Title != "The flat" || row.Line != said.Line || row.Thing != "t-1" || len(row.Works) != 2 {
		t.Fatalf("row = %+v", row)
	}
	// A Work waiting for a scheduled run has no row of its own, and still counts:
	// the judge read it too.
	snapshot.CurrentWork[1].Wake = &WorkWake{Kind: WorkWakeCalendarResult}
	if row := NewWorkList(snapshot, now).Progress[0]; row.Line != said.Line || len(row.Works) != 0 {
		t.Fatalf("beside a scheduled run: %+v", row)
	}
	snapshot.CurrentWork[1].Wake = nil
	snapshot.CurrentWork[1].Status = WorkRunning
	if row := NewWorkList(snapshot, now).Progress[0]; row.Line != "Painting the hall" {
		t.Fatalf("words of an earlier standing: %+v", row)
	}
	// The judge reads the others, and nothing for a Work alone in its thing.
	thing := snapshot.Things[0]
	text, standing := thingContext(thing, Work{ID: "a", Status: WorkRunning}, []Work{{ID: "b", Title: "Tiles", Status: WorkWaiting}})
	if !strings.Contains(text, "name: The flat") || !strings.Contains(text, "- Tiles (waiting)") || standing != said.Of {
		t.Fatalf("context = %q, %q", text, standing)
	}
	if text, _ := thingContext(thing, Work{ID: "a"}, []Work{{ID: "b", Title: "Tiles", Status: WorkDone}}); text != "" {
		t.Fatalf("a whole of one open Work was judged: %q", text)
	}
}
