package brain

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/calendar"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/work"
)

const calendarRouteThread = "brain-thread:calendar-route"

func newCalendarRouteService(t *testing.T) (*Store, *Service) {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetChatState(ChatState{ThreadID: calendarRouteThread}); err != nil {
		t.Fatal(err)
	}
	return store, newTestService(t, store, nil, nil)
}

func calendarRouteItem(itemID string, runs ...calendar.Run) calendar.Item {
	return calendar.Item{
		ID:                itemID,
		Kind:              calendar.KindScheduledAction,
		Title:             "Midnight release",
		ActionInstruction: "Run the release checklist",
		SourceThreadID:    calendarRouteThread,
		Runs:              runs,
	}
}

func calendarRouteRun(runID string, status calendar.Status, session string) calendar.Run {
	return calendar.Run{
		ID: runID, Title: "Midnight release", SourceThreadID: calendarRouteThread,
		StartedAt: time.Date(2026, 10, 24, 0, 20, 0, 0, time.UTC),
		Status:    status, WorkerSession: session,
	}
}

func calendarRouteResult(item calendar.Item, run calendar.Run) *calendar.ScheduledResult {
	return &calendar.ScheduledResult{
		ID: "result-" + run.ID, ThreadID: calendarRouteThread, Body: "released",
		Status: run.Status, Title: run.Title, CalendarItemID: item.ID, CalendarRunID: run.ID,
	}
}

func calendarRouteRoute(t *testing.T, service *Service, item calendar.Item, result *calendar.ScheduledResult) {
	t.Helper()
	if _, err := service.RouteCalendarEvent(calendar.Event{Item: item, ScheduledResult: result}); err != nil {
		t.Fatalf("route %s: %v", item.Runs[len(item.Runs)-1].Status, err)
	}
}

func calendarRouteWorks(t *testing.T, store *Store, prefix string) []Work {
	t.Helper()
	all, err := store.ListWork()
	if err != nil {
		t.Fatal(err)
	}
	var out []Work
	for _, item := range all {
		if strings.HasPrefix(item.ID, prefix) {
			out = append(out, item)
		}
	}
	return out
}

func calendarRouteEventKinds(t *testing.T, store *Store, workID string) map[string]int {
	t.Helper()
	events, err := store.ListWorkEvents(workID)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, event := range events {
		kinds[event.Kind]++
	}
	return kinds
}

