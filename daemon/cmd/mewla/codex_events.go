package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/agentevents/codex"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/codexctl"
	"github.com/daoleno/mewla/daemon/livetext"
	"github.com/daoleno/mewla/daemon/modelprofiles"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/google/uuid"
)

const (
	// codexConnectWindow bounds how long a new Worker's app-server is waited
	// for: the TUI starts it a moment before the first connection can land.
	codexConnectWindow = 90 * time.Second
	// codexAttachTries and codexAttachGap bound the attach that follows the
	// thread going active: thread/resume fails until the first turn's rollout
	// exists, which the spike measured at about half a second.
	codexAttachTries = 20
	codexAttachGap   = 250 * time.Millisecond
)

// codexEvents watches the app-server of every Codex Worker launched with one
// and feeds what it says into the Hub.
type codexEvents struct {
	ctx      context.Context
	hub      *agentevents.Hub
	now      func() time.Time
	mu       sync.Mutex
	sessions map[string]*codexSession
	// socketSource names the app-server socket of a Worker whose launch did
	// not come from the adapter.
	socketSource func(workerID string) string
	// notes are what the agent is told beside a message to it (StartTurn), nil
	// for a Session that is told nothing. Set before the first Session.
	notes func(sessionID, message string) map[string]string
	// stated says whether a Session's replies must say what they need from the
	// person (Brain's host; codexStatement). Set before the first Session.
	stated func(sessionID string) bool
	// answered hears that a turn of such a Session ended with its answer. Set
	// before the first Session.
	answered func()
	// doneAt says when a delegated Worker reported its work done, false while
	// it has not (delegatedDoneAt). Set before the first Session.
	doneAt func(sessionID string) (time.Time, bool)
	// gatewayServes says whether Mewla's machine gateway answers a model, for
	// a Session whose Codex sends its turns there.
	gatewayServes func(model string) bool
	// later holds a model choice made while a turn runs: Codex takes a
	// thread's settings at the start of a turn, so one changed mid-turn
	// leaves the running turn on the old model.
	later *turnPending
	// onAvailabilityChanged is called whenever a Session's ModelsAvailable
	// transitions between false and true (e.g. app-server connects and
	// announces its thread, or disconnects), so clients receive fresh
	// capabilities without polling.
	onAvailabilityChanged func(workerID string)
	// live takes the text of Codex's replies as its app-server streams them;
	// unset, or off by the flag, nothing is read.
	live atomic.Pointer[livetext.Hub]
}

// SetLiveText gives the replies Codex streams to the live text hub.
func (c *codexEvents) SetLiveText(hub *livetext.Hub) { c.live.Store(hub) }

func newCodexEvents(ctx context.Context, hub *agentevents.Hub) *codexEvents {
	return &codexEvents{ctx: ctx, hub: hub, now: time.Now, sessions: map[string]*codexSession{}, later: newTurnPending(hub)}
}

// SetSocketSource installs where a Worker's app-server socket is looked up
// when its pane does not name one.
func (c *codexEvents) SetSocketSource(source func(workerID string) string) {
	c.mu.Lock()
	c.socketSource = source
	c.mu.Unlock()
}

// SetGatewayModels installs which models the machine gateway answers.
func (c *codexEvents) SetGatewayModels(serves func(model string) bool) {
	c.mu.Lock()
	c.gatewayServes = serves
	c.mu.Unlock()
}

// SetAvailabilityListener installs the callback invoked whenever a Session's
// ModelsAvailable transitions between false and true.
func (c *codexEvents) SetAvailabilityListener(fn func(workerID string)) {
	c.mu.Lock()
	c.onAvailabilityChanged = fn
	c.mu.Unlock()
}

func (c *codexEvents) notifyAvailability(workerID string) {
	c.mu.Lock()
	fn := c.onAvailabilityChanged
	c.mu.Unlock()
	if fn != nil {
		fn(workerID)
	}
}

