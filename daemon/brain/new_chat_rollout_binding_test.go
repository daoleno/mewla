package brain

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/work"
)

// newChatRolloutRig is a New chat whose Codex Host announced its thread
// before that thread's rollout exists, while the Host's process tree holds an
// unrelated older rollout open (the 12/15 field case: a startup read of
// another conversation's file). All data is synthetic.
type newChatRolloutRig struct {
	t        *testing.T
	store    *Store
	service  *Service
	thread   string
	start    time.Time
	hostID   string
	oldID    string
	oldPath  string
	newID    string
	newPath  string
	worker   *classifier.Worker
	announce string
}

const (
	rigOldCwd       = "/synthetic/other-project"
	rigPersonBody   = "synthetic person question"
	rigAssistantOld = "synthetic old answer"
	rigAssistantNew = "synthetic new answer"
)

func newNewChatRolloutRig(t *testing.T) *newChatRolloutRig {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("open-file discovery is proven on Linux and macOS")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)
	r := &newChatRolloutRig{
		t: t, store: store, start: start,
		thread: fmt.Sprintf("brain_%d", start.UnixNano()),
		hostID: "mh-newchat-host",
		oldID:  "01a2038d-0000-7000-8000-00000000c0de",
		newID:  "01a279f5-0000-7000-8000-00000000beef",
	}
	old := time.Date(2026, 11, 22, 13, 58, 34, 0, time.UTC)
	r.oldPath = filepath.Join(home, ".codex", "sessions", "2026", "11", "22", "rollout-2026-11-22T21-58-34-"+r.oldID+".jsonl")
	r.newPath = filepath.Join(home, ".codex", "sessions", start.Format("2006/01/02"), "rollout-"+start.Format("2006-01-02T15-04-05")+"-"+r.newID+".jsonl")
	var oldEvents []map[string]any
	for i := 0; i < 6; i++ {
		at := old.Add(time.Duration(i) * time.Minute)
		oldEvents = append(oldEvents,
			rolloutEvent(at, "user_message", fmt.Sprintf("synthetic old question %d", i)),
			rolloutEvent(at.Add(time.Second), "agent_message", fmt.Sprintf("%s %d", rigAssistantOld, i)))
	}
	writeRigRollout(t, r.oldPath, r.oldID, rigOldCwd, old, oldEvents)

	if err := store.SetChatState(ChatState{ThreadID: r.thread}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetHostSession(r.hostID, "codex"); err != nil {
		t.Fatal(err)
	}

	// A process of the Host's tree reads the other conversation's rollout.
	holder := exec.Command("sh", "-c", `exec 3<"$1"; exec sleep 300`, "sh", r.oldPath)
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Process.Kill(); _ = holder.Wait() })
	waitForOpenRollout(t, holder.Process.Pid, r.oldPath)

	r.worker = &classifier.Worker{ID: r.hostID, Name: "Brain", Command: "codex", ProcessID: holder.Process.Pid, Cwd: store.WorkspacePath(), State: classifier.StateRunning, Hidden: true, StartedAt: start}
	r.service = newTestService(t, store, &fakeWatcher{sessions: map[string]*classifier.Worker{r.hostID: r.worker}}, nil)

	previous := work.CodexBoundRollout
	work.CodexBoundRollout = func(id string) string {
		if id == r.hostID {
			return r.announce
		}
		return ""
	}
	t.Cleanup(func() { work.CodexBoundRollout = previous })
	r.service.SetConversationCoverage(func(id string) bool { return id == r.hostID && r.announce != "" })
	return r
}

func rolloutEvent(at time.Time, kind, message string) map[string]any {
	return map[string]any{"timestamp": at.Format(time.RFC3339Nano), "type": "event_msg", "payload": map[string]any{"type": kind, "message": message}}
}

