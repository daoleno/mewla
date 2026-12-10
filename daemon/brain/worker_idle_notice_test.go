package brain

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// Case 12-10 (Work 0467588c, Sidecar): the Worker checked in `running` with a
// 30-minute lease, then ended its provider turn with "Still waiting on Brain:"
// and three questions. A leftover background shell kept its pane "waiting on
// background work", so the sweep renewed its ownership for four hours and
// Brain heard nothing until the owner asked.

// idleReviews are the Work's open-or-past runtime notices to Brain about an
// idle Worker that keeps its Work.
func idleNotices(t *testing.T, store *Store, workID string) []WorkEvent {
	t.Helper()
	events, err := store.ListWorkEvents(workID)
	if err != nil {
		t.Fatal(err)
	}
	var notices []WorkEvent
	for _, event := range events {
		if strings.Contains(event.DedupeKey, "@asked:") || strings.Contains(event.DedupeKey, "@idle:") {
			notices = append(notices, event)
		}
	}
	return notices
}

func resolveContinue(t *testing.T, store *Store, workID string) {
	t.Helper()
	st, err := store.FSM().State(lifecycle.WorkID(workID))
	if err != nil || st.Review == nil {
		t.Fatalf("no review to resolve: %v", err)
	}
	if _, err := store.FSM().ResolveReview(st.ID, st.Review.EventID, lifecycle.ResolveReviewInput{
		Disposition: lifecycle.DispositionContinue, Actor: "brain",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SyncWorkProjection(workID); err != nil {
		t.Fatal(err)
	}
}

func TestIdleWorkerBehindBackgroundWorkReachesBrainOnceItsCheckInRunsOut(t *testing.T) {
	f := newIdleWorkerFixture(t, 1800)
	f.fake.waiting = true
	// Inside the Worker's own 30-minute check-in nothing is raised.
	for i := 0; i < 6; i++ {
		f.advance(5 * time.Minute)
		if st := f.state(t); st.Review != nil {
			t.Fatalf("Brain was told at +%d min, inside the Worker's own check-in: %+v", (i+1)*5, st.Review)
		}
	}
	// Past it (and the grace), Brain hears once; the Worker keeps the Work.
	for i := 0; i < 4; i++ {
		f.advance(5 * time.Minute)
	}
	st := f.state(t)
	if st.Attempt == nil || st.Review == nil || st.Review.Reason != "session.needs_input" {
		t.Fatalf("an idle Worker whose check-in ran out did not reach Brain: attempt=%v review=%+v", st.Attempt != nil, st.Review)
	}
	notices := idleNotices(t, f.store, f.item.ID)
	if len(notices) != 1 || notices[0].Kind != "session.stale" ||
		!strings.Contains(notices[0].Summary, "background") || !strings.Contains(notices[0].Summary, "not released") {
		t.Fatalf("notice = %+v", notices)
	}
	item, err := f.store.Work(f.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Review == nil {
		t.Fatal("the review is not projected on the Work")
	}
	// Brain says continue: the same idle stretch is not raised again, and the
	// Worker is never released as lost while its background work runs.
	resolveContinue(t, f.store, f.item.ID)
	for i := 0; i < 36; i++ {
		f.advance(5 * time.Minute)
		st := f.state(t)
		if st.Attempt == nil || (st.Review != nil && st.Review.Reason == "turn_lost") {
			t.Fatalf("the waiting Worker was released: %+v", st.Review)
		}
		if st.Review != nil {
			t.Fatalf("the same idle stretch was raised again: %+v", st.Review)
		}
	}
	if got := len(idleNotices(t, f.store, f.item.ID)); got != 1 {
		t.Fatalf("%d notices for one idle stretch", got)
	}
	// The Worker is woken by its background work and ends another turn
	// without checking in: that end is told too.
	f.fake.providerEvidence["worker"] = watcher.ProviderActivityObservation{
		ID: "activity-2", Status: "completed", StartedAt: f.now, ProgressAt: f.now, SettledAt: f.now.Add(10 * time.Second),
	}
	// The sweep looks again once the lease it renews itself lapses: within
	// ten minutes.
	for i := 0; i < 3 && f.state(t).Review == nil; i++ {
		f.advance(5 * time.Minute)
	}
	if st := f.state(t); st.Review == nil || st.Attempt == nil {
		t.Fatalf("a second silent turn end did not reach Brain: %+v", st.Review)
	}
	if got := len(idleNotices(t, f.store, f.item.ID)); got != 2 {
		t.Fatalf("%d notices, want 2", got)
	}
}

// A Worker whose provider is still running is not idle, whatever its lease.
func TestRunningWorkerBehindBackgroundWorkIsNotRaised(t *testing.T) {
	f := newIdleWorkerFixture(t, 300)
	f.fake.waiting = true
	for i := 0; i < 24; i++ {
		f.fake.providerEvidence["worker"] = watcher.ProviderActivityObservation{
			ID: "activity", Status: "running", StartedAt: f.accepted, ProgressAt: f.now,
		}
		f.advance(5 * time.Minute)
	}
	if st := f.state(t); st.Review != nil || st.Attempt == nil {
		t.Fatalf("a running Worker was raised or released: %+v", st.Review)
	}
}

const longEndingInQuestions = "The anchor scoring is finished: the number re-listen does not ship. " +
	"It makes the transcript slightly worse, by 0.50 points, and helped in none of the 6 calls. " +
	"It checked 2,178 numbers and changed 59, which created 28 new errors and fixed 5. " +
	"Most of the new errors are real damage to years and exact values. It was also worse on syn2. " +
	"Final anchor results: 6 real bank earnings calls, 10.5 h, 4,603 facts. The product beats live by 4.2 points. " +
	"The rewrites-removed row drops facts where both readings miss identically; that rule held in 28 of 30 checks. " +
	"Doubao whole-sentence as a third reading gives no gain, so it isn't used. RESULT items are updated.\n\n" +
	"Still waiting on Brain:\n- the gateway key and route for gemini-3.8-flash;\n- whether Record the Room gets a global hotkey;\n" +
	"- whether to patch the diarization library."

func TestTheJudgeSeesTheEndOfTheWorkersLastMessage(t *testing.T) {
	created := time.Date(2026, 12, 10, 8, 34, 0, 0, time.UTC)
	item := Work{ID: "w", Title: "Sidecar", CreatedAt: created, Objective: "# Sidecar\nShip it."}
	conversation := work.CodexConversation{Events: []work.CodexConversationEvent{
		{Kind: "assistant_message", Timestamp: created.Add(time.Hour).Format(time.RFC3339), Body: "numfix finished; scoring."},
		{Kind: "assistant_message", Timestamp: created.Add(2 * time.Hour).Format(time.RFC3339), Body: longEndingInQuestions},
	}}
	brief, _ := buildProgressBrief(item, conversation, nil, nil, created.Add(3*time.Hour))
	for _, want := range []string{"Still waiting on Brain", "whether to patch the diarization library"} {
		if !strings.Contains(brief, want) {
			t.Errorf("the judge's brief lacks the end of the Worker's last message: %q", want)
		}
	}
	if !strings.Contains(progressSchema, `"waiting_on_brain"`) || !strings.Contains(progressInstructions, "waiting_on_brain") {
		t.Error("the judge has no field for what a Worker's ended turn leaves Brain to answer")
	}
}

// judgeAsks wires the idle-Worker fixture to a progress judge that reads the
// Worker's transcript and answers with waitingOnBrain.
func judgeAsks(t *testing.T, f *idleWorkerFixture, waitingOnBrain string) *fakeProgressModel {
	t.Helper()
	answer, err := json.Marshal(map[string]any{
		"measurable": true, "reason": "anchors scored", "reopened": []any{}, "dropped": []any{},
		"outcomes": []any{map[string]any{"id": "o1", "text": "Benchmark run", "weight": 1, "state": "doing", "proof": []int{}}},
		"title":    "Sidecar", "line": "Anchors scored", "next": "Ship", "project": "Sidecar", "ask": "", "asked": []int{},
		"step":             map[string]any{"kind": "", "text": "", "note": ""},
		"leftovers":        []string{},
		"waiting_on_brain": waitingOnBrain,
	})
	if err != nil {
		t.Fatal(err)
	}
	model := &fakeProgressModel{answers: []string{string(answer)}}
	f.service.SetProgressAsker(model.ask)
	f.service.progress.loading = func(WorkTranscriptLink) (work.CodexConversation, error) {
		return work.CodexConversation{Events: []work.CodexConversationEvent{
			{Kind: "assistant_message", Timestamp: f.now.Format(time.RFC3339), Body: longEndingInQuestions},
		}}, nil
	}
	return model
}

func TestAnEndedTurnThatAsksBrainReachesBrainAtOnce(t *testing.T) {
	f := newIdleWorkerFixture(t, 1800)
	f.fake.waiting = true // a leftover shell: the sweep alone would wait out the lease
	judgeAsks(t, f, "Gateway key and route for gemini-3.8-flash; a global hotkey for Record the Room?; patch the diarization library?")
	f.now = f.now.Add(time.Minute)
	f.service.judgeProgress(context.Background(), f.item.ID)
	st := f.state(t)
	if st.Attempt == nil || st.Review == nil || st.Review.Reason != "session.needs_input" {
		t.Fatalf("a turn that ended asking Brain did not reach it: attempt=%v review=%+v", st.Attempt != nil, st.Review)
	}
	notices := idleNotices(t, f.store, f.item.ID)
	if len(notices) != 1 || notices[0].Kind != "session.needs_input" || !strings.Contains(notices[0].Summary, "gemini-3.8-flash") {
		t.Fatalf("notice = %+v", notices)
	}
	// Re-judging the same turn end after Brain answered raises nothing new.
	resolveContinue(t, f.store, f.item.ID)
	f.now = f.now.Add(15 * time.Minute)
	f.service.judgeProgress(context.Background(), f.item.ID)
	if st := f.state(t); st.Review != nil {
		t.Fatalf("the same turn end was raised twice: %+v", st.Review)
	}
	if got := len(idleNotices(t, f.store, f.item.ID)); got != 1 {
		t.Fatalf("%d notices for one turn end", got)
	}
}

func TestAJudgedAskIsNotRaisedWhileTheWorkerStillWorks(t *testing.T) {
	f := newIdleWorkerFixture(t, 1800)
	f.fake.providerEvidence["worker"] = watcher.ProviderActivityObservation{
		ID: "activity", Status: "running", StartedAt: f.now, ProgressAt: f.now,
	}
	judgeAsks(t, f, "Which key should I use?")
	f.service.judgeProgress(context.Background(), f.item.ID)
	if st := f.state(t); st.Review != nil {
		t.Fatalf("raised while the provider still runs: %+v", st.Review)
	}
}

func TestAJudgmentWithNoAskRaisesNothing(t *testing.T) {
	f := newIdleWorkerFixture(t, 1800)
	judgeAsks(t, f, "")
	f.service.judgeProgress(context.Background(), f.item.ID)
	if st := f.state(t); st.Review != nil {
		t.Fatalf("raised with nothing asked: %+v", st.Review)
	}
}

// 12-10 live: the judge wrote the two characters `""` for no ask, and Brain
// was asked the question `""`.
func TestAPlaceholderForNoAskRaisesNothing(t *testing.T) {
	for _, placeholder := range []string{`""`, "none", "N/A", " ''. ", "—"} {
		f := newIdleWorkerFixture(t, 1800)
		judgeAsks(t, f, placeholder)
		f.service.judgeProgress(context.Background(), f.item.ID)
		if st := f.state(t); st.Review != nil {
			t.Fatalf("placeholder %q raised a review: %+v", placeholder, st.Review)
		}
	}
	if got := judgedAsk(`"Which key: staging or prod?"`); got != "Which key: staging or prod?" {
		t.Fatalf("a real ask was changed: %q", got)
	}
}
