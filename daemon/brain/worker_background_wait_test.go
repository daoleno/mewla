package brain

import (
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/watcher"
)

// backgroundWaitWatcher answers the sweep's question about the Worker's pane.
type backgroundWaitFake struct {
	*fakeWatcher
	waiting bool
	// working is the Worker's screen showing its agent at work.
	working bool
}

func (f *backgroundWaitFake) WorkerWaitingOnBackgroundWork(string) bool { return f.waiting }
func (f *backgroundWaitFake) WorkerShowsAgentWorking(string) bool       { return f.working }

type idleWorkerFixture struct {
	store   *Store
	service *Service
	fake    *backgroundWaitFake
	item    Work
	now     time.Time
	// accepted is when the delegated turn was accepted.
	accepted time.Time
	workers  []*classifier.Worker
}

func (f *idleWorkerFixture) advance(d time.Duration) {
	f.now = f.now.Add(d)
	f.service.ReconcileDelegatedSessions(f.workers)
}

// newIdleWorkerFixture is a delegated signal turn whose Worker reported
// `running` with a lease, then ended its provider turn (the provider shows
// completed) and sits idle at its prompt.
func newIdleWorkerFixture(t *testing.T, lease int) *idleWorkerFixture {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &idleWorkerFixture{store: store, now: time.Now().UTC()}
	f.accepted = f.now
	store.now = func() time.Time { return f.now }
	f.item = createSignalTestWork(t, store, "idle behind a background task", "worker")
	candidate := delegatedSubmissionCandidate(f.item.ID, "worker", "worker-turn", "task", f.now)
	candidate.SignalProtocol = true
	if _, _, err := store.PrepareInputAdmission(candidate); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyDelegatedTurnProgress(watcher.TurnFact{
		SessionID: "worker", TurnID: "worker-turn", Class: watcher.EvidenceControl, Kind: "running",
		SourceID: "first-report", Summary: "Released and reported. Waiting for the backfill.",
		LeaseSeconds: lease, At: f.now,
	}); err != nil {
		t.Fatal(err)
	}
	f.fake = &backgroundWaitFake{fakeWatcher: &fakeWatcher{providerEvidence: map[string]watcher.ProviderActivityObservation{
		"worker": {ID: "activity", Status: "completed", StartedAt: f.now, ProgressAt: f.now, SettledAt: f.now.Add(15 * time.Second)},
	}}}
	f.service = newTestService(t, store, f.fake, nil)
	f.service.now = func() time.Time { return f.now }
	f.workers = []*classifier.Worker{{ID: "worker", PaneAlive: true, ProcessID: 123, State: classifier.StateUnknown}}
	return f
}

