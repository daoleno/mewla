package brain

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/watcher"
	"pgregory.net/rapid"
)

// readings is everything the Store tells about its Works, Turns and Sessions.
func readings(t *rapid.T, store *Store, sessions []string, turns []omTurn, works []string) []string {
	var out []string
	say := func(what string, values ...any) {
		raw, err := json.Marshal(values)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, what+" "+string(raw))
	}
	service := NewService(store, nil, nil)
	service.now = store.now
	live := []WorkerRef{{ID: sessions[0], Name: "a", Delegated: true, Status: "running"}}
	var consumers []watcher.ProcessConsumer
	for _, id := range sessions {
		turn, found, err := store.Turn(id)
		say("current turn "+id, turn, found, fmt.Sprint(err))
		mark, found := store.workerTurnOf(id)
		say("worker's turn "+id, mark.TurnID, mark.WorkID, found, store.currentTurnWork(id))
		item, found, err := store.WorkByAttemptSession(id)
		say("work by session "+id, item, found, fmt.Sprint(err))
		consumers = append(consumers, watcher.ProcessConsumer{WorkerID: id, Owner: "worker"})
	}
	for _, turn := range turns {
		snapshot, found, err := store.TurnByID(turn.sessionID, turn.id)
		say("turn "+turn.id, snapshot, found, fmt.Sprint(err))
		workID, found := store.TurnWorkID(turn.sessionID, turn.id)
		lost, open := store.lossWorkID(turn.sessionID, turn.id)
		say("turn's work "+turn.id, workID, found, lost, open)
	}
	for _, id := range works {
		events, err := store.ListWorkEvents(id)
		say("events "+id, events, fmt.Sprint(err))
		for _, event := range events {
			one, found, err := store.WorkEvent(event.ID)
			say("event", one, found, fmt.Sprint(err))
		}
		detail, err := store.WorkDetail(id, live)
		say("page "+id, detail, fmt.Sprint(err))
		thread, err := store.workThreadSourcesOf(id)
		say("thread "+id, thread.events, thread.brain, fmt.Sprint(err))
	}
	for _, after := range []uint64{0, 3, store.presentation.NextEventSequence - 1} {
		events, err := store.WorkEventsAfter(after)
		say("events after", after, events, fmt.Sprint(err))
	}
	inventory, err := store.ProjectWorkInventory(live)
	say("inventory", inventory, fmt.Sprint(err))
	results, err := store.WorkResultLifecycles(works)
	say("results", results, fmt.Sprint(err))
	owed, err := store.CompletedOwnedTurns("")
	say("owed", owed, fmt.Sprint(err))
	about, queued, running, err := service.ResourceWorkContext(consumers)
	say("processes", about, queued, running, fmt.Sprint(err))
	store.mu.Lock()
	defer store.mu.Unlock()
	say("the person's messages", lastPersonMessages(&store.presentation))
	known := store.hostTurnsLocked()
	on := map[string][]string{}
	for id, spans := range known.on {
		for _, one := range spans {
			on[id] = append(on[id], fmt.Sprint(one.start, one.end))
		}
		slices.Sort(on[id])
	}
	failed := map[string][]string{}
	for id, times := range known.failed {
		for _, at := range times {
			failed[id] = append(failed[id], at.String())
		}
		slices.Sort(failed[id])
	}
	say("chat", fmt.Sprint(known.list), known.closed, failed, on)
	places := &chatPlaces{s: store, known: known, opens: map[string]*Work{}, goes: map[int]bool{}, waiting: -1}
	facts := map[string]*cardFacts{}
	for index := range store.presentation.BrainWork {
		facts[store.presentation.BrainWork[index].ID] = &cardFacts{work: &store.presentation.BrainWork[index]}
	}
	places.readCardFacts(facts)
	for _, id := range works {
		about := facts[id]
		say("card "+id, about.closed, about.wrote, about.answered, about.results)
		for _, until := range append(slices.Clone(about.results), store.nowUTC()) {
			card, found := places.resultCard(about, until)
			say("card then "+id, until, card, found)
		}
	}
	return out
}