func (c *codexEvents) socketOf(worker *classifier.Worker) string {
	if worker.AgentControl != "" {
		return worker.AgentControl
	}
	c.mu.Lock()
	source := c.socketSource
	c.mu.Unlock()
	if source == nil {
		return ""
	}
	return source(worker.ID)
}

// Observe follows the Watcher: a Worker with a control socket gets a session,
// and a Worker that is gone takes its app-server with it. The route table
// records a profile-routed Worker's socket a moment after the Worker appears,
// so every event of a Worker without a session looks again.
func (c *codexEvents) Observe(event watcher.SessionEvent) {
	switch event.Type {
	case "worker_discovered", "worker_state_change", "worker_metadata_change":
		if event.Worker != nil {
			if socket := c.socketOf(event.Worker); socket != "" {
				c.start(event.Worker.ID, socket, event.Worker.Cwd)
			}
		}
	case "worker_removed":
		c.stop(event.WorkerID)
		if event.Worker != nil && event.Worker.AgentControl != "" {
			_ = modelprofiles.CleanupCodexControlArtifacts(event.Worker.AgentControl)
		}
	}
}

func (c *codexEvents) start(workerID, socket, cwd string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	existing := c.sessions[workerID]
	if existing != nil && existing.socket == socket {
		return
	}
	if existing != nil {
		// A relaunched Worker's new app-server: the old one's session ends.
		existing.cancel()
	}
	ctx, cancel := context.WithCancel(c.ctx)
	s := &codexSession{owner: c, workerID: workerID, socket: socket, cwd: cwd, cancel: cancel, mapper: codex.NewMapper(workerID)}
	c.sessions[workerID] = s
	go s.run(ctx)
}

func (c *codexEvents) stop(workerID string) {
	c.mu.Lock()
	s := c.sessions[workerID]
	delete(c.sessions, workerID)
	c.mu.Unlock()
	if s != nil {
		client, thread := s.connection()
		s.cancel()
		if client != nil && thread != "" {
			c.notifyAvailability(workerID)
		}
	}
}

// client returns the live connection of a Worker's session, if it has one.
func (c *codexEvents) client(workerID string) (*codexctl.Client, string) {
	s := c.session(workerID)
	if s == nil {
		return nil, ""
	}
	return s.connection()
}

func (c *codexEvents) session(workerID string) *codexSession {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessions[workerID]
}

type codexSession struct {
	owner    *codexEvents
	workerID string
	socket   string
	cwd      string
	cancel   context.CancelFunc
	mapper   *codex.Mapper

	mu     sync.Mutex
	client *codexctl.Client
	thread string
	// commands holds, per turn, the commandExecution items that started and
	// have not completed: a Stop ends the ones of its own turn that still run
	// as background terminals. turns orders the turns, oldest first.
	commands map[string][]codexCommand
	turns    []string
	// firstTurn is the model and effort set on the thread before its first
	// turn (Codex's status has no thread to report them from until then).
	firstTurn *codexFirstTurn
	statement codexStatement
}

type codexFirstTurn struct{ thread, model, effort string }

func (s *codexSession) setFirstTurnSettings(thread, model, effort string) {
	s.mu.Lock()
	s.firstTurn = &codexFirstTurn{thread: thread, model: model, effort: effort}
	s.mu.Unlock()
}

func (s *codexSession) firstTurnSettings(thread string) (codexFirstTurn, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.firstTurn == nil || s.firstTurn.thread != thread {
		return codexFirstTurn{}, false
	}
	return *s.firstTurn, true
}

// codexCommand is one commandExecution item a turn started.
type codexCommand struct {
	itemID  string
	command string
}

// codexCommandTurns bounds the turns whose commands a session remembers: only
// the running turn's are ever stopped.
const codexCommandTurns = 8

func (s *codexSession) connection() (*codexctl.Client, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client, s.thread
}

func (s *codexSession) publish(events ...agentevents.Event) {
	for _, e := range events {
		s.owner.hub.Publish(e)
	}
}

