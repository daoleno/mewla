package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/sharedthread"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/gorilla/websocket"
)

// The owner's side of a Worker that runs on another computer: its thread is
// kept here as that computer gives it (lent_sessions.go there) and served by
// the same subscription, in the same frames, as a local Session's. The copy
// is on disk too, so the thread opens at once, after a restart and while that
// computer is away or once the Session ended.

const (
	// remoteThreadLinger is how long a thread is followed after its last
	// reader left, so coming back to it finds it as it is.
	remoteThreadLinger = 2 * time.Minute
	// remoteThreadCatchUp is how long an unread one is followed after its
	// Worker changed state.
	remoteThreadCatchUp = 3 * time.Second
	// remoteThreadCall bounds one request beyond the time it waits there: a
	// reply over a link that loses packets may take long.
	remoteThreadCall   = 45 * time.Second
	remoteThreadSave   = 15 * time.Second
	remoteThreadKept   = 30 * 24 * time.Hour
	remoteThreadsHeld  = 24
	remoteRetryLongest = 5 * time.Second
)

type remoteThreads struct {
	dir string
	ask func(ctx context.Context, id string, args lentThreadArgs, reply *sharedthread.Reply) error

	mu   sync.Mutex
	held map[string]*remoteThread
}

type remoteThread struct {
	id     string
	owner  *remoteThreads
	mu     sync.Mutex
	mirror sharedthread.Mirror
	// conversation is the mirror as subscriptions read it.
	conversation work.CodexConversation
	changed      chan struct{}
	readers      int
	until        time.Time
	following    bool
	unsaved      bool
	saved        time.Time
	used         time.Time
}

func newRemoteThreads(dir string, ask func(context.Context, string, lentThreadArgs, *sharedthread.Reply) error) *remoteThreads {
	return &remoteThreads{dir: dir, ask: ask, held: map[string]*remoteThread{}}
}

func (r *remoteThreads) path(id string) string { return filepath.Join(r.dir, id+".json") }

// of is the thread of a Worker elsewhere, read from disk the first time.
func (r *remoteThreads) of(id string) *remoteThread {
	r.mu.Lock()
	defer r.mu.Unlock()
	thread := r.held[id]
	if thread == nil {
		r.dropIdleLocked()
		thread = &remoteThread{id: id, owner: r, changed: make(chan struct{})}
		if raw, err := os.ReadFile(r.path(id)); err == nil {
			if err := json.Unmarshal(raw, &thread.mirror); err != nil {
				logger.Warn("a kept thread of a Worker elsewhere cannot be read; it is asked for again", applog.Session(id), applog.Err(err))
				thread.mirror = sharedthread.Mirror{}
			}
			thread.conversation = thread.mirror.Conversation()
		}
		r.held[id] = thread
	}
	thread.used = time.Now()
	return thread
}

// dropIdleLocked forgets the threads used longest ago; their files stay.
func (r *remoteThreads) dropIdleLocked() {
	for len(r.held) >= remoteThreadsHeld {
		var oldest *remoteThread
		for _, thread := range r.held {
			thread.mu.Lock()
			idle := !thread.following && thread.readers == 0 && !thread.unsaved
			thread.mu.Unlock()
			if idle && (oldest == nil || thread.used.Before(oldest.used)) {
				oldest = thread
			}
		}
		if oldest == nil {
			return
		}
		delete(r.held, oldest.id)
	}
}

// prune removes the kept threads nothing was written to for remoteThreadKept.
func (r *remoteThreads) prune(now time.Time) {
	entries, _ := os.ReadDir(r.dir)
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && now.Sub(info.ModTime()) > remoteThreadKept {
			_ = os.Remove(filepath.Join(r.dir, entry.Name()))
		}
	}
}

func (t *remoteThread) heard() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.mirror.Heard()
}

// now is the thread as held, and a channel closed at its next change.
func (t *remoteThread) now() (work.CodexConversation, <-chan struct{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.conversation, t.changed
}

// read keeps the thread followed until release.
func (t *remoteThread) read() (release func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.readers++
	t.followLocked()
	var once sync.Once
	return func() {
		once.Do(func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.readers--
			t.until = time.Now().Add(remoteThreadLinger)
		})
	}
}

