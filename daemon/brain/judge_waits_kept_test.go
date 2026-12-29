package brain

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The progress judge's and the acceptance check's waits after failed calls are
// kept over restarts, and one route's failures are one wait for every Work.

// sweep runs the progress judge's loop for span, a minute a step.
func (f *progressJudgeFixture) sweep(t *testing.T, span time.Duration) {
	t.Helper()
	for at := time.Duration(0); at < span; at += time.Minute {
		f.advance(time.Minute)
		f.service.requestChanged()
		for f.judgeDue(t) {
		}
	}
}

func (f *progressJudgeFixture) judged(t *testing.T) int {
	t.Helper()
	if progress := f.work(t).Progress; progress != nil {
		return progress.Judgments
	}
	return 0
}

func TestAFailingProgressJudgeStaysQuietOverRestarts(t *testing.T) {
	f := newProgressJudgeFixture(t, answerOneOfThree)
	f.reportVia(t, "running", "working", "one report, then nothing for weeks")
	f.model.err = errors.New("API Error: 403")

	for range 31 {
		f.restart(t)
		f.sweep(t, 24*time.Hour)
	}
	failed := len(f.model.prompts)
	if failed < 2 || failed > monthsCalls {
		t.Fatalf("a failing judgment was asked %d times in 31 days", failed)
	}
	t.Logf("failing progress judge, one quiet Work, 31 days: %d calls", failed)

	f.model.err = nil
	f.sweep(t, idleRetryMax+time.Hour)
	if after := len(f.model.prompts) - failed; after != 1 || f.judged(t) != 1 {
		t.Fatalf("after the cause was gone: %d calls, %d judgments", after, f.judged(t))
	}
}

// A Work still reporting is not left behind by a long wait, before or after a
// restart, and does not turn every report into a call.
func TestAWorkThatStillReportsWaitsAtMostAnHour(t *testing.T) {
	f := newProgressJudgeFixture(t, answerOneOfThree)
	f.model.err = errors.New("API Error: 429")
	seq := 0
	report := func(span time.Duration) {
		t.Helper()
		for at := time.Duration(0); at < span; at += 5 * time.Minute {
			seq++
			f.reportVia(t, "running", "working", "step "+strconv.Itoa(seq))
			f.sweep(t, 5*time.Minute)
		}
	}
	report(24 * time.Hour)
	day := len(f.model.prompts)
	if day < 20 || day > 30 {
		t.Fatalf("a running Work was asked %d times in a day of failures, want about one an hour", day)
	}
	t.Logf("failing progress judge, one running Work, a day: %d calls", day)

	f.restart(t)
	f.model.err = nil
	report(time.Hour + 10*time.Minute)
	if f.judged(t) == 0 {
		t.Fatal("not judged within about an hour of the cause going")
	}
}

// routeModel answers for every Work, fails them all while down, and always
// fails a Work whose brief says "poison".
type routeModel struct {
	down  bool
	asked []string
}

func (m *routeModel) ask(_ context.Context, _, prompt, _ string) (json.RawMessage, float64, error) {
	m.asked = append(m.asked, prompt)
	if m.down || strings.Contains(prompt, "poison") {
		return nil, 0, errors.New("context deadline exceeded")
	}
	return json.RawMessage(answerOneOfThree), 0, nil
}

func (m *routeModel) about(word string) (n int) {
	for _, prompt := range m.asked {
		if strings.Contains(prompt, word) {
			n++
		}
	}
	return n
}

// worksToJudge makes a Work per title and queues each.
func worksToJudge(t *testing.T, f *progressJudgeFixture, titles ...string) []string {
	t.Helper()
	var ids []string
	for _, title := range titles {
		item, err := f.store.CreateWork(Work{Title: title, Objective: title})
		if err != nil {
			t.Fatal(err)
		}
		f.service.requestProgress(item.ID, "", true)
		ids = append(ids, item.ID)
	}
	return ids
}

// 12-12: a route out of quota was asked by each Work on its own, 233 times in
// six hours.
func TestOneDownRouteIsAskedOnceForAllWorks(t *testing.T) {
	f := newProgressJudgeFixture(t)
	model := &routeModel{down: true}
	f.service.SetProgressAsker(model.ask)
	ids := worksToJudge(t, f, "alpha", "bravo", "charlie", "delta", "echo")

	f.sweep(t, 5*time.Minute)
	if len(model.asked) != 2 {
		t.Fatalf("%d calls in the first minutes of an outage, want 2", len(model.asked))
	}
	f.sweep(t, 6*time.Hour)
	if len(model.asked) > 9 {
		t.Fatalf("%d calls for six Works in six hours of an outage", len(model.asked))
	}
	t.Logf("six Works, a route down six hours: %d calls", len(model.asked))
	// The route answers again and nobody does anything.
	model.down = false
	f.sweep(t, 12*time.Hour)
	for _, id := range ids {
		if item, _ := f.store.Work(id); item.Progress == nil || item.Progress.Judgments == 0 {
			t.Fatalf("not judged after the outage: %s", item.Title)
		}
	}
}