func (s *codexSession) run(ctx context.Context) {
	client := s.dial(ctx)
	if client == nil {
		return
	}
	s.setClient(client)
	s.owner.hub.SetConnected(s.workerID, true)
	defer func() {
		s.setClient(nil)
		s.owner.hub.SetConnected(s.workerID, false)
		_ = client.Close()
	}()
	decided, cancelSub := s.owner.hub.Subscribe(s.workerID)
	defer cancelSub()
	replies := codex.NewReplies(s.owner.live.Load, s.workerID, work.IsPrivateHostPrompt)
	defer replies.Close()

	pending := map[string]json.RawMessage{}
	attached := map[string]bool{}
	attachResult := make(chan attachOutcome, 1)
	attaching := false
	// deferred is a thread whose attach was asked while another's was out: its
	// chance to attach (going active before its turn was seen) must not be
	// lost to the attach it waited behind.
	deferred := ""
	attach := func(thread string, tries int) {
		if attached[thread] {
			return
		}
		if attaching {
			deferred = thread
			return
		}
		attaching = true
		go func() { attachResult <- s.attach(ctx, client, thread, tries) }()
	}

	// A daemon that restarted, or a Worker found after its TUI started, meets
	// a thread that already exists: the server announced it before this
	// connection. Name it, and attach once if it has run a turn already; a
	// thread that has not has no rollout to attach to, and is attached when
	// it first goes active.
	ids, err := client.LoadedThreadIDs(ctx)
	if err == nil && len(ids) > 0 {
		id, err := client.ResolveThread(ctx, s.cwd)
		if err != nil {
			eventsLogger.Warn("Codex Session could not name its thread", applog.Err(err), applog.Session(s.workerID), slog.String("path", s.cwd))
		} else {
			path, _ := client.ThreadPath(ctx, id)
			known, _ := json.Marshal(map[string]any{"thread": map[string]any{"id": id, "ephemeral": false, "path": path}})
			s.publish(s.mapper.Notification("thread/started", known, s.owner.now().UTC())...)
			s.setThread(s.mapper.Thread())
			attach(id, 1)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case notification, ok := <-client.Notifications():
			if !ok {
				s.publish(agentevents.Event{WorkerID: s.workerID, Kind: agentevents.KindExit, At: s.owner.now().UTC()})
				return
			}
			if notification.Method == "item/started" || notification.Method == "item/completed" {
				s.noteCommand(notification.Method, notification.Params)
			}
			s.publish(s.mapper.Notification(notification.Method, notification.Params, s.owner.now().UTC())...)
			s.persistentStep(ctx, notification.Method, notification.Params)
			replies.Notification(notification.Method, notification.Params, s.mapper.Thread())
			s.checkStatement(ctx, client, notification.Method, notification.Params, s.mapper.Thread())
			if thread := s.mapper.Thread(); thread != "" {
				s.setThread(thread)
				if s.mapper.Active() {
					attach(thread, codexAttachTries)
				}
			}
		case request, ok := <-client.ServerRequests():
			if !ok {
				return
			}
			if approval, carried := s.mapper.Approval(request.ID, request.Method, request.Params); carried {
				pending[approval.ID] = request.ID
				s.publish(agentevents.Event{WorkerID: s.workerID, Kind: agentevents.KindApprovalRequest, At: s.owner.now().UTC(), Approval: &approval})
			}
		case outcome := <-attachResult:
			attaching = false
			waited := deferred
			deferred = ""
			if current := s.mapper.Thread(); outcome.thread != current {
				// The Worker moved to another thread while this attach was
				// out: its answer is of a thread the Worker left. It binds
				// nothing again, names no turn and sets no status (the new
				// thread's own events and attach do), and that thread is not
				// counted attached, so going back to it attaches it afresh.
				// The current thread's attach, held behind this one, goes now
				// (also when its turn was seen meanwhile: it went active while
				// this attach was out, so it may have started unseen).
				if current != "" && (s.mapper.Active() || waited == current) {
					attach(current, codexAttachTries)
				}
				continue
			}
			if outcome.err != nil {
				if outcome.tries > 1 {
					eventsLogger.Warn("Codex Session could not attach to its thread", applog.Err(outcome.err), applog.Session(s.workerID))
				}
				// Try again when the thread next goes active.
				if s.mapper.Active() && outcome.tries == 1 {
					attach(outcome.thread, codexAttachTries)
				}
				continue
			}
			attached[outcome.thread] = true
			s.publish(s.mapper.Notification("thread/started", outcome.threadJSON, s.owner.now().UTC())...)
			s.mapper.SetEffort(outcome.effort)
			s.publish(s.mapper.Resumed(outcome.threadJSON, s.owner.now().UTC())...)
			s.noteResumedCommands(outcome.threadJSON, s.mapper.Turn())
			if outcome.effort == codexPersistentEffort && !outcome.active {
				// Its last turn may have ended while no daemon ran.
				s.endPersistentIfDone(ctx)
			}
			replies.Resumed(outcome.threadJSON, s.mapper.Thread())
			if outcome.active {
				s.publish(s.mapper.Notification("thread/status/changed", outcome.statusJSON, s.owner.now().UTC())...)
			}
			s.setThread(s.mapper.Thread())
		case e := <-decided:
			if e.Kind != agentevents.KindApprovalResolved || e.By != "mewla" {
				continue
			}
			id, ok := pending[e.ApprovalID]
			if !ok {
				continue
			}
			delete(pending, e.ApprovalID)
			if response, ok := s.mapper.Decision(e.ApprovalID, e.OptionID); ok {
				if err := client.Respond(id, response); err != nil {
					eventsLogger.Warn("Codex approval could not be answered", applog.Err(err), applog.Session(s.workerID), slog.String("approval", e.ApprovalID))
				}
			}
		}
	}
}

