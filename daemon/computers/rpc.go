package computers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// A call asks the computer at the other end of a live channel to do one thing
// for this one: run a Worker, read a file, apply a fact to the Work ledger.
// Either end may call; the answer comes back on the same channel. Calls are
// typed (Method names a handler registered on the receiving side) and carry
// no free text that could steer anything: what a page, a file or a message
// says never becomes a call.
type call struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Args   json.RawMessage `json:"args,omitempty"`
	// Again: this id may have been asked before, on a lane that died; it is
	// done once (direct.go).
	Again bool `json:"again,omitempty"`
}

type answer struct {
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
	// Code is the remote error's kind ("executor_not_ready", "not_found"),
	// so a caller can act on it without reading text.
	Code string `json:"code,omitempty"`
}

// Peer is who made a call: the computer at the other end of the channel.
type Peer struct {
	// Key names the channel ("out:<daemon id>" or "in:<device id>"). It is
	// the identity authority checks use: it is settled by the pinned key or
	// the paired device, never by what the peer says about itself.
	Key      string
	DaemonID string
	Name     string
}

// CallHandler serves one method for a peer. A returned *RemoteError keeps its
// code across the channel.
type CallHandler func(ctx context.Context, peer Peer, args json.RawMessage) (any, error)

// RemoteError is an error the other computer answered with.
type RemoteError struct {
	Code    string
	Message string
}

func (e *RemoteError) Error() string { return e.Message }

// ErrorCode returns the code of a remote or local coded error, or "".
func ErrorCode(err error) string {
	var remote *RemoteError
	if errors.As(err, &remote) {
		return remote.Code
	}
	return ""
}

// CodedError builds an error whose code crosses the channel.
func CodedError(code, format string, args ...any) error {
	return &RemoteError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// OfflineError means the computer has no live channel now. It is an
// observation gap, never proof that anything there is gone.
type OfflineError struct {
	Name  string
	Since time.Time
	// Sent is set when the call left this computer before the channel
	// dropped: what it asked for may have happened there.
	Sent bool
	// Slow is set when the channel stayed up but no answer came within it:
	// the computer is connected and busy, or the link is slow.
	Slow time.Duration
	// Busy is set when it had too many requests under way to take this one.
	Busy bool
	// Drops is how often its channel ended in the last ten minutes: a link
	// that keeps dropping is reconnecting, not gone.
	Drops int
}

// RemoteCallSent says the call may have reached the other computer.
func (e *OfflineError) RemoteCallSent() bool { return e.Sent }

func (e *OfflineError) Error() string {
	if e.Sent {
		// 12-11: a command whose answer was lost read like one that never
		// ran; asking again started five sign-ins on one Mac.
		return e.offline() + "; what was asked had already left and may have happened there: check before asking again"
	}
	return e.offline()
}

func (e *OfflineError) offline() string {
	if e.Busy {
		return e.Name + " has too many requests under way; ask again later"
	}
	if e.Slow > 0 {
		return fmt.Sprintf("%s did not answer within %s", e.Name, e.Slow)
	}
	if e.Drops >= 2 {
		return fmt.Sprintf("%s is reconnecting: its link dropped %d times in the last 10 minutes (last heard from %s)", e.Name, e.Drops, e.Since.Local().Format("Jan 2 15:04:05"))
	}
	if e.Since.IsZero() {
		return fmt.Sprintf("%s is not connected", e.Name)
	}
	return fmt.Sprintf("%s is not connected (last heard from %s)", e.Name, e.Since.Local().Format("Jan 2 15:04"))
}

// OfflineComputer names the computer that could not be asked; callers that
// must not import this package find it through that method.
func (e *OfflineError) OfflineComputer() string { return e.Name }

// IsOffline reports whether err says the other computer could not be asked.
func IsOffline(err error) bool {
	var offline *OfflineError
	return errors.As(err, &offline)
}

// maxConcurrentCalls bounds the calls one channel serves at once; a slow
// handler (a Worker waiting to be ready) must not starve the ledger calls it
// itself depends on, so the bound is generous.
const maxConcurrentCalls = 64

// maxWaitingCalls is how many more may wait for their turn; past it a call is
// refused at once.
const maxWaitingCalls = 128

const codeBusy = "busy"

// stopsWithCaller are the calls that end when nobody waits for their answer
// any more: a command and a file read, as when an ssh client is killed. What
// changes something that outlives the call (a Worker's start, a fact for the
// ledger) runs to its end; only its answer is dropped.
var stopsWithCaller = map[string]bool{methodRun: true, methodRead: true, methodStat: true}

// SetHandler registers what this computer does for one method. Handlers are
// set before Run.
func (m *Manager) SetHandler(method string, handler CallHandler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handlers == nil {
		m.handlers = map[string]CallHandler{}
	}
	m.handlers[method] = handler
}

func newCallID() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return "c_" + hex.EncodeToString(raw)
}

