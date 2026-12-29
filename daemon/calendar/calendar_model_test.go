package calendar

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"
	_ "time/tzdata" // the same zone rules on every runner

	"pgregory.net/rapid"
)

// Zones whose rules break naive wall-clock arithmetic: 30-minute DST
// (Lord_Howe), a skipped calendar day (Apia 2011), negative DST (Dublin),
// Ramadan DST suspension (Casablanca), DST at midnight (Havana, Santiago),
// 45-minute offsets (Chatham), half-hour zones (St_Johns, Kolkata).
var calZones = []string{
	"America/New_York", "Europe/London", "Europe/Dublin", "Australia/Lord_Howe", "Pacific/Apia",
	"Africa/Casablanca", "America/Santiago", "America/Havana", "Pacific/Chatham", "America/St_Johns",
	"Asia/Kolkata", "UTC",
}

// TestNextOccurrenceMovesForwardOnTheSameWallClock checks CAL-NEXT-*:
// every repeat is strictly later, keeps the series' local wall clock, keeps
// its weekday (weekly) or a weekday (weekdays), keeps its UTC offset when the
// wall time occurs twice, and skips only days on which the wall time does not
// exist. advanceItem's catch-up loops and Claim's once-per-occurrence rule
// rely on the first; a series that stood still would be refused forever.
func TestNextOccurrenceMovesForwardOnTheSameWallClock(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		zone := rapid.SampledFrom(calZones).Draw(rt, "zone")
		loc, err := time.LoadLocation(zone)
		if err != nil {
			rt.Fatal(err)
		}
		recurrence := rapid.SampledFrom([]Recurrence{RecurrenceDaily, RecurrenceWeekly, RecurrenceWeekdays}).Draw(rt, "recurrence")
		// 2009-2031 covers Apia's skipped day and several rule changes.
		at := time.Unix(rapid.Int64Range(1230768000, 1956528000).Draw(rt, "unix"), 0).In(loc)
		if rapid.Bool().Draw(rt, "round-minute") {
			at = at.Truncate(15 * time.Minute)
		}
		// Generate only real series points: the wall time must exist at at's day.
		next, ok := NextOccurrence(at, recurrence, zone)
		if !ok {
			rt.Fatalf("CAL-NEXT-TOTAL: no next occurrence after %s (%s, %s)", at, recurrence, zone)
		}
		if !next.After(at) {
			rt.Fatalf("CAL-NEXT-FORWARD: %s -> %s (%s, %s)", at, next, recurrence, zone)
		}
		ln := next.In(loc)
		if ln.Hour() != at.Hour() || ln.Minute() != at.Minute() || ln.Second() != at.Second() {
			rt.Fatalf("CAL-NEXT-WALL: %s -> %s (%s, %s)", at, ln, recurrence, zone)
		}
		switch recurrence {
		case RecurrenceWeekly:
			if ln.Weekday() != at.Weekday() {
				rt.Fatalf("CAL-NEXT-WEEKDAY: weekly %s (%s) -> %s (%s)", at, at.Weekday(), ln, ln.Weekday())
			}
		case RecurrenceWeekdays:
			if ln.Weekday() == time.Saturday || ln.Weekday() == time.Sunday {
				rt.Fatalf("CAL-NEXT-WEEKDAY: weekdays series lands on %s", ln)
			}
		}
		// CAL-NEXT-NOSKIP: every calendar day strictly between the two that the
		// series would have used has no such wall time (a DST gap).
		step := 1
		if recurrence == RecurrenceWeekly {
			step = 7
		}
		for d := step; ; d += step {
			day := time.Date(at.Year(), at.Month(), at.Day()+d, 12, 0, 0, 0, loc)
			if !day.Before(time.Date(ln.Year(), ln.Month(), ln.Day(), 0, 0, 0, 0, loc)) {
				break
			}
			if recurrence == RecurrenceWeekdays && (day.Weekday() == time.Saturday || day.Weekday() == time.Sunday) {
				continue
			}
			if len(wallTimeCandidates(day.Year(), day.Month(), day.Day(), at.Hour(), at.Minute(), at.Second(), at.Nanosecond(), loc)) > 0 {
				rt.Fatalf("CAL-NEXT-NOSKIP: %s -> %s skipped %s, where %02d:%02d exists (%s, %s)",
					at, ln, day.Format("2006-01-02"), at.Hour(), at.Minute(), recurrence, zone)
			}
		}
		// CAL-NEXT-OFFSET: when the wall time occurs twice, the series keeps
		// the offset it had.
		_, prevOffset := at.Zone()
		_, nextOffset := ln.Zone()
		for _, c := range wallTimeCandidates(ln.Year(), ln.Month(), ln.Day(), ln.Hour(), ln.Minute(), ln.Second(), ln.Nanosecond(), loc) {
			if _, off := c.Zone(); off == prevOffset && nextOffset != prevOffset {
				rt.Fatalf("CAL-NEXT-OFFSET: %s -> %s although %s keeps the offset", at, ln, c)
			}
		}
	})
}