// noteCommand keeps the commandExecution items each turn has open. An
// interaction (write_stdin into a running terminal) is the earlier command's,
// not a new one, so it is never recorded as this turn's.
func (s *codexSession) noteCommand(method string, params json.RawMessage) {
	var p struct {
		TurnID string `json:"turnId"`
		Item   struct {
			Type    string `json:"type"`
			ID      string `json:"id"`
			Source  string `json:"source"`
			Command string `json:"command"`
		} `json:"item"`
	}
	if json.Unmarshal(params, &p) != nil || p.Item.Type != "commandExecution" || p.Item.ID == "" || p.TurnID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if method == "item/completed" {
		open := s.commands[p.TurnID]
		for i, command := range open {
			if command.itemID == p.Item.ID {
				s.commands[p.TurnID] = append(open[:i:i], open[i+1:]...)
				break
			}
		}
		return
	}
	if p.Item.Source == "unifiedExecInteraction" {
		return
	}
	if s.commands == nil {
		s.commands = map[string][]codexCommand{}
	}
	if _, known := s.commands[p.TurnID]; !known {
		s.turns = append(s.turns, p.TurnID)
		for len(s.turns) > codexCommandTurns {
			delete(s.commands, s.turns[0])
			s.turns = s.turns[1:]
		}
	}
	s.commands[p.TurnID] = append(s.commands[p.TurnID], codexCommand{itemID: p.Item.ID, command: p.Item.Command})
}

// noteResumedCommands keeps the commands turnID already had open when its
// thread was attached, so a Stop after a daemon restart ends them too.
func (s *codexSession) noteResumedCommands(threadJSON json.RawMessage, turnID string) {
	var p struct {
		Thread struct {
			Turns []struct {
				ID    string            `json:"id"`
				Items []json.RawMessage `json:"items"`
			} `json:"turns"`
		} `json:"thread"`
	}
	if turnID == "" || len(s.openCommands(turnID)) > 0 || json.Unmarshal(threadJSON, &p) != nil {
		return
	}
	for _, turn := range p.Thread.Turns {
		if turn.ID != turnID {
			continue
		}
		for _, item := range turn.Items {
			var state struct {
				Status string `json:"status"`
			}
			if json.Unmarshal(item, &state) != nil || state.Status != "inProgress" {
				continue
			}
			started, _ := json.Marshal(map[string]any{"turnId": turnID, "item": item})
			s.noteCommand("item/started", started)
		}
	}
}