// catchUp follows the thread for a moment, so it is held as it is now should
// its computer go away.
func (t *remoteThread) catchUp() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if until := time.Now().Add(remoteThreadCatchUp); until.After(t.until) {
		t.until = until
	}
	t.followLocked()
}

func (t *remoteThread) followLocked() {
	if !t.following {
		t.following = true
		go t.follow()
	}
}

// follow asks for what changed, one request at a time, while the thread is
// wanted. Each names what is held here, so one that got no answer is asked
// again as it is.
func (t *remoteThread) follow() {
	retry := time.Duration(0)
	for {
		t.mu.Lock()
		left := time.Until(t.until)
		if t.readers > 0 {
			left = lentThreadWait
		}
		incomplete := t.mirror.Heard() && len(t.mirror.Missing()) > 0
		if left <= 0 && (!incomplete || retry > 0) {
			t.following = false
			t.saveLocked()
			t.mu.Unlock()
			return
		}
		args := lentThreadArgs{Request: t.mirror.Next(), WaitMS: int(min(max(left, 0), lentThreadWait) / time.Millisecond)}
		t.mu.Unlock()

		var reply sharedthread.Reply
		ctx, cancel := context.WithTimeout(context.Background(), remoteThreadCall+time.Duration(args.WaitMS)*time.Millisecond)
		err := t.owner.ask(ctx, t.id, args, &reply)
		cancel()
		if code := computers.ErrorCode(err); code == "not_found" || code == "unknown_method" || code == "not_paired" || code == "not_allowed" {
			// It ended there, or that computer does not serve it, or not to
			// this one any more: what is held is what there is.
			t.mu.Lock()
			t.following = false
			t.saveLocked()
			t.mu.Unlock()
			return
		}
		if err != nil {
			retry = min(max(2*retry, 500*time.Millisecond), remoteRetryLongest)
			time.Sleep(retry)
			continue
		}
		retry = 0
		t.mu.Lock()
		changed, err := t.mirror.Apply(args.Request, reply)
		if err != nil {
			logger.Warn("a reply about a Worker elsewhere did not fit; its thread is asked for anew", applog.Session(t.id), applog.Err(err))
			t.mirror.Epoch, t.mirror.Since = "", 0
		}
		if changed {
			t.conversation = t.mirror.Conversation()
			t.unsaved = true
			close(t.changed)
			t.changed = make(chan struct{})
		}
		if time.Since(t.saved) > remoteThreadSave {
			t.saveLocked()
		}
		t.mu.Unlock()
	}
}

func (t *remoteThread) saveLocked() {
	if !t.unsaved || t.owner.dir == "" {
		return
	}
	t.unsaved, t.saved = false, time.Now()
	raw, err := json.Marshal(t.mirror)
	if err == nil {
		err = os.MkdirAll(t.owner.dir, 0o700)
	}
	if err == nil {
		temp := t.owner.path(t.id) + ".tmp"
		if err = os.WriteFile(temp, raw, 0o600); err == nil {
			err = os.Rename(temp, t.owner.path(t.id))
		}
	}
	if err != nil {
		logger.Warn("the thread of a Worker elsewhere is not kept on disk", applog.Session(t.id), applog.Err(err))
	}
}

// shareSessions connects this computer's Sessions to the computers it works
// with, both ways.
func (s *Server) shareSessions(manager *computers.Manager) {
	if manager == nil || s.auth == nil {
		return
	}
	s.serveLent(manager)
	s.remoteThreads = newRemoteThreads(filepath.Join(s.auth.StorageDir(), "computers", "threads"),
		func(ctx context.Context, id string, args lentThreadArgs, reply *sharedthread.Reply) error {
			return manager.CallLent(ctx, id, computers.MethodThread, args, reply)
		})
	s.remoteThreads.prune(time.Now())
	if s.remoteTerminal != nil {
		s.remoteTerminal.live = func(id string) remoteTerminalCaller {
			if view, ok := manager.RemoteView(id); !ok || !view.Shares {
				return nil
			}
			return func(ctx context.Context, method string, args, reply any) error {
				return manager.CallLent(ctx, id, method, args, reply)
			}
		}
	}
	// A Worker that changed state, or is heard from again, has news in its
	// thread: it is fetched though nobody reads it.
	var mu sync.Mutex
	quiet := map[string]bool{}
	s.watcher.ObserveSessions(func(event watcher.SessionEvent) {
		if event.Worker == nil || event.Worker.Computer == "" || !computers.IsRemoteWorkerID(event.WorkerID) {
			return
		}
		away := event.Worker.ComputerQuietSince != nil
		mu.Lock()
		was, known := quiet[event.WorkerID]
		quiet[event.WorkerID] = away
		mu.Unlock()
		if away || known && !was && event.Type != "worker_state_change" {
			return
		}
		go func() {
			if view, ok := manager.RemoteView(event.WorkerID); ok && view.Shares {
				s.remoteThreads.of(event.WorkerID).catchUp()
			}
		}()
	})
}