// TestScheduledActionInvariantsHoldOverRandomHistories drives the real Store
// and Scheduler (with a fake agent runner) through creation, edits, ticks,
// manual runs, launches, results, cancellation and restarts, and checks the
// CAL-* rows of spec/INVARIANTS.md after every step.
//
//	go test ./calendar -run TestScheduledActionInvariants -rapid.checks=5000 -rapid.steps=80
func TestScheduledActionInvariantsHoldOverRandomHistories(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		m := &calModel{t: t, rt: rt, root: t.TempDir()}
		m.now = time.Date(2026, time.March, 7, 8, 50, 0, 0, time.UTC) // before a US DST change
		m.open()
		rt.Repeat(m.actions())
	})
}

var calNY, _ = time.LoadLocation("America/New_York")

type calModel struct {
	t      *testing.T
	rt     *rapid.T
	root   string
	store  *Store
	sched  *Scheduler
	runner *calRunner
	now    time.Time
	ids    []string
	prev   map[string]Item
}

// calRunner launches nothing; the model decides when the "agent" finishes.
type calRunner struct{ fail, unread bool }

func (r *calRunner) RunScheduledAction(_ context.Context, item Item, run Run) (ActionResult, error) {
	if r.fail {
		return ActionResult{}, errString("agent could not start")
	}
	return ActionResult{WorkID: "work-" + run.ID, WorkerSession: "agent-" + run.ID, Launched: true}, nil
}

type errString string

func (e errString) Error() string { return string(e) }

func (m *calModel) open() {
	store, err := NewStore(m.root)
	if err != nil {
		m.rt.Fatalf("CAL-LOAD: reopen: %v", err)
	}
	m.t.Cleanup(func() { _ = store.db.Close() })
	store.now = func() time.Time { return m.now }
	m.runner = &calRunner{}
	sched := NewScheduler(store, m.runner)
	sched.now = func() time.Time { return m.now }
	store.FeedTakes(func() bool { return true })
	sched.FeedWaits(func(Item) bool { return m.runner.unread })
	m.store, m.sched = store, sched
}

func (m *calModel) pick(rt *rapid.T) string {
	if len(m.ids) == 0 {
		rt.Skip("no item")
	}
	return rapid.SampledFrom(m.ids).Draw(rt, "item")
}

func (m *calModel) running(item Item) (Run, bool) {
	for idx := len(item.Runs) - 1; idx >= 0; idx-- {
		if item.Runs[idx].Status == StatusRunning {
			return item.Runs[idx], true
		}
	}
	return Run{}, false
}

