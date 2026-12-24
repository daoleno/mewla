package computers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
)

// What a Session's own computer shows an app of it (its thread, its terminal,
// what its agent offers) it also gives the computer whose Brain started it,
// and nobody else: each of these methods names a Worker by the id its owner
// knows and is served through lentFor, as worker.session is. The server
// package says what each one does (server/lent_sessions.go); the channel
// carries it.

// Methods about a lent Session an app at its owner looks at.
const (
	MethodThread       = "worker.thread"
	MethodTerminal     = "worker.terminal"
	MethodTerminalRead = "worker.terminal_read"
	MethodModels       = "worker.models"
	MethodAttach       = "worker.attach"
)

// waitsForNews are the calls that wait at the other computer until there is
// something to say. One is nearly always under way while a Session is looked
// at, and is asked again as it is when its channel ends, so a channel about
// to move does not wait for it.
var waitsForNews = map[string]bool{MethodThread: true, MethodTerminalRead: true}

func init() {
	for method := range waitsForNews {
		stopsWithCaller[method] = true
	}
}

// LentCall is a call about a Session this computer runs for the caller.
type LentCall struct {
	Peer Peer
	// Session is this computer's id of it, ID the one its owner knows.
	Session string
	ID      string
	Args    json.RawMessage
}

type lentArgs struct {
	ID   string          `json:"id"`
	Args json.RawMessage `json:"args,omitempty"`
}

// lentCall is one call of HandleLent under way.
type lentCall struct{ end context.CancelFunc }

// HandleLent serves method for the owner of a lent Session. Anyone else is
// answered as if the Session did not exist, and so is an owner whose Session
// ended (its pane may be another one's now) or whose yes was taken back: a
// call that waits then ends at once.
func (m *Manager) HandleLent(method string, serve func(context.Context, LentCall) (any, error)) {
	m.SetHandler(method, func(ctx context.Context, peer Peer, raw json.RawMessage) (any, error) {
		var in lentArgs
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		held, end := context.WithCancel(ctx)
		defer end()
		// Counted before the hold is looked at, so none slips past its end.
		defer m.lentCallUnderWay(in.ID, &lentCall{end: end})()
		record, err := m.lentFor(peer, in.ID)
		if err != nil {
			return nil, err
		}
		if m.replaced(record) {
			return nil, errNoLent()
		}
		result, err := serve(held, LentCall{Peer: peer, Session: record.Session, ID: record.ID, Args: in.Args})
		if held.Err() != nil && ctx.Err() == nil {
			return nil, errNoLent()
		}
		return result, err
	})
}

func errNoLent() error { return CodedError("not_found", "no such Worker on this computer") }

func (m *Manager) lentCallUnderWay(id string, call *lentCall) (done func()) {
	id = strings.TrimSpace(id)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lentCalls == nil {
		m.lentCalls = map[string]map[*lentCall]bool{}
	}
	if m.lentCalls[id] == nil {
		m.lentCalls[id] = map[*lentCall]bool{}
	}
	m.lentCalls[id][call] = true
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if delete(m.lentCalls[id], call); len(m.lentCalls[id]) == 0 {
			delete(m.lentCalls, id)
		}
	}
}

// afterRelease closes what this computer's server held of a Session for the
// computer that lost it, and tells that computer its Worker is gone.
func (m *Manager) afterRelease(record lentSession) {
	m.mu.Lock()
	hooks, known := m.sessionHooks, m.knownKeyLocked(record.PeerKey)
	m.mu.Unlock()
	if hooks != nil && hooks.Released != nil {
		hooks.Released(record.Session)
	}
	if known && m.sess != nil {
		m.sendLentEvent(record, sessionEvent{Event: watcher.SessionEvent{Type: "worker_removed", WorkerID: record.ID}, TakenBack: true})
	}
}

