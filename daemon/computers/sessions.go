package computers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
)

// One Brain, every computer its hands.
//
// A Worker this computer's Brain starts on another computer is this
// computer's Worker: its Work, turns, prompts and results live in this
// computer's ledger, and Brain sends, answers, captures and closes it with
// the same commands as a local one. The other computer runs it: its watcher
// classifies the screen, reads the agent's transcript and pastes input,
// because those are files and processes there. It never hands the Worker to
// its own Brain; every turn fact its watcher derives goes back to the owner's
// ledger (ledgerProxy).
//
// Both sides know the Worker by one opaque id ("rw-…"), chosen by the
// computer that runs it and bound there to the pane and its generation. The
// id holds none of ": . % @", so it can never name a local tmux target.
//
// Who may do what:
//   - Only the computer that started a Worker (its channel key, settled by
//     the pinned key or the paired device) can act on it there; the running
//     computer answers anyone else as if it did not exist.
//   - Only this computer's local control socket (Brain, its managed Workers,
//     the person's shell) starts a call; nothing a page, a file or a message
//     says becomes one.
//   - A removed computer loses every door at once: its calls are refused and
//     its Workers here can no longer be steered by it.

// Methods between computers.
const (
	methodSpawn   = "worker.spawn"
	methodSession = "worker.session"
	methodEvent   = "worker.event"
	methodLedger  = "worker.ledger"
	methodRead    = "file.read"
	methodStat    = "file.stat"
)

// remoteWorker is a Worker of this computer that runs on another one.
type remoteWorker struct {
	ID        string    `json:"id"`
	PeerKey   string    `json:"peer_key"`
	Computer  string    `json:"computer"`
	CreatedAt time.Time `json:"created_at"`
	// Works are the Works this computer submitted input for to it; a ledger
	// call from its computer may name only these (or the one owning it now).
	Works []string `json:"works,omitempty"`
	// Last is its projection when its computer was last heard from, so it is
	// still listed (as not heard from) after this daemon restarts.
	Last *classifier.Worker `json:"last,omitempty"`
	// View is what that computer's server last told apps of it (lent.go).
	View json.RawMessage `json:"view,omitempty"`
	// Gone is set once its computer said the Session ended.
	Gone bool `json:"gone,omitempty"`
	// Refused is set when it is gone because the person there took back the
	// yes: it may run on, but not for this computer.
	Refused bool `json:"refused,omitempty"`
}