// remoteThreadOf is the thread of a Worker elsewhere, or nil: a Session that
// runs here, or one whose computer does not give its thread.
func (s *Server) remoteThreadOf(id string) *remoteThread {
	id = strings.TrimSpace(id)
	if s.remoteThreads == nil || s.computers == nil || !computers.IsRemoteWorkerID(id) {
		return nil
	}
	view, ok := s.computers.RemoteView(id)
	if !ok {
		return nil
	}
	thread := s.remoteThreads.of(id)
	if !view.Shares && !thread.heard() {
		return nil
	}
	return thread
}

// resolveRemoteThread says what a subscription to a Worker elsewhere reads.
func (s *Server) resolveRemoteThread(id string) (resolvedCodexConversationWorker, bool) {
	id = strings.TrimSpace(id)
	thread := s.remoteThreadOf(id)
	if thread == nil {
		return resolvedCodexConversationWorker{}, false
	}
	resolved := resolvedCodexConversationWorker{targetID: id, worker: classifier.Worker{ID: id}, remote: thread, ready: true}
	if worker := s.lookupWorker(id); worker != nil {
		resolved.worker = *worker
		// What the agent does now is known only while its computer is heard from.
		resolved.fromWatcher = worker.ComputerQuietSince == nil
	}
	resolved.provider = s.structuredProviderForWorker(&resolved.worker)
	if !thread.heard() {
		resolved.ready, resolved.reason = false, "session_not_ready"
		if !resolved.fromWatcher {
			resolved.reason = "computer_away"
		}
	}
	return resolved, true
}

// followRemoteThread keeps the thread a subscription reads followed; wake is
// nil for a Session that runs here.
func (s *Server) followRemoteThread(raw clientMessage) (wake func() <-chan struct{}, release func()) {
	target := raw.TargetID
	if strings.TrimSpace(target) == "" {
		target = raw.WorkerID
	}
	thread := s.remoteThreadOf(target)
	if thread == nil {
		return func() <-chan struct{} { return nil }, func() {}
	}
	return func() <-chan struct{} {
		_, changed := thread.now()
		return changed
	}, thread.read()
}

// withoutLiveRows leaves out the text being written, for a subscriber that
// does not take it.
func withoutLiveRows(events []work.CodexConversationEvent) []work.CodexConversationEvent {
	out := make([]work.CodexConversationEvent, 0, len(events))
	for _, event := range events {
		if !isLiveRow(event) {
			out = append(out, event)
		}
	}
	return out
}

// remoteSessionWire is the wire of a Worker elsewhere, made of what its own
// computer says of it. Nil for a Session that runs here.
func (s *Server) remoteSessionWire(worker *classifier.Worker) *workerSessionWire {
	if worker == nil || s.computers == nil || !computers.IsRemoteWorkerID(worker.ID) {
		return nil
	}
	remote, ok := s.computers.RemoteView(worker.ID)
	if !ok {
		return nil
	}
	shown := *worker
	shown.Command = work.ShownCommand(shown.Command)
	wire := &workerSessionWire{Worker: &shown, FileRun: s.sessionFileRun(worker), ComputerOutdated: remote.Outdated}
	var view remoteSessionView
	if remote.Shares && len(remote.View) > 0 && json.Unmarshal(remote.View, &view) == nil {
		shown.ExecutorID = view.ExecutorID
		if view.Command != "" {
			shown.Command = view.Command
		}
		wire.Provider, wire.Asking, wire.Capabilities = view.Provider, view.Asking, view.Capabilities
		wire.Capabilities.RemoteChat = view.Capabilities.StructuredEvents
		if worker.ComputerQuietSince == nil {
			wire.Approvals = view.Approvals
			wire.Activity, wire.ActivityTool, wire.ActivitySummary = view.Activity, view.ActivityTool, view.ActivitySummary
		}
		return wire
	}
	// Its computer says no more than its screen: this computer names the
	// agent, and offers nothing it cannot do there.
	shown.ExecutorID, wire.Provider = s.workerExecutor(worker)
	return wire
}