func TestRouteCalendarEventLaunchedRunSurvivesRestartAndNeverBecomesLost(t *testing.T) {
	store, service := newCalendarRouteService(t)
	claimed := calendarRouteItem("item-1", calendarRouteRun("run-1", calendar.StatusRunning, ""))
	launched := calendarRouteItem("item-1", calendarRouteRun("run-1", calendar.StatusRunning, "%77"))
	calendarRouteRoute(t, service, claimed, nil)
	calendarRouteRoute(t, service, launched, nil)

	workID := calendarWorkID("item-1", "run-1")
	before, err := store.Work(workID)
	if err != nil {
		t.Fatal(err)
	}
	// Calendar owns the Worker's execution: it is not a lifecycle Attempt, so
	// nothing can lease-expire it while it works.
	if before.Status != WorkWaiting || before.Wake == nil || before.Wake.Kind != WorkWakeCalendarResult ||
		before.Wake.Ref != "calendar:item-1:run-1" {
		t.Fatalf("a running occurrence must leave its Work waiting on the result, not open: %+v", before)
	}
	if before.AttemptSessionID != "" || before.ContextRef != "calendar:item-1:run-1" {
		t.Fatalf("calendar Work identity: %+v", before)
	}

	// Routing the same stages after a daemon restart changes nothing.
	reopened, err := NewStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	restarted := newTestService(t, reopened, nil, nil)
	calendarRouteRoute(t, restarted, claimed, nil)
	calendarRouteRoute(t, restarted, launched, nil)
	after, err := reopened.Work(workID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != before.Revision {
		t.Fatalf("restart replay changed the Work: before=%+v after=%+v", before, after)
	}
	if works := calendarRouteWorks(t, reopened, calendarWorkPrefix); len(works) != 1 {
		t.Fatalf("restart replay created a second Work: %+v", works)
	}

	// An action that runs for hours must not wake Brain with a lost Session.
	base := time.Now()
	reopened.now = func() time.Time { return base.Add(5 * time.Hour) }
	if err := reopened.SweepLifecycle(); err != nil {
		t.Fatal(err)
	}
	long, err := reopened.Work(workID)
	if err != nil {
		t.Fatal(err)
	}
	if long.Status == WorkNeedsInput || long.Review != nil {
		t.Fatalf("a running calendar Worker was declared lost: %+v", long)
	}
	for kind, n := range calendarRouteEventKinds(t, reopened, workID) {
		if kind != "calendar.due" && kind != "calendar.launched" || n != 1 {
			t.Fatalf("unexpected event %s x%d", kind, n)
		}
	}
}

func TestRouteCalendarEventFailureClosesItsWork(t *testing.T) {
	store, service := newCalendarRouteService(t)
	workID := calendarWorkID("item-1", "run-1")
	calendarRouteRoute(t, service, calendarRouteItem("item-1", calendarRouteRun("run-1", calendar.StatusRunning, "")), nil)
	run := calendarRouteRun("run-1", calendar.StatusFailed, "")
	failed := calendarRouteItem("item-1", run)
	calendarRouteRoute(t, service, failed, calendarRouteResult(failed, run))

	item, err := store.Work(workID)
	if err != nil {
		t.Fatal(err)
	}
	// Calendar already posts the failure to the thread, so the run's Work has
	// nothing left pending and must not linger as open.
	if item.Status != WorkCancelled {
		t.Fatalf("a failed run must close its Work: %+v", item)
	}
	if kinds := calendarRouteEventKinds(t, store, workID); kinds["calendar.failure"] != 1 {
		t.Fatalf("failure event must be recorded once: %+v", kinds)
	}
}

func TestRouteCalendarEventSupersedesAnOlderOpenOccurrence(t *testing.T) {
	store, service := newCalendarRouteService(t)
	calendarRouteRoute(t, service, calendarRouteItem("item-1", calendarRouteRun("run-1", calendar.StatusRunning, "")), nil)
	older, err := store.Work(calendarWorkID("item-1", "run-1"))
	if err != nil || older.Status == WorkDone || older.Status == WorkCancelled {
		t.Fatalf("first occurrence = %+v err=%v", older, err)
	}
	calendarRouteRoute(t, service, calendarRouteItem("item-1", calendarRouteRun("run-2", calendar.StatusRunning, "")), nil)
	if older, _ = store.Work(older.ID); older.Status != WorkCancelled {
		t.Fatalf("an older open occurrence survived the next run: %+v", older)
	}
	if current, _ := store.Work(calendarWorkID("item-1", "run-2")); current.Status == WorkCancelled || current.Status == WorkDone {
		t.Fatalf("the current occurrence was closed: %+v", current)
	}
}

func TestRouteCalendarEventKeepsInFlightRunWhenNextOccurrenceIsRouted(t *testing.T) {
	store, service := newCalendarRouteService(t)
	first := calendarRouteRun("run-1", calendar.StatusRunning, "%77")
	calendarRouteRoute(t, service, calendarRouteItem("item-1", calendarRouteRun("run-1", calendar.StatusRunning, "")), nil)
	calendarRouteRoute(t, service, calendarRouteItem("item-1", first), nil)

	// The next occurrence is due while run-1 is still running; Calendar claims
	// it separately and each Worker stays attached to its own Work.
	second := calendarRouteRun("run-2", calendar.StatusRunning, "%78")
	calendarRouteRoute(t, service, calendarRouteItem("item-1", first, second), nil)
	// A re-broadcast of the older state must not move run-1's Worker.
	calendarRouteRoute(t, service, calendarRouteItem("item-1", first), nil)

	a, _ := store.Work(calendarWorkID("item-1", "run-1"))
	b, _ := store.Work(calendarWorkID("item-1", "run-2"))
	if a.Status == WorkDone || b.Status == WorkDone || a.ID == b.ID {
		t.Fatalf("in-flight runs must stay separate: first=%+v second=%+v", a, b)
	}
	for _, id := range []string{a.ID, b.ID} {
		if kinds := calendarRouteEventKinds(t, store, id); kinds["calendar.launched"] != 1 {
			t.Fatalf("each run records its own launch once: %s %+v", id, kinds)
		}
	}
}

// Calendar occurrence Work names its schedule and run wherever the app lists
// it, so a running or returned occurrence is never an anonymous new Work.
func TestCalendarOccurrenceWorkNamesItsScheduleAndRun(t *testing.T) {
	store, service := newCalendarRouteService(t)
	calendarRouteRoute(t, service, calendarRouteItem("item-1", calendarRouteRun("run-1", calendar.StatusRunning, "%77")), nil)
	inventory, err := store.ProjectWorkInventory(nil)
	if err != nil {
		t.Fatal(err)
	}
	want := WorkCalendarRef{ItemID: "item-1", RunID: "run-1"}
	found := false
	for _, work := range inventory.Current {
		if work.ID == calendarWorkID("item-1", "run-1") {
			found = work.Calendar != nil && *work.Calendar == want
		}
	}
	for _, work := range inventory.Open {
		if work.ID == calendarWorkID("item-1", "run-1") {
			found = work.Calendar != nil && *work.Calendar == want
		}
	}
	if !found {
		t.Fatalf("calendar ref missing: %+v", inventory)
	}
	if ref := workCalendarRef(Work{ID: calendarWorkID("item-1", "run-1"), ContextRef: "calendar:item-2:run-1"}); ref != nil {
		t.Fatalf("a context that does not match the Work ID was trusted: %+v", ref)
	}
	if ref := workCalendarRef(Work{ID: "ordinary", ContextRef: "calendar:item-1:run-1"}); ref != nil {
		t.Fatalf("ordinary Work got a calendar ref: %+v", ref)
	}
}

// 12-04: the PerpLab daily review committed its journal entry and Calendar
// kept the result, but the Work's result event named it without carrying it,
// so the progress judge read "no result" and listed the Work as leftovers.
// A scheduled run's result is the Work's result, read like a Worker's.
func TestRouteCalendarEventResultIsTheWorksLastResultForTheJudge(t *testing.T) {
	store, service := newCalendarRouteService(t)
	workID := calendarWorkID("item-1", "run-1")
	calendarRouteRoute(t, service, calendarRouteItem("item-1", calendarRouteRun("run-1", calendar.StatusRunning, "")), nil)
	calendarRouteRoute(t, service, calendarRouteItem("item-1", calendarRouteRun("run-1", calendar.StatusRunning, "%77")), nil)
	run := calendarRouteRun("run-1", calendar.StatusCompleted, "%77")
	run.Result = "**PerpLab daily review.** Journal entry written and pushed (commit e609d3a).\n\n- paper P&L +$20.26\n- data health normal"
	done := calendarRouteItem("item-1", run)
	calendarRouteRoute(t, service, done, calendarRouteResult(done, run))

	events, err := store.ListWorkEvents(workID)
	if err != nil {
		t.Fatal(err)
	}
	if got := lastResult(events); got != run.Result {
		t.Fatalf("the run's result must be the Work's last result: %q", got)
	}
	item, err := store.Work(workID)
	if err != nil {
		t.Fatal(err)
	}
	brief, _ := buildProgressBrief(item, work.CodexConversation{}, nil, events, nil, time.Now().UTC())
	if !strings.Contains(brief, "## The Worker's last result, as Brain received it") || !strings.Contains(brief, "commit e609d3a") {
		t.Fatalf("the judge must see the run's result:\n%s", brief)
	}
}

// A result larger than a Worker report is kept to what the judge reads.
func TestRouteCalendarEventResultIsBoundedAndAFailureSaysWhy(t *testing.T) {
	store, service := newCalendarRouteService(t)
	calendarRouteRoute(t, service, calendarRouteItem("item-1", calendarRouteRun("run-1", calendar.StatusRunning, "")), nil)
	run := calendarRouteRun("run-1", calendar.StatusCompleted, "%77")
	run.Result = strings.Repeat("长", calendarResultSummaryRunes*2)
	done := calendarRouteItem("item-1", run)
	calendarRouteRoute(t, service, done, calendarRouteResult(done, run))
	events, _ := store.ListWorkEvents(calendarWorkID("item-1", "run-1"))
	if got := []rune(lastResult(events)); len(got) != calendarResultSummaryRunes {
		t.Fatalf("result summary must be bounded, got %d runes", len(got))
	}

	calendarRouteRoute(t, service, calendarRouteItem("item-2", calendarRouteRun("run-2", calendar.StatusRunning, "")), nil)
	failedRun := calendarRouteRun("run-2", calendar.StatusFailed, "")
	failedRun.FailureReason = "The agent finished without writing its result."
	failed := calendarRouteItem("item-2", failedRun)
	calendarRouteRoute(t, service, failed, calendarRouteResult(failed, failedRun))
	events, _ = store.ListWorkEvents(calendarWorkID("item-2", "run-2"))
	if got := lastResult(events); got != failedRun.FailureReason {
		t.Fatalf("a failed run's last result is its failure: %q", got)
	}
}

// 12-04 AI Team credits check: the run finished 48 s after it started, before
// the judge had read the waiting Work once, so the Work closed with no row and
// no judgment, and a closed Work with no row was never read at all.
func TestAScheduledWorkClosedBeforeItsFirstJudgmentIsStillJudged(t *testing.T) {
	store, service := newCalendarRouteService(t)
	clock := newFixtureClock()
	service.now = clock.now
	model := &fakeProgressModel{answers: []string{answerShownZh}}
	service.SetProgressAsker(model.ask)
	service.progress.loading = func(WorkTranscriptLink) (work.CodexConversation, error) { return work.CodexConversation{}, nil }
	workID := calendarWorkID("item-1", "run-1")

	calendarRouteRoute(t, service, calendarRouteItem("item-1", calendarRouteRun("run-1", calendar.StatusRunning, "%77")), nil)
	service.requestChanged() // a scan while the run works notes the Work; the judge has not run
	service.progress.mu.Lock()
	service.progress.pending = nil // a restart drops the queue
	service.progress.mu.Unlock()
	run := calendarRouteRun("run-1", calendar.StatusCompleted, "%77")
	run.Result = "检查脚本报错：GOOGLE 查询失败；AWS 已被 credits 覆盖"
	done := calendarRouteItem("item-1", run)
	calendarRouteRoute(t, service, done, calendarRouteResult(done, run))

	service.requestChanged()
	clock.advance(progressQuietGap + time.Second)
	workIDDue := service.nextProgressDue()
	if workIDDue != workID {
		t.Fatalf("the closed scheduled Work was not queued for its judgment: %q", workIDDue)
	}
	service.judgeProgress(context.Background(), workIDDue)
	item, err := store.Work(workID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Shown == nil || item.Progress == nil || item.Progress.Judged == nil {
		t.Fatalf("the judgment did not land on the closed Work: shown=%v progress=%+v", item.Shown, item.Progress)
	}
	if len(model.prompts) != 1 || !strings.Contains(model.prompts[0], "AWS 已被 credits 覆盖") {
		t.Fatalf("the judge must read the run's result: %v", model.prompts)
	}
	// Judged once: another scan asks for nothing more.
	service.requestChanged()
	if service.nextProgressDue() != "" {
		t.Fatal("a judged closed Work was queued again")
	}
}

// 12-04 (3c0fb4b9): Brain checked a card, deleted the trigger and closed the
// Work; the leftovers judge saw no evidence and listed the whole objective as
// unmet. The reason Brain closes with is the Work's final result.
func TestBrainsCloseReasonIsTheWorksLastResultForTheJudge(t *testing.T) {
	store, _ := newCalendarRouteService(t)
	item, err := store.CreateWork(Work{
		Title: "AI Team credits check", Objective: "verify the card of the scheduled check, then delete the trigger",
		Status: WorkNeedsInput, CompletionPolicy: CompletionBounded,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CloseWork(WorkCloseRequest{
		WorkID: item.ID, ExpectedRevision: item.Revision, Status: WorkDone,
		Actor: "brain", Reason: "Checked the card: AWS fully covered by credits; trigger deleted.",
	}); err != nil {
		t.Fatal(err)
	}
	events, err := store.ListWorkEvents(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := lastResult(events); got != "Checked the card: AWS fully covered by credits; trigger deleted." {
		t.Fatalf("Brain's close reason must be the last result: %q", got)
	}
	closed, _ := store.Work(item.ID)
	brief, _ := buildProgressBrief(closed, work.CodexConversation{}, nil, events, nil, time.Now().UTC())
	if !strings.Contains(brief, "AWS fully covered by credits") {
		t.Fatalf("the judge must see what Brain checked:\n%s", brief)
	}

	// The runtime's own close reasons are bookkeeping, not a result.
	other, err := store.CreateWork(Work{Title: "list", Objective: "a list", Status: WorkNeedsInput, CompletionPolicy: CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CloseWork(WorkCloseRequest{
		WorkID: other.ID, ExpectedRevision: other.Revision, Status: WorkDone,
		Actor: lifecycle.ActorRuntime, Reason: "Replaced by a newer list.",
	}); err != nil {
		t.Fatal(err)
	}
	events, _ = store.ListWorkEvents(other.ID)
	if got := lastResult(events); got != "" {
		t.Fatalf("a runtime close is not a result: %q", got)
	}
}

// A Calendar run's Work closed by Brain while the run goes is how the Calendar
// learns nobody waits on it any more (calendar.WorkRunner.ScheduledActionWorkClosed).
func TestCalendarRunWorkClosedSeesBrainClosingTheOccurrencesWork(t *testing.T) {
	_, service := newCalendarRouteService(t)
	if closed, err := service.CalendarRunWorkClosed("item-1", "run-1"); err != nil || closed {
		t.Fatalf("a run with no Work yet = (%v, %v), want open", closed, err)
	}
	calendarRouteRoute(t, service, calendarRouteItem("item-1", calendarRouteRun("run-1", calendar.StatusRunning, "%77")), nil)
	if closed, err := service.CalendarRunWorkClosed("item-1", "run-1"); err != nil || closed {
		t.Fatalf("a waiting Work = (%v, %v), want open", closed, err)
	}
	done := WorkDone
	if _, err := service.UpdateWork(calendarWorkID("item-1", "run-1"), WorkUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	if closed, err := service.CalendarRunWorkClosed("item-1", "run-1"); err != nil || !closed {
		t.Fatalf("a Work Brain closed = (%v, %v), want closed", closed, err)
	}
}

// A run whose agent said it needs the person keeps its Work open, asking them:
// the Calendar row reads Needs you only while it is, so a closed Work (Brain
// moved the question to its own Work) turns the row Done. Neither the closure
// judge nor the no-owner list takes it.
func TestRouteCalendarEventNeedsYouKeepsItsWorkOpenUntilClosed(t *testing.T) {
	store, service := newCalendarRouteService(t)
	workID := calendarWorkID("item-1", "run-1")
	calendarRouteRoute(t, service, calendarRouteItem("item-1", calendarRouteRun("run-1", calendar.StatusRunning, "%77")), nil)
	run := calendarRouteRun("run-1", calendar.StatusCompleted, "%77")
	run.Result = "**Crawler tick 88.** No code changed.\n\nA source lost its login."
	run.Outcome = calendar.RunOutcomeNeedsYou
	done := calendarRouteItem("item-1", run)
	calendarRouteRoute(t, service, done, calendarRouteResult(done, run))

	item, err := store.Work(workID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Status != WorkWaiting || item.Question != "Midnight release needs you: Crawler tick 88. No code changed." {
		t.Fatalf("a run that needs the person keeps its Work waiting on them: status %q question %q", item.Status, item.Question)
	}
	if closed, err := service.CalendarRunWorkClosed("item-1", "run-1"); err != nil || closed {
		t.Fatalf("open Work = (%v, %v)", closed, err)
	}
	if kinds := calendarRouteEventKinds(t, store, workID); kinds["calendar.result"] != 1 {
		t.Fatalf("the result still reaches Brain as an event: %v", kinds)
	}
	st, err := store.fsmState(workID)
	if err != nil || st == nil {
		t.Fatalf("lifecycle state: %v", err)
	}
	later := service.nowUTC().Add(48 * time.Hour)
	if settleCandidate(item, st, later) {
		t.Fatal("the closure judge must not take a Work that asks the person")
	}
	if entry, owned := service.ownerless(item, later); owned {
		t.Fatalf("the no-owner list must not take a Work that asks the person: %+v", entry)
	}
	candidates, err := service.settleCandidates()
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range candidates {
		if candidate.work.ID == workID {
			t.Fatal("the closure judge listed the Work that asks the person")
		}
	}

	// Brain moves the question to its own Work and closes this one.
	closedStatus := WorkDone
	if _, err := service.UpdateWork(workID, WorkUpdate{Status: &closedStatus}); err != nil {
		t.Fatal(err)
	}
	if closed, err := service.CalendarRunWorkClosed("item-1", "run-1"); err != nil || !closed {
		t.Fatalf("closed Work = (%v, %v)", closed, err)
	}
}

// A run that stated nothing, or succeeded, still closes its Work at once.
func TestRouteCalendarEventWithoutNeedsYouClosesItsWork(t *testing.T) {
	store, service := newCalendarRouteService(t)
	run := calendarRouteRun("run-1", calendar.StatusCompleted, "%77")
	run.Outcome = calendar.RunOutcomeSucceeded
	done := calendarRouteItem("item-1", run)
	calendarRouteRoute(t, service, done, calendarRouteResult(done, run))
	item, err := store.Work(calendarWorkID("item-1", "run-1"))
	if err != nil || item.Status != WorkDone || item.Question != "" {
		t.Fatalf("a succeeded run's Work = %q %q, %v", item.Status, item.Question, err)
	}
}

// A result the feed takes closes its Work and wakes nobody, nor does it when it
// is given back: it stands in the chat then.
func TestRouteCalendarEventLeavesAResultOfTheFeedToTheFeed(t *testing.T) {
	store, service := newCalendarRouteService(t)
	run := calendarRouteRun("run-fed", calendar.StatusCompleted, "worker-fed")
	run.Result, run.Results = "three things", calendar.ResultsFeed
	item := calendarRouteItem("item-fed", run)
	calendarRouteRoute(t, service, item, nil)
	works := calendarRouteWorks(t, store, calendarWorkPrefix)
	if len(works) != 1 || works[0].Status != WorkDone {
		t.Fatalf("%+v", works)
	}
	wakes := func() (n int) {
		events, err := store.ListWorkEvents(works[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range events {
			if event.Actionable {
				n++
			}
		}
		return n
	}
	if wakes() != 0 {
		t.Error("Brain is woken for what the person reads in their feed")
	}
	item.Runs[0].Results = ""
	for range 2 {
		calendarRouteRoute(t, service, item, calendarRouteResult(item, item.Runs[0]))
	}
	if got := calendarRouteEventKinds(t, store, works[0].ID)["calendar.result"]; got != 1 || wakes() != 0 {
		t.Errorf("given back: %d results, %d wakes", got, wakes())
	}
}
