package brain

import (
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/work"
)

// The line a person has read stays word for word while nothing moved: a judge
// that says it still holds changes neither the line nor the word, whatever it
// wrote beside.
func TestALineThatStillHoldsIsNotReworded(t *testing.T) {
	base := `"title":"Login page","next":"","project":"","measurable":true,"reason":"","outcomes":[{"id":"fix","text":"Fix merged","weight":1,"state":"doing"}]`
	f := newProgressJudgeFixture(t,
		`{"line":"The fix is written; its tests are running","word":"Testing","same":false,`+base+`}`,
		`{"line":"Tests run on the written fix","word":"In tests","same":true,`+base+`}`,
		`{"line":"The fix is merged; the release comes next","word":"Releasing","same":false,`+base+`}`)
	f.judgeNow(t, "tests started")
	if got := f.work(t).Shown; got.Line != "The fix is written; its tests are running" || got.State != "Testing" {
		t.Fatalf("first reading = %#v", got)
	}
	changed := f.work(t).Shown.ChangedAt
	f.judgeNow(t, "still testing")
	if prompt := f.model.prompts[1]; !strings.Contains(prompt, "line: The fix is written; its tests are running\nword: Testing\n") {
		t.Fatalf("the judge is not shown the line and word to keep:\n%s", prompt)
	}
	got := f.work(t).Shown
	if got.Line != "The fix is written; its tests are running" || got.State != "Testing" || !got.ChangedAt.Equal(changed) || len(got.SoFar) != 1 {
		t.Fatalf("reworded with nothing moved: %#v", got)
	}
	f.judgeNow(t, "merged")
	if got := f.work(t).Shown; got.Line != "The fix is merged; the release comes next" || got.State != "Releasing" {
		t.Fatalf("news did not reach the line: %#v", got)
	}
}

// "Still holds" is taken only for a line of the present format, written while
// the Work stood as it does now.
func TestOnlyALineOfThePresentStandingCanStillHold(t *testing.T) {
	good := WorkShown{Title: "Parcel", Line: "Waiting for the courier", State: "Waiting", Status: "waiting", Format: shownFormat}
	if !stillHolds(&good, "waiting") {
		t.Fatal("a line of the present standing cannot be kept")
	}
	noWord, old := good, good
	noWord.State, old.Format = "", shownFormat-1
	for name, shown := range map[string]*WorkShown{"none": nil, "no word": &noWord, "an older format": &old} {
		if stillHolds(shown, "waiting") {
			t.Fatalf("%s was kept", name)
		}
	}
	if stillHolds(&good, "running") {
		t.Fatal("the line of a wait was kept once the Work runs")
	}
	// One that may not be kept is not shown to the judge, which copies it.
	now := time.Now()
	kept := buildShownContext(Work{Status: WorkWaiting, Shown: &good}, nil, nil, now, "")
	stale := buildShownContext(Work{Status: WorkWaiting, Shown: &old}, nil, nil, now, "")
	if !strings.Contains(kept, "line: "+good.Line+"\nword: "+good.State+"\n") || strings.Contains(stale, good.Line) {
		t.Fatalf("shown to the judge: kept %q, stale %q", kept, stale)
	}
}

func judgedUnasked(t *testing.T, store *Store, workID, unasked string, at time.Time) {
	t.Helper()
	if err := store.applyWorkProgress(workID, progressVerdict{Measurable: true, WaitingOnPerson: unasked}, false, nil, 0, at); err != nil {
		t.Fatal(err)
	}
}

// A Work that waits on the person with nobody asking them goes to Brain once,
// though its wait (a time) owns it.
func TestAWorkWaitingOnThePersonUnaskedReachesBrainOnce(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	until := clock.now.Add(72 * time.Hour)
	item := parkedWork(t, store, service, "Move the domain", "the transfer code", &until)
	raiseNoOwner(t, service)
	if got := len(noOwnerLists(t, store)); got != 0 {
		t.Fatalf("a Work with an owner was listed: %d", got)
	}
	judgedUnasked(t, store, item.ID, `Send the transfer code from their registrar.`, clock.now)
	raiseNoOwner(t, service)
	lists := noOwnerLists(t, store)
	if len(lists) != 1 {
		t.Fatalf("lists = %d", len(lists))
	}
	entry := listedOn(t, store, lists[0])[item.ID]
	if entry.Why != NoOwnerUnasked || len(entry.Unmet) != 1 || !strings.HasPrefix(entry.Unmet[0], "Send the transfer code") {
		t.Fatalf("entry = %+v", entry)
	}
	// Said in other words it is the same wait.
	judgedUnasked(t, store, item.ID, "Give Brain the code for the transfer.", clock.now)
	if entry, ok := service.ownerless(mustWork(t, store, item.ID), clock.now); ok {
		t.Fatalf("listed again: %+v", entry)
	}
	// Once it no longer waits on them, the next wait is a new one.
	judgedUnasked(t, store, item.ID, "", clock.now)
	judgedUnasked(t, store, item.ID, "Approve the new price.", clock.now)
	if entry, ok := service.ownerless(mustWork(t, store, item.ID), clock.now); !ok || entry.Why != NoOwnerUnasked {
		t.Fatalf("the next wait was not listed: %+v %v", entry, ok)
	}
	// Asked, it is the person's.
	question := "Is the new price fine?"
	if _, err := service.BrainUpdateWork(item.ID, WorkUpdate{Question: &question}); err != nil {
		t.Fatal(err)
	}
	if entry, ok := service.ownerless(mustWork(t, store, item.ID), clock.now); ok {
		t.Fatalf("an asked Work was listed: %+v", entry)
	}
	// A judge's word for nothing is nothing, and a closed Work has leftovers instead.
	plain := parkedWork(t, store, service, "Pick a font", "the designer", &until)
	judgedUnasked(t, store, plain.ID, `""`, clock.now)
	if got := mustWork(t, store, plain.ID); got.Unowned != nil && got.Unowned.Unasked != "" {
		t.Fatalf("a placeholder was kept: %+v", got.Unowned)
	}
}