// openCommands are the commandExecution items turnID started that have not
// completed.
func (s *codexSession) openCommands(turnID string) []codexCommand {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]codexCommand(nil), s.commands[turnID]...)
}

func (s *codexSession) setClient(client *codexctl.Client) {
	s.mu.Lock()
	before := s.client != nil && s.thread != ""
	s.client = client
	after := s.client != nil && s.thread != ""
	s.mu.Unlock()
	if before != after && s.owner.session(s.workerID) == s {
		s.owner.notifyAvailability(s.workerID)
	}
}

func (s *codexSession) setThread(thread string) {
	s.mu.Lock()
	before := s.client != nil && s.thread != ""
	s.thread = thread
	after := s.client != nil && s.thread != ""
	s.mu.Unlock()
	if before != after && s.owner.session(s.workerID) == s {
		s.owner.notifyAvailability(s.workerID)
	}
}

// dial connects to the Worker's app-server, which the TUI's launch starts
// moments before the Worker is discovered.
func (s *codexSession) dial(ctx context.Context) *codexctl.Client {
	deadline := time.Now().Add(codexConnectWindow)
	for {
		client, err := codexctl.Open(ctx, s.socket, codexctl.DialOptions{ClientName: "mewla-events", DialTimeout: 3 * time.Second})
		if err == nil {
			return client
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			eventsLogger.Warn("no Codex app-server to follow the Session", applog.Err(err), applog.Session(s.workerID), slog.String("socket", s.socket))
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(500 * time.Millisecond):
		}
	}
}

type attachOutcome struct {
	thread     string
	tries      int
	effort     string
	threadJSON json.RawMessage
	statusJSON json.RawMessage
	active     bool
	err        error
}

// errAttachThreadLeft ends the attach of a thread the Worker no longer runs.
var errAttachThreadLeft = errors.New("the Worker left this thread")

// attach subscribes to the thread once it can be: thread/resume is refused
// until the thread's first turn has written its rollout.
func (s *codexSession) attach(ctx context.Context, client *codexctl.Client, thread string, tries int) attachOutcome {
	var lastErr error
	for try := 0; try < tries; try++ {
		if _, current := s.connection(); try > 0 && current != "" && current != thread {
			// The Worker left this thread: trying again would only keep the
			// attach of its current thread waiting.
			return attachOutcome{thread: thread, tries: tries, err: errAttachThreadLeft}
		}
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		raw, effort, err := client.Attach(callCtx, thread)
		cancel()
		if err == nil {
			var described struct {
				ID     string `json:"id"`
				Status struct {
					Type string `json:"type"`
				} `json:"status"`
			}
			_ = json.Unmarshal(raw, &described)
			statusJSON, _ := json.Marshal(map[string]any{"threadId": thread, "status": map[string]any{"type": described.Status.Type}})
			threadJSON, _ := json.Marshal(map[string]any{"thread": json.RawMessage(raw)})
			return attachOutcome{thread: thread, tries: tries, effort: effort, threadJSON: threadJSON, statusJSON: statusJSON, active: described.Status.Type == "active"}
		}
		lastErr = err
		select {
		case <-ctx.Done():
			return attachOutcome{thread: thread, tries: tries, err: ctx.Err()}
		case <-time.After(codexAttachGap):
		}
	}
	return attachOutcome{thread: thread, tries: tries, err: lastErr}
}