func writeRigRollout(t *testing.T, path, id, cwd string, at time.Time, events []map[string]any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	lines := []map[string]any{{"timestamp": at.Format(time.RFC3339Nano), "type": "session_meta", "payload": map[string]any{"id": id, "cwd": cwd, "originator": "codex_cli_rs", "timestamp": at.Format(time.RFC3339Nano)}}}
	var out []byte
	for _, line := range append(lines, events...) {
		raw, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		out = append(append(out, raw...), '\n')
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

func waitForOpenRollout(t *testing.T, pid int, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		identity, ok := work.ResolveCodexTranscriptIdentity(pid)
		if ok && identity.Path == path {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("holder never showed %s open", path)
}

// announceNewThread is the hub's thread/started: the path is named before
// Codex writes the file.
func (r *newChatRolloutRig) announceNewThread() {
	r.announce = r.newPath
	r.service.NoteConversationRebound(r.hostID)
}

// writeNewRollout is Codex writing the real thread's first turn.
func (r *newChatRolloutRig) writeNewRollout(person time.Time) {
	writeRigRollout(r.t, r.newPath, r.newID, r.store.WorkspacePath(), r.start, []map[string]any{
		rolloutEvent(person, "user_message", rigPersonBody),
		rolloutEvent(person.Add(2*time.Second), "agent_message", rigAssistantNew),
	})
}

func (r *newChatRolloutRig) admitPerson(at time.Time) {
	r.t.Helper()
	r.store.now = func() time.Time { return at }
	prepared, created, err := r.service.PrepareHostUserInput(r.hostID, "receipt-newchat", rigPersonBody, "brain-thread:"+r.thread)
	if err != nil || !created {
		r.t.Fatalf("prepare: created=%v err=%v", created, err)
	}
	if err := r.service.AdmitHostUserInput(prepared); err != nil {
		r.t.Fatal(err)
	}
	r.store.now = nil
}

func (r *newChatRolloutRig) capture(passes int) {
	r.t.Helper()
	reader := work.NewProviderConversationReader()
	state := &hostTranscriptCaptureState{}
	for i := 0; i < passes; i++ {
		if _, err := r.service.captureHostTranscript(reader, state); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *newChatRolloutRig) host() HostSession {
	r.t.Helper()
	host, err := r.store.HostSession()
	if err != nil {
		r.t.Fatal(err)
	}
	return host
}

// shown counts the chat rows of the thread a client is sent.
func (r *newChatRolloutRig) shown() (person, assistant, foreign int) {
	r.t.Helper()
	rows, err := r.store.ThreadTimeline(r.thread, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, row := range rows {
		switch {
		case strings.Contains(row.Body, "synthetic old"):
			foreign++
		case row.Body == rigPersonBody:
			person++
		case row.Body == rigAssistantNew:
			assistant++
		}
	}
	return
}

// The thread a Codex Host announced is its conversation from that moment,
// before Codex has written the thread's file: another rollout the Host's
// process happens to hold open never binds it, and the binding follows the
// announcement when the file appears without a second announcement.
func TestNewChatCodexHostBindsAnnouncedThreadBeforeItsRolloutExists(t *testing.T) {
	r := newNewChatRolloutRig(t)
	r.announceNewThread()

	r.capture(3)
	if host := r.host(); host.ProviderSessionID == r.oldID || host.TranscriptPath == r.oldPath {
		t.Fatalf("Host bound to another conversation's rollout: %+v", host)
	}
	if _, _, foreign := r.shown(); foreign != 0 {
		t.Fatalf("another conversation's rows reached the new chat: %d", foreign)
	}

	person := time.Now().UTC().Truncate(time.Millisecond)
	r.admitPerson(person.Add(-100 * time.Millisecond))
	r.writeNewRollout(person)
	// Several snapshots and reconnects read the chat again.
	r.capture(4)
	host := r.host()
	if host.ProviderSessionID != r.newID || host.TranscriptPath != r.newPath {
		t.Fatalf("Host not bound to its announced thread: %+v", host)
	}
	for pass := 0; pass < 3; pass++ {
		r.capture(1)
		p, a, foreign := r.shown()
		if p != 1 || a != 1 || foreign != 0 {
			t.Fatalf("pass %d: person=%d assistant=%d foreign=%d, want 1/1/0", pass, p, a, foreign)
		}
	}
}

// The field state: the binding was proven against the other rollout and then
// held while the agent stayed announced on its real thread. Trusted evidence
// (the announcement and the file it names) re-proves it; the rows the wrong
// rollout brought are kept in the store but not shown, and the replies that
// never landed are recovered once.
func TestPollutedNewChatRecoversFromAnnouncedThread(t *testing.T) {
	r := newNewChatRolloutRig(t)
	person := time.Now().UTC().Truncate(time.Millisecond)
	r.admitPerson(person.Add(-100 * time.Millisecond))
	r.writeNewRollout(person)
	// The damaged state, as the daemon left it: bound to the other rollout,
	// its rows in the new thread, and the proof covered by the hub.
	if err := r.store.SetHostProviderTranscript(r.oldID, r.oldPath, filepath.Dir(filepath.Dir(r.newPath))); err != nil {
		t.Fatal(err)
	}
	old, err := work.LoadCodexConversationByIdentity(work.CodexTranscriptIdentity{SessionID: r.oldID, Path: r.oldPath})
	if err != nil || len(old.Events) == 0 {
		t.Fatalf("old fixture: %v %d", err, len(old.Events))
	}
	for _, event := range old.Events {
		if item, ok := timelineItemFromProviderEvent(r.thread, r.oldID, event); ok {
			if _, err := r.store.AppendTimelineItem(item); err != nil {
				t.Fatal(err)
			}
		}
	}
	stored := r.storedRows()
	r.announce = r.newPath
	r.service.NoteConversationRebound(r.hostID)
	host := r.host()
	r.service.hostIdentityProof.record(r.hostID, workIdentity(host), time.Now(), mustEpoch(r.service, r.hostID))

	r.capture(3)
	host = r.host()
	if host.ProviderSessionID != r.newID || host.TranscriptPath != r.newPath {
		t.Fatalf("covered proof kept the wrong conversation: %+v", host)
	}
	for pass := 0; pass < 3; pass++ {
		r.capture(1)
		p, a, foreign := r.shown()
		if p != 1 || a != 1 || foreign != 0 {
			t.Fatalf("pass %d: person=%d assistant=%d foreign=%d, want 1/1/0", pass, p, a, foreign)
		}
	}
	if after := r.storedRows(); after < stored {
		t.Fatalf("recovery deleted stored rows: %d -> %d", stored, after)
	}
}

// An earlier chat keeps every row of its own, and rows a chat holds from
// before it began stay hidden only in that chat.
func TestEarlierChatRowsStayShown(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	earlierStart := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	earlier := fmt.Sprintf("brain_%d", earlierStart.UnixNano())
	conversation := work.CodexConversation{Available: true, SessionID: "earlier-native", Events: []work.CodexConversationEvent{
		{ID: "before-earlier-user", Kind: "user_message", Role: "user", Body: "asked before the chat", Timestamp: earlierStart.Add(-time.Hour).Format(time.RFC3339Nano)},
		{ID: "before-earlier", Kind: "assistant_message", Role: "assistant", Body: "from before the chat", Timestamp: earlierStart.Add(-time.Hour + time.Second).Format(time.RFC3339Nano)},
		{ID: "earlier-user", Kind: "user_message", Role: "user", Body: "earlier question", Timestamp: earlierStart.Add(time.Hour).Format(time.RFC3339Nano)},
		{ID: "earlier-assistant", Kind: "assistant_message", Role: "assistant", Body: "earlier answer", Timestamp: earlierStart.Add(time.Hour + time.Second).Format(time.RFC3339Nano)},
	}}
	if err := store.MaterializeProviderConversation(earlier, conversation); err != nil {
		t.Fatal(err)
	}
	// A legacy thread id carries no start: nothing in it is judged by time.
	legacy := conversation
	legacy.Events = nil
	for _, event := range conversation.Events {
		event.ID = "legacy-" + event.ID
		legacy.Events = append(legacy.Events, event)
	}
	if err := store.MaterializeProviderConversation("thread-legacy", legacy); err != nil {
		t.Fatal(err)
	}
	if err := store.SetChatState(ChatState{ThreadID: fmt.Sprintf("brain_%d", time.Now().UnixNano())}); err != nil {
		t.Fatal(err)
	}
	rows, err := store.ThreadTimeline(earlier, 0)
	if err != nil || len(rows) != 2 || rows[0].ID != "earlier-user" || rows[1].ID != "earlier-assistant" {
		t.Fatalf("earlier chat rows: %+v %v", rows, err)
	}
	rows, err = store.ThreadTimeline("thread-legacy", 0)
	if err != nil || len(rows) != 4 {
		t.Fatalf("legacy chat rows: %+v %v", rows, err)
	}
}

func (r *newChatRolloutRig) storedRows() int {
	r.t.Helper()
	var n int
	if err := r.store.db.QueryRow(`SELECT count(*) FROM timeline WHERE thread_id = ?`, r.thread).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

func workIdentity(host HostSession) work.HostTranscriptIdentity {
	return work.HostTranscriptIdentity{Provider: work.WorkerProviderCodex, SessionID: host.ProviderSessionID, Path: host.TranscriptPath, DataRoot: host.ProviderDataRoot}
}

func mustEpoch(s *Service, id string) uint64 {
	epoch, _ := s.rebinds.state(id)
	return epoch
}

// New chat after New chat, through the real NewChat: each chat's Host
// announces its thread before Codex writes it while an unrelated rollout is
// held open; each chat shows its own person and assistant messages once
// (an attached file included), goes on normally, and leaves the chat before it
// as it was.
func TestConsecutiveNewChatsEachBindTheirOwnThread(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("open-file discovery is proven on Linux and macOS")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("MEWLA_BRAIN_HOST_EXECUTOR", "")
	previousLook := hostLookPath
	hostLookPath = func(name string) (string, error) {
		if name == "codex" {
			return "/usr/bin/codex", nil
		}
		return "", exec.ErrNotFound
	}
	t.Cleanup(func() { hostLookPath = previousLook })
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldID := "01a2038d-0000-7000-8000-00000000c0de"
	oldPath := filepath.Join(home, ".codex", "sessions", "2026", "11", "22", "rollout-2026-11-22T21-58-34-"+oldID+".jsonl")
	oldAt := time.Date(2026, 11, 22, 13, 58, 34, 0, time.UTC)
	writeRigRollout(t, oldPath, oldID, rigOldCwd, oldAt, []map[string]any{
		rolloutEvent(oldAt.Add(time.Minute), "user_message", "synthetic old question"),
		rolloutEvent(oldAt.Add(time.Minute+time.Second), "agent_message", rigAssistantOld),
	})
	holder := exec.Command("sh", "-c", `exec 3<"$1"; exec sleep 300`, "sh", oldPath)
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Process.Kill(); _ = holder.Wait() })
	waitForOpenRollout(t, holder.Process.Pid, oldPath)

	fw := &fakeWatcher{sessions: map[string]*classifier.Worker{}}
	fw.createHook = func() {
		created := fw.workers[len(fw.workers)-1]
		created.ProcessID = holder.Process.Pid
		created.StartedAt = time.Now().UTC()
	}
	service := newTestService(t, store, fw, work.NewExecutorConfig(map[string]work.Executor{
		"codex": {Command: "codex", Kind: "codex"},
	}))
	announced := map[string]string{}
	previousBound := work.CodexBoundRollout
	work.CodexBoundRollout = func(id string) string { return announced[id] }
	t.Cleanup(func() { work.CodexBoundRollout = previousBound })
	service.SetConversationCoverage(func(id string) bool { return announced[id] != "" })

	type chat struct{ thread, host, native, path string }
	var chats []chat
	count := func(thread string, bodies ...string) []int {
		t.Helper()
		rows, err := store.ThreadTimeline(thread, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]int, len(bodies)+1)
		for _, row := range rows {
			if strings.Contains(row.Body, "synthetic old") {
				out[len(bodies)]++
			}
			for i, body := range bodies {
				if row.Body == body {
					out[i]++
				}
			}
		}
		return out
	}
	capture := func(passes int) {
		t.Helper()
		reader := work.NewProviderConversationReader()
		state := &hostTranscriptCaptureState{}
		for i := 0; i < passes; i++ {
			if _, err := service.captureHostTranscript(reader, state); err != nil {
				t.Fatal(err)
			}
		}
	}
	send := func(c chat, receipt, body string, at time.Time) {
		t.Helper()
		store.now = func() time.Time { return at }
		prepared, created, err := service.PrepareHostUserInput(c.host, receipt, body, "brain-thread:"+c.thread)
		if err != nil || !created {
			t.Fatalf("prepare %s: created=%v err=%v", receipt, created, err)
		}
		if err := service.AdmitHostUserInput(prepared); err != nil {
			t.Fatal(err)
		}
		store.now = nil
	}
	attached := attachment.Message{Text: "synthetic look at this", Files: []attachment.File{{Name: "shot.jpg", Path: "/synthetic/uploads/shot.jpg", ContentType: "image/jpeg", Kind: "image"}}}.Render()

	for round := 0; round < 2; round++ {
		if _, err := service.NewChat(); err != nil {
			t.Fatalf("round %d New chat: %v", round, err)
		}
		thread, err := store.ChatThreadID()
		if err != nil {
			t.Fatal(err)
		}
		host := fw.created[len(fw.created)-1].id
		native := fmt.Sprintf("01a279f5-0000-7000-8000-%012d", round+1)
		now := time.Now().UTC()
		c := chat{thread: thread, host: host, native: native,
			path: filepath.Join(home, ".codex", "sessions", now.Format("2006/01/02"), "rollout-"+now.Format("2006-01-02T15-04-05")+"-"+native+".jsonl")}
		chats = append(chats, c)
		// thread/started: the path is named, the file is not written yet.
		announced[host] = c.path
		service.NoteConversationRebound(host)
		capture(3)
		if got, err := store.HostSession(); err != nil || got.ProviderSessionID == oldID || got.TranscriptPath == oldPath {
			t.Fatalf("round %d: Host bound to another conversation: %+v %v", round, got, err)
		}
		person := now.Add(time.Second).Truncate(time.Millisecond)
		send(c, fmt.Sprintf("receipt-%d-a", round), attached, person.Add(-100*time.Millisecond))
		answer := fmt.Sprintf("synthetic answer %d-a", round)
		writeRigRollout(t, c.path, native, store.WorkspacePath(), now, []map[string]any{
			rolloutEvent(person, "user_message", attached),
			rolloutEvent(person.Add(time.Second), "agent_message", answer),
		})
		capture(4)
		if got := count(thread, attached, answer); got[0] != 1 || got[1] != 1 || got[2] != 0 {
			t.Fatalf("round %d first turn: person=%d assistant=%d foreign=%d", round, got[0], got[1], got[2])
		}
		// The chat goes on: a second turn in the same thread.
		follow := fmt.Sprintf("synthetic follow-up %d", round)
		reply := fmt.Sprintf("synthetic answer %d-b", round)
		send(c, fmt.Sprintf("receipt-%d-b", round), follow, person.Add(5*time.Second-100*time.Millisecond))
		writeRigRollout(t, c.path, native, store.WorkspacePath(), now, []map[string]any{
			rolloutEvent(person, "user_message", attached),
			rolloutEvent(person.Add(time.Second), "agent_message", answer),
			rolloutEvent(person.Add(5*time.Second), "user_message", follow),
			rolloutEvent(person.Add(6*time.Second), "agent_message", reply),
		})
		for pass := 0; pass < 3; pass++ {
			capture(1)
			if got := count(thread, attached, answer, follow, reply); got[0] != 1 || got[1] != 1 || got[2] != 1 || got[3] != 1 || got[4] != 0 {
				t.Fatalf("round %d pass %d: %v (want each once, no foreign)", round, pass, got)
			}
		}
		if got, _ := store.HostSession(); got.ProviderSessionID != native || got.TranscriptPath != c.path {
			t.Fatalf("round %d: Host not on its thread: %+v", round, got)
		}
	}
	// The first chat is as it was after the second began.
	first := chats[0]
	if got := count(first.thread, attached, "synthetic answer 0-a", "synthetic follow-up 0", "synthetic answer 0-b"); got[0] != 1 || got[1] != 1 || got[2] != 1 || got[3] != 1 || got[4] != 0 {
		t.Fatalf("earlier chat changed: %v", got)
	}
	if count(chats[1].thread, "synthetic answer 0-a")[0] != 0 {
		t.Fatal("the earlier chat's reply reached the new chat")
	}
}

// A Host that ended after announcing its thread but before the thread's first
// turn left nothing to resume: it starts fresh. Once Codex wrote the thread,
// the same identity resumes.
func TestCodexHostThreadNeverWrittenIsNotResumed(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service := newTestService(t, store, nil, nil)
	native := "01a279f5-0000-7000-8000-00000000beef"
	path := filepath.Join(home, ".codex", "sessions", "2026", "12", "15", "rollout-2026-12-15T21-47-24-"+native+".jsonl")
	host := HostSession{ID: "mh-gone", ExecutorID: "codex", ProviderSessionID: native, TranscriptPath: path, ProviderDataRoot: home}
	executor := work.WorkerExecutor{ID: "codex", Command: "codex", Provider: work.WorkerProviderCodex}
	if token, known, resumable := service.hostProviderResumeToken(host, executor); !known || resumable || token != native {
		t.Fatalf("never-written thread: token=%q known=%v resumable=%v", token, known, resumable)
	}
	writeRigRollout(t, path, native, store.WorkspacePath(), time.Now().UTC(), nil)
	if token, known, resumable := service.hostProviderResumeToken(host, executor); !known || !resumable || token != native {
		t.Fatalf("written thread: token=%q known=%v resumable=%v", token, known, resumable)
	}
	// An id alone (no recorded rollout) keeps resuming by id, as before.
	host.TranscriptPath = ""
	if _, _, resumable := service.hostProviderResumeToken(host, executor); !resumable {
		t.Fatal("an id without a recorded rollout must still resume")
	}
}