func (m *calModel) actions() map[string]func(*rapid.T) {
	return map[string]func(*rapid.T){
		"": func(rt *rapid.T) { m.check("invariants") },
		"create": func(rt *rapid.T) {
			if len(m.ids) >= 3 {
				rt.Skip("enough items")
			}
			due := m.now.Add(time.Duration(rapid.IntRange(-20, 90).Draw(rt, "due-min")) * time.Minute).Truncate(time.Minute).In(calNY)
			rec := rapid.SampledFrom([]Recurrence{RecurrenceNone, RecurrenceDaily, RecurrenceWeekdays}).Draw(rt, "recurrence")
			item, err := m.store.Create(Item{Title: "A", Kind: KindScheduledAction, DueAt: &due, Timezone: "America/New_York",
				Recurrence: rec, ActionInstruction: "do", SourceThreadID: "thread", Results: rapid.SampledFrom([]string{"", ResultsFeed}).Draw(rt, "results")})
			if err != nil {
				rt.Fatalf("create: %v", err)
			}
			m.ids = append(m.ids, item.ID)
			m.check("create")
		},
		"edit": func(rt *rapid.T) {
			id := m.pick(rt)
			item, _ := m.store.Get(id)
			edited := item
			if edited.DueAt != nil {
				due := edited.DueAt.In(calNY)
				edited.DueAt = &due
			}
			edited.ActionInstruction = "do better"
			switch rapid.IntRange(0, 2).Draw(rt, "edit-time") {
			case 0: // keep the time the client shows
			case 1: // move it
				due := m.now.Add(time.Duration(rapid.IntRange(-20, 90).Draw(rt, "due-min")) * time.Minute).Truncate(time.Minute).In(calNY)
				edited.DueAt = &due
			default: // back onto an occurrence that already ran
				if len(item.Runs) == 0 {
					rt.Skip("no run")
				}
				at := rapid.SampledFrom(item.Runs).Draw(rt, "run").ScheduledFor.In(calNY)
				edited.DueAt = &at
			}
			_, err := m.store.Update(edited, item.Revision)
			if err != nil && item.Status != StatusRunning {
				rt.Fatalf("edit: %v", err)
			}
			m.check("edit")
		},
		"cancel": func(rt *rapid.T) {
			id := m.pick(rt)
			_, _ = m.store.Cancel(id, 0)
			m.check("cancel")
		},
		"tick": func(rt *rapid.T) {
			m.runner.fail = rapid.IntRange(0, 4).Draw(rt, "start-fails") == 0
			m.runner.unread = rapid.IntRange(0, 2).Draw(rt, "unread") == 0
			m.sched.Tick(context.Background())
			m.settle()
			m.check("tick")
		},
		"run-now": func(rt *rapid.T) {
			id := m.pick(rt)
			m.runner.fail = rapid.IntRange(0, 4).Draw(rt, "start-fails") == 0
			_, _ = m.sched.RunNow(context.Background(), id)
			m.check("run-now")
		},
		"agent-finishes": func(rt *rapid.T) {
			id := m.pick(rt)
			item, _ := m.store.Get(id)
			run, ok := m.running(item)
			if !ok {
				rt.Skip("nothing running")
			}
			result, failure := "done", ""
			if rapid.Bool().Draw(rt, "failed") {
				result, failure = "", "it broke"
			}
			if _, err := m.store.FinishRun(id, run.ID, result, failure); err != nil {
				rt.Fatalf("finish: %v", err)
			}
			m.check("agent-finishes")
		},
		"clock": func(rt *rapid.T) {
			d := rapid.SampledFrom([]time.Duration{time.Minute, 10 * time.Minute, 20 * time.Minute, 3 * time.Hour, 23 * time.Hour}).Draw(rt, "advance")
			m.now = m.now.Add(d)
			m.check("clock")
		},
		"restart": func(rt *rapid.T) {
			before := m.items()
			_ = m.store.db.Close()
			m.open()
			if after := m.items(); !reflect.DeepEqual(jsonOf(before), jsonOf(after)) {
				rt.Fatalf("CAL-LOAD: restart changed the calendar\nbefore %s\nafter  %s", jsonOf(before), jsonOf(after))
			}
			m.check("restart")
		},
	}
}