func mustWork(t *testing.T, store *Store, id string) Work {
	t.Helper()
	item, err := store.Work(id)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// What is listed once is carried by the list that replaces an unread one.
func TestAnUnreadListsOnceOnlyEntriesAreCarried(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	until := clock.now.Add(72 * time.Hour)
	item := parkedWork(t, store, service, "Move the domain", "the transfer code", &until)
	judgedUnasked(t, store, item.ID, "Send the transfer code.", clock.now)
	raiseNoOwner(t, service)
	soon := clock.now.Add(time.Hour)
	other := parkedWork(t, store, service, "Docs check", "the docs", &soon)
	clock.advance(2 * time.Hour)
	raiseNoOwner(t, service)
	for _, list := range noOwnerLists(t, store) {
		if list.Status == WorkCancelled {
			continue
		}
		listed := listedOn(t, store, list)
		if listed[item.ID].Why != NoOwnerUnasked || listed[other.ID].Why != NoOwnerWaitEnded {
			t.Fatalf("the newer list = %+v", listed)
		}
		return
	}
	t.Fatal("no open list")
}

// Why Brain does not ask is told to the judge, however many events came after,
// and the wait Brain named is never said to be somebody else's.
func TestTheJudgeReadsWhyThePersonIsNotAsked(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	item := Work{ID: "w", Title: "t", Objective: "o", Status: WorkWaiting, WaitFor: "the owner's transfer code", CreatedAt: now.Add(-time.Hour), Wake: &WorkWake{Kind: WorkWakeNamed}}
	events := []WorkEvent{{WorkID: "w", Kind: askKeptKind, Summary: "They said they will do it after the holidays", CreatedAt: now.Add(-50 * time.Minute)}}
	for i := 0; i < 12; i++ {
		events = append(events, WorkEvent{WorkID: "w", Kind: "note", Summary: "later", CreatedAt: now.Add(-40 * time.Minute)})
	}
	brief, _ := buildProgressBrief(item, work.CodexConversation{}, nil, events, nil, now)
	if !strings.Contains(brief, "## Why Brain does not ask the person\nThey said they will do it after the holidays\n") {
		t.Fatalf("the reason did not reach the judge:\n%s", brief)
	}
	if standing := workStanding(item, now); strings.Contains(standing, "not on the person") || !strings.Contains(standing, "the owner's transfer code") {
		t.Fatalf("standing = %s", standing)
	}
}

// A firing Brain read and left with no conclusion for a day comes to Brain,
// once a day, until Brain says what came of it.
func TestAFiringBrainLeftForADayReachesBrain(t *testing.T) {
	store, service, item := endedHandlingFixture(t, &fakeJudge{})
	service.SetStandingWork(func(id string) bool { return id == item.ID })
	watch := TriggerWatch{ID: "trg-shop", Title: "shop status", WorkID: item.ID}
	service.SetTriggerWatches(func() []TriggerWatch { return []TriggerWatch{watch} })
	now := service.nowUTC()
	if entry, ok := service.ownerless(mustWork(t, store, item.ID), now); ok {
		t.Fatalf("listed at once: %+v", entry)
	}
	later := now.Add(StuckAfter + time.Hour)
	entry, ok := service.ownerless(mustWork(t, store, item.ID), later)
	if !ok || entry.Why != NoOwnerTriggerUnsettled || entry.TriggerID != "trg-shop" || !strings.Contains(entry.Unmet[0], "nothing says what came of it") {
		t.Fatalf("a firing left for a day = %+v %v", entry, ok)
	}
	watch.Paused = true
	if entry, ok := service.ownerless(mustWork(t, store, item.ID), later); ok {
		t.Fatalf("a paused Trigger was listed: %+v", entry)
	}
	watch.Paused = false
	waiting, wait := WorkWaiting, "the next firing"
	if _, err := service.BrainUpdateWork(item.ID, WorkUpdate{Status: &waiting, WaitFor: &wait}); err != nil {
		t.Fatal(err)
	}
	if entry, ok := service.ownerless(mustWork(t, store, item.ID), later); ok {
		t.Fatalf("a settled firing was listed: %+v", entry)
	}
}
