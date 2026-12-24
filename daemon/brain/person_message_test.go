package brain

import (
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/work"
)

// adamBackground is the shape of what a person adds in a Worker's Session:
// background for the task, typed at length after the Worker reported.
const adamBackground = "Background for this task: the staging cluster also needs the new build, and keep the old preview up until Friday."

func personMessageEvents(t *testing.T, store *Store, workID string) []WorkEvent {
	t.Helper()
	var out []WorkEvent
	for _, event := range mustWorkEvents(t, store, workID) {
		if event.Kind == personMessageKind {
			out = append(out, event)
		}
	}
	return out
}

// Adam (12-04): he wrote a long message to a delegated Worker in its Session;
// the Worker answered, its Work was closed as finished and the Session was
// torn down, his words with it. Nothing told Brain that the person had written
// to the Worker. Here the person has the Session open and is typing when the
// judge closes the Work: the Session is kept while they hold it, and their
// message, once sent, is a follow-up on the Work: it reopens the Work, lands
// on it as an event and keeps the Session after they let go.
func TestAPersonsMessageToTheWorkerOfAJudgedWorkReopensItAndKeepsItsSession(t *testing.T) {
	judge := &fakeJudge{verdict: JudgeVerdict{Outcome: VerdictDone, Reason: "The Worker deployed it."}}
	store, service, item := endedHandlingFixture(t, judge)
	holding := map[string]string{"worker": "the person has typed in it and not sent"}
	service.SetPersonHolds(func(id string) string { return holding[id] })
	fw := service.watcher.(*fakeWatcher)
	runSettle(t, service)
	if got, _ := store.Work(item.ID); got.Status != WorkDone {
		t.Fatalf("the judge did not close the Work: %+v", got)
	}
	if entry, ok := reclaimSet(t, store)["worker"]; !ok || entry.Why != reclaimWorkClosed {
		t.Fatalf("the closed Work's Worker is not reclaimable: %+v", reclaimSet(t, store))
	}
	if containsSession(fw.killed, "worker") {
		t.Fatal("the Session the person is typing in was torn down when its Work closed")
	}

	workID, noted, err := service.NotePersonMessage("worker", "req-1", adamBackground)
	if err != nil || !noted || workID != item.ID {
		t.Fatalf("NotePersonMessage = %q %v %v", workID, noted, err)
	}
	delete(holding, "worker")
	if got, _ := store.Work(item.ID); got.Status == WorkDone || got.Status == WorkCancelled {
		t.Fatalf("a person's follow-up left the Work closed: %+v", got)
	}
	events := personMessageEvents(t, store, item.ID)
	if len(events) != 1 || events[0].Summary != adamBackground || events[0].PayloadRef != "session:worker" || events[0].Actionable {
		t.Fatalf("the person's message is not on the Work: %+v", events)
	}
	if _, ok := reclaimSet(t, store)["worker"]; ok {
		t.Fatal("the Session the person just wrote to is in the cleanup set")
	}
	if err := service.ReconcileCompletedSessions(); err != nil || containsSession(fw.killed, "worker") {
		t.Fatalf("the Session the person wrote to was torn down: %v %v", fw.killed, err)
	}
	// The same request again (a resend of the same id) is one message.
	if _, _, err := service.NotePersonMessage("worker", "req-1", adamBackground); err != nil || len(personMessageEvents(t, store, item.ID)) != 1 {
		t.Fatalf("a repeated request was recorded twice: %v", err)
	}
}