func (f *idleWorkerFixture) state(t *testing.T) *lifecycle.State {
	t.Helper()
	st, err := f.store.FSM().State(lifecycle.WorkID(f.item.ID))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// Brain 11-10 (Works e4a43dbd, e2da954c): a Worker that waits on its own
// background work cannot check in, so its declared lease ran out and the
// lifecycle released it as lost 30 minutes later while it was only waiting.
// Since 12-10 Brain is told once its check-in ran out (worker_idle_notice.go),
// and the Worker keeps the Work.
func TestWorkerWaitingOnItsOwnBackgroundWorkIsNeverReleasedAsLost(t *testing.T) {
	f := newIdleWorkerFixture(t, 900)
	f.fake.waiting = true
	for i := 0; i < 36; i++ { // three hours, well past lease + LostGrace
		f.advance(5 * time.Minute)
		st := f.state(t)
		if st.Attempt == nil || (st.Review != nil && st.Review.Reason != "session.needs_input") {
			t.Fatalf("after %d min the waiting Worker was released: attempt=%v review=%+v", (i+1)*5, st.Attempt != nil, st.Review)
		}
		if st.Review != nil {
			resolveContinue(t, f.store, f.item.ID)
		}
	}
	// The background work ends and the Worker never reports: the lease runs
	// out as before and Brain hears once.
	f.fake.waiting = false
	for i := 0; i < 20 && f.state(t).Attempt != nil; i++ {
		f.advance(5 * time.Minute)
	}
	lost := f.state(t)
	if lost.Attempt != nil || lost.Review == nil || lost.Review.Reason != "turn_lost" {
		t.Fatalf("without background work the lapsed lease must still escalate: %+v", lost)
	}
}

// The loss shown to Brain states its own reason and time. It used to borrow the
// provider's provisional "reported done" hint (summary and timestamp), which
// read as if the Worker had finished.
func TestLeaseLossNeverBorrowsTheProviderDoneHint(t *testing.T) {
	f := newIdleWorkerFixture(t, 900)
	f.fake.waiting = false
	var lostSeen bool
	for i := 0; i < 20 && !lostSeen; i++ {
		f.advance(5 * time.Minute)
		lostSeen = f.state(t).Review != nil
	}
	st := f.state(t)
	if st.Review == nil || st.Review.Reason != "turn_lost" {
		t.Fatalf("setup: expected a lease loss, got %+v", st)
	}
	events, err := f.store.ListWorkEvents(f.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	hints := 0
	for _, event := range events {
		if strings.HasPrefix(event.Summary, "Delegated provider reported") {
			hints++
		}
	}
	if hints == 0 {
		t.Fatal("setup: the sweep never recorded the provider done hint this test is about")
	}
	var lost *WorkEvent
	for i := range events {
		if events[i].Kind == "turn_lost" {
			lost = &events[i]
		}
	}
	if lost == nil {
		t.Fatalf("no turn_lost event in %+v", events)
	}
	if strings.Contains(lost.Summary, "reported done") || strings.Contains(lost.Summary, "turn binding") ||
		!strings.Contains(lost.Summary, "No sign of work since its check-in ran out") {
		t.Fatalf("turn_lost carries hint text: %q", lost.Summary)
	}
	if !lost.CreatedAt.Equal(st.Review.OpenedAt) {
		t.Fatalf("turn_lost stamped %s, want the loss time %s", lost.CreatedAt, st.Review.OpenedAt)
	}
}

// A Worker that sends its done report gets turn_done whether the report comes
// while its lease is still running, after the lease lapsed, or after the loss.
func TestWorkerDoneReportIsTurnDoneNeverTurnLost(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after time.Duration
	}{
		{"within the lease", 5 * time.Minute},
		{"after the lease lapsed", 20 * time.Minute},
		{"after the loss", 3 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIdleWorkerFixture(t, 900)
			f.fake.waiting = false
			end := f.now.Add(tc.after)
			for f.now.Before(end) {
				f.advance(5 * time.Minute)
			}
			if _, err := f.store.ApplyDelegatedTurnProgress(watcher.TurnFact{
				SessionID: "worker", TurnID: "worker-turn", Class: watcher.EvidenceControl, Kind: "done",
				SourceID: "done-report", Summary: "Shipped.", At: f.now,
			}); err != nil {
				t.Fatal(err)
			}
			st := f.state(t)
			if st.Attempt != nil || st.Review == nil || st.Review.Reason != "turn_done" {
				t.Fatalf("done report %s produced %+v", tc.name, st.Review)
			}
		})
	}
}

// 12-01: the daemon was down two hours after an OOM kill. Workers whose model
// call it refused meanwhile sat at their prompts with Claude's own error
// record (server_error / connection_failed) and check-ins long run out. The
// first sweep after the restart released four of them as lost before turn
// recovery's first poll; their Works sat in needs_input until Brain re-sent
// "continue" by hand. A turn a transient provider error ended stays with
// turn recovery however long ago its check-in ran out.
func TestProviderErrorTurnSurvivesTheSweepAfterADaemonOutage(t *testing.T) {
	f := newIdleWorkerFixture(t, 300)
	f.fake.providerEvidence["worker"] = watcher.ProviderActivityObservation{
		ID: "activity", Status: "completed", StartedAt: f.now, ProgressAt: f.now, SettledAt: f.now.Add(15 * time.Second),
		Error: &watcher.ProviderActivityError{Code: "server_error", Message: "API Error: Connection refused — a firewall or proxy may be blocking it (ECONNREFUSED)"},
	}
	f.advance(2 * time.Hour) // the first sweep of the daemon that came back
	for i := 0; i < 12; i++ {
		if st := f.state(t); st.Attempt == nil || st.Review != nil {
			t.Fatalf("sweep %d released the provider-error turn: attempt=%v review=%+v", i, st.Attempt != nil, st.Review)
		}
		f.advance(5 * time.Minute)
	}
	// Turn recovery still finds the live Attempt to continue.
	workID, _, found, err := f.store.TurnRecoveries("worker", "worker-turn")
	if err != nil || !found || workID != f.item.ID {
		t.Fatalf("turn recovery cannot continue it: work=%q found=%v err=%v", workID, found, err)
	}
	events, err := f.store.ListWorkEvents(f.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Kind == "turn_lost" || event.Kind == workEventKindStalled {
			t.Fatalf("lost/stalled event recorded: %+v", event)
		}
	}
}