// CallLent asks the computer that runs this computer's Worker id.
func (m *Manager) CallLent(ctx context.Context, id, method string, args, reply any) error {
	m.mu.Lock()
	worker, ok := m.state.Remote[strings.TrimSpace(id)]
	m.mu.Unlock()
	if worker.Refused {
		return refusedBy(worker.Computer)
	}
	if !ok || worker.Gone {
		return CodedError("not_found", "Worker %s is not this computer's", id)
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	asked := time.Now()
	err = m.Call(ctx, worker.PeerKey, method, lentArgs{ID: worker.ID, Args: raw}, reply)
	if err != nil && errors.Is(err, context.DeadlineExceeded) {
		return &OfflineError{Name: worker.Computer, Since: time.Now().UTC(), Sent: true, Slow: max(time.Since(asked).Round(time.Second), time.Second)}
	}
	return err
}

// SwapIDs returns v with a Session's id on one computer replaced by its id on
// the other.
func SwapIDs[T any](v T, from, to string) T { return swapIDs(v, from, to) }

// SessionHooks connect lent Sessions to what this computer's server knows of
// a Session beyond the watcher's projection. View is what it tells apps of it
// (which agent, what it can do, what it waits on); BeforeInput runs before a
// message of its owner reaches it. Neither may be nil. Released runs when
// the Session stops being its owner's and runs on as this computer's own.
type SessionHooks struct {
	View        func(session string) json.RawMessage
	BeforeInput func(session string)
	Released    func(session string)
}

func (m *Manager) SetSessionHooks(hooks SessionHooks) {
	m.mu.Lock()
	m.sessionHooks = &hooks
	m.mu.Unlock()
}

// lentView is what the running computer's server says of a lent Session, in
// its owner's ids.
func (m *Manager) lentView(id string) json.RawMessage {
	m.mu.Lock()
	hooks := m.sessionHooks
	record, ok := m.state.Lent[id]
	m.mu.Unlock()
	if hooks == nil || !ok {
		return nil
	}
	return swapIDs(hooks.View(record.Session), record.Session, record.ID)
}

// LentChanged tells a lent Session's owner how it is now, after something
// the watcher does not see changed (its agent's menu, a decision it waits on).
func (m *Manager) LentChanged(worker *classifier.Worker) {
	if m == nil || worker == nil {
		return
	}
	m.forwardLentEvent(watcher.SessionEvent{Type: "worker_metadata_change", WorkerID: worker.ID, Worker: worker})
}

// takeView keeps what the running computer's server says of a Worker.
func (m *Manager) takeView(id string, view json.RawMessage) {
	if len(view) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if record, ok := m.state.Remote[id]; ok {
		record.View = view
		m.state.Remote[id] = record
	}
}

// RemoteView is what is known here of a Worker on another computer.
type RemoteView struct {
	// View is what that computer's server last said of it (SessionHooks).
	View json.RawMessage
	// Shares: that computer gives its owner the thread and the terminal.
	Shares bool
	// Outdated: it is connected and does not, so updating Mewla there helps.
	Outdated bool
	Online   bool
	// QuietSince is when it was last heard from, while it is not connected.
	QuietSince time.Time
}

// RefusedBy names the computer a Worker of this one runs, or ran, on when its
// person took back the yes; "" for any other Session.
func (m *Manager) RefusedBy(id string) string {
	if m == nil || !IsRemoteWorkerID(id) {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if record := m.state.Remote[strings.TrimSpace(id)]; record.Refused {
		return record.Computer
	}
	return ""
}

// RemoteView answers false for a Session that is not a Worker elsewhere.
func (m *Manager) RemoteView(id string) (RemoteView, bool) {
	if m == nil || !IsRemoteWorkerID(id) {
		return RemoteView{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	record, ok := m.state.Remote[strings.TrimSpace(id)]
	if !ok {
		return RemoteView{}, false
	}
	out := RemoteView{View: record.View, Shares: len(record.View) > 0, QuietSince: m.lastSeen[record.PeerKey]}
	if conn := m.conns[record.PeerKey]; conn != nil && !conn.quiet(time.Now()) {
		out.Online = true
	}
	if hello, said := m.hellos[record.PeerKey]; said {
		// Its last hello outranks what an earlier version of it sent.
		out.Shares, out.Outdated = hello.Shares, !hello.Shares && out.Online
	}
	return out, true
}

// beforeInput runs the server's hook before an owner's message.
func (m *Manager) beforeInput(session, method string) {
	switch method {
	case watcher.RemoteSendInput, watcher.RemoteSendInputReceipt, watcher.RemoteSendInputReceiptReady, watcher.RemoteSendInputReady:
	default:
		return
	}
	m.mu.Lock()
	hooks := m.sessionHooks
	m.mu.Unlock()
	if hooks != nil {
		hooks.BeforeInput(session)
	}
}

// OfflineReason is err in a person's words, for something they asked of a
// Worker on another computer.
func OfflineReason(err error) string {
	var offline *OfflineError
	if errors.As(err, &offline) {
		if offline.Slow > 0 {
			return offline.Name + " did not answer in time."
		}
		return fmt.Sprintf("%s is not connected now.", offline.Name)
	}
	logger.Debug("a call about a Worker elsewhere was refused", applog.Err(err))
	return err.Error()
}
