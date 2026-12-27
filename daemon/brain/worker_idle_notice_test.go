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
	brief, _ := buildProgressBrief(item, conversation, nil, nil, nil, created.Add(3*time.Hour))
	for _, want := range []string{"Still waiting on Brain", "whether to patch the diarization library"} {
		if !strings.Contains(brief, want) {
			t.Errorf("the judge's brief lacks the end of the Worker's last message: %q", want)
		}
	}
	if !strings.Contains(progressSchema, `"waiting_on_brain"`) || !strings.Contains(progressInstructions, "waiting_on_brain") {
		t.Error("the judge has no field for what a Worker's ended turn leaves Brain to answer")
	}
}

// judgeAsks wires the idle-Worker fixture to a progress judge that answers
// with waitingOnBrain about a Worker whose last message ends in questions.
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
	f.says("message-1", longEndingInQuestions)
	return model
}

// says is the Worker's last message as its Session's computer reads it.
func (f *idleWorkerFixture) says(id, text string) {
	f.fake.said = map[string]watcher.AgentMessage{"worker": {ID: id, Text: text}}
}

// ends is one more turn end of the Worker's provider.
func (f *idleWorkerFixture) ends(activity string) {
	f.now = f.now.Add(time.Minute)
	f.fake.providerEvidence["worker"] = watcher.ProviderActivityObservation{
		ID: activity, Status: "completed", StartedAt: f.now, ProgressAt: f.now, SettledAt: f.now.Add(10 * time.Second),
	}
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

// Case 12-24 (Work b9b123fd): a Worker on another computer whose last message
// never reached the judge. The judge read the question from the runtime's own
// earlier notice and the row's line, and Brain was asked to review two merged
// PRs at the end of every turn, after it had said they were merged.
func TestAnAskIsReadOnlyFromTheTurnsOwnLastMessage(t *testing.T) {
	f := newIdleWorkerFixture(t, 1800)
	judgeAsks(t, f, "Review PRs 11 and 12 before merge")
	f.says("message-1", "PRs 11 and 12 are open. Waiting on Brain: review them before I merge.")
	f.service.judgeProgress(context.Background(), f.item.ID)
	if f.state(t).Review == nil {
		t.Fatal("the first, real question did not reach Brain")
	}
	// Brain disposes of it as `mewla work disposition` does, with a note.
	claimAndDeliverTestReview(t, f.store, "brain-host:@stale-ask")
	lease := requireReviewDelivered(t, f.store, f.item.ID)
	if _, _, err := f.store.ResolveWorkReview(WorkReviewDispositionRequest{
		WorkID: f.item.ID, HandlingID: lease.HandlingID, ProviderTurnID: lease.ProviderTurnID,
		ExpectedWorkRevision: lease.DeliveryWorkRevision, Disposition: WorkDispositionContinue,
		Summary: "PRs 11 and 12 are merged",
	}); err != nil {
		t.Fatal(err)
	}

	// The judge is told what was asked and what Brain noted, and the runtime's
	// own notice is not handed back to it as the Worker's result or message.
	item, err := f.store.Work(f.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.says("", "")
	words, _, _ := f.service.workerSaid(item)
	brief, _, _, _, _ := f.service.progressBrief(item, &words.message)
	if !strings.Contains(brief, "Review PRs 11 and 12 before merge | handled: PRs 11 and 12 are merged") {
		t.Errorf("the judge is not told the ask was handled:\n%s", brief)
	}
	for _, unwanted := range []string{"## The Worker's last message", "## The Worker's last result", "with a question for Brain in its last message"} {
		if strings.Contains(brief, unwanted) {
			t.Errorf("the brief of a Worker with no message holds %q:\n%s", unwanted, brief)
		}
	}

	// Later turns end with a computer that sends no message: even a judge that
	// still answers the old question raises nothing.
	for _, activity := range []string{"activity-2", "activity-3"} {
		f.ends(activity)
		f.service.judgeProgress(context.Background(), f.item.ID)
		if st := f.state(t); st.Review != nil {
			t.Fatalf("an ask with no message behind it reached Brain: %+v", st.Review)
		}
	}
	if got := len(idleNotices(t, f.store, f.item.ID)); got != 1 {
		t.Fatalf("%d notices, want the first only", got)
	}
}

// One message is one question, however often the turn around it ends; asking
// again after an answer that did not answer is a new
// message and reaches Brain.
func TestOneMessageIsAskedOnceAndAskingAgainReachesBrain(t *testing.T) {
	f := newIdleWorkerFixture(t, 1800)
	judgeAsks(t, f, "Which key?")
	f.service.judgeProgress(context.Background(), f.item.ID)
	resolveContinue(t, f.store, f.item.ID)
	f.ends("activity-2")
	f.service.judgeProgress(context.Background(), f.item.ID)
	if st := f.state(t); st.Review != nil {
		t.Fatalf("the same message was asked twice: %+v", st.Review)
	}
	f.says("message-2", "That is not the key I meant. Which key?")
	f.ends("activity-3")
	f.service.judgeProgress(context.Background(), f.item.ID)
	if st := f.state(t); st.Review == nil {
		t.Fatal("the question asked again did not reach Brain")
	}
	if got := len(idleNotices(t, f.store, f.item.ID)); got != 2 {
		t.Fatalf("%d notices, want 2", got)
	}
}

// writtenTo is a message sent to the Worker, as its transcript names it.
func (f *idleWorkerFixture) writtenTo(id string) {
	observation := f.fake.providerEvidence["worker"]
	observation.AdmissionID = id
	f.fake.providerEvidence["worker"] = observation
}

// whileJudging runs during runs while the model is answering.
func (f *idleWorkerFixture) whileJudging(model *fakeProgressModel, during func()) {
	f.service.SetProgressAsker(func(ctx context.Context, system, prompt, schema string) (json.RawMessage, float64, error) {
		during()
		return model.ask(ctx, system, prompt, schema)
	})
}

// Case 12-23: the judgment began before the Worker had read Brain's answer and
// ended after its next turn did, so the answered question was raised against
// the new turn end. An ask is old once something was sent to the Worker, and a
// line read in the middle of a turn that ends with another was never what the
// turn ended with.
func TestAnAskThatIsOldWhenJudgedIsNotRaised(t *testing.T) {
	for name, set := range map[string]func(f *idleWorkerFixture, model *fakeProgressModel){
		"the Worker was written to": func(f *idleWorkerFixture, model *fakeProgressModel) {
			f.whileJudging(model, func() {
				f.writtenTo("brain-answer")
				f.says("", "")
			})
		},
		"the Worker was written to and answered": func(f *idleWorkerFixture, model *fakeProgressModel) {
			f.whileJudging(model, func() {
				f.writtenTo("brain-answer")
				f.says("message-2", "The export is ready.")
			})
		},
		"a line on the way, and the turn ended with another": func(f *idleWorkerFixture, model *fakeProgressModel) {
			ended := f.fake.providerEvidence["worker"]
			f.fake.providerEvidence["worker"] = watcher.ProviderActivityObservation{ID: "activity", Status: "running", StartedAt: f.now, ProgressAt: f.now}
			f.whileJudging(model, func() {
				f.fake.providerEvidence["worker"] = ended
				f.says("message-2", "I decided it myself.")
			})
		},
	} {
		f := newIdleWorkerFixture(t, 1800)
		set(f, judgeAsks(t, f, "Confirm the report format before the export"))
		f.service.judgeProgress(context.Background(), f.item.ID)
		if st := f.state(t); st.Review != nil {
			t.Fatalf("%s: a stale ask reached Brain: %+v", name, st.Review)
		}
	}
}

// judgeDue runs the judgment that is due, as the judge's loop does.
func (f *idleWorkerFixture) judgeDue(t *testing.T) bool {
	t.Helper()
	f.service.background.Wait()
	workID := f.service.nextProgressDue()
	if workID == "" {
		return false
	}
	f.service.judgeProgress(context.Background(), workID)
	return true
}

// turnEnded is the Worker's provider turn ending, as the judge hears of it,
// with the evidence settled and judged.
func (f *idleWorkerFixture) turnEnded(t *testing.T) {
	t.Helper()
	f.service.noteProgressFact(watcher.TurnFact{SessionID: "worker", TurnID: "worker-turn", Class: watcher.EvidenceProvider, Kind: "done"}, false)
	f.service.background.Wait()
	f.now = f.now.Add(progressQuietGap + time.Second)
	if !f.judgeDue(t) {
		t.Fatal("the turn end was not judged")
	}
}

// minutes is the judge's loop over n minutes with nothing new reported.
func (f *idleWorkerFixture) minutes(t *testing.T, n int) {
	t.Helper()
	for range n {
		f.now = f.now.Add(time.Minute)
		f.service.requestChanged()
		f.now = f.now.Add(progressQuietGap + time.Second)
		for f.judgeDue(t) {
		}
	}
}

// settled is a fixture whose Work the judge has already read as Brain left it,
// so that only what follows asks for another judgment.
func settled(t *testing.T, ask string) (*idleWorkerFixture, *fakeProgressModel) {
	t.Helper()
	f := newIdleWorkerFixture(t, 1800)
	model := judgeAsks(t, f, ask)
	f.says("", "")
	f.minutes(t, 2)
	f.says("message-1", "Which key?")
	return f, model
}

// A background task that ends while the judge reads wakes the Worker, which
// says so and no more: the question its turn ended with still stands, and no
// other judgment would raise it (the delegated Turn already counts as ended).
func TestAQuestionSurvivesTheWorkerSayingMore(t *testing.T) {
	f, model := settled(t, "Which key?")
	f.whileJudging(model, func() {
		f.ends("activity-2")
		f.says("message-2", "The build finished, nothing to add.")
	})
	f.turnEnded(t)
	if f.state(t).Review == nil {
		t.Fatal("the question was dropped because the Worker said more")
	}
	notices := idleNotices(t, f.store, f.item.ID)
	if len(notices) != 1 || !strings.Contains(notices[0].DedupeKey, "@asked:message-1:") {
		t.Fatalf("notice = %+v", notices)
	}
}

// A failed read (the computer unreachable, the transcript unreadable, the
// Session not listed yet) is not a Worker that said nothing: it is read again
// until it answers, without a model call while it does not.
func TestAQuestionIsReadOnceItsComputerAnswersAgain(t *testing.T) {
	for name, set := range map[string]func(f *idleWorkerFixture, model *fakeProgressModel){
		"at the first look": func(f *idleWorkerFixture, model *fakeProgressModel) {
			f.fake.unreadable = map[string]bool{"worker": true}
		},
		"at the second look": func(f *idleWorkerFixture, model *fakeProgressModel) {
			f.whileJudging(model, func() { f.fake.unreadable = map[string]bool{"worker": true} })
		},
	} {
		f, model := settled(t, "Which key?")
		set(f, model)
		f.turnEnded(t)
		if f.state(t).Review != nil {
			t.Fatalf("%s: raised without a read", name)
		}
		judged := len(model.prompts)
		f.minutes(t, 30)
		if f.state(t).Review != nil || len(model.prompts) != judged {
			t.Fatalf("%s: a Worker that cannot be read was judged %d more times", name, len(model.prompts)-judged)
		}
		f.fake.unreadable = nil
		f.service.SetProgressAsker(model.ask)
		f.minutes(t, int(unreadRetryMax/time.Minute))
		if f.state(t).Review == nil {
			t.Fatalf("%s: the question never reached Brain", name)
		}
		if got := len(model.prompts) - judged; got != 1 {
			t.Fatalf("%s: %d judgments once it answered, want 1", name, got)
		}
	}
}

// A computer whose Mewla does not send the message does answer: nothing to
// read again.
func TestAComputerThatSendsNoMessageIsNotAskedAgain(t *testing.T) {
	f, model := settled(t, "Which key?")
	f.says("", "")
	f.turnEnded(t)
	judged := len(model.prompts)
	f.minutes(t, 30)
	if f.state(t).Review != nil || len(model.prompts) != judged {
		t.Fatalf("judged %d more times, review %+v", len(model.prompts)-judged, f.state(t).Review)
	}
}
