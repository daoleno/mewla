package brain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// 12-08: Brain handled two Triggers' firings with the disposition complete
// ("this firing is handled") and closed their standing Works; every later
// firing was recorded as history on a closed Work and never reached Brain
// (the PR loop for 2 days, the release watch for 20 hours). A Trigger's Work
// refuses every terminal transition while the Trigger exists.
func TestATriggersWorkRefusesEveryTerminalTransition(t *testing.T) {
	store, service, item, claimed := hostHandlingFixture(t)
	service.SetStandingWork(func(id string) bool { return id == item.ID })
	lease := requireReviewDelivered(t, store, item.ID)
	current, _ := store.Work(item.ID)
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrStandingWork) || !strings.Contains(err.Error(), "continue") || !strings.Contains(err.Error(), "mewla trigger delete") {
			t.Fatalf("%s = %v, want the Trigger refusal that names continue and trigger delete", what, err)
		}
	}

	for _, disposition := range []WorkDisposition{WorkDispositionComplete, WorkDispositionCancel} {
		_, _, err := service.ResolveWorkReview(WorkReviewDispositionRequest{
			WorkID: item.ID, HandlingID: claimed.HandlingID, ProviderTurnID: claimed.ProviderTurnID,
			ExpectedWorkRevision: lease.DeliveryWorkRevision, Disposition: disposition, Summary: "handled",
		})
		refused("resolve "+string(disposition), err)
	}
	for _, status := range []WorkStatus{WorkDone, WorkCancelled} {
		status := status
		_, err := service.BrainUpdateWork(item.ID, WorkUpdate{Status: &status})
		refused("work update -status "+string(status), err)
		_, err = service.UpdateWork(item.ID, WorkUpdate{Status: &status})
		refused("update "+string(status), err)
		_, err = service.CloseWork(WorkCloseRequest{WorkID: item.ID, ExpectedRevision: current.Revision, Status: status, Actor: "brain", Reason: "handled"})
		refused("close "+string(status), err)
	}
	_, err := service.ActOnWork(WorkUserActionRequest{WorkID: item.ID, Kind: WorkUserClose})
	refused("the person's close", err)
	_, err = service.ActOnWork(WorkUserActionRequest{WorkID: item.ID, Kind: WorkUserDismiss})
	refused("the person's dismiss", err)

	if after, _ := store.Work(item.ID); after.Status == WorkDone || after.Status == WorkCancelled {
		t.Fatalf("the Work closed anyway: %s", after.Status)
	}
	if live, ok, err := store.LiveReviewHandling(item.ID); err != nil || !ok {
		t.Fatalf("the refusals ended Brain's handling: %+v %v %v", live, ok, err)
	}

	// The firing is handled with continue.
	if _, _, err := service.ResolveWorkReview(WorkReviewDispositionRequest{
		WorkID: item.ID, HandlingID: claimed.HandlingID, ProviderTurnID: claimed.ProviderTurnID,
		ExpectedWorkRevision: lease.DeliveryWorkRevision, Disposition: WorkDispositionContinue, Summary: "dispatched v0.4.61",
	}); err != nil {
		t.Fatalf("continue: %v", err)
	}
	// Deleting the Trigger first lets its Work close (trigger delete).
	service.SetStandingWork(func(string) bool { return false })
	after, _ := store.Work(item.ID)
	if _, err := service.CloseWork(WorkCloseRequest{WorkID: item.ID, ExpectedRevision: after.Revision, Status: WorkCancelled, Actor: "trigger", Reason: "Trigger deleted"}); err != nil {
		t.Fatalf("closing the Work of a deleted Trigger: %v", err)
	}
}