func TestAWorkThatCannotBeJudgedByProgressDoesNotHoldTheRest(t *testing.T) {
	f := newProgressJudgeFixture(t)
	model := &routeModel{}
	f.service.SetProgressAsker(model.ask)
	ids := worksToJudge(t, f, "poison", "alpha")
	for range 24 * 6 {
		for _, id := range ids {
			f.service.requestProgress(id, "", true)
		}
		f.sweep(t, 10*time.Minute)
	}
	if fine := model.about("alpha"); fine < 120 {
		t.Fatalf("the other Work was asked %d times in a day", fine)
	}
	if poisoned := model.about("poison"); poisoned > 30 {
		t.Fatalf("the Work that cannot be judged was asked %d times in a day", poisoned)
	}
}

func TestThePersonAsksTheProgressJudgeAgain(t *testing.T) {
	f := newProgressJudgeFixture(t)
	model := &routeModel{down: true}
	f.service.SetProgressAsker(model.ask)
	worksToJudge(t, f, "alpha", "bravo", "charlie")
	f.sweep(t, 3*24*time.Hour)
	for before := len(model.asked); len(model.asked) == before; {
		f.sweep(t, time.Minute)
	}
	asked := len(model.asked)

	model.down = false
	f.service.retryJudgesNow()
	f.sweep(t, judgeRetryAfter+time.Minute)
	if len(model.asked) == asked {
		t.Fatal("still waiting after the person did something")
	}
}

// A judgment cut off by the daemon stopping is not a failure of the route.
func TestAStoppingDaemonNotesNoFailure(t *testing.T) {
	f := newProgressJudgeFixture(t)
	f.model.err = errors.New("signal: killed")
	stopping, stop := context.WithCancel(context.Background())
	stop()
	_, _ = f.service.judgeKinds(stopping)
	worksToJudge(t, f, "alpha")
	f.advance(progressQuietGap)
	f.service.judgeProgress(stopping, f.service.nextProgressDue())
	if len(f.model.prompts) != 2 {
		t.Fatalf("setup: %d calls", len(f.model.prompts))
	}
	for _, judge := range []string{kindsJudge, progressOfWorks} {
		if kept := f.store.loadJudgeRetry(judge); kept.Failures != 0 {
			t.Fatalf("%s kept %+v", judge, kept)
		}
	}
}

func TestAFailingAcceptanceReadStaysQuietOverRestarts(t *testing.T) {
	store, service, clock := waitEndFixture(t)
	closedWithResult(t, store, clock, "chat-load", "PR merged.", "brain", "Merged.")
	closedWithResult(t, store, clock, "search", "PR merged.", "brain", "Merged.")
	down, calls := true, 0
	ask := func(context.Context, string, string, string) (json.RawMessage, float64, error) {
		calls++
		if down {
			return nil, 0, errors.New("API Error: 403")
		}
		return json.RawMessage(`{"checked":"live_system","gap":"","reason":"checked"}`), 0, nil
	}
	every := func(span time.Duration) {
		for at := time.Duration(0); at < span; at += time.Minute {
			if at%(time.Hour) == 0 {
				next := newTestService(t, store, service.watcher, nil)
				next.now = clock.at
				next.SetAcceptanceAsker(ask)
				service = next
			}
			service.requestAcceptance(context.Background())
			clock.advance(time.Minute)
		}
	}
	every(5 * time.Hour)
	if calls < 2 || calls > 10 {
		t.Fatalf("two claims were asked %d times in five hours of failures and restarts", calls)
	}
	t.Logf("failing acceptance read, two claims, five hours: %d calls", calls)

	// The route answers again while the claims can still be read.
	down = false
	every(acceptanceCloseWindow - 5*time.Hour)
	for _, item := range mustListWork(t, store) {
		if item.Acceptance == nil {
			t.Fatalf("not read once the cause was gone: %s", item.Title)
		}
	}
}

func mustListWork(t *testing.T, store *Store) []Work {
	t.Helper()
	items, err := store.ListWork()
	if err != nil {
		t.Fatal(err)
	}
	return items
}