// withEverything runs read on the Store as it would be with no Work at rest.
func withEverything(t *rapid.T, store *Store, read func()) {
	everything, _, err := readPresentationImage(store.db)
	if err != nil {
		t.Fatal(err)
	}
	swap := func(image presentationDatabase) presentationDatabase {
		store.mu.Lock()
		defer store.mu.Unlock()
		was := store.presentation
		store.presentation = image
		store.presentationSeq++
		store.turnCache, store.hostTurns, store.aliasSnapshotSet = turnReadCache{}, hostTurns{}, false
		return was
	}
	rests := swap(everything)
	defer swap(rests)
	read()
	// What is in memory is what the database has.
	for _, event := range rests.BrainWorkEvents {
		if stored, ok := workEventByID(everything.BrainWorkEvents, event.ID); !ok || !reflect.DeepEqual(stored, event) {
			t.Fatalf("event %s in memory is %+v, in the database %+v", event.ID, event, stored)
		}
	}
	for _, turn := range rests.BrainTurns {
		if at := everything.turnIndexOf(turn.SessionID, turn.TurnID); at < 0 || !reflect.DeepEqual(everything.BrainTurns[at], turn) {
			t.Fatalf("Turn %s in memory is not the database's", turn.TurnID)
		}
	}
	marks := 0
	rests.eachTurn(func(turnMark) { marks++ })
	if marks != len(everything.BrainTurns) {
		t.Fatalf("%d Turns are known, the database has %d", marks, len(everything.BrainTurns))
	}
}

// Whatever happened to Brain's Works, nobody can tell from what the Store says
// which of them are in memory.
func TestPropAReadDoesNotDependOnWhatRests(t *testing.T) {
	seen := map[string]int{}
	rapid.Check(t, func(rt *rapid.T) {
		m := newOwnerModel(t, rt)
		defer func() { m.store.Close() }()
		actions := m.actions()
		check := actions[""]
		actions[""] = func(rt *rapid.T) {
			check(rt)
			is := readings(rt, m.store, omSessions, m.turns, m.works)
			withEverything(rt, m.store, func() {
				was := readings(rt, m.store, omSessions, m.turns, m.works)
				for index := range was {
					if index >= len(is) || is[index] != was[index] {
						rt.Fatalf("reads otherwise with Works at rest:\n%s\nwith all in memory:\n%s", is[min(index, len(is)-1)], was[index])
					}
				}
			})
			if m.store.presentation.resting != nil {
				seen["at rest"]++
			}
		}
		work := func(rt *rapid.T) string { return rapid.SampledFrom(m.works).Draw(rt, "work") }
		actions["new"] = func(rt *rapid.T) {
			if len(m.works) >= 5 {
				rt.Skip("enough")
			}
			item, err := m.store.CreateWork(Work{Title: fmt.Sprintf("work %d", len(m.works)), Objective: "model", CompletionPolicy: CompletionBounded})
			if err != nil {
				rt.Fatal(err)
			}
			m.works = append(m.works, item.ID)
		}
		actions["close"] = func(rt *rapid.T) {
			done := rapid.SampledFrom([]WorkStatus{WorkDone, WorkCancelled}).Draw(rt, "how")
			m.tick()
			_, _ = m.store.UpdateWork(work(rt), WorkUpdate{Status: &done})
		}
		actions["reopen"] = func(rt *rapid.T) {
			id := work(rt)
			m.store.presentation.eachTurn(func(turn turnMark) {
				if turn.WorkID == id && !turn.HostHandling && !watcher.TurnTerminal(turn.Status) {
					rt.Skip("refused (TestReopeningUnderARunningTurnDoesNotDependOnWhatRests)")
				}
			})
			m.tick()
			if reopened, err := m.store.ReopenWorkForPerson(id, "more"); err != nil {
				rt.Fatal(err)
			} else if reopened {
				seen["reopened"]++
			}
		}
		actions["tear down"] = func(rt *rapid.T) {
			owed, err := m.store.CompletedOwnedTurns("")
			if err != nil {
				rt.Fatal(err)
			}
			var turns []watcher.TurnSnapshot
			for _, turn := range owed {
				turns = append(turns, turn.TurnSnapshot)
			}
			if err := m.store.MarkTurnsReclaimed(turns); err != nil {
				rt.Fatal(err)
			}
		}
		actions["event"] = func(rt *rapid.T) {
			id, session := work(rt), rapid.SampledFrom(omSessions).Draw(rt, "session")
			m.seq++
			event := WorkEvent{WorkID: id, DedupeKey: fmt.Sprint("e", rapid.IntRange(0, 12).Draw(rt, "key")), Summary: "s", CreatedAt: m.tick()}
			event.Kind = rapid.SampledFrom([]string{"note", personMessageKind, "user.replied", "brain.work_closed", "turn_failed"}).Draw(rt, "kind")
			switch event.Kind {
			case "user.replied":
				event.DetailsJSON = rapid.SampledFrom([]string{"", `{"question":"which?"}`}).Draw(rt, "details")
			case personMessageKind, "turn_failed":
				event.PayloadRef = "session:" + session
			}
			rested := m.store.presentation.resting.of(id) != nil
			var err error
			if rapid.Bool().Draw(rt, "audit") {
				_, err = m.store.appendWorkAuditEvent(event)
			} else {
				_, _, err = m.store.AppendWorkEvent(event)
			}
			if err != nil {
				rt.Fatal(err)
			}
			if rested {
				seen["written at rest"]++
			}
		}
		actions["row"] = func(rt *rapid.T) {
			if err := m.store.updateWorkProgressLocked(work(rt), func(item *Work) (*WorkEvent, bool) {
				item.ContextRef = fmt.Sprint("row ", m.seq)
				return nil, false
			}); err != nil {
				rt.Fatal(err)
			}
		}
		rt.Repeat(actions)
	})
	t.Logf("seen: %+v", seen)
	if restAtOnce && (seen["at rest"] == 0 || seen["written at rest"] == 0 || seen["reopened"] == 0) {
		t.Fatalf("the runs were not about Works at rest: %+v", seen)
	}
}