func closedWork(t *testing.T, service *Service, store *Store, title string, status WorkStatus) Work {
	t.Helper()
	item, err := store.CreateWork(Work{Title: title, Objective: "standing", CompletionPolicy: CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CloseWork(WorkCloseRequest{WorkID: item.ID, ExpectedRevision: item.Revision, Status: status, Actor: "brain", Reason: "closed before the guard"}); err != nil {
		t.Fatal(err)
	}
	item, _ = store.Work(item.ID)
	return item
}

// A Trigger whose Work is already closed (made so by an older daemon, or
// cancelled behind it) reaches Brain on the no-owner list, whatever the
// closing status, and comes back daily until it is resolved.
func TestAClosedTriggerWorkReachesBrainOnTheNoOwnerList(t *testing.T) {
	store, service, _ := endedHandlingFixture(t, &fakeJudge{})
	done := closedWork(t, service, store, "Trigger: release watch", WorkDone)
	cancelled := closedWork(t, service, store, "Trigger: designer repo", WorkCancelled)
	plain := closedWork(t, service, store, "an ordinary closed Work", WorkDone)
	service.SetStandingWork(func(id string) bool { return id == done.ID || id == cancelled.ID })
	heldSince := service.nowUTC().Add(-5 * time.Hour)
	service.SetTriggerWatches(func() []TriggerWatch {
		return []TriggerWatch{
			{ID: "trg-release", Title: "release watch", WorkID: done.ID, HeldSince: heldSince, HeldTries: 25},
			{ID: "trg-designer", Title: "designer repo", WorkID: cancelled.ID},
		}
	})

	raiseNoOwner(t, service)
	lists := noOwnerLists(t, store)
	if len(lists) != 1 {
		t.Fatalf("lists = %d, want one", len(lists))
	}
	entries := listedOn(t, store, lists[0])
	if _, ok := entries[plain.ID]; ok {
		t.Fatal("an ordinary closed Work was listed")
	}
	for id, trigger := range map[string]string{done.ID: "trg-release", cancelled.ID: "trg-designer"} {
		entry, ok := entries[id]
		if !ok || entry.Why != NoOwnerTriggerClosed || entry.TriggerID != trigger || len(entry.Unmet) != 1 {
			t.Fatalf("Work %s on the list = %+v ok=%v, want trigger_closed for %s", id, entry, ok, trigger)
		}
	}
	if got := entries[done.ID].Unmet[0]; !strings.Contains(got, "25 tries") || !strings.Contains(got, "none of its firings reaches you") {
		t.Fatalf("the entry does not say what was lost: %q", got)
	}

	// Listed once a day until it is resolved.
	readList(t, store, service, lists[0])
	raiseNoOwner(t, service)
	if got := len(noOwnerLists(t, store)); got != 1 {
		t.Fatalf("listed again at once: %d lists", got)
	}
	later := service.nowUTC().Add(WaitDefaultEnd + time.Minute)
	service.now = func() time.Time { return later }
	raiseNoOwner(t, service)
	if got := len(noOwnerLists(t, store)); got != 2 {
		t.Fatalf("not listed again after a day: %d lists", got)
	}

	// The Trigger deleted: the Work is no longer on any list.
	service.SetTriggerWatches(func() []TriggerWatch { return nil })
	service.SetStandingWork(func(string) bool { return false })
	if _, ok := service.ownerless(done, later); ok {
		t.Fatal("a closed Work with no Trigger is listed")
	}
}

// An open Work that refuses a firing for an hour or more (Brain never
// finished another event of it, a Worker owns it) says so to Brain instead of
// staying a try counter on the Trigger. A firing held under the hour, or a
// paused Trigger, is not listed.
func TestAFiringTheOpenWorkRefusesForAnHourReachesBrain(t *testing.T) {
	store, service, _ := endedHandlingFixture(t, &fakeJudge{})
	now := service.nowUTC()
	open, err := store.CreateWork(Work{Title: "Trigger: PR loop", Objective: "standing", CompletionPolicy: CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	service.SetStandingWork(func(id string) bool { return id == open.ID })
	watch := func(w TriggerWatch) {
		w.ID, w.Title, w.WorkID = "trg-pr", "PR loop", open.ID
		service.SetTriggerWatches(func() []TriggerWatch { return []TriggerWatch{w} })
	}

	for name, w := range map[string]TriggerWatch{
		"nothing held": {},
		"held 20 min":  {HeldSince: now.Add(-20 * time.Minute), HeldTries: 20},
		"paused, 3h":   {HeldSince: now.Add(-3 * time.Hour), HeldTries: 3, Paused: true},
	} {
		watch(w)
		if entry, ok := service.ownerless(open, now); ok {
			t.Fatalf("%s: listed %+v", name, entry)
		}
	}

	watch(TriggerWatch{HeldSince: now.Add(-90 * time.Minute), HeldTries: 90})
	entry, ok := service.ownerless(open, now)
	if !ok || entry.Why != NoOwnerTriggerHeld || entry.TriggerID != "trg-pr" || !strings.Contains(entry.Unmet[0], "90 tries") {
		t.Fatalf("a firing held 90 min = %+v ok=%v", entry, ok)
	}
	// Its relist mark is the Work, not its lifecycle revision: a Worker's
	// heartbeats must not list it again and again.
	if entry.revision != 0 {
		t.Fatalf("revision %d would relist on every lifecycle change", entry.revision)
	}
}

// A Worker's turn owns its Work, and a Work a Worker owns cannot take a
// firing: no Worker attaches to a Trigger's Work, by spawn -work, worker send
// -work-id, or a retried continuation (all admit through PrepareInputAdmission).
func TestNoWorkerAttachesToATriggersWork(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	trigger, err := store.CreateWork(Work{Title: "Trigger: release watch", Objective: "standing", CompletionPolicy: CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := store.CreateWork(Work{Title: "a task", Objective: "do it", CompletionPolicy: CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	store.SetStandingWork(func(id string) bool { return id == trigger.ID })
	now := time.Now().UTC()

	_, _, err = store.PrepareInputAdmission(delegatedSubmissionCandidate(trigger.ID, "worker:@1", "turn:one", "turn:one", now))
	if !errors.Is(err, ErrStandingWork) || !strings.Contains(err.Error(), "own Work") {
		t.Fatalf("a Worker on a Trigger's Work = %v, want the refusal that says to give it its own Work", err)
	}
	if err := store.RefuseStandingWorker(trigger.ID); !errors.Is(err, ErrStandingWork) {
		t.Fatalf("spawn preflight = %v", err)
	}
	if st, _ := store.fsmState(trigger.ID); st != nil && (st.Attempt != nil || st.ActiveAdmission() != nil) {
		t.Fatalf("the refused Worker left an admission behind: %+v", st)
	}
	if pending, created, err := store.PrepareInputAdmission(delegatedSubmissionCandidate(ordinary.ID, "worker:@2", "turn:two", "turn:two", now)); err != nil || !created {
		t.Fatalf("an ordinary Work refused its Worker: %+v %v %v", pending, created, err)
	}
}
