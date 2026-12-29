package brain

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// A background model call that fails waits longer each time, and still comes
// back by itself. Both judges here used to ask again every ten minutes for as
// long as they failed: 4464 rounds in 31 days. The daemon starts often, so the
// month here has a restart every day.

const month = 31 * 24 * time.Hour

// monthsCalls is the most a month of failures may ask.
const monthsCalls = 15

// everyTenMinutes runs round as the daemon's passes would, for span.
func everyTenMinutes(clock *fixtureClock, span time.Duration, round func()) {
	for at := time.Duration(0); at < span; at += 10 * time.Minute {
		round()
		clock.advance(10 * time.Minute)
	}
}

func TestAFailingClosureJudgeAsksAHandfulOfTimesAndComesBack(t *testing.T) {
	judge := &fakeJudge{err: errors.New("the route refused")}
	store, service, item := endedHandlingFixture(t, judge)
	clock := &fixtureClock{moment: service.now()}
	service.now = clock.now
	round := func() { runSettle(t, service) }
	restart := func() {
		next := newTestService(t, store, service.watcher, nil)
		next.SetWorkJudge(judge)
		next.now = clock.now
		service = next
	}

	for range 31 {
		restart()
		everyTenMinutes(clock, 24*time.Hour, round)
	}
	failed := len(judge.briefs)
	if failed < 2 || failed > monthsCalls {
		t.Fatalf("a failing judge was asked %d times in 31 days", failed)
	}
	t.Logf("failing closure judge over 31 days: %d calls", failed)

	// The cause goes; nobody does anything.
	judge.err, judge.verdict = nil, JudgeVerdict{Outcome: VerdictDone, Reason: "Relayed."}
	everyTenMinutes(clock, idleRetryMax+10*time.Minute, round)
	if got, _ := store.Work(item.ID); got.Status != WorkDone {
		t.Fatalf("not judged once the cause was gone: %+v", got)
	}
	if after := len(judge.briefs) - failed; after != 1 {
		t.Fatalf("asked %d times after the cause was gone, want once", after)
	}
}

// pickyJudge fails for a Work whose brief says "poison", and keeps the others.
type pickyJudge struct{ poisoned, fine int }

func (j *pickyJudge) Judge(_ context.Context, brief string) (JudgeVerdict, error) {
	if strings.Contains(brief, "poison") {
		j.poisoned++
		return JudgeVerdict{}, errors.New("judge reply is not a verdict")
	}
	j.fine++
	return JudgeVerdict{Outcome: VerdictKeep, Reason: "Still going."}, nil
}

func schedulingService(t *testing.T, judge WorkJudge) (*Service, *fixtureClock) {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service := newTestService(t, store, nil, nil)
	service.SetWorkJudge(judge)
	clock := newFixtureClock()
	service.now = clock.now
	return service, clock
}

func candidateFor(id, title string, revision uint64, changed time.Time) settleItem {
	return settleItem{work: Work{ID: id, Title: title}, revision: revision, changed: changed}
}

func TestOneWorkThatCannotBeJudgedDoesNotHoldUpTheRest(t *testing.T) {
	judge := &pickyJudge{}
	service, clock := schedulingService(t, judge)
	start := clock.now().Add(-time.Hour)
	round := func() {
		service.judgeCandidates([]settleItem{
			candidateFor("a", "poison", 1, start),
			candidateFor("b", "fine", 1, start),
		})
	}
	everyTenMinutes(clock, 20*time.Minute, round)
	if judge.fine != 1 {
		t.Fatalf("the other Work was asked %d times in 20 minutes", judge.fine)
	}
	everyTenMinutes(clock, month, round)
	if judge.poisoned > monthsCalls {
		t.Fatalf("the Work that cannot be judged was asked %d times while others succeeded", judge.poisoned)
	}
}

func TestAChangeToTheWorkOrThePersonAsksAFailingJudgeAgain(t *testing.T) {
	judge := &fakeJudge{err: errors.New("the route refused")}
	service, clock := schedulingService(t, judge)
	candidate := candidateFor("a", "deploy", 1, clock.now().Add(-time.Hour))
	round := func() { service.judgeCandidates([]settleItem{candidate}) }
	everyTenMinutes(clock, month, round)
	// Just after a call, with days to wait.
	for before := len(judge.briefs); len(judge.briefs) == before; clock.advance(10 * time.Minute) {
		round()
	}
	asked := len(judge.briefs)
	expect := func(want int, what string) {
		t.Helper()
		round()
		if got := len(judge.briefs) - asked; got != want {
			t.Fatalf("%s: asked %d more times, want %d", what, got, want)
		}
	}
	clock.advance(time.Hour)
	expect(0, "waiting")
	// A Work that changed, or one that is new.
	candidate = candidateFor("a", "deploy", 2, clock.now())
	clock.advance(judgeRetryAfter)
	expect(1, "the Work changed")
	clock.advance(judgeRetryAfter)
	expect(1, "the Work changed, once")
	// The person writes, or the provider answers again.
	service.retryJudgesNow()
	expect(2, "the person did something")
}