// restingFixture is a Store with an open Work and a closed one that rests.
func restingFixture(t *testing.T) (store *Store, open, closed Work) {
	t.Helper()
	was := restAtOnce
	restAtOnce = true
	t.Cleanup(func() { restAtOnce = was })
	store, _, _ = ledgerTestStore(t)
	closed = store.presentation.BrainWork[0]
	done := WorkDone
	if _, err := store.UpdateWork(closed.ID, WorkUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.AppendWorkEvent(WorkEvent{WorkID: closed.ID, Kind: "note", DedupeKey: "note", Summary: "Said once."}); err != nil {
		t.Fatal(err)
	}
	if store.presentation.resting.of(closed.ID) == nil {
		t.Fatal("the closed Work does not rest")
	}
	open, err := store.CreateWork(Work{Title: "Open", Objective: "Stays"})
	if err != nil {
		t.Fatal(err)
	}
	return store, open, closed
}

// A writer that forgets that a Work rests is told so, and changes nothing.
func TestAWriteToARestingWorkThatWasNotReadIsRefused(t *testing.T) {
	store, open, closed := restingFixture(t)
	before, _ := storeImage(t, store)
	stored := mustWorkEvents(t, store, closed.ID)[0]
	store.mu.Lock()
	now := store.nowUTC()
	for name, write := range map[string]func(*presentationDatabase){
		"its row": func(d *presentationDatabase) { d.BrainWork[workIndex(d.BrainWork, closed.ID)].Title = "Other" },
		"a new event": func(d *presentationDatabase) {
			d.NextEventSequence++
			d.BrainWorkEvents = append(d.BrainWorkEvents, WorkEvent{ID: "new", WorkID: closed.ID, Kind: "note", DedupeKey: "new",
				CreatedAt: now, Sequence: d.NextEventSequence, WorkRevision: 1})
		},
		"a new Turn": func(d *presentationDatabase) {
			d.BrainTurns = append(d.BrainTurns, TurnRecord{SessionID: "s", TurnID: "new", WorkID: closed.ID, Status: watcher.TurnDone,
				AcceptedAt: now, SettledAt: &now, UpdatedAt: now, Facts: []TurnFactRecord{}})
		},
		"one of its events, for another Work": func(d *presentationDatabase) {
			d.NextEventSequence++
			d.BrainWorkEvents = append(d.BrainWorkEvents, WorkEvent{ID: stored.ID, WorkID: open.ID, Kind: "note", DedupeKey: "new",
				CreatedAt: now, Sequence: d.NextEventSequence, WorkRevision: 1})
		},
	} {
		database, err := store.loadPresentationLocked()
		if err != nil {
			t.Error(err)
			break
		}
		write(&database)
		if err := store.persistPresentationLocked(database); err == nil || !errors.Is(err, errWorkResting) && !strings.Contains(err.Error(), "UNIQUE") {
			t.Errorf("%s was written over a Work at rest: %v", name, err)
		}
	}
	store.mu.Unlock()
	if after, _ := storeImage(t, store); string(after) != string(before) {
		t.Fatal("a refused write changed the database")
	}
}

// The committed history never loses a row.
func TestACommitThatLostRowsIsRefused(t *testing.T) {
	store, open, _ := restingFixture(t)
	if _, _, err := store.AppendWorkEvent(WorkEvent{WorkID: open.ID, Kind: "note", DedupeKey: "note", Summary: "Kept."}); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	database, err := store.loadPresentationLocked()
	if err != nil {
		t.Fatal(err)
	}
	if len(database.BrainWorkEvents) == 0 {
		t.Fatal("no event in memory")
	}
	database.BrainWorkEvents = nil
	if err := store.persistPresentationLocked(database); err == nil {
		t.Fatal("a commit without the events went through")
	}
}

func TestAWorkRestsAWeekAfterItClosed(t *testing.T) {
	was := restAtOnce
	restAtOnce = false
	t.Cleanup(func() { restAtOnce = was })
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return clock }
	item, err := store.CreateWork(Work{Title: "Rests", Objective: "A week from now", CompletionPolicy: CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	sessionID, turnID := "mewla-worker-test:@1", "turn-1"
	sent := delegatedSubmissionCandidate(item.ID, sessionID, turnID, "Do it.", clock)
	sent.SignalProtocol = true
	if _, _, err := store.PrepareInputAdmission(sent); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Minute)
	if result, err := store.ApplyDelegatedTurnProgress(watcher.TurnFact{SessionID: sessionID, TurnID: turnID, Class: watcher.EvidenceControl,
		Kind: "done", SourceID: "control", At: clock, Summary: "Finished."}); err != nil || !result.Matched {
		t.Fatalf("report: %+v, %v", result, err)
	}
	done := WorkDone
	if _, err := store.UpdateWork(item.ID, WorkUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	owed, err := store.CompletedOwnedTurns("")
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range owed {
		if err := store.MarkTurnsReclaimed([]watcher.TurnSnapshot{turn.TurnSnapshot}); err != nil {
			t.Fatal(err)
		}
	}
	sweep := func(after time.Duration) bool {
		t.Helper()
		clock = clock.Add(after)
		if err := store.SweepLifecycle(); err != nil {
			t.Fatal(err)
		}
		return store.presentation.resting.of(item.ID) != nil
	}
	if sweep(restAfter - 2*time.Hour) {
		t.Fatal("the Work rests before its week is over")
	}
	if !sweep(2 * time.Hour) {
		t.Fatal("the Work does not rest after a week")
	}
	if len(store.presentation.BrainTurns) != 0 {
		t.Fatalf("%d Turns of a resting Work stay in memory", len(store.presentation.BrainTurns))
	}
	// A look leaves it at rest; the person's follow-up brings it back whole.
	if turn, found, err := store.TurnByID(sessionID, turnID); err != nil || !found || turn.TurnID != turnID {
		t.Fatalf("its Turn: %+v, %v, %v", turn, found, err)
	}
	if store.presentation.resting.of(item.ID) == nil {
		t.Fatal("a read woke the Work")
	}
	if reopened, err := store.ReopenWorkForPerson(item.ID, "more"); err != nil || !reopened {
		t.Fatalf("reopen: %v, %v", reopened, err)
	}
	if store.presentation.resting.of(item.ID) != nil || len(store.presentation.BrainTurns) != 1 {
		t.Fatal("the reopened Work is not whole in memory")
	}
	// So does a start, and it changes nothing of what is stored.
	if _, err := store.UpdateWork(item.ID, WorkUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	stored, _ := storeImage(t, store)
	reopened, err := NewStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.presentation.resting.of(item.ID) == nil {
		t.Fatal("a start read a Work that may rest into memory")
	}
	if again, _ := storeImage(t, reopened); string(again) != string(stored) {
		t.Fatal("a start changed what is stored")
	}
}

// A closed Work whose Worker is not torn down yet stays: the cleanup finds it
// in memory (CompletedOwnedTurns).
func TestAWorkWithItsWorkerStillThereDoesNotRest(t *testing.T) {
	item := Work{ID: "w", Status: WorkDone}
	turn := turnMark{SessionID: "s", TurnID: "1", WorkID: "w", SignalProtocol: true}
	for reclaimed, stays := range map[bool]bool{false: true, true: false} {
		turn.Reclaimed = reclaimed
		candidates := map[string]*restingWork{item.ID: {turns: []turnMark{turn}}}
		keepInMemory(candidates, map[string]turnMark{}, map[string]turnMark{"s": turn})
		if (candidates["w"] == nil) != stays {
			t.Errorf("reclaimed %v: stays %v", reclaimed, candidates["w"] == nil)
		}
	}
}

// A follow-up on a Work that was closed under a running Turn is refused, and it
// is refused alike whether the Work rests: reopened, it would have a running
// Turn whose Session it does not own.
func TestReopeningUnderARunningTurnDoesNotDependOnWhatRests(t *testing.T) {
	was := restAtOnce
	t.Cleanup(func() { restAtOnce = was })
	said := map[bool]string{}
	for _, rests := range []bool{false, true} {
		restAtOnce = rests
		store, _, _ := ledgerTestStore(t)
		item, done := store.presentation.BrainWork[0], WorkDone
		if _, err := store.UpdateWork(item.ID, WorkUpdate{Status: &done}); err != nil {
			t.Fatal(err)
		}
		if (store.presentation.resting.of(item.ID) != nil) != rests {
			t.Fatalf("rests: %v, want %v", !rests, rests)
		}
		reopened, err := store.ReopenWorkForPerson(item.ID, "more")
		said[rests] = strings.ReplaceAll(fmt.Sprint(reopened, " ", err), item.ID, "it")
	}
	if said[true] != said[false] {
		t.Fatalf("at rest: %s\nin memory: %s", said[true], said[false])
	}
	t.Log(said[true])
}
