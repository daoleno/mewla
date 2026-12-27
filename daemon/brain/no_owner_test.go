package brain

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

func noOwnerLists(t *testing.T, store *Store) []Work {
	t.Helper()
	items, err := store.ListWork()
	if err != nil {
		t.Fatal(err)
	}
	var out []Work
	for _, item := range items {
		if strings.HasPrefix(item.ID, noOwnerWorkPrefix) {
			out = append(out, item)
		}
	}
	return out
}

// listedOn is the list one no-owner Work's event carries, by Work id.
func listedOn(t *testing.T, store *Store, list Work) map[string]OwnerlessWork {
	t.Helper()
	listed := map[string]OwnerlessWork{}
	for _, event := range mustWorkEvents(t, store, list.ID) {
		if event.Kind != noOwnerEventKind {
			continue
		}
		var brief noOwnerBrief
		if err := json.Unmarshal([]byte(event.DetailsJSON), &brief); err != nil {
			t.Fatal(err)
		}
		for _, entry := range brief.Works {
			listed[entry.WorkID] = entry
		}
	}
	return listed
}

func raiseNoOwner(t *testing.T, service *Service) {
	t.Helper()
	if err := service.raiseNoOwner(); err != nil {
		t.Fatal(err)
	}
}

// judgedOutcomes gives the Work the progress checklist the judge would have
// written, marked as given.
func judgedOutcomes(t *testing.T, store *Store, workID string, states ...string) {
	t.Helper()
	verdict := progressVerdict{Measurable: true}
	texts := []string{"setting changed to never reauthenticate", "signed in to the admin console", "before/after screenshots saved"}
	for index, state := range states {
		verdict.Outcomes = append(verdict.Outcomes, verdictOutcome{ProgressOutcome: ProgressOutcome{ID: "o" + string(rune('1'+index)), Text: texts[index%len(texts)], Weight: 1, State: state}})
	}
	if err := store.applyWorkProgress(workID, verdict, false, nil, 0, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// readList hands Brain the list (unless the Host lane already did) and ends
// its reading, as a Host turn would.
func readList(t *testing.T, store *Store, service *Service, list Work) {
	t.Helper()
	var handling, turn string
	if lease := reviewLeaseOf(t, store, list.ID); lease != nil && lease.DeliveredAt != nil {
		handling, turn = lease.HandlingID, lease.ProviderTurnID
	} else {
		claimed, _ := claimAndDeliverTestReview(t, store, "host")
		if claimed.WorkID != list.ID || claimed.Kind != noOwnerEventKind {
			t.Fatalf("Brain was handed %+v, want the no-owner list", claimed)
		}
		input, err := marshalDirectWorkEventInput(claimed, list)
		if err != nil {
			t.Fatal(err)
		}
		if parsed, ok := work.ParseCanonicalDirectWorkEventInput(input); !ok || len(parsed.NoOwner) == 0 {
			t.Fatalf("Brain's input does not carry the list: %s", input)
		}
		handling, turn = claimed.HandlingID, claimed.ProviderTurnID
	}
	settleCanonicalHostTurnForTest(t, store, "host", turn)
	if _, ended, err := store.EndReviewDelivery(list.ID, handling, turn); err != nil || !ended {
		t.Fatalf("end handling = %v, %v", ended, err)
	}
	later := service.nowUTC().Add(settleDebounce + time.Minute)
	service.now = func() time.Time { return later }
	if err := service.settleWorkLocked(); err != nil {
		t.Fatal(err)
	}
	service.waitBackground()
	if got, _ := store.Work(list.ID); got.Status != WorkDone {
		t.Fatalf("a read list stayed %s", got.Status)
	}
}

// 12-04 dbb37dfa (acelabs-gcp-reauth): the Worker stopped at a passkey step
// with the setting not changed and 0 of 3 outcomes done; Brain answered in
// prose, its turn ended, and the closure judge closed the Work as done. A
// result that is not finished is never closed by the runtime: it stays open
// and reaches Brain once as a Work with no owner.
func TestAPartialResultBrainAnsweredInProseIsNotClosed(t *testing.T) {
	judge := &fakeJudge{verdict: JudgeVerdict{Outcome: VerdictDone, Reason: "stopped at the person step, which meets the done criteria"}}
	store, service, item := endedHandlingFixture(t, judge)
	judgedOutcomes(t, store, item.ID, OutcomeTodo, OutcomeDoing, OutcomeTodo)

	runSettle(t, service)
	if got, _ := store.Work(item.ID); got.Status == WorkDone || got.Status == WorkCancelled || closedByRuntime(t, store, item.ID) {
		t.Fatalf("an unfinished result was closed: %+v", got)
	}
	if len(judge.briefs) != 0 {
		t.Fatalf("the closure judge was asked about an unfinished result %d times", len(judge.briefs))
	}

	raiseNoOwner(t, service)
	raiseNoOwner(t, service)
	lists := noOwnerLists(t, store)
	if len(lists) != 1 {
		t.Fatalf("no-owner lists = %d, want 1", len(lists))
	}
	listed := listedOn(t, store, lists[0])
	entry, ok := listed[item.ID]
	if len(listed) != 1 || !ok || entry.Why != NoOwnerNotFinished || len(entry.Unmet) != 3 ||
		!strings.Contains(strings.Join(entry.Unmet, "|"), "never reauthenticate") {
		t.Fatalf("list = %+v", listed)
	}
	readList(t, store, service, lists[0])

	// Once a day: later looks the same day raise nothing more while the Work
	// stays as it is.
	for _, step := range []time.Duration{30 * time.Minute, 20 * time.Hour} {
		later := service.nowUTC().Add(step)
		service.now = func() time.Time { return later }
		runSettle(t, service)
		raiseNoOwner(t, service)
	}
	if got := noOwnerLists(t, store); len(got) != 1 {
		t.Fatalf("the Work was listed again within the day: %d lists", len(got))
	}
	if got, _ := store.Work(item.ID); got.Status == WorkDone || len(judge.briefs) != 0 {
		t.Fatalf("the Work closed later (%s) or was judged (%d)", got.Status, len(judge.briefs))
	}
}

// Brain read the list and left the Work with no owner: it comes back once a
// day, on the same single list, until it has an owner or is closed (Brain
// 12-04: otherwise "Brain forgot" again).
func TestAWorkLeftOwnerlessComesBackDailyUntilOwned(t *testing.T) {
	judge := &fakeJudge{verdict: JudgeVerdict{Outcome: VerdictDone, Reason: "x"}}
	store, service, item := endedHandlingFixture(t, judge)
	judgedOutcomes(t, store, item.ID, OutcomeTodo, OutcomeDone)
	advance := func(d time.Duration) {
		later := service.nowUTC().Add(d)
		service.now = func() time.Time { return later }
	}
	openLists := func() []Work {
		var open []Work
		for _, list := range noOwnerLists(t, store) {
			if list.Status != WorkDone && list.Status != WorkCancelled {
				open = append(open, list)
			}
		}
		return open
	}
	raiseNoOwner(t, service)
	readList(t, store, service, openLists()[0])

	for day := 1; day <= 2; day++ {
		advance(WaitDefaultEnd)
		raiseNoOwner(t, service)
		raiseNoOwner(t, service)
		open := openLists()
		if len(noOwnerLists(t, store)) != day+1 || len(open) != 1 {
			t.Fatalf("day %d: lists %d, open %d; want one more list", day, len(noOwnerLists(t, store)), len(open))
		}
		if entry, ok := listedOn(t, store, open[0])[item.ID]; !ok || entry.Why != NoOwnerNotFinished {
			t.Fatalf("day %d: the Work is not back on the list: %+v", day, listedOn(t, store, open[0]))
		}
		readList(t, store, service, open[0])
	}

	// Brain closes it: it never comes back.
	done := WorkDone
	if _, err := service.BrainUpdateWork(item.ID, WorkUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	advance(3 * WaitDefaultEnd)
	raiseNoOwner(t, service)
	if got := noOwnerLists(t, store); len(got) != 3 {
		t.Fatalf("a closed Work came back: %d lists", len(got))
	}
}

// A complete result still closes itself: done stays implicit for it.
func TestACompleteResultStillClosesItself(t *testing.T) {
	judge := &fakeJudge{verdict: JudgeVerdict{Outcome: VerdictDone, Reason: "Brain relayed the result."}}
	store, service, item := endedHandlingFixture(t, judge)
	judgedOutcomes(t, store, item.ID, OutcomeDone, OutcomeDone, OutcomeDone)
	runSettle(t, service)
	if got, _ := store.Work(item.ID); got.Status != WorkDone || !closedByRuntime(t, store, item.ID) || len(judge.briefs) != 1 {
		t.Fatalf("a complete result did not close: %+v (judge calls %d)", got, len(judge.briefs))
	}
	raiseNoOwner(t, service)
	if got := noOwnerLists(t, store); len(got) != 0 {
		t.Fatalf("a closed complete Work was listed: %d", len(got))
	}
}

// A Worker that reported it is blocked (needs a person) has not finished,
// whatever the checklist says.
func TestAWorkerThatReportedBlockedIsNotClosed(t *testing.T) {
	judge := &fakeJudge{verdict: JudgeVerdict{Outcome: VerdictDone, Reason: "x"}}
	store, service, item := endedHandlingFixture(t, judge)
	judgedOutcomes(t, store, item.ID, OutcomeDone, OutcomeDone)
	if _, err := store.noteProgressEvidence(item.ID, "turn:first", true, &ProgressReport{
		At: time.Now(), Kind: "attention", Summary: "needs the person's passkey step",
	}); err != nil {
		t.Fatal(err)
	}
	runSettle(t, service)
	if got, _ := store.Work(item.ID); got.Status == WorkDone || len(judge.briefs) != 0 {
		t.Fatalf("a blocked result was closed or judged: %s (%d)", got.Status, len(judge.briefs))
	}
	raiseNoOwner(t, service)
	lists := noOwnerLists(t, store)
	if len(lists) != 1 || !strings.Contains(strings.Join(listedOn(t, store, lists[0])[item.ID].Unmet, "|"), "passkey") {
		t.Fatalf("lists = %+v", lists)
	}
}

// Brain's explicit done still wins over an unfinished checklist.
func TestBrainsDoneWinsOverAnUnfinishedResult(t *testing.T) {
	store, service, item := endedHandlingFixture(t, &fakeJudge{verdict: JudgeVerdict{Outcome: VerdictKeep}})
	judgedOutcomes(t, store, item.ID, OutcomeTodo)
	done := WorkDone
	if _, err := service.BrainUpdateWork(item.ID, WorkUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Work(item.ID); got.Status != WorkDone {
		t.Fatalf("Brain's done = %s", got.Status)
	}
	raiseNoOwner(t, service)
	if got := noOwnerLists(t, store); len(got) != 0 {
		t.Fatalf("a Work Brain closed was listed: %d", len(got))
	}
}

// Owners keep a Work off the list: a Worker on it, a question, a wait with a
// time to come, a Trigger. Only the lapse of each lists it.
func TestOwnedWorkIsNeverListed(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	until := clock.now.Add(2 * time.Hour)
	waiting := parkedWork(t, store, service, "Release check", "the 0.4.18 release", &until)
	asked, err := store.CreateWork(Work{Title: "Pick a plan", Objective: "pick"})
	if err != nil {
		t.Fatal(err)
	}
	question := "Which plan?"
	if _, err := service.BrainUpdateWork(asked.ID, WorkUpdate{Question: &question, Choices: &[]string{"A", "B"}}); err != nil {
		t.Fatal(err)
	}
	trigger := parkedWork(t, store, service, "Trigger: Mac back online", "trigger.fired", &until)
	service.SetStandingWork(func(id string) bool { return id == trigger.ID })

	clock.advance(time.Hour)
	raiseNoOwner(t, service)
	if got := noOwnerLists(t, store); len(got) != 0 {
		t.Fatalf("owned Works were listed: %+v", listedOn(t, store, got[0]))
	}
	clock.advance(2 * time.Hour)
	raiseNoOwner(t, service)
	lists := noOwnerLists(t, store)
	if len(lists) != 1 {
		t.Fatalf("lists after the wait ended = %d", len(lists))
	}
	listed := listedOn(t, store, lists[0])
	if len(listed) != 1 || listed[waiting.ID].Why != NoOwnerWaitEnded || listed[waiting.ID].WaitsFor != "the 0.4.18 release" {
		t.Fatalf("list = %+v", listed)
	}
}

// A list Brain has not been handed yet is replaced by a newer one carrying
// its Works too; one Brain has stops new lists until it is read.
func TestAnUnreadListIsReplacedAndAHandledOneHoldsTheNext(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	if err := store.SetHostSession("host", "codex"); err != nil {
		t.Fatal(err)
	}
	soon := clock.now.Add(time.Hour)
	first := parkedWork(t, store, service, "Release check", "the release", &soon)
	later := clock.now.Add(3 * time.Hour)
	second := parkedWork(t, store, service, "Device test", "the device test", &later)
	third := parkedWork(t, store, service, "Docs check", "the docs", &later)
	_ = third

	clock.advance(2 * time.Hour)
	raiseNoOwner(t, service)
	clock.advance(2 * time.Hour)
	raiseNoOwner(t, service)
	lists := noOwnerLists(t, store)
	var open []Work
	for _, list := range lists {
		if list.Status != WorkCancelled {
			open = append(open, list)
		}
	}
	if len(lists) != 2 || len(open) != 1 {
		t.Fatalf("lists = %d, open %d; want the unread one replaced", len(lists), len(open))
	}
	listed := listedOn(t, store, open[0])
	if _, ok := listed[first.ID]; !ok || len(listed) != 3 {
		t.Fatalf("the newer list does not carry the older one's Works: %+v", listed)
	}

	// Brain has it now: a new lapse waits until it is read.
	claimed, _ := claimAndDeliverTestReview(t, store, "host")
	if claimed.WorkID != open[0].ID {
		t.Fatalf("Brain was handed %+v", claimed)
	}
	end := clock.now.Add(time.Hour)
	parkedWork(t, store, service, "Late wait", "a reply", &end)
	clock.advance(2 * time.Hour)
	raiseNoOwner(t, service)
	if got := noOwnerLists(t, store); len(got) != 2 {
		t.Fatalf("a list was raised while Brain had one: %d", len(got))
	}
	_ = second
}

// A Work closed done whose last result names something left undone hands
// Brain its leftovers, once.
func TestLeftoversOfADoneWorkReachBrainOnce(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	item, err := store.CreateWork(Work{Title: "PDF fix", Objective: "fix the PDF export"})
	if err != nil {
		t.Fatal(err)
	}
	done := WorkDone
	if _, err := service.BrainUpdateWork(item.ID, WorkUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	verdict := progressVerdict{Measurable: true, Leftovers: []string{"PDF fix awaits a live check", "#76 is not released"}}
	if err := store.applyWorkProgress(item.ID, verdict, false, nil, 0, clock.now); err != nil {
		t.Fatal(err)
	}
	// A second reading of how it ended adds nothing.
	verdict.Leftovers = []string{"something else"}
	if err := store.applyWorkProgress(item.ID, verdict, false, nil, 0, clock.now); err != nil {
		t.Fatal(err)
	}
	raiseNoOwner(t, service)
	raiseNoOwner(t, service)
	lists := noOwnerLists(t, store)
	if len(lists) != 1 {
		t.Fatalf("lists = %d", len(lists))
	}
	entry := listedOn(t, store, lists[0])[item.ID]
	if entry.Why != NoOwnerLeftovers || strings.Join(entry.Unmet, "|") != "PDF fix awaits a live check|#76 is not released" {
		t.Fatalf("entry = %+v", entry)
	}
	if got, _ := store.Work(item.ID); got.Status != WorkDone {
		t.Fatalf("listing reopened the Work: %s", got.Status)
	}
	// Leftovers on a Work still open are not kept: only a done Work has them.
	open, _ := store.CreateWork(Work{Title: "open", Objective: "open"})
	if err := store.applyWorkProgress(open.ID, progressVerdict{Measurable: true, Leftovers: []string{"x"}}, false, nil, 0, clock.now); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Work(open.ID); got.Unowned != nil {
		t.Fatalf("an open Work kept leftovers: %+v", got.Unowned)
	}
}

// Eight entries at their longest, in Chinese, still fit Brain's event input.
func TestNoOwnerListFitsTheEventInput(t *testing.T) {
	long := strings.Repeat("测", 600)
	var listed []OwnerlessWork
	for i := 0; i < noOwnerListLimit; i++ {
		listed = append(listed, OwnerlessWork{WorkID: strings.Repeat("a", 36), Title: judgeClip(long, 80), Status: WorkWaiting,
			Why: NoOwnerNotFinished, Line: judgeClip(long, 80), WaitsFor: judgeClip(long, 120),
			Unmet: []string{judgeClip(long, 60), judgeClip(long, 60), judgeClip(long, 60), "and 9 more"},
			Since: time.Now(), Age: "12d"})
	}
	details, _ := json.Marshal(noOwnerBrief{Works: listed, More: 30})
	action := WorkReviewAction{EventID: "e", WorkID: "w", HandlingID: "h", ProviderTurnID: "p", DeliveryWorkRevision: 1,
		Kind: noOwnerEventKind, Summary: noOwnerSummary(make([]OwnerlessWork, 8), 30), DetailsJSON: string(details)}
	if _, err := marshalDirectWorkEventInput(action, Work{Title: "Works with no owner", NextAction: noOwnerNext}); err != nil {
		t.Fatal(err)
	}
}

// Eight unasked waits at their longest fit too: each is read whole.
func TestEightUnaskedWaitsFitTheEventInput(t *testing.T) {
	var listed []OwnerlessWork
	for i := 0; i < noOwnerListLimit; i++ {
		listed = append(listed, OwnerlessWork{WorkID: strings.Repeat("a", 36), Title: judgeClip(strings.Repeat("测", 600), 80), Status: WorkWaiting,
			Why: NoOwnerUnasked, Line: judgeClip(strings.Repeat("测", 600), 80), Unmet: []string{judgeClip(strings.Repeat("测", 600), unaskedMax)}, Since: time.Now(), Age: "1h"})
	}
	details, _ := json.Marshal(noOwnerBrief{Works: listed, More: 30})
	action := WorkReviewAction{EventID: "e", WorkID: "w", HandlingID: "h", ProviderTurnID: "p", DeliveryWorkRevision: 1,
		Kind: noOwnerEventKind, Summary: noOwnerSummary(listed, 30), DetailsJSON: string(details)}
	if _, err := marshalDirectWorkEventInput(action, Work{Title: "Works with no owner", NextAction: noOwnerNext}); err != nil {
		t.Fatal(err)
	}
}

// Eight acceptance gaps at their longest, in Chinese (the read has answered
// in the person's language), still fit Brain's event input: a gap is listed
// whole, unlike the other reasons' unmet lines.
func TestEightUncheckedGapsFitTheEventInput(t *testing.T) {
	gap, _ := parseAcceptanceVerdict(json.RawMessage(`{"checked":"none","gap":"` + strings.Repeat("测", 900) + `","reason":""}`))
	var listed []OwnerlessWork
	for i := 0; i < noOwnerListLimit; i++ {
		listed = append(listed, OwnerlessWork{WorkID: strings.Repeat("a", 36), Title: judgeClip(strings.Repeat("测", 600), 80), Status: WorkDone,
			Why: NoOwnerUnchecked, Line: judgeClip(strings.Repeat("测", 600), 80), Unmet: []string{gap.Gap}, Since: time.Now(), Age: "1h"})
	}
	details, _ := json.Marshal(noOwnerBrief{Works: listed, More: 30})
	action := WorkReviewAction{EventID: "e", WorkID: "w", HandlingID: "h", ProviderTurnID: "p", DeliveryWorkRevision: 1,
		Kind: noOwnerEventKind, Summary: noOwnerSummary(listed, 30), DetailsJSON: string(details)}
	if _, err := marshalDirectWorkEventInput(action, Work{Title: "Works with no owner", NextAction: noOwnerNext}); err != nil {
		t.Fatal(err)
	}
}

var _ = watcher.EvidenceControl

// A complete result the closure judge never settles (it keeps failing, or
// the Host has none) is listed once a day has passed with nothing owning it.
func TestAResultTheJudgeNeverSettlesIsListedAfterADay(t *testing.T) {
	judge := &fakeJudge{err: errors.New("headless judge timed out after 1m30s")}
	store, service, item := endedHandlingFixture(t, judge)
	judgedOutcomes(t, store, item.ID, OutcomeDone)
	runSettle(t, service)
	raiseNoOwner(t, service)
	if got := noOwnerLists(t, store); len(got) != 0 {
		t.Fatalf("listed while the judge still owns it: %d", len(got))
	}
	later := service.nowUTC().Add(WaitDefaultEnd)
	service.now = func() time.Time { return later }
	runSettle(t, service)
	raiseNoOwner(t, service)
	lists := noOwnerLists(t, store)
	if len(lists) != 1 || listedOn(t, store, lists[0])[item.ID].Why != NoOwnerUnsettled {
		t.Fatalf("lists = %+v", lists)
	}
	if got, _ := store.Work(item.ID); got.Status == WorkDone {
		t.Fatal("a judge failure closed the Work")
	}
}

// More Works than a list holds: the unread list is delivered as it is, not
// replaced every minute by one with the same Works, and the rest wait for the
// next list without being marked.
func TestAFullListIsNotReplacedEveryMinute(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	soon := clock.now.Add(time.Hour)
	var all []Work
	for i := 0; i < noOwnerListLimit+2; i++ {
		all = append(all, parkedWork(t, store, service, fmt.Sprintf("wait %d", i), "a reply", &soon))
	}
	clock.advance(2 * time.Hour)
	for range 3 {
		raiseNoOwner(t, service)
		clock.advance(time.Minute)
	}
	lists := noOwnerLists(t, store)
	if len(lists) != 1 || lists[0].Status == WorkCancelled {
		t.Fatalf("lists = %+v, want one open list", lists)
	}
	listed := listedOn(t, store, lists[0])
	if len(listed) != noOwnerListLimit {
		t.Fatalf("listed %d, want %d", len(listed), noOwnerListLimit)
	}
	unmarked := 0
	for _, item := range all {
		got, _ := store.Work(item.ID)
		if got.Unowned == nil {
			unmarked++
		}
	}
	if unmarked != 2 {
		t.Fatalf("unmarked = %d, want the 2 the list could not hold", unmarked)
	}
}

// A list Brain was handed a day ago and still holds (a quarantined delivery)
// no longer stops the next one, which carries its Works.
func TestAStuckListDoesNotStopTheNext(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	if err := store.SetHostSession("host", "codex"); err != nil {
		t.Fatal(err)
	}
	soon := clock.now.Add(time.Hour)
	first := parkedWork(t, store, service, "Release check", "the release", &soon)
	clock.advance(2 * time.Hour)
	raiseNoOwner(t, service)
	if _, ok, err := store.ClaimNextReviewAction("host"); err != nil || !ok {
		t.Fatalf("claim = %v %v", ok, err)
	}
	clock.advance(time.Hour)
	raiseNoOwner(t, service)
	if got := noOwnerLists(t, store); len(got) != 1 {
		t.Fatalf("a list was raised while Brain had one: %d", len(got))
	}
	clock.advance(WaitDefaultEnd)
	raiseNoOwner(t, service)
	lists := noOwnerLists(t, store)
	if len(lists) != 2 {
		t.Fatalf("lists after a day stuck = %d, want 2", len(lists))
	}
	newest := lists[0]
	if lists[1].CreatedAt.After(newest.CreatedAt) {
		newest = lists[1]
	}
	if _, ok := listedOn(t, store, newest)[first.ID]; !ok {
		t.Fatal("the next list does not carry the stuck list's Work")
	}
}

// The list is Brain's: it never shows in the person's current Work or chat.
func TestTheNoOwnerListNeverReachesThePerson(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	if err := store.SetChatState(ChatState{ThreadID: "brain_thread"}); err != nil {
		t.Fatal(err)
	}
	soon := clock.now.Add(time.Hour)
	parkedWork(t, store, service, "Release check", "the release", &soon)
	clock.advance(2 * time.Hour)
	raiseNoOwner(t, service)
	if len(noOwnerLists(t, store)) != 1 {
		t.Fatal("no list raised")
	}
	snapshot, err := service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, current := range snapshot.CurrentWork {
		if strings.HasPrefix(current.ID, noOwnerWorkPrefix) {
			t.Fatalf("the list is in the person's current Work: %+v", current)
		}
	}
	rows, err := store.ThreadTimeline("brain_thread", 80)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if strings.Contains(row.Body, "no owner") || strings.Contains(row.WorkID, noOwnerWorkPrefix) {
			t.Fatalf("the list reached the person's chat: %+v", row)
		}
	}
}

// 12-04: the closed-Work reading listed "confirm the chip shows Expert" as a
// leftover because the result's last words ("the chip read Expert") were cut
// at 200 runes. The progress judge reads the last result whole, and the
// result file it names.
func TestTheProgressJudgeReadsTheLastResultWholeAndItsResultFile(t *testing.T) {
	store, service, _ := waitEndFixture(t)
	item, err := store.CreateWork(Work{Title: "kind picker", Objective: "press the picker and read the chip"})
	if err != nil {
		t.Fatal(err)
	}
	resultFile := filepath.Join(store.WorkspacePath(), "worklog", "kind-picker", "RESULT.md")
	if err := os.MkdirAll(filepath.Dir(resultFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resultFile, []byte("release checked: the picker closed by itself"), 0o600); err != nil {
		t.Fatal(err)
	}
	summary := "Last output: " + strings.Repeat("listed the kinds in order. ", 12) +
		"Pressed the second kind. Verified the picker was closed and the chip read Second. Report: " + resultFile
	if _, _, err := store.AppendWorkEvent(WorkEvent{WorkID: item.ID, Kind: "turn_lost", DedupeKey: "lost:1", SourceName: "worker", Summary: summary}); err != nil {
		t.Fatal(err)
	}
	brief, _, _, _, _ := service.progressBrief(item, nil)
	if !strings.Contains(brief, "the chip read Second") {
		t.Fatalf("the brief cuts the last result:\n%s", brief)
	}
	if !strings.Contains(brief, "the picker closed by itself") {
		t.Fatalf("the brief lacks the result file the last result names:\n%s", brief)
	}
}

// 12-04 (8f26535b): the Worker's result and its RESULT.md showed the What's
// New lines, the Find path and the kept Worker done; Brain closed with a short
// reason that did not repeat them, and the judge read only that reason as the
// last result and listed all three as unmet. Brain's reason adds to the
// Worker's result and its file; it never replaces them.
func TestBrainsCloseReasonAddsToTheWorkersResultAndItsFile(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	item, err := store.CreateWork(Work{Title: "follow-up", Objective: "a person's message to a Worker lands on its Work"})
	if err != nil {
		t.Fatal(err)
	}
	resultFile := filepath.Join(store.WorkspacePath(), "worklog", "follow-up", "RESULT.md")
	if err := os.MkdirAll(filepath.Dir(resultFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resultFile, []byte("3. What's New lines added. 4. Find reaches the Worker through its Work; until_done keeps its Worker 48 h."), 0o600); err != nil {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(time.Minute)
	if _, _, err := store.AppendWorkEvent(WorkEvent{WorkID: item.ID, Kind: "turn_done", DedupeKey: "done:1", SourceName: "worker",
		Summary: "Done: What's New lines written; the Find path to the Worker works. Report: " + resultFile}); err != nil {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(time.Minute)
	current, _ := store.Work(item.ID)
	if _, err := store.CloseWork(WorkCloseRequest{
		WorkID: item.ID, ExpectedRevision: current.Revision, Status: WorkDone, Actor: "brain", Reason: "Reviewed; no revision needed.",
	}); err != nil {
		t.Fatal(err)
	}
	events, err := store.ListWorkEvents(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	worker, reason := resultParts(events)
	if !strings.Contains(worker, "What's New lines written") || reason != "Reviewed; no revision needed." {
		t.Fatalf("parts = %q / %q", worker, reason)
	}
	if got := lastResult(events); !strings.Contains(got, "the Find path to the Worker works") || !strings.Contains(got, "no revision needed") {
		t.Fatalf("the last result lost one part: %q", got)
	}
	closed, _ := store.Work(item.ID)
	brief, _, _, _, _ := service.progressBrief(closed, nil)
	for _, want := range []string{"What's New lines written", "until_done keeps its Worker 48 h", "Reviewed; no revision needed."} {
		if !strings.Contains(brief, want) {
			t.Fatalf("the brief lacks %q:\n%s", want, brief)
		}
	}

	// A Worker result after the close is newer than the close reason.
	clock.now = clock.now.Add(time.Minute)
	if _, _, err := store.AppendWorkEvent(WorkEvent{WorkID: item.ID, Kind: "turn_done", DedupeKey: "done:2", SourceName: "worker", Summary: "Second pass done."}); err != nil {
		t.Fatal(err)
	}
	events, _ = store.ListWorkEvents(item.ID)
	if got := lastResult(events); got != "Second pass done." {
		t.Fatalf("an older close reason joined a newer result: %q", got)
	}
}

// 12-04 (234338a0, bb138005, 1dd9b19f): Brain closes a Work while handling that
// Work's result Event, which still holds the Host lane. The close was refused,
// Brain fell back to a reasonless done, and the no-owner list reported the
// Work Brain had just closed. Closing from that handling ends it, keeps the
// reason as the Work's last result and leaves nothing to list.
func TestBrainClosesTheWorkItIsHandlingWithAReason(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const hostID = "brain-host:@close-in-handling"
	if err := store.SetHostSession(hostID, "codex"); err != nil {
		t.Fatal(err)
	}
	host := &classifier.Worker{ID: hostID, Hidden: true, State: classifier.StateDone}
	fw := &fakeWatcher{
		sessions:         map[string]*classifier.Worker{hostID: host},
		ownedGenerations: map[string]string{hostID: "host-generation"},
		outcomes:         map[string]watcher.InputOutcome{},
		turnStore:        store,
	}
	service := newTestService(t, store, fw, nil)
	item := createSignalTestWork(t, store, "Close what Brain checked", "mewla-worker-worker:@1")
	event := appendSignalTestEvent(t, store, item, "close-in-handling")
	if delivered, err := service.ReconcileHostLane(); err != nil || !delivered {
		t.Fatalf("delivery=%v err=%v", delivered, err)
	}
	requireReviewDelivered(t, store, item.ID)
	current, _ := store.Work(item.ID)

	// An outside close (no handling behind it) is still refused.
	reason := "Checked the result: all three files exist and the tests pass."
	if _, err := store.CloseWork(WorkCloseRequest{
		WorkID: item.ID, ExpectedRevision: current.Revision, Status: WorkDone, Actor: "brain", Reason: reason,
	}); !errors.Is(err, ErrWorkCloseConflict) {
		t.Fatalf("an outside close while the lane is held: %v", err)
	}

	if _, err := service.CloseWork(WorkCloseRequest{
		WorkID: item.ID, ExpectedRevision: current.Revision, Status: WorkDone, Actor: "brain", Reason: reason,
	}); err != nil {
		t.Fatalf("Brain's close from its own handling: %v", err)
	}
	closed, _ := store.Work(item.ID)
	if closed.Status != WorkDone || closed.Review != nil {
		t.Fatalf("the Work did not close and end its review: %+v", closed)
	}
	if live, ok, err := store.LiveReviewHandling(item.ID); err != nil || ok {
		t.Fatalf("the handling is still live: %+v %v %v", live, ok, err)
	}
	handled, found, err := store.WorkEvent(event.ID)
	if err != nil || !found || handled.HandledAt == nil || handled.Disposition != WorkDispositionComplete ||
		handled.DispositionSummary != reason {
		t.Fatalf("the Event was not handled by the close: %+v found=%v err=%v", handled, found, err)
	}
	events, err := store.ListWorkEvents(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := lastResult(events); got != reason {
		t.Fatalf("the judge reads %q, want Brain's reason", got)
	}
	raiseNoOwner(t, service)
	if lists := noOwnerLists(t, store); len(lists) != 0 {
		t.Fatalf("a Work Brain closed was listed: %d", len(lists))
	}
}

// 12-04 (69d89648): the owner answered "wait" to a question card; the judge
// listed the unstarted backend steps as leftovers. A step the person deferred
// with no time is held, not unowned: the instructions say so (the real-model
// case is l09 in testdata/leftovers_eval.json).
func TestTheLeftoversRuleExcludesWhatThePersonDeferred(t *testing.T) {
	if !strings.Contains(progressInstructions, "declined or deferred with no time") {
		t.Fatal("the leftovers rule lost the person's deferral")
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "leftovers_eval.json"))
	if err != nil || !strings.Contains(string(raw), "l09-person-deferred-no-date") {
		t.Fatalf("the deferral case is missing from the eval set: %v", err)
	}
}

// 12-04 (511e45b6, a part of a shared brief): the objective named the shared
// brief by path and part A's brief by bare name; the judge read only the shared
// brief (every Worker's parts), and the result file named bare in Brain's close
// reason never. A bare name resolves beside a file the text names by path, and
// the brief's two files do not take the result file's place.
func TestAPartBriefAndItsResultFileReachTheJudgeByBareName(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	dir := filepath.Join(store.WorkspacePath(), "worklog", "rework")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"BRIEF-common.md": "shared: six requirements across parts A, B and C",
		"BRIEF-A.md":      "part A: only R1 and R2",
		"RESULT-A.md":     "migration proven on a fresh database and on a copy of the test database",
		"BRIEF-C.md":      "part C is not this Work's",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	item, err := store.CreateWork(Work{Title: "part A", Objective: "Read " + filepath.Join(dir, "BRIEF-common.md") + ", then BRIEF-A.md, and do part A."})
	if err != nil {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(time.Minute)
	if _, _, err := store.AppendWorkEvent(WorkEvent{WorkID: item.ID, Kind: "turn_done", DedupeKey: "done:1", SourceName: "worker", Summary: "R1 and R2 done; RESULT-A.md written"}); err != nil {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(time.Minute)
	current, _ := store.Work(item.ID)
	if _, err := store.CloseWork(WorkCloseRequest{
		WorkID: item.ID, ExpectedRevision: current.Revision, Status: WorkDone, Actor: "brain", Reason: "Read RESULT-A.md incl. follow-ups: R1+R2 on dev",
	}); err != nil {
		t.Fatal(err)
	}
	closed, _ := store.Work(item.ID)
	brief, _, _, _, _ := service.progressBrief(closed, nil)
	for _, want := range []string{"six requirements across parts A, B and C", "part A: only R1 and R2", "migration proven on a fresh database"} {
		if !strings.Contains(brief, want) {
			t.Fatalf("the brief lacks %q:\n%s", want, brief)
		}
	}
	if strings.Contains(brief, "part C is not this Work's") {
		t.Fatalf("a file nothing names was read:\n%s", brief)
	}
}

// 12-04 (note-compaction:current.md:20261204T071847Z): the objective names the
// archived previous version of the note, whose own header says "history goes to
// the item's worklog folder"; the judge read it as a brief and listed history
// not moved there. The archive is not a brief file; the judge is told what a
// compaction is, with the note's measured size.
func TestACompactionWorkIsJudgedOnItsOwnBudgetNotTheArchivedNote(t *testing.T) {
	store, service, _ := waitEndFixture(t)
	if err := os.MkdirAll(store.NoteArchiveDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(store.NoteArchiveDir(), "20261204T071847Z-current.md")
	if err := os.WriteFile(archive, []byte("history goes to the item's worklog folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateWork(Work{
		ID: noteCompactionPrefix + "current.md:20261204T071847Z", Title: "Compact current.md",
		Objective: "Bring current.md under its 16 KiB budget (now 16 KiB) without losing what still matters; the full version is archived at " + archive + ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	brief, _, _, _, _ := service.progressBrief(item, nil)
	if strings.Contains(brief, "history goes to the item's worklog folder") {
		t.Fatalf("the archived note was read as a brief file:\n%s", brief)
	}
	if !strings.Contains(brief, "A note compaction") || !strings.Contains(brief, noteCompactionRule) {
		t.Fatalf("the judge is not told what a compaction is:\n%s", brief)
	}
	other, err := store.CreateWork(Work{Title: "not a compaction", Objective: "do something"})
	if err != nil {
		t.Fatal(err)
	}
	if brief, _, _, _, _ := service.progressBrief(other, nil); strings.Contains(brief, "A note compaction") {
		t.Fatalf("an ordinary Work got the compaction text:\n%s", brief)
	}
}

// 12-04 (a part-brief Worker and Brain's own bookkeeping): the leftovers rule
// says a Work is judged on the part its objective assigns, and that a step the
// brief asked for and the result does not restate is not a leftover (the
// real-model cases are l10-l14 in testdata/leftovers_eval.json).
func TestTheLeftoversRuleScopesAPartAndIgnoresUnrestatedSteps(t *testing.T) {
	for _, want := range []string{"names one part of it", "other Works' even when no card", "\"confirm that it was done\" is never a leftover"} {
		if !strings.Contains(progressInstructions, want) {
			t.Fatalf("the leftovers rule lost %q", want)
		}
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "leftovers_eval.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"l10-part-brief-judged-on-its-part", "l11-brains-own-bookkeeping", "l12-note-compaction-own-rules", "l13-part-brief-own-step-undone", "l14-bookkeeping-failed"} {
		if !strings.Contains(string(raw), id) {
			t.Fatalf("the eval set lacks %s", id)
		}
	}
}
