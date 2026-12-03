package brain

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"os"
	"testing"
	"time"
)

// Latency gate for the Store reads the daemon runs on every Session event,
// every reconcile tick and every snapshot. The fixture is invented: only its
// shape (row counts and ratios) follows a long-lived Brain, never its content
// or dates. Run with
//
//	go test ./brain -run '^$' -bench Latency -benchtime 5x
//
// scripts/bench/latency/run.sh records the numbers next to the daemon-level
// ones.

// latencyFixtureShape is a long-lived Brain: thousands of Works with ten
// events each, tens of thousands of chat rows over a few threads (one holds a
// quarter), and thousands of accepted inputs, almost all with their provider
// echo already claimed.
type latencyFixtureShape struct {
	Works          int
	EventsPerWork  int
	ChatRows       int
	Threads        int
	AdmissionEvery int // every Nth chat row is an accepted input's row
	UnclaimedEvery int // every Nth of those still waits for its echo
	UserEvery      int // every Nth chat row is a plain user message
	ResultEveryNth int
	OpenEvery      int // every Nth Work is still open
}

var latencyShape = latencyFixtureShape{
	Works: 3700, EventsPerWork: 10, ChatRows: 42000, Threads: 20,
	AdmissionEvery: 6, UnclaimedEvery: 32, UserEvery: 35, ResultEveryNth: 3, OpenEvery: 74,
}

// latencyPhrases vary the chat text so a search term matches a share of rows
// like it does in a real chat: "release" one row in eighteen, "the" half.
var latencyPhrases = []string{
	"the build is green", "tests pass on the branch", "waiting for review", "merged into main",
	"the worker is still running", "nothing changed since the last check", "opened a pull request",
	"the fix is in", "rebased onto main", "the daemon restarted cleanly", "notes are in the worklog",
	"asked for a decision", "measured it again", "the phone shows the new screen", "left a comment",
	"the queue is empty", "release notes drafted", "one more pass before done",
}