// A Host agent with no judge made no call, so nothing is held back: the next
// Host agent judges within ten minutes.
func TestAHostWithNoJudgeDoesNotBackOff(t *testing.T) {
	judge := &fakeJudge{err: fmt.Errorf("%w: Brain runs codex", ErrNoJudge)}
	service, clock := schedulingService(t, judge)
	candidate := candidateFor("a", "deploy", 1, clock.now().Add(-time.Hour))
	round := func() { service.judgeCandidates([]settleItem{candidate}) }
	everyTenMinutes(clock, 24*time.Hour, round)
	asked := len(judge.briefs)
	judge.err, judge.verdict = nil, JudgeVerdict{Outcome: VerdictKeep, Reason: "Still going."}
	round()
	if len(judge.briefs) != asked+1 {
		t.Fatalf("a Host with a judge waited: %d calls after %d", len(judge.briefs), asked)
	}
}

func TestAFailingKindJudgeAsksAHandfulOfTimesAndComesBack(t *testing.T) {
	f := newProgressJudgeFixture(t)
	f.model.err = errors.New("API Error: 403")
	round := func() { _, _ = f.service.judgeKinds(context.Background()) }

	for range 31 {
		f.restart(t)
		everyTenMinutes(f.fixtureClock, 24*time.Hour, round)
	}
	failed := len(f.model.prompts)
	if failed < 2 || failed > monthsCalls {
		t.Fatalf("a failing kind judge was asked %d times in 31 days", failed)
	}
	t.Logf("failing kind judge over 31 days: %d calls", failed)

	f.model.err = nil
	f.model.answers = []string{fmt.Sprintf(`{"kinds":[{"id":%q,"kind":"fix"}]}`, f.workID)}
	everyTenMinutes(f.fixtureClock, idleRetryMax+10*time.Minute, round)
	if shown := f.work(t).Shown; shown == nil || shown.Kind != "fix" {
		t.Fatalf("not sorted once the cause was gone: %+v", shown)
	}
	if after := len(f.model.prompts) - failed; after != 1 {
		t.Fatalf("asked %d times after the cause was gone, want once", after)
	}
}

// restart is the daemon starting again on the same state.
func (f *progressJudgeFixture) restart(t *testing.T) {
	t.Helper()
	next := newTestService(t, f.store, nil, nil)
	next.SetProgressAsker(f.model.ask)
	next.now = f.service.now
	next.progress.loading = f.service.progress.loading
	f.service = next
}

// An answer with no kind for a Work is an answer, kept over a restart, until
// the Work reads differently or the person hands the kind back.
func TestNoKindIsAnAnswerUntilTheWorkChanges(t *testing.T) {
	f := newProgressJudgeFixture(t, `{"kinds":[]}`)
	round := func() { _, _ = f.service.judgeKinds(context.Background()) }
	everyTenMinutes(f.fixtureClock, 24*time.Hour, round)

	f.restart(t)
	everyTenMinutes(f.fixtureClock, 24*time.Hour, round)
	if len(f.model.prompts) != 1 {
		t.Fatalf("asked %d times about a Work with no answer", len(f.model.prompts))
	}
	if shown := f.work(t).Shown; shown.view() != nil || f.work(t).shownDetail(f.now()).KindAsked != "" {
		t.Fatalf("the mark reaches clients: %+v", shown)
	}

	if _, err := f.store.SetWorkShown(f.workID, ShownTitle, "Fix the login loop", f.now()); err != nil {
		t.Fatal(err)
	}
	everyTenMinutes(f.fixtureClock, 24*time.Hour, round)
	if len(f.model.prompts) != 2 {
		t.Fatalf("asked %d times after the title changed, want 2", len(f.model.prompts))
	}
	if _, err := f.store.SetWorkShown(f.workID, ShownKind, "", f.now()); err != nil {
		t.Fatal(err)
	}
	everyTenMinutes(f.fixtureClock, 24*time.Hour, round)
	if len(f.model.prompts) != 3 {
		t.Fatalf("asked %d times after the kind was handed back, want 3", len(f.model.prompts))
	}
}

// An answer that is not the shape asked for is a failure, not "no kind".
func TestAKindAnswerWithoutKindsIsAFailure(t *testing.T) {
	f := newProgressJudgeFixture(t, `{}`)
	if _, err := f.service.judgeKinds(context.Background()); err == nil {
		t.Fatal("an answer with no kinds passed")
	}
	if shown := f.work(t).Shown; shown != nil && shown.KindAsked != "" {
		t.Fatalf("marked as answered: %+v", shown)
	}
}

func TestAMessageFromThePersonEndsTheWait(t *testing.T) {
	store, service, _, claimed := hostHandlingFixtureOnThread(t, "thread")
	settleCanonicalHostTurnForTest(t, store, "host", claimed.ProviderTurnID)
	service.kinds.failed(store, service.nowUTC())
	prepared, created, err := service.PrepareHostUserInput("host", "receipt", "how is it going?", "brain-thread:thread")
	if err != nil || !created {
		t.Fatalf("prepare = %v, %v", created, err)
	}
	if !service.kinds.waiting(service.nowUTC()) {
		t.Fatal("setup: nothing is waiting")
	}
	if err := service.AdmitHostUserInput(prepared); err != nil {
		t.Fatal(err)
	}
	if service.kinds.waiting(service.nowUTC()) {
		t.Fatal("still waiting after the person wrote")
	}
}