// The closure judge never closes a Work whose latest input is a person's
// message the Worker has not acted on: while its Session works on it, and for
// the debounce after it arrived. Once the Worker rested after it, the judge
// reads the message with the Work.
func TestTheJudgeWaitsForTheWorkerToActOnAPersonsMessage(t *testing.T) {
	judge := &fakeJudge{verdict: JudgeVerdict{Outcome: VerdictDone, Reason: "The Worker deployed it."}}
	store, service, item := endedHandlingFixture(t, judge)
	// The person writes well after the Worker's result was read.
	sentAt := service.nowUTC().Add(time.Hour)
	store.now = func() time.Time { return sentAt }
	if _, _, err := service.NotePersonMessage("worker", "req-1", adamBackground); err != nil {
		t.Fatal(err)
	}
	fw := service.watcher.(*fakeWatcher)
	fw.busy = map[string]bool{"worker": true}
	for _, at := range []time.Time{sentAt.Add(time.Minute), sentAt.Add(settleDebounce + time.Hour)} {
		at := at
		service.now = func() time.Time { return at }
		runSettle(t, service)
		if got, _ := store.Work(item.ID); got.Status == WorkDone || len(judge.briefs) != 0 {
			t.Fatalf("the judge read a Work whose Worker is still on the person's message (at +%s): %+v briefs=%d", at.Sub(sentAt), got, len(judge.briefs))
		}
	}
	// Rested, but the message is younger than the debounce: still not judged.
	fw.busy = nil
	soon := sentAt.Add(time.Minute)
	service.now = func() time.Time { return soon }
	runSettle(t, service)
	if len(judge.briefs) != 0 {
		t.Fatalf("judged %d times within the debounce of the person's message", len(judge.briefs))
	}
	later := sentAt.Add(settleDebounce + time.Minute)
	service.now = func() time.Time { return later }
	runSettle(t, service)
	if len(judge.briefs) != 1 || !strings.Contains(judge.briefs[0], adamBackground) || !strings.Contains(judge.briefs[0], personMessageKind) {
		t.Fatalf("the judge did not read the person's message with the Work: %q", judge.briefs)
	}
}