// writeLatencyFixture builds an invented Brain under root with shape.
func writeLatencyFixture(tb testing.TB, root string, shape latencyFixtureShape) {
	tb.Helper()
	store, err := NewStore(root)
	if err != nil {
		tb.Fatal(err)
	}
	defer store.Close()
	base := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	threadOf := func(i int) string {
		if i%4 == 0 {
			return "thread-00"
		}
		return fmt.Sprintf("thread-%02d", 1+i%(shape.Threads-1))
	}
	if err := store.SetChatState(ChatState{ThreadID: threadOf(0)}); err != nil {
		tb.Fatal(err)
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	database, err := store.loadPresentationLocked()
	if err != nil {
		tb.Fatal(err)
	}
	at := func(i int) time.Time { return base.Add(time.Duration(i) * time.Second) }
	for w := 0; w < shape.Works; w++ {
		status, terminal := WorkDone, uint64(1)
		if w%shape.OpenEvery == 0 {
			status, terminal = WorkOpen, 0
		}
		workID := fmt.Sprintf("work-%05d", w)
		database.BrainWork = append(database.BrainWork, Work{
			ID: workID, Revision: 1, TerminalRevision: terminal, Title: fmt.Sprintf("Invented work %d", w),
			Objective: "Invented objective", Status: status, SourceThreadID: threadOf(0),
			CompletionPolicy: CompletionBounded, CreatedAt: at(w * 100), UpdatedAt: at(w*100 + 50),
		})
		for e := 0; e < shape.EventsPerWork; e++ {
			kind := "worker.progress"
			switch {
			case e == shape.EventsPerWork-1 && w%shape.ResultEveryNth == 0:
				kind = "worker.result"
			case e == 2:
				kind = "user.replied"
			}
			database.NextEventSequence++
			database.BrainWorkEvents = append(database.BrainWorkEvents, WorkEvent{
				ID: fmt.Sprintf("event-%05d-%02d", w, e), WorkID: workID, Kind: kind,
				DedupeKey: fmt.Sprintf("dedupe-%05d-%02d", w, e), Summary: "Invented progress line",
				CreatedAt: at(w*100 + e), Sequence: database.NextEventSequence, WorkRevision: 1,
			})
		}
	}
	rows := make([]TimelineItem, 0, shape.ChatRows)
	for i := 0; i < shape.ChatRows; i++ {
		thread := threadOf(i)
		item := TimelineItem{
			ID: fmt.Sprintf("chat-%06d", i), ThreadID: thread, SessionID: "session-" + thread,
			Role: "assistant", Kind: "assistant_message", Body: fmt.Sprintf("Invented reply %d: %s", i, latencyPhrases[i%len(latencyPhrases)]),
			CreatedAt: at(i * 5),
		}
		switch {
		case i%shape.AdmissionEvery == 0:
			accepted := at(i*5 + 1)
			body := fmt.Sprintf("Invented message %d", i)
			admission := BrainInputAdmission{
				RequestID: fmt.Sprintf("receipt-%06d", i), ThreadID: thread, SessionID: item.SessionID,
				HostSessionID: "brain-host:@latency", DisplayBody: body, BodySHA256: AdmissionDigest(body),
				State: BrainInputAdmissionAccepted, CreatedAt: at(i * 5), AcceptedAt: &accepted,
			}
			database.BrainInputAdmissions = append(database.BrainInputAdmissions, admission)
			item = brainInputAdmissionTimelineItem(admission)
			if (i/shape.AdmissionEvery)%shape.UnclaimedEvery != 0 {
				item.AdmissionEchoEventID = fmt.Sprintf("echo-%06d", i)
			}
		case i%shape.UserEvery == 0:
			item.Role, item.Kind, item.Body = "user", timelineKindUserMessage, fmt.Sprintf("Invented question %d", i)
		}
		rows = append(rows, item)
	}
	if err := store.persistPresentationLocked(database); err != nil {
		tb.Fatal(err)
	}
	tx, err := store.db.Begin()
	if err != nil {
		tb.Fatal(err)
	}
	for _, item := range rows {
		raw, err := json.Marshal(item)
		if err != nil {
			tb.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO timeline(id, thread_id, body) VALUES(?, ?, ?)`, item.ID, item.ThreadID, string(raw)); err != nil {
			tb.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		tb.Fatal(err)
	}
}

// latencyFixture returns a fixture Brain root shared by every benchmark in
// one run (building it is the slow part).
var latencyFixtureRoot string

func latencyFixture(b *testing.B) string {
	b.Helper()
	if latencyFixtureRoot != "" {
		return latencyFixtureRoot
	}
	dir, err := os.MkdirTemp("", "mewla-latency-brain-")
	if err != nil {
		b.Fatal(err)
	}
	writeLatencyFixture(b, dir, latencyShape)
	latencyFixtureRoot = dir
	return dir
}

// TestWriteLatencyFixture writes the invented Brain to
// MEWLA_LATENCY_FIXTURE_DIR, for scripts/bench/latency/run.sh's daemon.
func TestWriteLatencyFixture(t *testing.T) {
	dir := os.Getenv("MEWLA_LATENCY_FIXTURE_DIR")
	if dir == "" {
		t.Skip("MEWLA_LATENCY_FIXTURE_DIR not set")
	}
	writeLatencyFixture(t, dir, latencyShape)
}

func openLatencyStore(b *testing.B) (*Store, *Service) {
	b.Helper()
	store, err := NewStore(latencyFixture(b))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })
	return store, NewService(store, nil, nil)
}

func BenchmarkLatencyNewStore(b *testing.B) {
	root := latencyFixture(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		store, err := NewStore(root)
		if err != nil {
			b.Fatal(err)
		}
		_ = store.Close()
	}
}

func BenchmarkLatencyUnprojectedAdmissions(b *testing.B) {
	store, _ := openLatencyStore(b)
	_, _, _, _ = store.unprojectedBrainInputAdmissions(64) // the tick runs warm
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, _, err := store.unprojectedBrainInputAdmissions(64); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLatencySnapshot(b *testing.B) {
	_, service := openLatencyStore(b)
	_, _ = service.Snapshot()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := service.Snapshot(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLatencyContext(b *testing.B) {
	_, service := openLatencyStore(b)
	_, _ = service.Context()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := service.Context(); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkLatencyWatcherPending is the watcher's poll: every listed Session
// asks for its unresolved submissions.
func BenchmarkLatencyWatcherPending(b *testing.B) {
	store, _ := openLatencyStore(b)
	// The live Brain has a lifecycle aggregate per Work; the fixture's image
	// has none, so define them here.
	for work := 0; work < latencyShape.Works; work++ {
		if _, err := store.fsm.DefineWork(lifecycle.WorkID(fmt.Sprintf("lc-%05d", work)), lifecycle.DefineWorkInput{
			Title: "w", Objective: "o", Policy: lifecycle.PolicyBounded, SourceThreadID: "thread-00",
		}); err != nil && !errors.Is(err, lifecycle.ErrWorkExists) {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for session := 0; session < 20; session++ {
			if _, err := store.PendingInputAdmissions(fmt.Sprintf("agent:@%d", session)); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkLatencyPendingAdmissions(b *testing.B) {
	store, _ := openLatencyStore(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := store.PendingBrainInputAdmissions(); err != nil {
			b.Fatal(err)
		}
		if _, err := store.PendingHostInputAdmission("brain-host:@latency"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLatencyWork(b *testing.B) {
	store, _ := openLatencyStore(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := store.Work(fmt.Sprintf("work-%05d", i%latencyShape.Works)); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkLatencyUnprojectedAfterWrite is the same pass right after a write,
// which drops the memo: what the tick pays once per change.
func BenchmarkLatencyUnprojectedAfterWrite(b *testing.B) {
	store, _ := openLatencyStore(b)
	_, _, _, _ = store.unprojectedBrainInputAdmissions(64)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		store.rev.Add(1)
		if _, _, _, err := store.unprojectedBrainInputAdmissions(64); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkLatencyWrite is one small Work write: what every chat send, Work
// update and progress note pays to commit the presentation image.
func BenchmarkLatencyWrite(b *testing.B) {
	store, _ := openLatencyStore(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		workID := fmt.Sprintf("work-%05d", (i*10)%latencyShape.Works)
		if _, err := store.noteBrainEvidence(workID, fmt.Sprintf("key-%d", i)); err != nil {
			b.Fatal(err)
		}
	}
}