// interrupt stops the Worker's running turn through the app-server, then ends
// the background terminals that turn started: turn/interrupt aborts the tool
// call but leaves its process running. A Worker with a connected thread and
// no running turn has nothing to stop, and gets no keystroke either: Ctrl-C at
// an idle Codex prompt starts its quit.
func (c *codexEvents) interrupt(sessionID string) (handled bool, err error) {
	client, thread := c.client(sessionID)
	if client == nil || thread == "" {
		return false, nil
	}
	state, ok := c.hub.State(sessionID)
	if !ok || state.Current == nil || state.Current.Status != agentevents.TurnRunning {
		return true, nil
	}
	turnID := state.Current.ID
	ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
	defer cancel()
	if err := client.InterruptTurn(ctx, thread, turnID); err != nil {
		return true, err
	}
	if s := c.session(sessionID); s != nil {
		if stopped := stopCodexTurnCommands(ctx, client, thread, s.openCommands(turnID)); len(stopped) > 0 {
			c.hub.Publish(agentevents.Event{WorkerID: sessionID, Kind: agentevents.KindCommandsStopped, At: c.now().UTC(), TurnID: turnID, Stopped: stopped})
		}
	}
	return true, nil
}

// stopCodexTurnCommands terminates the background terminals among a turn's
// open commands, by the item id that started each one; another turn's
// terminal is never touched. A command the server cannot list or end is
// reported as not ended.
func stopCodexTurnCommands(ctx context.Context, client *codexctl.Client, thread string, open []codexCommand) []agentevents.StoppedCommand {
	if len(open) == 0 {
		return nil
	}
	terminals, err := client.ListBackgroundTerminals(ctx, thread)
	if err != nil {
		eventsLogger.Warn("cannot list the background terminals of a Codex thread", applog.Err(err), slog.String("thread", thread))
		stopped := make([]agentevents.StoppedCommand, 0, len(open))
		for _, command := range open {
			stopped = append(stopped, agentevents.StoppedCommand{Command: command.command, Reason: "Codex could not list its background terminals"})
		}
		return stopped
	}
	mine := make(map[string]bool, len(open))
	for _, command := range open {
		mine[command.itemID] = true
	}
	var stopped []agentevents.StoppedCommand
	for _, terminal := range terminals {
		if !mine[terminal.ItemID] {
			continue
		}
		result := agentevents.StoppedCommand{Command: terminal.Command}
		terminated, err := client.TerminateBackgroundTerminal(ctx, thread, terminal.ProcessID)
		switch {
		case err != nil:
			eventsLogger.Warn("cannot terminate a background terminal of a Codex thread", applog.Err(err), slog.String("thread", thread), slog.String("terminal", fmt.Sprint(terminal.ProcessID)))
			result.Reason = "Codex refused to end it"
		case !terminated:
			result.Reason = "Codex no longer had it"
		default:
			result.Ended = true
		}
		stopped = append(stopped, result)
	}
	return stopped
}

// send submits a message to the Worker's thread through the app-server.
// handled is false for a Worker without a connected session, which is typed
// into its pane instead.
func (c *codexEvents) send(sessionID, payload, receipt string, begin func() error) (handled bool, err error) {
	client, thread := c.client(sessionID)
	if client == nil || thread == "" {
		return false, nil
	}
	if receipt == "" {
		receipt = "mewla-msg-" + uuid.NewString()
	}
	if err := begin(); err != nil {
		return true, err
	}
	ctx, cancel := context.WithTimeout(c.ctx, 15*time.Second)
	defer cancel()
	var notes map[string]string
	if c.notes != nil {
		notes = c.notes(sessionID, payload)
	}
	if _, err := client.StartTurn(ctx, thread, receipt, payload, notes); err != nil {
		// A refusal came back from the server: the message was not taken.
		return true, &watcher.StructuredInputError{Err: err, NotSent: codexctl.Rejected(err)}
	}
	return true, nil
}

// ErrNoCodexStatus says a Worker has no app-server connection to ask: a Codex
// opened by hand, or one whose thread has not been announced yet.
var ErrNoCodexStatus = errors.New("this Codex was not started by Mewla, so it has no app-server to ask")