// A persistent provider error (credentials, billing, request shape) is no
// outage: its lapsed check-in is released to Brain as before.
func TestPersistentProviderErrorTurnIsStillReleasedAsLost(t *testing.T) {
	f := newIdleWorkerFixture(t, 300)
	f.fake.providerEvidence["worker"] = watcher.ProviderActivityObservation{
		ID: "activity", Status: "completed", StartedAt: f.now, ProgressAt: f.now, SettledAt: f.now.Add(15 * time.Second),
		Error: &watcher.ProviderActivityError{Code: "authentication_failed", HTTPStatus: 401, Message: "Invalid API key"},
	}
	for i := 0; i < 20 && f.state(t).Attempt != nil; i++ {
		f.advance(5 * time.Minute)
	}
	if st := f.state(t); st.Attempt != nil || st.Review == nil || st.Review.Reason != "turn_lost" {
		t.Fatalf("persistent provider error must still escalate: %+v", st)
	}
}

// F49: a Worker's latest lease is the turn's lease, shorter or longer. One
// 24-hour lease must not keep a Worker that then declares 5 minutes (and goes
// quiet) looking alive for the rest of the day.
func TestDeclaredLeaseOfTheLatestReportSetsTheTurnDeadlineShorterOrLonger(t *testing.T) {
	f := newIdleWorkerFixture(t, 86400)
	deadline := func() time.Time {
		t.Helper()
		turn, ok, err := f.store.Turn("worker")
		if err != nil || !ok {
			t.Fatalf("turn: ok=%v err=%v", ok, err)
		}
		return turn.LeaseDeadline
	}
	if got, want := deadline(), f.now.Add(24*time.Hour); !got.Equal(want) {
		t.Fatalf("first deadline = %s, want %s", got, want)
	}

	f.now = f.now.Add(time.Minute)
	if _, err := f.store.ApplyDelegatedTurnProgress(watcher.TurnFact{
		SessionID: "worker", TurnID: "worker-turn", Class: watcher.EvidenceControl, Kind: "running",
		SourceID: "second-report", Summary: "Shorter", LeaseSeconds: 300, At: f.now,
	}); err != nil {
		t.Fatal(err)
	}
	if got, want := deadline(), f.now.Add(5*time.Minute); !got.Equal(want) {
		t.Fatalf("shortened deadline = %s, want %s", got, want)
	}
	if st := f.state(t); st.Attempt == nil || !st.Attempt.LeaseDeadline.Equal(f.now.Add(5*time.Minute)) {
		t.Fatalf("lifecycle deadline = %+v, want %s", st.Attempt, f.now.Add(5*time.Minute))
	}

	f.now = f.now.Add(time.Minute)
	if _, err := f.store.ApplyDelegatedTurnProgress(watcher.TurnFact{
		SessionID: "worker", TurnID: "worker-turn", Class: watcher.EvidenceControl, Kind: "running",
		SourceID: "third-report", Summary: "Longer", LeaseSeconds: 7200, At: f.now,
	}); err != nil {
		t.Fatal(err)
	}
	if got, want := deadline(), f.now.Add(2*time.Hour); !got.Equal(want) {
		t.Fatalf("extended deadline = %s, want %s", got, want)
	}
}