// Call asks the computer behind key to run method and decodes its result into
// reply (nil skips it). It fails with *OfflineError when that computer has no
// live channel, and when the channel drops before the answer comes.
func (m *Manager) Call(ctx context.Context, key, method string, args, reply any) error {
	conn := m.connAfterRedial(ctx, key)
	m.mu.Lock()
	name := m.peerNameLocked(key)
	since := m.lastSeen[key]
	drops := m.dropsLocked(key, time.Now())
	m.mu.Unlock()
	if conn == nil {
		return &OfflineError{Name: name, Since: since, Drops: drops}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	id := newCallID()
	waiting := make(chan answer, 1)
	via := conn.path(ctx)
	pending := &pendingCall{ctx: ctx, call: &call{ID: id, Method: method, Args: raw}, via: via, waiting: waiting}
	conn.callMu.Lock()
	conn.calls[id] = pending
	conn.callMu.Unlock()
	defer func() {
		conn.callMu.Lock()
		delete(conn.calls, id)
		conn.callMu.Unlock()
	}()
	if len(raw)+len(method)+256 > maxFrameBytes {
		return fmt.Errorf("%s: request too large for the channel", method)
	}
	err = via.send(ctx, frame{Type: "call", Call: pending.call})
	if via != conn {
		if err != nil && ctx.Err() == nil {
			via.ws.Close()
		}
		select {
		case <-via.closed:
			// The lane died around this call. Whoever saw it first asks again,
			// over the channel.
			conn.leaveLane(via)
			err = nil
		default:
			if ctx.Err() == nil {
				err = nil // its end, now under way, asks again
			}
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		logger.Info("a call to a computer could not be written; the channel ends", applog.Computer(name), "method", method, applog.Err(err))
		conn.ws.Close()
		return &OfflineError{Name: name, Since: time.Now().UTC(), Sent: true, Drops: drops + 1}
	}
	select {
	case <-ctx.Done():
		// What it holds there (a running command, a large answer on its way)
		// ends now. An older Mewla ignores the word and finishes it.
		go conn.write(frame{Type: "cancel", Cancel: id})
		if via != conn {
			go via.write(frame{Type: "cancel", Cancel: id})
		}
		return ctx.Err()
	case <-conn.closed:
		return &OfflineError{Name: name, Since: time.Now().UTC(), Sent: true, Drops: drops + 1}
	case got := <-waiting:
		if got.Code == codeBusy {
			// It never started there: as good as not asked, so what is kept
			// for a computer that cannot be asked is kept for this one too.
			return &OfflineError{Name: name, Since: since, Busy: true}
		}
		if got.Code == codeAnswerLost {
			return &OfflineError{Name: name, Since: time.Now().UTC(), Sent: true, Drops: drops}
		}
		if got.Error != "" || got.Code != "" {
			return &RemoteError{Code: got.Code, Message: got.Error}
		}
		if reply == nil || len(got.Result) == 0 {
			return nil
		}
		return json.Unmarshal(got.Result, reply)
	}
}

// CallComputer is Call by computer name (see mewla computers list).
func (m *Manager) CallComputer(ctx context.Context, computer, method string, args, reply any) error {
	m.mu.Lock()
	key, _, err := m.resolveLocked(computer)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return m.Call(ctx, key, method, args, reply)
}

// takeAnswer hands an answer to the call waiting for it.
func (conn *peerConn) takeAnswer(got answer) {
	conn.callMu.Lock()
	pending := conn.calls[got.ID]
	conn.callMu.Unlock()
	if pending != nil {
		select {
		case pending.waiting <- got:
		default:
		}
	}
}

// serveCall runs one incoming call and writes its answer. wanted ends when
// the caller stops waiting; ctx only with the channel.
func (m *Manager) serveCall(ctx, wanted context.Context, key string, conn *peerConn, incoming call) {
	if stopsWithCaller[incoming.Method] {
		ctx = wanted
	}
	m.mu.Lock()
	handler := m.handlers[incoming.Method]
	peer := Peer{Key: key, Name: m.peerNameLocked(key), DaemonID: m.peerDaemonIDLocked(key)}
	known := m.knownKeyLocked(key)
	allowed := m.allowedLocked(peer.DaemonID)
	m.mu.Unlock()
	out := answer{ID: incoming.ID}
	if !known {
		// Removed or revoked while its channel was still closing.
		out.Code, out.Error = "not_paired", "this computer is no longer paired with that one"
	} else if handler == nil {
		out.Code, out.Error = "unknown_method", fmt.Sprintf("this computer does not know %q; update Mewla on it", incoming.Method)
	} else if gatedMethods[incoming.Method] && !allowed {
		err := m.notAllowed(peer)
		out.Code, out.Error = ErrorCode(err), err.Error()
	} else {
		result, err := handler(ctx, peer, incoming.Args)
		if err != nil {
			var remote *RemoteError
			if errors.As(err, &remote) {
				out.Code = remote.Code
			}
			out.Error = err.Error()
			if out.Error == "" {
				out.Error = "failed"
			}
		} else if result != nil {
			raw, err := json.Marshal(result)
			if err != nil {
				out.Error = err.Error()
			} else {
				out.Result = raw
			}
		}
	}
	if len(out.Result) > maxFrameBytes-1024 {
		out.Result, out.Code, out.Error = nil, "too_large", incoming.Method+": answer too large for the channel"
	}
	if err := conn.answerCall(wanted, &out); err != nil && wanted.Err() == nil {
		logger.Warn("answer to a computer's call was not sent", applog.Computer(peer.Name), "method", incoming.Method, applog.Err(err))
	}
}

func (m *Manager) peerDaemonIDLocked(key string) string {
	if daemonID, ok := strings.CutPrefix(key, "out:"); ok {
		return daemonID
	}
	// An inbound computer is the identity its pairing pinned (proven by its
	// binding), never the id its hello states.
	if deviceID, ok := strings.CutPrefix(key, "in:"); ok {
		if device, ok := m.opts.Auth.Device(deviceID); ok {
			return device.DaemonID
		}
	}
	return ""
}

// PeerKey finds the channel key of a computer by name, as Call takes it.
func (m *Manager) PeerKey(computer string) (string, PeerView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.resolveLocked(computer)
}

// PeerName is the name of the computer behind key.
func (m *Manager) PeerName(key string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.peerNameLocked(key)
}

// Known reports whether key is still a paired computer. A removed or revoked
// computer is not, and loses every door at once.
func (m *Manager) Known(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.knownKeyLocked(key)
}

// Online reports whether key has a live channel, and when it was last heard
// from.
func (m *Manager) Online(key string) (bool, time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.conns[key] != nil, m.lastSeen[key]
}

// callSlots bounds concurrent incoming calls per channel.
type callSlots struct {
	once sync.Once
	ch   chan struct{}
}

func (s *callSlots) acquire(ctx context.Context) bool {
	s.once.Do(func() { s.ch = make(chan struct{}, maxConcurrentCalls) })
	select {
	case s.ch <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *callSlots) release() { <-s.ch }