// settle waits for the launches a Tick starts in the background: until no
// item is both due and scheduled and nothing is launching, or two seconds,
// after which CAL-DUE-SETTLES reports what stayed.
func (m *calModel) settle() {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		busy := false
		for _, item := range m.store.List() {
			if m.sched.isLaunching(item.ID) || (item.Status == StatusScheduled && !item.NextAt.After(m.now)) {
				busy = true
			}
		}
		if !busy {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func jsonOf(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func (m *calModel) items() map[string]Item {
	out := map[string]Item{}
	for _, item := range m.store.List() {
		out[item.ID] = item
	}
	return out
}

func (m *calModel) check(step string) {
	rt := m.rt
	items := m.items()
	for id, item := range items {
		running := 0
		occurrences := map[int64]bool{}
		for _, run := range item.Runs {
			if run.Status == StatusRunning {
				running++
			}
			// CAL-OCCURRENCE-ONCE: no scheduled occurrence has two runs.
			if !run.Manual {
				key := run.ScheduledFor.UnixNano()
				if occurrences[key] {
					rt.Fatalf("CAL-OCCURRENCE-ONCE (%s): occurrence %s ran twice", step, run.ScheduledFor)
				}
				occurrences[key] = true
			}
		}
		// CAL-ONE-RUNNING and CAL-RUNNING-IFF.
		if running > 1 || (item.Status == StatusRunning) != (running == 1) {
			rt.Fatalf("CAL-RUNNING-IFF (%s): status %s with %d running runs", step, item.Status, running)
		}
		// CAL-SPENT: a scheduled item is never parked on an occurrence that
		// already has a run; Claim would refuse it forever.
		if item.Status == StatusScheduled {
			for _, run := range item.Runs {
				if run.ScheduledFor.Equal(item.NextAt) {
					rt.Fatalf("CAL-SPENT (%s): scheduled at %s, which run %s already claimed", step, item.NextAt, run.ID)
				}
			}
		}
		// CAL-DUE-SETTLES: after a tick nothing due within reach stays
		// scheduled: it runs, fails as missed, or moves on.
		if step == "tick" && item.Status == StatusScheduled && !item.NextAt.After(m.now) {
			rt.Fatalf("CAL-DUE-SETTLES: due %s still scheduled after a tick at %s", item.NextAt, m.now)
		}
		prev, seen := m.prev[id]
		if !seen {
			continue
		}
		// CAL-RUNS-APPEND: runs are only added; a finished run never changes.
		if len(item.Runs) < len(prev.Runs) {
			rt.Fatalf("CAL-RUNS-APPEND (%s): runs shrank", step)
		}
		for idx, before := range prev.Runs {
			after := item.Runs[idx]
			if before.ID != after.ID || (before.Status != StatusRunning && jsonOf(before) != jsonOf(after)) {
				rt.Fatalf("CAL-RUNS-APPEND (%s): finished run changed\nwas %+v\nnow %+v", step, before, after)
			}
		}
		// CAL-REVISION: the revision never goes back.
		if item.Revision < prev.Revision {
			rt.Fatalf("CAL-REVISION (%s): %d -> %d", step, prev.Revision, item.Revision)
		}
		// CAL-CANCELLED-FINAL: nothing but an edit leaves cancelled.
		if prev.Status == StatusCancelled && item.Status != StatusCancelled && step != "edit" {
			rt.Fatalf("CAL-CANCELLED-FINAL (%s): cancelled item became %s", step, item.Status)
		}
	}
	m.prev = items
}

func TestWithRunsFollowingWorkDropsNeedsYouOfAClosedWork(t *testing.T) {
	needs := Run{ID: "needs", Status: StatusCompleted, Outcome: RunOutcomeNeedsYou}
	open := Run{ID: "open", Status: StatusCompleted, Outcome: RunOutcomeNeedsYou}
	failed := Run{ID: "failed", Status: StatusCompleted, Outcome: RunOutcomeFailed}
	item := Item{ID: "item", Runs: []Run{needs, open, failed}}
	got := WithRunsFollowingWork(item, func(_, runID string) bool { return runID == "open" })
	if got.Runs[0].Outcome != "" || got.Runs[1].Outcome != RunOutcomeNeedsYou || got.Runs[2].Outcome != RunOutcomeFailed {
		t.Fatalf("only a closed Work's needs_you is dropped: %+v", got.Runs)
	}
	if item.Runs[0].Outcome != RunOutcomeNeedsYou {
		t.Fatal("the item's own runs must not be rewritten")
	}
	if same := WithRunsFollowingWork(item, nil); same.Runs[0].Outcome != RunOutcomeNeedsYou {
		t.Fatal("with no way to ask, the item reads as stored")
	}
	if !HasNeedsYouRun(item) || HasNeedsYouRun(Item{Runs: []Run{failed}}) {
		t.Fatal("HasNeedsYouRun")
	}
}