// lentSession is a Session this computer runs for another computer's Brain.
type lentSession struct {
	ID             string    `json:"id"`
	PeerKey        string    `json:"peer_key"`
	Session        string    `json:"session"`
	PaneGeneration string    `json:"pane_generation,omitempty"`
	Command        string    `json:"command,omitempty"`
	Cwd            string    `json:"cwd,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	// ContextDir is the brief folder shipped for it, kept while it runs.
	ContextDir string `json:"context_dir,omitempty"`
	// SpawnKey is the caller's key for the spawn that started it; Name and
	// Executor are what that spawn answered, for a repeat of it.
	SpawnKey string `json:"spawn_key,omitempty"`
	Name     string `json:"name,omitempty"`
	Executor string `json:"executor,omitempty"`
	// DisownedAt is when its computer first answered that it has no such
	// Worker. It is closed disownGrace later unless that computer asks for
	// it first (a start whose answer it never got, asked again).
	DisownedAt *time.Time `json:"disowned_at,omitempty"`
}

// A Session its owner says it never had is kept this long for the owner to
// ask for it again, then closed: nobody can give it work or hear its end, and
// kept as this computer's own it ran idle for good (12-11: five on a Mac).
var (
	disownGrace = 10 * time.Minute
	disownSweep = time.Minute
)

// SpawnRequest asks another computer to start a Worker for this one. The
// executor, model and directory are checked there, against that computer's
// own agents and files.
type SpawnRequest struct {
	Name      string `json:"name,omitempty"`
	Executor  string `json:"executor,omitempty"`
	Model     string `json:"model,omitempty"`
	Reasoning string `json:"reasoning,omitempty"`
	Cwd       string `json:"cwd"`
	Profile   string `json:"profile,omitempty"`
	// Context names a brief folder shipped first (ShipContext).
	Context     string `json:"context,omitempty"`
	ContextName string `json:"context_name,omitempty"`
	// Key makes the spawn safe to ask again: a computer with SpawnKeys
	// answers the same Key with the Worker it already started.
	Key string `json:"key,omitempty"`
}

// Spawned is what the other computer started.
type Spawned struct {
	// ID is the Worker's id on both computers.
	ID       string `json:"id"`
	Session  string `json:"-"`
	Name     string `json:"name"`
	Command  string `json:"command"`
	Cwd      string `json:"cwd"`
	Executor string `json:"executor,omitempty"`
	Computer string `json:"computer,omitempty"`
	// ComputerID is that computer's pinned id: what its Work goes back to,
	// whatever another computer is named (review fix 4).
	ComputerID string `json:"computer_id,omitempty"`
	// ContextDir is where the brief folder is on that computer.
	ContextDir string `json:"context_dir,omitempty"`
	// Rules are that computer's rules as it holds them now; the brief
	// carries them (WithRules).
	Rules   string `json:"rules,omitempty"`
	RulesBy string `json:"rules_by,omitempty"`
}

// SpawnFunc starts a delegated Session on this computer for another
// computer's Brain: no Work here, the turn contract kept. It returns this
// computer's Session id.
type SpawnFunc func(ctx context.Context, from string, req SpawnRequest) (Spawned, error)

// sessionCall acts on one Worker the caller owns there.
type sessionCall struct {
	ID     string             `json:"id"`
	Method string             `json:"method"`
	Args   watcher.RemoteArgs `json:"args"`
}

// sessionEvent is one event of a Worker the caller owns, from the computer
// that runs it, in order (Seq).
type sessionEvent struct {
	// Epoch names the running computer's daemon run: Seq starts again with
	// each one.
	Epoch string               `json:"epoch,omitempty"`
	Seq   uint64               `json:"seq"`
	Event watcher.SessionEvent `json:"event"`
	// Window and PaneAlive are the Worker's fields its JSON leaves out.
	Window    string `json:"window,omitempty"`
	PaneAlive bool   `json:"pane_alive,omitempty"`
	// View is what the running computer's server tells apps of it (lent.go).
	View json.RawMessage `json:"view,omitempty"`
	// TakenBack is said with a worker_removed: the Worker runs on, but the
	// person took back the yes of the computer that started it.
	TakenBack bool `json:"taken_back,omitempty"`
}

// withHidden carries what the Worker's JSON leaves out.
func withHidden(event sessionEvent) sessionEvent {
	if event.Event.Worker != nil {
		event.Window, event.PaneAlive = event.Event.Worker.Window, event.Event.Worker.PaneAlive
	}
	return event
}

// restoreHidden puts it back.
func restoreHidden(event sessionEvent) sessionEvent {
	if event.Event.Worker != nil {
		event.Event.Worker.Window, event.Event.Worker.PaneAlive = event.Window, event.PaneAlive
	}
	return event
}

// eventQueue sends one owner its Workers' events, one at a time and in order.
// An event that cannot be told is not kept: the owner gets the current
// projection when it can be told again (resyncLent).
type eventQueue struct {
	events  chan sessionEvent
	running bool
}

const eventQueueDepth = 1024

func (s *sessions) enqueue(m *Manager, key string, event sessionEvent) {
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	if s.queues == nil {
		s.queues = map[string]*eventQueue{}
	}
	queue := s.queues[key]
	if queue == nil {
		queue = &eventQueue{events: make(chan sessionEvent, eventQueueDepth)}
		s.queues[key] = queue
	}
	select {
	case queue.events <- event:
	default:
		// Far behind: what it says now replaces what it missed.
		go m.resyncLent(key)
	}
	if !queue.running {
		queue.running = true
		go s.drain(m, key, queue)
	}
}

func (s *sessions) drain(m *Manager, key string, queue *eventQueue) {
	failed := false
	for {
		s.eventMu.Lock()
		var event sessionEvent
		select {
		case event = <-queue.events:
		default:
			queue.running = false
			s.eventMu.Unlock()
			if failed {
				if online, _ := m.Online(key); online {
					m.resyncLent(key)
				}
			}
			return
		}
		s.eventMu.Unlock()
		if failed {
			continue // the resync at the end says it
		}
		if event.Event.Type != "worker_removed" && !m.lends(event.Event.WorkerID) {
			continue // no longer its owner's to hear of
		}
		if event.Event.Worker != nil {
			// Read here, not where the event was made: that holds the
			// watcher's lock, and this is how the Session is as it leaves.
			event.View = m.lentView(event.Event.WorkerID)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err := m.Call(ctx, key, methodEvent, event, nil)
		cancel()
		if ErrorCode(err) == "not_found" {
			m.disowned(event.Event.WorkerID)
		} else if err != nil && ErrorCode(err) == "" {
			failed = true
		}
	}
}

type appliedSeq struct {
	epoch string
	seq   uint64
}

// ledgerCall applies one call to the owner's Work ledger.
type ledgerCall struct {
	Method string          `json:"method"`
	Args   json.RawMessage `json:"args"`
}

func newWorkerID() string {
	raw := make([]byte, 9)
	_, _ = rand.Read(raw)
	return "rw-" + hex.EncodeToString(raw)
}

// IsRemoteWorkerID reports whether id has the shape of a Worker on another
// computer.
func IsRemoteWorkerID(id string) bool {
	id = strings.TrimSpace(id)
	return strings.HasPrefix(id, "rw-") && !strings.ContainsAny(id, ":.%@ ")
}

// sessions holds both sides: Workers of this computer elsewhere, and
// Sessions this computer runs for others.
type sessions struct {
	watcher *watcher.Watcher
	ledger  watcher.TurnLedger
	spawn   SpawnFunc

	// eventMu guards what this computer sends (seq, queues). The watcher
	// publishes with its own event lock held and its observers take this
	// one, so nothing may hold it while calling into the watcher.
	eventMu sync.Mutex
	epoch   string            // this daemon run, for the events it sends
	seq     map[string]uint64 // next event seq per owner
	queues  map[string]*eventQueue
	// applyMu orders what this computer receives (applied), and is held
	// while an event goes into the watcher: only serveEvent takes it, so a
	// computer that both runs Workers for the other and has Workers there
	// never waits on itself.
	applyMu sync.Mutex
	applied map[string]appliedSeq // last event applied per running computer
}

// Bind connects the Workers to this computer's watcher (which runs lent
// Sessions and projects remote ones), the Work ledger (which owns this
// computer's Workers wherever they run) and how this computer starts a
// Session for another one. Call before Run.
func (m *Manager) Bind(w *watcher.Watcher, ledger watcher.TurnLedger, spawn SpawnFunc) {
	m.mu.Lock()
	m.sess = &sessions{watcher: w, ledger: ledger, spawn: spawn, epoch: newContextToken(), seq: map[string]uint64{}, applied: map[string]appliedSeq{}}
	m.here = w
	m.mu.Unlock()
	w.SetRemoteSessions(remoteRouter{m: m})
	w.ObserveSessions(m.forwardLentEvent)
	w.SetLentOwner(m.lentLabel)
	m.SetHandler(methodSpawn, m.serveSpawn)
	m.SetHandler(methodSession, m.serveSession)
	m.SetHandler(methodEvent, m.serveEvent)
	m.SetHandler(methodLedger, m.serveLedger)
	m.SetHandler(methodRead, m.serveRead)
	m.SetHandler(methodStat, m.serveStat)
	m.SetHandler(methodRun, m.serveRun)
	m.SetHandler(methodLoad, m.serveLoad)
	m.SetHandler(methodContextPut, m.serveContextPut)
	// This computer's Workers elsewhere are listed from the start, as last
	// heard, until their computer says how they are now.
	m.mu.Lock()
	var restore []watcher.SessionEvent
	for id, worker := range m.state.Remote {
		if worker.Gone || worker.Last == nil {
			continue
		}
		last := *worker.Last
		last.ID, last.Computer, last.ComputerID = id, m.peerNameLocked(worker.PeerKey), m.peerDaemonIDLocked(worker.PeerKey)
		quiet := m.lastSeen[worker.PeerKey]
		if quiet.IsZero() {
			quiet = worker.CreatedAt
		}
		last.ComputerQuietSince = &quiet
		restore = append(restore, watcher.SessionEvent{Type: "worker_added", WorkerID: id, Worker: &last})
	}
	m.mu.Unlock()
	for _, event := range restore {
		w.ApplyRemoteEvent(event)
	}
}

// LedgerRouter is the Work ledger this computer's watcher uses: lent Sessions
// go to the computer that owns them, every other Session to local.
func (m *Manager) LedgerRouter(local watcher.TurnLedger) watcher.TurnLedger {
	return &ledgerRouter{m: m, local: local}
}

// ---- The owning side ----

// remoteRouter is the watcher's way to the other computers' Sessions.
type remoteRouter struct{ m *Manager }

func (r remoteRouter) Owns(id string) bool {
	if !IsRemoteWorkerID(id) {
		return false
	}
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	_, ok := r.m.state.Remote[strings.TrimSpace(id)]
	return ok
}

// goneLocked marks a Worker elsewhere gone. One whose computer says it lets
// this one work there no more was not ended: its person took back the yes.
func (m *Manager) goneLocked(record *remoteWorker, takenBack bool) {
	hello, said := m.hellos[record.PeerKey]
	record.Gone, record.Last = true, nil
	record.Refused = record.Refused || takenBack || said && !hello.AllowsYou
}

// refusedBy is what is said of a Worker whose computer took back the yes.
func refusedBy(computer string) error {
	return CodedError(CodeNotAllowed, "%s no longer lets this computer use it; what ran there may run on", computer)
}

// Forget marks a Worker elsewhere ended, as its computer's removal event
// would: a kill it confirmed does not wait for that event.
func (r remoteRouter) Forget(id string) {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	if record, ok := r.m.state.Remote[strings.TrimSpace(id)]; ok && !record.Gone {
		r.m.goneLocked(&record, false)
		r.m.state.Remote[strings.TrimSpace(id)] = record
		r.m.saveLocked()
	}
}

func (r remoteRouter) Invoke(id, method string, args watcher.RemoteArgs, reply *watcher.RemoteReply) error {
	r.m.mu.Lock()
	worker, ok := r.m.state.Remote[strings.TrimSpace(id)]
	r.m.mu.Unlock()
	if !ok {
		return fmt.Errorf("Worker %s is not this computer's", id)
	}
	if worker.Refused {
		switch method {
		case watcher.RemoteProbe:
			*reply = watcher.RemoteReply{Presence: watcher.SessionPresenceAbsent}
			return nil
		case watcher.RemoteAbsence:
			*reply = watcher.RemoteReply{OK: true}
			return nil
		}
		return refusedBy(worker.Computer)
	}
	r.m.noteRemoteWork(worker.ID, args.WorkID)
	timeout := 20 * time.Second
	switch method {
	case watcher.RemoteSendInputReady, watcher.RemoteSendInputReceiptReady, watcher.RemoteSubmitDelegatedReady,
		watcher.RemoteSubmitDelegated, watcher.RemoteSubmitDelegatedWork, watcher.RemoteKill,
		watcher.RemoteKillCompleted, watcher.RemoteKillResting, watcher.RemoteReclaimIdle:
		timeout = 3 * time.Minute
	}
	ask := func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		err := r.m.Call(ctx, worker.PeerKey, methodSession, sessionCall{ID: worker.ID, Method: method, Args: args}, reply)
		if err != nil && ErrorCode(err) == "" && !IsOffline(err) && errors.Is(err, context.DeadlineExceeded) {
			return &OfflineError{Name: worker.Computer, Since: time.Now().UTC(), Sent: true, Slow: timeout}
		}
		return err
	}
	if method == watcher.RemoteSendInputReceipt && strings.TrimSpace(args.Receipt) != "" {
		return settleInput(ask)
	}
	return ask(context.Background())
}

// inputSettle is how long a message to a Worker elsewhere is asked for again
// when its link drops, within what the app waits for an answer
// (OUTBOX_ACK_STALL_MS); inputRetryWait is the pause between.
var (
	inputSettle    = 150 * time.Second
	inputRetryWait = time.Second
)

// settleInput sends a message that carries a receipt, and sends it again when
// the link drops under it: the computer it goes to answers a receipt it holds
// with what became of it, and never gives the agent the message twice. A
// computer that is simply away (no drop lately) fails at once. One that may
// have it and never says stays unclear.
func settleInput(ask func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), inputSettle)
	defer cancel()
	left := false
	for {
		err := ask(ctx)
		var offline *OfflineError
		if !errors.As(err, &offline) {
			return err
		}
		left = left || offline.Sent
		if (!left && offline.Drops == 0 && !offline.Busy) || !sleepCtx(ctx, inputRetryWait) {
			last := *offline
			last.Sent = left
			return &last
		}
	}
}

// Spawn starts a Worker of this computer's Brain on another computer. Its
// Work is created and kept here by the caller.
func (m *Manager) Spawn(ctx context.Context, computer string, req SpawnRequest) (Spawned, error) {
	if m.sess == nil {
		return Spawned{}, errors.New("Workers on other computers are not available here")
	}
	key, view, err := m.PeerKey(computer)
	if err != nil {
		return Spawned{}, err
	}
	if req.Key == "" {
		req.Key = newCallID()
	}
	var spawned Spawned
	for {
		err := m.Call(ctx, key, methodSpawn, req, &spawned)
		if err == nil {
			break
		}
		// A spawn lost in a link drop is asked again once the link is
		// back: always when it never left, and when it may have started
		// only of a computer that answers a repeat with the same Worker.
		var offline *OfflineError
		// A computer that is simply away (no drop lately) fails at once.
		if !errors.As(err, &offline) || offline.Slow > 0 || offline.Drops == 0 || (offline.Sent && !m.spawnKeys(key)) || ctx.Err() != nil {
			return Spawned{}, err
		}
		logger.Info("a Worker's start was lost in a link drop; asking again", applog.Computer(view.Name), applog.Err(err))
		if !sleepCtx(ctx, spawnRetryWait) {
			return Spawned{}, err
		}
	}
	if !IsRemoteWorkerID(spawned.ID) {
		return Spawned{}, fmt.Errorf("%s answered with an unusable Worker id %q", view.Name, spawned.ID)
	}
	m.mu.Lock()
	m.state.Remote[spawned.ID] = remoteWorker{ID: spawned.ID, PeerKey: key, Computer: view.Name, CreatedAt: time.Now().UTC()}
	err = saveState(m.dir, m.state)
	m.mu.Unlock()
	if err != nil {
		return Spawned{}, err
	}
	spawned.Computer, spawned.ComputerID = view.Name, view.DaemonID
	// The first projection, so the Worker is listed before its first event.
	var reply watcher.RemoteReply
	if err := (remoteRouter{m: m}).Invoke(spawned.ID, watcher.RemoteWorker, watcher.RemoteArgs{}, &reply); err == nil && reply.Worker != nil {
		reply.Worker.Computer, reply.Worker.ComputerID = view.Name, view.DaemonID
		reply.Worker.LentTo, reply.Worker.LentID = "", ""
		reply.Worker.PaneAlive = true
		last := *reply.Worker
		m.mu.Lock()
		if record, ok := m.state.Remote[spawned.ID]; ok {
			record.Last = &last
			m.state.Remote[spawned.ID] = record
			m.saveLocked()
		}
		m.mu.Unlock()
		m.sess.watcher.ApplyRemoteEvent(watcher.SessionEvent{Type: "worker_added", WorkerID: spawned.ID, Worker: reply.Worker})
	}
	return spawned, nil
}

// WorkerComputer names the computer a Worker of this computer runs on, or
// "" for a local one.
// WorkerComputerID is the pinned id of the computer a Worker of this
// computer runs on, or "" for a local one: calls about it go there by id.
func (m *Manager) WorkerComputerID(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if worker, ok := m.state.Remote[strings.TrimSpace(id)]; ok {
		return m.peerDaemonIDLocked(worker.PeerKey)
	}
	return ""
}

// NameOf is the name of the computer with the full id daemonID.
func (m *Manager) NameOf(daemonID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if view, err := m.viewByDaemonIDLocked(strings.ToLower(daemonID)); err == nil {
		return view.Name
	}
	return shortID(daemonID)
}

func (m *Manager) WorkerComputer(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if worker, ok := m.state.Remote[strings.TrimSpace(id)]; ok {
		return m.peerNameLocked(worker.PeerKey)
	}
	return ""
}

// serveEvent takes an event of one of this computer's Workers from the
// computer that runs it.
func (m *Manager) serveEvent(_ context.Context, peer Peer, raw json.RawMessage) (any, error) {
	var in sessionEvent
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	in = restoreHidden(in)
	m.mu.Lock()
	worker, ok := m.state.Remote[in.Event.WorkerID]
	m.mu.Unlock()
	if !ok || worker.PeerKey != peer.Key {
		return nil, CodedError("not_found", "no such Worker")
	}
	m.sess.applyMu.Lock()
	defer m.sess.applyMu.Unlock()
	// Events of one computer's run come in order; an old one after a newer
	// one is a retry and is dropped. A new run starts counting again.
	last := m.sess.applied[peer.Key]
	if in.Seq != 0 && in.Epoch == last.epoch && in.Seq <= last.seq {
		return nil, nil
	}
	if in.Seq != 0 {
		m.sess.applied[peer.Key] = appliedSeq{epoch: in.Epoch, seq: in.Seq}
	}
	if in.Event.Type == "worker_resync" {
		in.Event.Type = "worker_metadata_change"
	}
	if in.Event.Worker != nil {
		in.Event.Worker.Computer, in.Event.Worker.ComputerID = peer.Name, peer.DaemonID
		in.Event.Worker.LentTo, in.Event.Worker.LentID = "", ""
		in.Event.Worker.ComputerQuietSince = nil
	}
	m.mu.Lock()
	if record, ok := m.state.Remote[in.Event.WorkerID]; ok {
		if in.Event.Type == "worker_removed" {
			m.goneLocked(&record, in.TakenBack)
			m.state.Remote[in.Event.WorkerID] = record
			m.saveLocked()
		} else if in.Event.Worker != nil {
			// Kept in memory; written when the computer goes quiet.
			last := *in.Event.Worker
			record.Last = &last
			m.state.Remote[in.Event.WorkerID] = record
		}
	}
	m.mu.Unlock()
	m.takeView(in.Event.WorkerID, in.View)
	m.sess.watcher.ApplyRemoteEvent(in.Event)
	return nil, nil
}

// serveLedger applies a ledger call from the computer that runs one of this
// computer's Workers. Every Session it names must be one of this computer's
// Workers that runs there.
func (m *Manager) serveLedger(_ context.Context, peer Peer, raw json.RawMessage) (any, error) {
	var in ledgerCall
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if m.sess == nil || m.sess.ledger == nil {
		return nil, errors.New("this computer has no Work ledger")
	}
	return applyLedger(m.sess.ledger, in.Method, in.Args, func(sessions, works []string) error {
		for _, id := range sessions {
			m.mu.Lock()
			worker, ok := m.state.Remote[id]
			m.mu.Unlock()
			if !ok || worker.PeerKey != peer.Key {
				return CodedError("not_found", "no such Worker")
			}
		}
		// A Work named must be one these Workers serve: the Work this
		// computer submitted to them, or the one that owns them now.
		for _, work := range works {
			if !m.workOfRemote(sessions, work) {
				return CodedError("not_found", "no such Work for this Worker")
			}
		}
		return nil
	})
}

// workOfRemote reports whether work is a Work one of these remote Workers
// serves.
func (m *Manager) workOfRemote(sessions []string, work string) bool {
	for _, id := range sessions {
		m.mu.Lock()
		worker := m.state.Remote[id]
		m.mu.Unlock()
		for _, known := range worker.Works {
			if known == work {
				return true
			}
		}
		if owner, ok := m.sess.ledger.(watcher.SessionWorkLedger); ok {
			if active, found := owner.ActiveWorkOfSession(id); found && active == work {
				return true
			}
		}
	}
	return false
}

// noteRemoteWork remembers a Work this computer submitted input for to one of
// its Workers elsewhere.
func (m *Manager) noteRemoteWork(id, work string) {
	work = strings.TrimSpace(work)
	if work == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	worker, ok := m.state.Remote[id]
	if !ok {
		return
	}
	for _, known := range worker.Works {
		if known == work {
			return
		}
	}
	worker.Works = append(worker.Works, work)
	m.state.Remote[id] = worker
	m.saveLocked()
}

// ---- The running side ----

// serveSpawn starts a Session here for the calling computer's Brain.
func (m *Manager) serveSpawn(ctx context.Context, peer Peer, raw json.RawMessage) (any, error) {
	var req SpawnRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	if m.sess == nil || m.sess.spawn == nil {
		return nil, CodedError("unavailable", "this computer does not run Workers for other computers")
	}
	// A repeat of a start still under way (its answer was lost with the
	// channel it came on) waits for that start and is answered with its
	// Worker, never a second Session.
	for {
		if again, ok := m.spawnedBefore(peer, req.Key); ok {
			return again, nil
		}
		wait, done := m.startingSpawn(peer, req.Key)
		if wait == nil {
			defer done()
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wait:
		}
	}
	contextDir, err := m.lentContextDir(peer, req.Context, req.ContextName)
	if err != nil {
		return nil, err
	}
	spawned, err := m.sess.spawn(ctx, peer.Name, req)
	if err != nil {
		return nil, err
	}
	record := lentSession{
		ID: newWorkerID(), PeerKey: peer.Key, Session: spawned.Session, Command: spawned.Command,
		Cwd: spawned.Cwd, CreatedAt: time.Now().UTC(), ContextDir: contextDir,
		SpawnKey: strings.TrimSpace(req.Key), Name: spawned.Name, Executor: spawned.Executor,
	}
	if owned, err := m.sess.watcher.ResolveOwnedGeneration(spawned.Session); err == nil {
		record.PaneGeneration = owned.PaneGeneration
	}
	m.mu.Lock()
	// The caller was removed, or its channel ended, while the Session
	// started: nobody would own it, so it does not stay (review fix 5). A
	// start with a key stays when only its channel ended: its caller asks
	// again on the next channel and gets it, and one that never does is
	// closed once it answers that it has no such Worker.
	if !m.knownKeyLocked(peer.Key) || !m.allowedLocked(peer.DaemonID) || (ctx.Err() != nil && record.SpawnKey == "") {
		m.mu.Unlock()
		_ = m.sess.watcher.KillSession(spawned.Session)
		return nil, CodedError("not_paired", "%s was removed or went away while its Worker started; the Worker was stopped", peerNameOr(peer))
	}
	m.state.Lent[record.ID] = record
	err = saveState(m.dir, m.state)
	m.mu.Unlock()
	if err != nil {
		_ = m.sess.watcher.KillSession(spawned.Session)
		return nil, err
	}
	logger.Info("computer started a Worker here as a Session", applog.Computer(peer.Name), applog.Session(spawned.Session), "worker", record.ID, "command", spawned.Command, "cwd", spawned.Cwd)
	spawned.ID = record.ID
	spawned.ContextDir = contextDir
	spawned.Rules, spawned.RulesBy = m.Rules(), m.RulesBy()
	return spawned, nil
}

// lentFor finds the Session a caller's Worker runs in here. Anyone but its
// owner is answered as if it did not exist; a computer without the person's
// yes hears that, whatever it asks of.
func (m *Manager) lentFor(peer Peer, id string) (lentSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.knownKeyLocked(peer.Key) && !m.holdsLocked(peer.Key) {
		return lentSession{}, m.notAllowed(peer)
	}
	record, ok := m.state.Lent[strings.TrimSpace(id)]
	if !ok || record.PeerKey != peer.Key || !m.knownKeyLocked(peer.Key) {
		return lentSession{}, errNoLent()
	}
	m.reclaimedLocked(&record, peer.Name)
	return record, nil
}

// reclaimedLocked keeps a Session its owner said it did not have, now that
// the owner asked for it after all.
func (m *Manager) reclaimedLocked(record *lentSession, owner string) {
	if record.DisownedAt == nil {
		return
	}
	record.DisownedAt = nil
	m.state.Lent[record.ID] = *record
	m.saveLocked()
	logger.Info("computer asked for a Worker it had said it did not have; it stays", applog.Computer(owner), applog.Session(record.Session), "worker", record.ID)
}

// startingSpawn marks the start of peer's spawn key under way: the first
// caller gets a nil wait and must call done when its start has ended; a later
// one gets a wait that closes then.
func (m *Manager) startingSpawn(peer Peer, key string) (<-chan struct{}, func()) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, func() {}
	}
	id := peer.Key + "\x00" + key
	m.mu.Lock()
	defer m.mu.Unlock()
	if wait, busy := m.starting[id]; busy {
		return wait, nil
	}
	if m.starting == nil {
		m.starting = map[string]chan struct{}{}
	}
	ch := make(chan struct{})
	m.starting[id] = ch
	return nil, func() {
		m.mu.Lock()
		delete(m.starting, id)
		m.mu.Unlock()
		close(ch)
	}
}

// closeDisowned closes the Sessions whose owner said, longer than
// disownGrace ago, that it has no such Worker.
func (m *Manager) closeDisowned(now time.Time) {
	m.mu.Lock()
	if m.sess == nil {
		m.mu.Unlock()
		return
	}
	var due []lentSession
	for id, record := range m.state.Lent {
		if record.DisownedAt != nil && now.Sub(*record.DisownedAt) >= disownGrace {
			due = append(due, record)
			delete(m.state.Lent, id)
		}
	}
	if len(due) > 0 {
		m.saveLocked()
	}
	m.mu.Unlock()
	for _, record := range due {
		err := m.sess.watcher.KillSession(record.Session)
		logger.Info("closed a Session its computer said it never had", applog.Computer(m.PeerName(record.PeerKey)), applog.Session(record.Session), "worker", record.ID, "disowned_for", now.Sub(*record.DisownedAt).Round(time.Second), applog.Err(err))
	}
}

// lentBySession finds the lent record of a local Session.
func (m *Manager) lentBySession(session string) (lentSession, bool) {
	session = strings.TrimSpace(session)
	if session == "" {
		return lentSession{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, record := range m.state.Lent {
		if record.Session == session {
			if !m.knownKeyLocked(record.PeerKey) {
				// Its computer is gone: the Session is this computer's own.
				key := record.PeerKey
				m.releaseLentLocked(func(of string) bool { return of == key })
				m.saveLocked()
				return lentSession{}, false
			}
			return record, true
		}
	}
	return lentSession{}, false
}

// replaced reports whether the pane behind a lent Session is no longer the
// one started for it (a recycled id after the session host restarted).
func (m *Manager) replaced(record lentSession) bool {
	if record.PaneGeneration == "" {
		return false
	}
	// Read only: every call of the owner asks this, also while an ended agent
	// is being started again, and proving ownership then would report its turn
	// as lost.
	owned, err := m.sess.watcher.ResolveDelegatedControl(record.Session)
	return err == nil && owned.PaneGeneration != "" && owned.PaneGeneration != record.PaneGeneration
}

func (m *Manager) serveSession(_ context.Context, peer Peer, raw json.RawMessage) (any, error) {
	var in sessionCall
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	record, err := m.lentFor(peer, in.ID)
	if err != nil {
		// No Session here for this caller: for its owner that is a Session
		// that ended (this computer said so, or forgot it), never "unknown".
		// One it has here still, for which the yes has lapsed, is neither.
		if ErrorCode(err) == CodeNotAllowed && m.lentTo(peer, in.ID) {
			return nil, err
		}
		switch in.Method {
		case watcher.RemoteProbe:
			return watcher.RemoteReply{Presence: watcher.SessionPresenceAbsent}, nil
		case watcher.RemoteAbsence:
			return watcher.RemoteReply{OK: true}, nil
		case watcher.RemoteWorker:
			return watcher.RemoteReply{}, nil
		}
		return watcher.RemoteReply{Fault: watcher.EncodeRemoteFault(fmt.Errorf("%w: %s", watcher.ErrSessionEnded, in.ID))}, nil
	}
	if m.replaced(record) {
		switch in.Method {
		case watcher.RemoteProbe:
			return watcher.RemoteReply{Presence: watcher.SessionPresenceAbsent}, nil
		case watcher.RemoteAbsence:
			return watcher.RemoteReply{OK: true}, nil
		}
		return watcher.RemoteReply{Fault: watcher.EncodeRemoteFault(watcher.ErrSessionEnded)}, nil
	}
	args := in.Args
	if in.Method == watcher.RemoteSendInputReady || in.Method == watcher.RemoteSendInputReceiptReady || in.Method == watcher.RemoteSubmitDelegatedReady {
		// The agent here is what this computer started, whatever the owner
		// thinks its command is.
		args.Command = record.Command
	}
	rawArgs, err := json.Marshal(swapIDs(args, record.ID, record.Session))
	if err != nil {
		return nil, err
	}
	m.beforeInput(record.Session, in.Method)
	reply := m.sess.watcher.ServeRemote(record.Session, in.Method, rawArgs)
	return swapIDs(reply, record.Session, record.ID), nil
}

// forwardLentEvent sends an event of a lent Session to its owner.
func (m *Manager) forwardLentEvent(event watcher.SessionEvent) {
	if m.sess == nil {
		return
	}
	record, ok := m.lentBySession(event.WorkerID)
	if !ok {
		return
	}
	event = swapIDs(event, record.Session, record.ID)
	if event.Type == "worker_removed" {
		m.dropLent(record.ID)
	} else if !m.lends(record.ID) {
		return // told how it is once the yes stands again (resumeLentLocked)
	}
	m.sendLentEvent(record, sessionEvent{Event: event})
}

// sendLentEvent queues an event, in the owner's ids, for the owner.
func (m *Manager) sendLentEvent(record lentSession, event sessionEvent) {
	m.sess.eventMu.Lock()
	m.sess.seq[record.PeerKey]++
	event.Epoch, event.Seq = m.sess.epoch, m.sess.seq[record.PeerKey]
	m.sess.eventMu.Unlock()
	m.sess.enqueue(m, record.PeerKey, withHidden(event))
}

// resyncLent tells an owner whose channel just opened what its Workers here
// look like now, and that the ones it does not hear of are gone.
func (m *Manager) resyncLent(key string) {
	if m.sess == nil {
		return
	}
	// What the owner hears is the projection after this computer's first
	// full look at its Sessions, never the blank one of a fresh start.
	ready, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	_ = m.sess.watcher.WaitForLentSnapshot(ready, m.PeerName(key))
	cancel()
	m.mu.Lock()
	var records []lentSession
	for _, record := range m.state.Lent {
		if record.PeerKey == key && m.holdsLocked(key) {
			records = append(records, record)
		}
	}
	m.mu.Unlock()
	for _, record := range records {
		worker := m.sess.watcher.GetWorker(record.Session)
		event := watcher.SessionEvent{Type: "worker_resync", WorkerID: record.ID}
		if worker == nil || m.replaced(record) {
			if presence, err := m.sess.watcher.ProbeSession(record.Session); err == nil && presence == watcher.SessionPresenceAbsent {
				event.Type = "worker_removed"
			} else {
				continue
			}
		} else {
			event.Worker = swapIDs(worker, record.Session, record.ID)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		told := withHidden(sessionEvent{Event: event})
		if event.Worker != nil {
			told.View = m.lentView(record.ID)
		}
		err := m.Call(ctx, key, methodEvent, told, nil)
		cancel()
		if event.Type == "worker_removed" {
			m.dropLent(record.ID)
		} else if ErrorCode(err) == "not_found" {
			m.disowned(record.ID)
		}
	}
}

// disowned marks a Worker whose owner answers that it has no such Worker: a
// start it gave up on before the answer came (its Work says the start
// failed), one whose answer it has not taken in yet, or its state was reset.
// The owner may still ask for it (a repeat of the start, or once the answer
// is in); otherwise it is closed disownGrace later, since nobody can reach it.
func (m *Manager) disowned(id string) {
	m.mu.Lock()
	record, ok := m.state.Lent[id]
	if !ok || record.DisownedAt != nil {
		m.mu.Unlock()
		return
	}
	now := time.Now().UTC()
	record.DisownedAt = &now
	m.state.Lent[id] = record
	m.saveLocked()
	m.mu.Unlock()
	logger.Info("computer has no such Worker; its Session is closed unless that computer asks for it", applog.Computer(m.PeerName(record.PeerKey)), applog.Session(record.Session), "worker", id, "within", disownGrace)
}

// lentTo reports whether peer started a Worker that is here under id, whether
// or not it may still act on it.
func (m *Manager) lentTo(peer Peer, id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, ok := m.state.Lent[strings.TrimSpace(id)]
	return ok && record.PeerKey == peer.Key
}

// lends reports whether the computer that started a Worker here may hear of
// it and act on it now.
func (m *Manager) lends(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, ok := m.state.Lent[id]
	return ok && m.holdsLocked(record.PeerKey)
}

func (m *Manager) dropLent(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.state.Lent[id]; ok {
		delete(m.state.Lent, id)
		m.saveLocked()
	}
}

// lentLabel names the owner of a lent Session and the id it knows it by.
func (m *Manager) lentLabel(session string) (string, string) {
	record, ok := m.lentBySession(session)
	if !ok {
		return "", ""
	}
	return m.PeerName(record.PeerKey), record.ID
}

// LentOwner names the computer a local Session runs for, or "" when it is
// this computer's own.
func (m *Manager) LentOwner(session string) string {
	record, ok := m.lentBySession(session)
	if !ok {
		return ""
	}
	return m.PeerName(record.PeerKey)
}

// minSwapInText is the shortest id swapped inside text.
const minSwapInText = 12

// swapIDs returns a copy of v with every string equal to from replaced by to:
// a Session's id on one computer becomes its id on the other. Ids are opaque
// tokens ("%12", "rw-…"), so an exact match is the Session and nothing else.
func swapIDs[T any](v T, from, to string) T {
	if from == "" || from == to {
		return v
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	// Numbers stay as written: a cursor or a nanosecond time above 2^53
	// would not survive a float.
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var tree any
	if err := decoder.Decode(&tree); err != nil {
		return v
	}
	tree = swapTree(tree, from, to)
	raw, err = json.Marshal(tree)
	if err != nil {
		return v
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return v
	}
	return out
}

func swapTree(node any, from, to string) any {
	switch value := node.(type) {
	case string:
		if value == from {
			return to
		}
		// A long random id ("mh-…", "rw-…") is also replaced inside text: a
		// hint like "mewla worker answer -id <id>" must name the id the reader
		// can use. A short one ("%12") could be part of anything else.
		if len(from) >= minSwapInText && strings.Contains(value, from) {
			return strings.ReplaceAll(value, from, to)
		}
	case []any:
		for i := range value {
			value[i] = swapTree(value[i], from, to)
		}
	case map[string]any:
		for key, child := range value {
			value[key] = swapTree(child, from, to)
		}
	}
	return node
}

// sessionIDs lists every Session id field in v, for the owner's check that a
// ledger call names only its own Workers.
func sessionIDs(v any) []string { return fieldValues(v, "SessionID") }

// fieldValues lists every string field called name anywhere in v.
func fieldValues(v any, name string) []string {
	var out []string
	var walk func(reflect.Value)
	walk = func(value reflect.Value) {
		switch value.Kind() {
		case reflect.Pointer, reflect.Interface:
			if !value.IsNil() {
				walk(value.Elem())
			}
		case reflect.Struct:
			for i := 0; i < value.NumField(); i++ {
				field := value.Type().Field(i)
				if !field.IsExported() {
					continue
				}
				if field.Name == name && value.Field(i).Kind() == reflect.String {
					out = append(out, value.Field(i).String())
					continue
				}
				walk(value.Field(i))
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < value.Len(); i++ {
				walk(value.Index(i))
			}
		}
	}
	walk(reflect.ValueOf(v))
	return out
}

// markRemoteQuiet says on every Worker of this computer that runs on key's
// computer since when that computer has not been heard from. They keep
// running there; their next event clears it.
func (m *Manager) markRemoteQuiet(key string, since time.Time) {
	if m.sess == nil {
		return
	}
	m.mu.Lock()
	var ids []string
	for id, worker := range m.state.Remote {
		if worker.PeerKey == key {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		worker := m.sess.watcher.GetWorker(id)
		if worker == nil {
			continue
		}
		worker.ComputerQuietSince = nil
		if !since.IsZero() {
			at := since
			worker.ComputerQuietSince = &at
		}
		m.sess.watcher.ApplyRemoteEvent(watcher.SessionEvent{Type: "worker_metadata_change", WorkerID: id, Worker: worker})
	}
	m.mu.Lock()
	m.saveLocked()
	m.mu.Unlock()
}

// spawnRetryWait is the pause before a spawn lost in a link drop is asked
// again (the call itself then waits for the redial).
var spawnRetryWait = 2 * time.Second

// spawnKeys reports whether the computer behind key answers a repeated spawn
// with the Worker it already started.
func (m *Manager) spawnKeys(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hellos[key].SpawnKeys
}

// spawnedBefore is the Worker this computer already started for peer's
// spawn key: the answer to that spawn was lost, and it is asked again.
func (m *Manager) spawnedBefore(peer Peer, spawnKey string) (Spawned, bool) {
	spawnKey = strings.TrimSpace(spawnKey)
	if spawnKey == "" {
		return Spawned{}, false
	}
	m.mu.Lock()
	var record lentSession
	found := false
	for _, lent := range m.state.Lent {
		if lent.PeerKey == peer.Key && lent.SpawnKey == spawnKey {
			record, found = lent, true
			m.reclaimedLocked(&record, peer.Name)
			break
		}
	}
	m.mu.Unlock()
	if !found {
		return Spawned{}, false
	}
	logger.Info("a computer asked again for a Worker started here; answering with it", applog.Computer(peer.Name), "worker", record.ID)
	return Spawned{
		ID: record.ID, Session: record.Session, Name: record.Name, Command: record.Command, Cwd: record.Cwd,
		Executor: record.Executor, ContextDir: record.ContextDir, Rules: m.Rules(), RulesBy: m.RulesBy(),
	}, true
}