// remoteModels answers the Model sheet of a Worker elsewhere from its own
// computer; false for a Session that runs here.
func (s *Server) remoteModels(raw clientMessage, set bool, answer func(any)) bool {
	id := strings.TrimSpace(raw.WorkerID)
	if id == "" {
		id = strings.TrimSpace(raw.SessionID)
	}
	if s.computers == nil || !computers.IsRemoteWorkerID(id) {
		return false
	}
	if _, ok := s.computers.RemoteView(id); !ok {
		return false
	}
	budget, args := sessionModelsBudget, lentModelsArgs{}
	if set {
		budget, args.Set = sessionModelSetBudget+2*time.Second, &clientMessage{Runtime: raw.Runtime}
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	var payload map[string]any
	if err := s.computers.CallLent(ctx, id, computers.MethodModels, args, &payload); err != nil {
		code := "binding_not_found"
		if set {
			code = "runtime_switch_failed"
		}
		answer(errorMessage(raw.RequestID, code, computers.OfflineReason(err)))
		return true
	}
	payload["request_id"] = raw.RequestID
	answer(payload)
	return true
}

// decideRemote answers a decision a Worker elsewhere waits on; false for a
// Session that runs here.
func (s *Server) decideRemote(conn *websocket.Conn, raw clientMessage) bool {
	id := strings.TrimSpace(raw.WorkerID)
	if s.computers == nil || !computers.IsRemoteWorkerID(id) {
		return false
	}
	var asked *ApprovalWire
	if wire := s.remoteSessionWire(s.lookupWorker(id)); wire != nil {
		for _, pending := range wire.Approvals {
			if pending.ID == strings.TrimSpace(raw.ID) {
				copied := pending
				asked = &copied
			}
		}
	}
	remote, err := s.computers.DecideRemote(id, strings.TrimSpace(raw.ID), strings.TrimSpace(raw.OptionID), "the person, in the app")
	if !remote {
		return false
	}
	if err != nil {
		code := computers.ErrorCode(err)
		if code == "" {
			code = "approval_failed"
		}
		s.sendErrorWithRequestID(conn, raw.RequestID, code, computers.OfflineReason(err))
		return true
	}
	if asked != nil {
		s.recordAnswered(ApprovalAnswerRecord(id, *asked, strings.TrimSpace(raw.OptionID), s.answeredByConn(conn), time.Now()))
	}
	s.sendJSON(conn, map[string]any{"type": "approval_decided", "request_id": raw.RequestID, "worker_id": id, "approval_id": raw.ID})
	return true
}

// asksElsewhere reports a request about a Worker elsewhere that waits for its
// computer. What must keep its order (messages, keys, the terminal's input)
// has lanes of its own (input_queue.go, remote_live_terminal.go).
func (s *Server) asksElsewhere(raw clientMessage) bool {
	switch raw.Type {
	case "get_thread_runtime", "set_thread_runtime", "codex_asset", "approval_decision":
		id := raw.WorkerID
		if id == "" {
			id = raw.SessionID
		}
		return s.remoteWorkerComputer(id) != ""
	case "kill_worker":
		return computers.IsRemoteWorkerID(raw.WorkerID)
	case "terminal_history":
		return computers.IsRemoteWorkerID(strings.SplitN(raw.SessionID, "#", 2)[0])
	}
	return false
}

func (s *Server) handleElsewhere(conn *websocket.Conn, raw clientMessage) {
	switch raw.Type {
	case "get_thread_runtime":
		s.handleGetThreadRuntime(conn, raw)
	case "set_thread_runtime":
		s.handleSetThreadRuntime(conn, raw)
	case "codex_asset":
		s.handleCodexAsset(conn, raw)
	case "approval_decision":
		s.handleApprovalDecision(conn, raw)
	case "kill_worker":
		s.handleSessionLifecycleMessage(conn, raw)
	case "terminal_history":
		s.handleTerminalMessage(conn, raw)
	}
}