// Brain's own close is final for Brain's automation, not for the person: the
// person writing to the Worker of a Work Brain closed is a follow-up too.
func TestAPersonsMessageReopensAWorkBrainClosed(t *testing.T) {
	store, service, item, claimed := hostHandlingFixture(t)
	endLiveCaseHostTurn(t, store, service, claimed)
	service.SetPersonHolds(func(id string) string {
		if id == "worker" {
			return "the person has it open"
		}
		return ""
	})
	current, err := store.Work(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CloseWork(WorkCloseRequest{WorkID: item.ID, ExpectedRevision: current.Revision, Status: WorkDone, Actor: "brain", Reason: "deployed"}); err != nil && !strings.Contains(err.Error(), "cleanup") {
		t.Fatal(err)
	}
	if _, noted, err := service.NotePersonMessage("worker", "req-2", adamBackground); err != nil || !noted {
		t.Fatalf("NotePersonMessage = %v %v", noted, err)
	}
	if got, _ := store.Work(item.ID); got.Status == WorkDone || got.Status == WorkCancelled {
		t.Fatalf("a Work Brain closed stayed closed after the person's follow-up: %+v", got)
	}
	if _, ok := reclaimSet(t, store)["worker"]; ok {
		t.Fatal("the Session the person wrote to is in the cleanup set")
	}
}

// A Session no Work owns (the person's own) and Brain's own Session record
// nothing.
func TestAPersonsMessageOutsideAWorkersSessionRecordsNothing(t *testing.T) {
	store, service, item, _ := hostHandlingFixture(t)
	for _, session := range []string{"host", "mine", ""} {
		if workID, noted, err := service.NotePersonMessage(session, "req", adamBackground); err != nil || noted || workID != "" {
			t.Fatalf("NotePersonMessage(%q) = %q %v %v", session, workID, noted, err)
		}
	}
	if events := personMessageEvents(t, store, item.ID); len(events) != 0 {
		t.Fatalf("recorded: %+v", events)
	}
}

// A Worker another one took over, or whose Work's wait ended, is kept for a
// day after the person last wrote to it, as after its own last turn.
func TestAPersonsMessageKeepsASupersededWorkerForADay(t *testing.T) {
	store, service, fw, item := parkedWorkerFixture(t, WorkUpdate{WaitFor: reclaimText("the next stage")})
	fw.sessions["newer"] = &classifier.Worker{ID: "newer", Delegated: true, State: classifier.StateRunning}
	if _, err := fw.SubmitDelegatedWorkInput("newer", "next stage", item.ID, "turn:newer", "", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Add(WaitDefaultEnd + time.Minute)
	store.now = func() time.Time { return day }
	if _, ok := reclaimSet(t, store)["worker"]; !ok {
		t.Fatal("fixture: the superseded Worker is not reclaimable after a day")
	}
	if _, _, err := service.NotePersonMessage("worker", "req-3", adamBackground); err != nil {
		t.Fatal(err)
	}
	if _, ok := reclaimSet(t, store)["worker"]; ok {
		t.Fatal("a superseded Worker the person just wrote to is reclaimable")
	}
	twoDays := day.Add(WaitDefaultEnd + time.Minute)
	store.now = func() time.Time { return twoDays }
	if _, ok := reclaimSet(t, store)["worker"]; !ok {
		t.Fatal("a person's message a day old still holds the Worker")
	}
}

// The person has the Session open, or its composer holds what they typed and
// have not sent: its teardown waits, whatever closed its Work.
func TestAPersonHoldingTheSessionKeepsItFromTeardown(t *testing.T) {
	judge := &fakeJudge{verdict: JudgeVerdict{Outcome: VerdictDone, Reason: "The Worker deployed it."}}
	store, service, item := endedHandlingFixture(t, judge)
	holding := map[string]string{"worker": "the person has typed in it and not sent"}
	service.SetPersonHolds(func(id string) string { return holding[id] })
	fw := service.watcher.(*fakeWatcher)
	runSettle(t, service)
	if got, _ := store.Work(item.ID); got.Status != WorkDone {
		t.Fatalf("fixture: %+v", got)
	}
	if err := service.ReconcileCompletedSessions(); err != nil || containsSession(fw.killed, "worker") {
		t.Fatalf("a Session holding the person's draft was torn down: %v %v", fw.killed, err)
	}
	delete(holding, "worker")
	if err := service.ReconcileCompletedSessions(); err != nil || !containsSession(fw.killed, "worker") {
		t.Fatalf("the Session was not reclaimed once the person let go: %v %v", fw.killed, err)
	}
}

// The progress card's judge reads what the person wrote to the Worker; a
// person's direct message carries no turn contract, so it was dropped.
func TestTheProgressBriefCarriesThePersonsMessages(t *testing.T) {
	now := time.Now().UTC()
	item := Work{ID: "w", Title: "deploy", Objective: "deploy the preview build", CreatedAt: now.Add(-time.Hour)}
	events := []WorkEvent{{WorkID: "w", Kind: personMessageKind, PayloadRef: "session:worker", SourceName: "person", Summary: adamBackground, CreatedAt: now.Add(-time.Minute)}}
	brief, _ := buildProgressBrief(item, work.CodexConversation{}, nil, events, nil, now)
	if !strings.Contains(brief, "## The person's messages to the Worker") || !strings.Contains(brief, adamBackground) {
		t.Fatalf("progress brief lacks the person's message:\n%s", brief)
	}
}

// Brain is told that the person's message to a Worker lands on its Work and
// that a continuation goes back to that Worker with the background.
func TestBrainIsToldAboutThePersonsMessagesToWorkers(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	agents := string(mustReadFile(t, store.workspaceInstructionsPath()))
	for _, want := range []string{"the person writing to its Worker (a person.message event) reopens it", "Read them before closing; continue with that Worker (worker send -work-id)"} {
		if !strings.Contains(agents, want) {
			t.Fatalf("AGENTS.md lacks %q", want)
		}
	}
}

// Adam's sent message, as the isolated daemon showed it (12-04): the Worker
// reported done, the person wrote to it, and Brain closed the Work while the
// Worker answered: the Session was torn down at once, its turn having reported
// its end. A Session the person wrote to after its turn waits until it rests.
func TestBrainsCloseWaitsForAWorkerAnsweringThePerson(t *testing.T) {
	store, service, item, claimed := hostHandlingFixture(t)
	endLiveCaseHostTurn(t, store, service, claimed)
	fw := service.watcher.(*fakeWatcher)
	if _, _, err := service.NotePersonMessage("worker", "req-1", adamBackground); err != nil {
		t.Fatal(err)
	}
	fw.busy = map[string]bool{"worker": true}
	current, err := store.Work(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CloseWork(WorkCloseRequest{WorkID: item.ID, ExpectedRevision: current.Revision, Status: WorkDone, Actor: "brain", Reason: "deployed"}); err != nil && !strings.Contains(err.Error(), "cleanup") {
		t.Fatal(err)
	}
	if entry, ok := reclaimSet(t, store)["worker"]; !ok || !entry.PersonSpoke {
		t.Fatalf("the closed Work's Session is not marked as written to: %+v", entry)
	}
	if err := service.ReconcileCompletedSessions(); containsSession(fw.killed, "worker") {
		t.Fatalf("a Worker answering the person was torn down: %v %v", fw.killed, err)
	}
	fw.busy = nil
	if err := service.ReconcileCompletedSessions(); err != nil || !containsSession(fw.killed, "worker") {
		t.Fatalf("the Worker was not reclaimed once it rested: %v %v", fw.killed, err)
	}
}
