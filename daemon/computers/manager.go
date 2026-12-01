package computers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/gorilla/websocket"
)

// Timings, shortened by tests.
var (
	// sendsPerHour caps messages to one computer: a loop between two Brains
	// must fail loudly instead of running up both sides' bills.
	sendsPerHour = 30

	retryPending      = 10 * time.Second
	retryNotSubmitted = 30 * time.Second
	sendTick          = 5 * time.Second
	redialMin         = 2 * time.Second
)

const maxFrameBytes = 1 << 20

// DeliverFunc submits an envelope to its local owner using existing Session
// input or Work events, and reports a brain.ExternalInputDisposition value.
type DeliverFunc func(Delivery) (string, error)

type Options struct {
	StateDir      string
	Auth          *auth.Manager
	Deliver       DeliverFunc
	ResolveOrigin func(sessionID string) (Origin, error)
	Version       string
	// Name is how this computer introduces itself; the hostname by default.
	Name string
	// Addresses lists the URLs other computers may use to reach this one.
	Addresses func() []string
	Caps      func() Caps
	// Thread names the Brain conversation a message is sent from, so its
	// card shows there.
	Thread func() string
	// OpenRequests counts the requests on this computer that wait for the
	// person; the other computers show it ("1 needs you"). Nil means this
	// computer does not report one.
	OpenRequests func() int
	// OnChange is called, outside the Manager's lock, when what PeerViews
	// show changes: a channel opens or closes, a computer reports new caps or
	// a new open-request count, a peer is added or removed.
	OnChange func()
}

type Manager struct {
	opts Options
	dir  string

	deliveryMu sync.Mutex
	mu         sync.Mutex
	state      persisted
	conns      map[string]*peerConn
	hellos     map[string]Hello
	lastSeen   map[string]time.Time
	lastErr    map[string]string
	loops      map[string]context.CancelFunc
	runCtx     context.Context
	inflight   map[string]bool
	// refused is the last refusal of each incoming message this computer
	// could not take yet, by delivery identity; its sender retries it.
	refused map[string]refusal
	// handlers serve calls from the other computers, by method (rpc.go).
	handlers map[string]CallHandler
	// sess runs Workers across computers (sessions.go); nil until Bind.
	sess *sessions
	// snapshots is the last turn each lent Session's owner reported, for the
	// watcher while the owner cannot be asked (ledger.go).
	snapMu    sync.Mutex
	snapshots map[string]watcher.TurnSnapshot
	// running tracks every live channel and outbound loop so Run returns
	// only after they stop touching the state file.
	running sync.WaitGroup

	unsubscribe func()
}

type peerConn struct {
	ws      *websocket.Conn
	writeMu sync.Mutex
	url     string
	wake    chan struct{}
	// closed ends with the channel, failing the calls still waiting on it.
	closed chan struct{}
	callMu sync.Mutex
	calls  map[string]chan answer
	slots  callSlots
}

func newPeerConn(ws *websocket.Conn, url string) *peerConn {
	return &peerConn{ws: ws, url: url, wake: make(chan struct{}, 1), closed: make(chan struct{})}
}

func (c *peerConn) write(f frame) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return c.ws.WriteJSON(f)
}

func (c *peerConn) poke() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func NewManager(opts Options) (*Manager, error) {
	if opts.Auth == nil {
		return nil, errors.New("computers need the daemon identity")
	}
	dir := opts.StateDir
	if strings.TrimSpace(dir) == "" {
		dir = opts.Auth.StorageDir()
	}
	dir = dir + "/computers"
	state, err := loadState(dir)
	if err != nil {
		return nil, err
	}
	if state.Origins == nil {
		state.Origins = map[string]Origin{}
	}
	if state.Deliveries == nil {
		state.Deliveries = map[string]deliveryRecord{}
	}
	if state.Seen == nil {
		state.Seen = map[string]seenRecord{}
	}
	if state.Remote == nil {
		state.Remote = map[string]remoteWorker{}
	}
	if state.Lent == nil {
		state.Lent = map[string]lentSession{}
	}
	m := &Manager{
		opts: opts, dir: dir, state: state,
		conns: map[string]*peerConn{}, hellos: map[string]Hello{},
		lastSeen: map[string]time.Time{}, lastErr: map[string]string{},
		loops: map[string]context.CancelFunc{}, inflight: map[string]bool{},
		refused: map[string]refusal{},
	}
	for key, seen := range m.state.Seen {
		m.lastSeen[key] = seen.At
	}
	// A message cut off by a restart is sent again; the receiving Brain's
	// receipt makes the resend harmless.
	for index := range m.state.Outbox {
		if m.state.Outbox[index].State == StateSent {
			m.state.Outbox[index].State = StateQueued
		}
	}
	m.unsubscribe = opts.Auth.SubscribeRevocations(m.forgetInbound)
	return m, nil
}

// Run keeps a channel open to every outbound peer until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	m.mu.Lock()
	m.runCtx = ctx
	for _, peer := range m.state.Peers {
		m.startLoopLocked(peer)
	}
	m.mu.Unlock()
	<-ctx.Done()
	if m.unsubscribe != nil {
		m.unsubscribe()
	}
	// Channels are added under mu only while ctx is live, so none can start
	// after this point.
	m.mu.Lock()
	m.mu.Unlock()
	m.running.Wait()
}

func outboundKey(daemonID string) string { return "out:" + daemonID }
func inboundKey(deviceID string) string  { return "in:" + deviceID }

func (m *Manager) startLoopLocked(peer outboundPeer) {
	if m.runCtx == nil {
		return
	}
	key := outboundKey(peer.DaemonID)
	if _, running := m.loops[key]; running {
		return
	}
	ctx, cancel := context.WithCancel(m.runCtx)
	m.loops[key] = cancel
	m.running.Add(1)
	go func() {
		defer m.running.Done()
		m.outboundLoop(ctx, peer.DaemonID)
	}()
}

func (m *Manager) outboundLoop(ctx context.Context, daemonID string) {
	key := outboundKey(daemonID)
	backoff := redialMin
	for ctx.Err() == nil {
		m.mu.Lock()
		peer, ok := m.outboundPeerLocked(daemonID)
		m.mu.Unlock()
		if !ok {
			return
		}
		ws, remote, url, err := dial(ctx, peer, m.hello())
		if err != nil {
			m.setError(key, err)
			if !sleepCtx(ctx, backoff) {
				return
			}
			if backoff < time.Minute {
				backoff *= 2
			}
			continue
		}
		backoff = redialMin
		m.serve(ctx, key, newPeerConn(ws, url), remote)
		if !sleepCtx(ctx, redialMin) {
			return
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  32 << 10,
	WriteBufferSize: 32 << 10,
	// Another daemon is not a browser; a browser page cannot sign as a
	// computer-kind device anyway.
	CheckOrigin: func(*http.Request) bool { return true },
}

// ServeInbound runs the channel for a computer-kind device that dialed in.
// The caller has already verified the device's signature for /computer.
func (m *Manager) ServeInbound(w http.ResponseWriter, r *http.Request, device *auth.TrustedDevice) {
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(maxFrameBytes)
	_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	var first frame
	if err := ws.ReadJSON(&first); err != nil || first.Type != "hello" || first.Hello == nil {
		ws.Close()
		return
	}
	_ = ws.SetReadDeadline(time.Time{})
	conn := newPeerConn(ws, "")
	if first.Hello.Protocol != ProtocolVersion {
		_ = conn.write(frame{Type: "error", Error: versionMismatch(ProtocolVersion, m.opts.Version).Error()})
		ws.Close()
		return
	}
	hello := m.hello()
	assertion, err := m.opts.Auth.CreateServerAssertion(helloPurpose)
	if err != nil {
		ws.Close()
		return
	}
	hello.Assertion = &assertion
	if err := conn.write(frame{Type: "hello", Hello: &hello}); err != nil {
		ws.Close()
		return
	}
	// A hijacked connection outlives the HTTP server, so the channel also
	// ends with Run.
	m.mu.Lock()
	runCtx := m.runCtx
	if runCtx == nil || runCtx.Err() != nil {
		m.mu.Unlock()
		ws.Close()
		return
	}
	m.running.Add(1)
	m.mu.Unlock()
	defer m.running.Done()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(runCtx, cancel)
	defer stop()
	m.serve(ctx, inboundKey(device.ID), conn, *first.Hello)
}

func (m *Manager) hello() Hello {
	caps := Caps{}
	if m.opts.Caps != nil {
		caps = m.opts.Caps()
	}
	return Hello{
		Protocol:     ProtocolVersion,
		Version:      m.opts.Version,
		Name:         m.name(),
		DaemonID:     m.opts.Auth.DaemonID(),
		Caps:         caps,
		OpenRequests: m.openRequests(),
	}
}

func (m *Manager) openRequests() *int {
	if m.opts.OpenRequests == nil {
		return nil
	}
	count := m.opts.OpenRequests()
	return &count
}

func sameCount(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (m *Manager) changed() {
	if m.opts.OnChange != nil {
		m.opts.OnChange()
	}
}

func (m *Manager) name() string {
	if name := strings.TrimSpace(m.opts.Name); name != "" {
		return name
	}
	return "computer"
}

// serve owns one live channel: it sends due outbox items for this peer and
// delivers what the peer sends to this computer's Brain.
func (m *Manager) serve(ctx context.Context, key string, conn *peerConn, remote Hello) {
	m.mu.Lock()
	if old := m.conns[key]; old != nil {
		old.ws.Close()
	}
	m.conns[key] = conn
	m.hellos[key] = remote
	m.lastSeen[key] = time.Now().UTC()
	delete(m.lastErr, key)
	m.saveSeenLocked(key)
	m.mu.Unlock()
	m.changed()
	// The owner of Workers here hears first what they did while it could not
	// be told, in order, then how they are now; Workers of this computer
	// there are heard from again.
	go func() {
		m.flushFacts(key)
		m.resyncLent(key)
	}()

	ctx, cancel := context.WithCancel(ctx)
	// Closing the socket is what unblocks the read below.
	stopClose := context.AfterFunc(ctx, func() { conn.ws.Close() })
	defer stopClose()
	var workers sync.WaitGroup
	var calls sync.WaitGroup
	defer func() {
		cancel()
		conn.ws.Close()
		close(conn.closed)
		workers.Wait()
		calls.Wait()
		m.mu.Lock()
		if m.conns[key] == conn {
			delete(m.conns, key)
		}
		m.lastSeen[key] = time.Now().UTC()
		m.requeueInflightLocked(key)
		m.saveSeenLocked(key)
		quiet := m.lastSeen[key]
		m.mu.Unlock()
		m.markRemoteQuiet(key, quiet)
		m.changed()
	}()

	workers.Add(2)
	go func() {
		defer workers.Done()
		m.sendLoop(ctx, key, conn)
	}()
	conn.ws.SetPongHandler(func(string) error {
		_ = conn.ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		return nil
	})
	inbox := make(chan Message, 32)
	go func() {
		defer workers.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case message := <-inbox:
				result := m.deliver(key, message)
				if err := conn.write(frame{Type: "result", Result: &result}); err != nil {
					cancel()
					return
				}
			}
		}
	}()
	for {
		_ = conn.ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		var incoming frame
		if err := conn.ws.ReadJSON(&incoming); err != nil {
			return
		}
		m.mu.Lock()
		m.lastSeen[key] = time.Now().UTC()
		m.mu.Unlock()
		switch incoming.Type {
		case "message":
			if incoming.Message == nil {
				continue
			}
			select {
			case inbox <- *incoming.Message:
			case <-ctx.Done():
				return
			}
		case "call":
			if incoming.Call == nil {
				continue
			}
			if !conn.slots.acquire(ctx) {
				return
			}
			calls.Add(1)
			go func(incoming call) {
				defer calls.Done()
				defer conn.slots.release()
				m.serveCall(ctx, key, conn, incoming)
			}(*incoming.Call)
		case "answer":
			if incoming.Answer != nil {
				conn.takeAnswer(*incoming.Answer)
			}
		case "result":
			if incoming.Result != nil {
				m.applyResult(key, *incoming.Result)
				conn.poke()
			}
		case "hello":
			// A later hello only brings new caps; who is at the other end
			// was settled by the first.
			if incoming.Hello != nil {
				m.mu.Lock()
				moved := false
				if hello, ok := m.hellos[key]; ok {
					moved = !reflect.DeepEqual(hello.Caps, incoming.Hello.Caps) || !sameCount(hello.OpenRequests, incoming.Hello.OpenRequests)
					hello.Caps = incoming.Hello.Caps
					hello.OpenRequests = incoming.Hello.OpenRequests
					m.hellos[key] = hello
				}
				m.mu.Unlock()
				if moved {
					m.changed()
				}
			}
		}
	}
}

func (m *Manager) sendLoop(ctx context.Context, key string, conn *peerConn) {
	ticker := time.NewTicker(sendTick)
	defer ticker.Stop()
	pings := 0
	// What this computer offers changes while the channel is up (Chrome gets
	// ready, the screen is turned off), so the other Brain is told again;
	// once early too, in case they changed while the channel opened.
	var sentCaps Caps
	// The open-request count is told as soon as it moves (checked every
	// tick); it rides a hello with the caps last sent.
	sentCount := m.openRequests()
	for {
		for _, message := range m.claimDue(key) {
			if err := conn.write(frame{Type: "message", Message: &message}); err != nil {
				conn.ws.Close()
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-conn.wake:
		case <-ticker.C:
			pings++
			if pings%6 != 0 && !sameCount(m.openRequests(), sentCount) {
				hello := m.hello()
				if err := conn.write(frame{Type: "hello", Hello: &hello}); err != nil {
					conn.ws.Close()
					return
				}
				sentCaps, sentCount = hello.Caps, hello.OpenRequests
			}
			if pings%6 == 0 {
				if hello := m.hello(); !reflect.DeepEqual(hello.Caps, sentCaps) || !sameCount(hello.OpenRequests, sentCount) {
					if err := conn.write(frame{Type: "hello", Hello: &hello}); err != nil {
						conn.ws.Close()
						return
					}
					sentCaps = hello.Caps
					sentCount = hello.OpenRequests
				}
				conn.writeMu.Lock()
				err := conn.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second))
				conn.writeMu.Unlock()
				if err != nil {
					conn.ws.Close()
					return
				}
			}
		}
	}
}

// claimDue marks every due item for key as sent and returns its messages.
func (m *Manager) claimDue(key string) []Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	var out []Message
	changed := false
	for index := range m.state.Outbox {
		item := &m.state.Outbox[index]
		if item.PeerKey != key || item.State != StateQueued || now.Before(item.NextAttemptAt) {
			continue
		}
		if now.Sub(item.Message.CreatedAt) > giveUpAfter {
			item.State, item.Error, item.UpdatedAt = StateFailed, "not delivered within a day", now
			changed = true
			continue
		}
		item.State, item.UpdatedAt = StateSent, now
		m.inflight[item.Message.ID] = true
		out = append(out, item.Message)
		changed = true
	}
	if changed {
		m.saveLocked()
	}
	return out
}

func (m *Manager) requeueInflightLocked(key string) {
	changed := false
	for index := range m.state.Outbox {
		item := &m.state.Outbox[index]
		if item.PeerKey == key && item.State == StateSent {
			item.State = StateQueued
			delete(m.inflight, item.Message.ID)
			changed = true
		}
	}
	if changed {
		m.saveLocked()
	}
}

// applyResult follows the recipient's delivery answer. Retries retain the
// message identity even when a failed admission needs a new attempt receipt.
// An uncertain delivery is never resent.
func (m *Manager) applyResult(key string, result DeliveryResult) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for index := range m.state.Outbox {
		item := &m.state.Outbox[index]
		if item.PeerKey != key || item.Message.ID != result.ID || item.Message.Attempt != result.Attempt {
			continue
		}
		delete(m.inflight, item.Message.ID)
		item.Disposition, item.Error, item.UpdatedAt = result.Disposition, result.Error, now
		switch result.Disposition {
		case DispositionAccepted:
			item.State = StateDelivered
		case DispositionUncertain:
			item.State = StateUncertain
		case DispositionPending:
			item.State, item.NextAttemptAt = StateQueued, now.Add(retryPending)
		default:
			// Not submitted: the recipient was unavailable. A new admission
			// receipt may retry, under the same message-level delivery identity.
			item.State, item.NextAttemptAt = StateQueued, now.Add(retryNotSubmitted)
			item.Message.Attempt++
		}
		m.saveLocked()
		return
	}
}

// deliver claims a message identity durably before touching a recipient. An
// interrupted admission is uncertain, never replayed into a different recipient.
// Only a proven not-submitted outcome permits another admission attempt.
func (m *Manager) deliver(key string, message Message) DeliveryResult {
	result := DeliveryResult{ID: message.ID, Attempt: message.Attempt}
	if m.opts.Deliver == nil || strings.TrimSpace(message.ID) == "" || strings.TrimSpace(message.Text) == "" {
		result.Disposition, result.Error = DispositionNotSubmitted, "Recipient is not available on this computer"
		return result
	}
	m.deliveryMu.Lock()
	defer m.deliveryMu.Unlock()
	identity := "computer:" + key + ":" + message.ID
	m.mu.Lock()
	previous, exists := m.state.Deliveries[identity]
	if exists && previous.Pending == nil {
		result.Disposition, result.Error = previous.Disposition, previous.Error
		m.mu.Unlock()
		return result
	}
	from := m.peerNameLocked(key)
	origin := m.state.Origins["computer:"+key+":"+message.ReplyTo]
	m.state.Deliveries[identity] = deliveryRecord{Disposition: DispositionUncertain, Error: "Delivery interrupted before its outcome was recorded"}
	if err := saveState(m.dir, m.state); err != nil {
		delete(m.state.Deliveries, identity)
		m.mu.Unlock()
		result.Disposition, result.Error = DispositionNotSubmitted, err.Error()
		return result
	}
	m.mu.Unlock()
	// A failed provider admission is terminal for that receipt. Transport retries
	// may use a new admission receipt; the message-level claim above never changes.
	delivery := Delivery{Identity: identity, Receipt: fmt.Sprintf("%s:%d", identity, message.Attempt), Body: Envelope(from, message), Origin: origin}
	if previous.Pending != nil {
		delivery = *previous.Pending
	}
	var err error
	result.Disposition, err = m.opts.Deliver(delivery)
	if err != nil {
		result.Error = err.Error()
	}
	// An unspecified outcome is not proof that the recipient was untouched.
	if result.Disposition == "" {
		result.Disposition = DispositionUncertain
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if result.Disposition == DispositionNotSubmitted {
		delete(m.state.Deliveries, identity)
		m.noteRefusalLocked(identity, from, message, result.Error)
	} else {
		if previous, ok := m.refused[identity]; ok {
			log.Printf("computers: message %s from %s taken (%s) after %d refused attempts", message.ID, from, result.Disposition, previous.Attempts)
			delete(m.refused, identity)
		}
		record := deliveryRecord{Disposition: result.Disposition, Error: result.Error, Kind: message.Kind, ReplyTo: message.ReplyTo, At: time.Now().UTC()}
		if result.Disposition == DispositionPending {
			record.Pending = &delivery
		}
		m.state.Deliveries[identity] = record
	}
	if err := saveState(m.dir, m.state); err != nil {
		result.Disposition, result.Error = DispositionUncertain, err.Error()
		m.state.Deliveries[identity] = deliveryRecord{Disposition: result.Disposition, Error: result.Error}
	}
	return result
}

// refusal is why an incoming message was not taken yet.
type refusal struct {
	Kind, ReplyTo, Error string
	Attempts             int
	First, Last          time.Time
}

// noteRefusalLocked keeps the cause of a refused incoming message for status
// and logs it on the first refusal and whenever the cause changes, not on
// every retry.
func (m *Manager) noteRefusalLocked(identity, from string, message Message, cause string) {
	now := time.Now().UTC()
	if strings.TrimSpace(cause) == "" {
		cause = "no cause given"
	}
	previous, seen := m.refused[identity]
	if !seen || previous.Error != cause {
		log.Printf("computers: message %s from %s was not taken: %s; %s sends it again", message.ID, from, cause, from)
	}
	if !seen {
		previous.First = now
	}
	m.refused[identity] = refusal{Kind: message.Kind, ReplyTo: message.ReplyTo, Error: cause, Attempts: previous.Attempts + 1, First: previous.First, Last: now}
}

// inboundViewLocked finds a message another computer sent here: taken, or
// refused so far with its cause.
func (m *Manager) inboundViewLocked(id string) (OutboxView, bool) {
	for identity, record := range m.state.Deliveries {
		key, ok := inboundKeyOf(identity, id)
		if !ok {
			continue
		}
		state := StateDelivered
		switch record.Disposition {
		case DispositionUncertain:
			state = StateUncertain
		case DispositionPending:
			state = StateQueued
		}
		return OutboxView{ID: id, Direction: DirectionIn, Computer: m.peerNameLocked(key), Kind: record.Kind, ReplyTo: record.ReplyTo,
			State: state, Disposition: record.Disposition, Error: record.Error, CreatedAt: record.At, UpdatedAt: record.At}, true
	}
	for identity, refused := range m.refused {
		key, ok := inboundKeyOf(identity, id)
		if !ok {
			continue
		}
		return OutboxView{ID: id, Direction: DirectionIn, Computer: m.peerNameLocked(key), Kind: refused.Kind, ReplyTo: refused.ReplyTo,
			State: StateQueued, Disposition: DispositionNotSubmitted, Error: refused.Error, Attempt: refused.Attempts,
			CreatedAt: refused.First, UpdatedAt: refused.Last}, true
	}
	return OutboxView{}, false
}

// inboundKeyOf splits a delivery identity ("computer:<peer key>:<message id>").
func inboundKeyOf(identity, id string) (string, bool) {
	rest, ok := strings.CutPrefix(identity, "computer:")
	if !ok || id == "" {
		return "", false
	}
	key, ok := strings.CutSuffix(rest, ":"+id)
	return key, ok && key != ""
}

// Envelope is the text the receiving Brain reads. The sender is a relay of
// your other Brain, not you; your own words travel separately in user_said.
func Envelope(from string, message Message) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<mewla_computer_message from=%q id=%q kind=%q", cleanAttr(from), cleanAttr(message.ID), cleanAttr(message.Kind))
	if message.ReplyTo != "" {
		fmt.Fprintf(&b, " reply_to=%q", cleanAttr(message.ReplyTo))
	}
	b.WriteString(">\n")
	if message.UserSaid != "" {
		b.WriteString("<user_said>" + cleanBody(message.UserSaid) + "</user_said>\n")
	}
	b.WriteString(cleanBody(message.Text))
	b.WriteString("\n</mewla_computer_message>\n")
	switch message.Kind {
	case KindRequest, KindQuestion, KindCancel:
		fmt.Fprintf(&b, "Answer once with: mewla computers send %q --reply-to %s --kind reply|question \"...\"", cleanAttr(from), cleanAttr(message.ID))
	default:
		// Acknowledging a reply would start a loop between two Brains.
		b.WriteString("This needs no reply unless it asks you something.")
	}
	return b.String()
}

func cleanAttr(value string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '"', '<', '>', '\n', '\r':
			return -1
		}
		return r
	}, strings.TrimSpace(value))
}

func cleanBody(value string) string {
	value = strings.ReplaceAll(value, "</mewla_computer_message", "&lt;/mewla_computer_message")
	value = strings.ReplaceAll(value, "<mewla_computer_message", "&lt;mewla_computer_message")
	value = strings.ReplaceAll(value, "</user_said", "&lt;/user_said")
	return strings.TrimSpace(value)
}

func (m *Manager) setError(key string, err error) {
	m.mu.Lock()
	m.lastErr[key] = err.Error()
	m.mu.Unlock()
}

// saveSeenLocked keeps when key's channel last opened or closed. Frames in
// between only move the in-memory time: one write per channel change.
func (m *Manager) saveSeenLocked(key string) {
	if !m.knownKeyLocked(key) {
		// Removed or revoked while its channel was closing.
		delete(m.lastSeen, key)
		return
	}
	record := seenRecord{At: m.lastSeen[key], DaemonID: m.state.Seen[key].DaemonID}
	if hello, ok := m.hellos[key]; ok && hello.DaemonID != "" {
		record.DaemonID = hello.DaemonID
	}
	m.state.Seen[key] = record
	m.saveLocked()
}

func (m *Manager) knownKeyLocked(key string) bool {
	if daemonID, ok := strings.CutPrefix(key, "out:"); ok {
		_, found := m.outboundPeerLocked(daemonID)
		return found
	}
	if deviceID, ok := strings.CutPrefix(key, "in:"); ok {
		for _, device := range m.opts.Auth.ListDevices() {
			if device.ID == deviceID && device.Kind == auth.DeviceKindComputer {
				return true
			}
		}
	}
	return false
}

func (m *Manager) saveLocked() {
	if err := saveState(m.dir, m.state); err != nil {
		log.Printf("computers: save state: %v", err)
	}
}

func (m *Manager) outboundPeerLocked(daemonID string) (outboundPeer, bool) {
	for _, peer := range m.state.Peers {
		if peer.DaemonID == daemonID {
			return peer, true
		}
	}
	return outboundPeer{}, false
}

func (m *Manager) peerNameLocked(key string) string {
	if strings.HasPrefix(key, "out:") {
		if peer, ok := m.outboundPeerLocked(strings.TrimPrefix(key, "out:")); ok {
			return peer.Name
		}
	}
	if strings.HasPrefix(key, "in:") {
		id := strings.TrimPrefix(key, "in:")
		for _, device := range m.opts.Auth.ListDevices() {
			if device.ID == id {
				return device.Name
			}
		}
	}
	return key
}

// forgetInbound drops a revoked computer's channel and undelivered messages.
func (m *Manager) forgetInbound(deviceID string) {
	key := inboundKey(deviceID)
	m.mu.Lock()
	defer m.mu.Unlock()
	if conn := m.conns[key]; conn != nil {
		conn.ws.Close()
	}
	if m.knownKeyLocked(key) {
		// Paired again with a new key: the same computer, whose old channel
		// ends; its Workers here stay its own.
		return
	}
	delete(m.lastSeen, key)
	delete(m.state.Seen, key)
	m.releaseLentLocked(key)
	m.dropOutboxLocked(key)
}

func (m *Manager) dropOutboxLocked(key string) {
	kept := m.state.Outbox[:0]
	for _, item := range m.state.Outbox {
		if item.PeerKey == key && (item.State == StateQueued || item.State == StateSent) {
			continue
		}
		kept = append(kept, item)
	}
	m.state.Outbox = kept
	m.saveLocked()
}

// peers lists every computer this one can message.
func (m *Manager) peersLocked() []PeerView {
	var views []PeerView
	for _, peer := range m.state.Peers {
		key := outboundKey(peer.DaemonID)
		view := PeerView{Name: peer.Name, DaemonID: peer.DaemonID, Direction: DirectionOutbound}
		m.fillLiveLocked(key, &view)
		views = append(views, view)
	}
	for _, device := range m.opts.Auth.ListDevices() {
		if device.Kind != auth.DeviceKindComputer {
			continue
		}
		key := inboundKey(device.ID)
		view := PeerView{Name: device.Name, DeviceID: device.ID, Direction: DirectionInbound}
		if !device.LastSeenAt.IsZero() {
			seen := device.LastSeenAt
			view.LastSeen = &seen
		}
		m.fillLiveLocked(key, &view)
		views = append(views, view)
	}
	sort.SliceStable(views, func(i, j int) bool { return strings.ToLower(views[i].Name) < strings.ToLower(views[j].Name) })
	return views
}

func (m *Manager) fillLiveLocked(key string, view *PeerView) {
	if conn := m.conns[key]; conn != nil {
		view.Online = true
		view.URL = conn.url
	}
	if hello, ok := m.hellos[key]; ok {
		caps := hello.Caps
		view.Caps = &caps
		if view.Online && hello.OpenRequests != nil {
			count := *hello.OpenRequests
			view.OpenRequests = &count
		}
		view.Version = hello.Version
		view.Protocol = hello.Protocol
		if view.DaemonID == "" {
			view.DaemonID = hello.DaemonID
		}
	}
	if view.DaemonID == "" {
		view.DaemonID = m.state.Seen[key].DaemonID
	}
	if seen, ok := m.lastSeen[key]; ok {
		seenCopy := seen
		view.LastSeen = &seenCopy
	}
	view.LastError = m.lastErr[key]
	for _, item := range m.state.Outbox {
		if item.PeerKey == key && (item.State == StateQueued || item.State == StateSent) {
			view.Queued++
		}
	}
}

// resolveLocked finds a computer by name, then by a unique name prefix, then
// by daemon or device id prefix.
func (m *Manager) resolveLocked(name string) (string, PeerView, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", PeerView{}, errors.New("name the computer; see mewla computers list")
	}
	views := m.peersLocked()
	keyOf := func(view PeerView) string {
		if view.Direction == DirectionOutbound {
			return outboundKey(view.DaemonID)
		}
		return inboundKey(view.DeviceID)
	}
	lower := strings.ToLower(name)
	var prefix []PeerView
	for _, view := range views {
		if strings.ToLower(view.Name) == lower {
			return keyOf(view), view, nil
		}
		if strings.HasPrefix(strings.ToLower(view.Name), lower) ||
			(len(lower) >= 6 && (strings.HasPrefix(view.DaemonID, lower) || strings.HasPrefix(view.DeviceID, lower))) {
			prefix = append(prefix, view)
		}
	}
	if len(prefix) == 1 {
		return keyOf(prefix[0]), prefix[0], nil
	}
	if len(prefix) > 1 {
		return "", PeerView{}, fmt.Errorf("%q matches more than one computer", name)
	}
	return "", PeerView{}, fmt.Errorf("no computer named %q; see mewla computers list", name)
}

func newMessageID() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return "m_" + hex.EncodeToString(raw)
}

// Handle serves the control socket and the app's admin routes.
func (m *Manager) Handle(ctx context.Context, req Request) (Result, error) {
	switch strings.TrimSpace(req.Action) {
	case "list", "":
		m.mu.Lock()
		defer m.mu.Unlock()
		return Result{Computers: m.peersLocked()}, nil
	case "send":
		return m.send(req)
	case "status":
		return m.status(req)
	case "invite":
		return m.invite()
	case "add":
		return m.add(ctx, req)
	case "remove":
		return m.remove(req)
	case "read", "ls":
		return m.handleFile(ctx, req)
	case "run":
		out, err := m.RunCommand(ctx, req.Computer, RunRequest{Argv: req.Argv, Dir: req.Dir, Timeout: time.Duration(req.TimeoutSeconds) * time.Second})
		if err != nil {
			return Result{}, err
		}
		return Result{Run: &out}, nil
	}
	return Result{}, fmt.Errorf("unknown computers action %q", req.Action)
}

func (m *Manager) send(req Request) (Result, error) {
	kind := strings.TrimSpace(req.Kind)
	if kind == "" {
		kind = KindRequest
		if strings.TrimSpace(req.ReplyTo) != "" {
			kind = KindReply
		}
	}
	switch kind {
	case KindRequest, KindReply, KindQuestion, KindAnswer, KindCancel:
	default:
		return Result{}, fmt.Errorf("kind must be request, reply, question, answer or cancel")
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return Result{}, errors.New("message text is empty")
	}
	if len(text) > 64<<10 || len(req.UserSaid) > 16<<10 {
		return Result{}, errors.New("message is too long; send a short brief and let the other Brain ask")
	}
	origin := Origin{}
	if strings.TrimSpace(req.SenderSession) != "" {
		if m.opts.ResolveOrigin == nil {
			return Result{}, errors.New("Worker sender routing is unavailable")
		}
		var err error
		origin, err = m.opts.ResolveOrigin(strings.TrimSpace(req.SenderSession))
		if err != nil {
			return Result{}, err
		}
	}
	thread := ""
	if origin.SessionID == "" && m.opts.Thread != nil {
		thread = m.opts.Thread()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key, view, err := m.resolveLocked(req.Computer)
	if err != nil {
		return Result{}, err
	}
	now := time.Now().UTC()
	recent := 0
	for _, existing := range m.state.Outbox {
		if existing.PeerKey == key && now.Sub(existing.Message.CreatedAt) < time.Hour {
			recent++
		}
	}
	if recent >= sendsPerHour {
		return Result{}, fmt.Errorf("already %d messages to %s in the last hour; this looks like a loop between the two Brains, so stop and tell the user", recent, view.Name)
	}
	item := outboxItem{
		PeerKey: key,
		Message: Message{
			ID: newMessageID(), Kind: kind, ReplyTo: strings.TrimSpace(req.ReplyTo),
			UserSaid: strings.TrimSpace(req.UserSaid), Text: text, CreatedAt: now, Attempt: 1,
		},
		State: StateQueued, UpdatedAt: now, NextAttemptAt: now,
	}
	routeKey := "computer:" + key + ":" + item.Message.ID
	m.state.Origins[routeKey] = origin
	m.state.Outbox = append(m.state.Outbox, item)
	if thread != "" {
		m.state.Handoffs = append(m.state.Handoffs, handoff{
			ID: item.Message.ID, Thread: thread, PeerKey: key, Computer: view.Name, Kind: kind,
			ReplyTo: item.Message.ReplyTo, UserSaid: clip(item.Message.UserSaid), Text: clip(text),
			State: StateQueued, CreatedAt: now,
		})
	}
	if err := saveState(m.dir, m.state); err != nil {
		delete(m.state.Origins, routeKey)
		m.state.Outbox = m.state.Outbox[:len(m.state.Outbox)-1]
		if thread != "" {
			m.state.Handoffs = m.state.Handoffs[:len(m.state.Handoffs)-1]
		}
		return Result{}, err
	}
	if conn := m.conns[key]; conn != nil {
		conn.poke()
	}
	out := outboxView(item, view.Name)
	return Result{Message: &out, Computer: &view}, nil
}

func outboxView(item outboxItem, name string) OutboxView {
	return OutboxView{
		ID: item.Message.ID, Computer: name, Kind: item.Message.Kind, ReplyTo: item.Message.ReplyTo,
		State: item.State, Disposition: item.Disposition, Error: item.Error, Attempt: item.Message.Attempt,
		CreatedAt: item.Message.CreatedAt, UpdatedAt: item.UpdatedAt,
	}
}

func (m *Manager) status(req Request) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := strings.TrimSpace(req.ID)
	var views []OutboxView
	for _, item := range m.state.Outbox {
		if id != "" && item.Message.ID != id {
			continue
		}
		views = append(views, outboxView(item, m.peerNameLocked(item.PeerKey)))
	}
	if id != "" {
		if len(views) == 0 {
			if view, ok := m.inboundViewLocked(id); ok {
				return Result{Message: &view}, nil
			}
			return Result{}, fmt.Errorf("no message %s", id)
		}
		return Result{Message: &views[0]}, nil
	}
	return Result{Messages: views}, nil
}

// invite issues a one-time invite another computer uses to pair with this
// one as a computer-kind device.
func (m *Manager) invite() (Result, error) {
	token, err := m.opts.Auth.IssuePairingTokenForKind(auth.DefaultPairingTTL, auth.DeviceKindComputer)
	if err != nil {
		return Result{}, err
	}
	var urls []string
	if m.opts.Addresses != nil {
		urls = usableURLs(m.opts.Addresses())
	}
	invite := Invite{
		V: 1, DaemonID: m.opts.Auth.DaemonID(), DaemonPublicKey: m.opts.Auth.PublicKeyHex(),
		Name: m.name(), URLs: urls, Token: token.Value, ExpiresAt: token.ExpiresAt,
	}
	invite.Signature = m.opts.Auth.CreateComputerInviteSignature(invite.signedPayload())
	expires := token.ExpiresAt
	return Result{Invite: EncodeInvite(invite), ExpiresAt: &expires}, nil
}

// add pairs with the computer an invite names and keeps a channel open to it.
func (m *Manager) add(ctx context.Context, req Request) (Result, error) {
	invite, err := DecodeInvite(req.Invite, time.Now())
	if err != nil {
		return Result{}, err
	}
	if expected := strings.ToLower(strings.TrimSpace(req.ExpectedDaemonID)); expected != "" && expected != invite.DaemonID {
		return Result{}, errors.New("the invite is from a different computer than expected")
	}
	if invite.DaemonID == m.opts.Auth.DaemonID() {
		return Result{}, errors.New("this invite is from this computer itself")
	}
	var candidates []string
	for _, raw := range req.URLs {
		if parsed, err := checkTransport(raw); err == nil {
			candidates = append(candidates, parsed.Scheme+"://"+parsed.Host)
		}
	}
	candidates = append(candidates, invite.URLs...)
	if len(candidates) == 0 {
		return Result{}, errors.New("the invite has no address this computer may use; add a Tailscale or HTTPS address on the other computer (mewla address add)")
	}
	seed, err := newClientSeed()
	if err != nil {
		return Result{}, err
	}
	key, _ := clientKey(seed)
	ourID := m.opts.Auth.DaemonID()
	deviceID := "computer-" + ourID[:16]
	var reached string
	var lastErr error
	for _, base := range candidates {
		if _, err := checkTransport(base); err != nil {
			lastErr = err
			continue
		}
		pairCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		lastErr = pair(pairCtx, base, invite, deviceID, m.name(), key)
		cancel()
		if lastErr == nil {
			reached = base
			break
		}
	}
	if reached == "" {
		return Result{}, &UnreachableError{Name: invite.Name, Cause: lastErr}
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = invite.Name
	}
	urls := []string{reached}
	for _, candidate := range candidates {
		if candidate != reached {
			urls = append(urls, candidate)
		}
	}
	peer := outboundPeer{
		Name: name, DaemonID: invite.DaemonID, DaemonPublicKey: invite.DaemonPublicKey, URLs: urls,
		DeviceID: deviceID, ClientSeedHex: seed, AddedAt: time.Now().UTC(),
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	replaced := false
	for index := range m.state.Peers {
		if m.state.Peers[index].DaemonID == peer.DaemonID {
			if cancel := m.loops[outboundKey(peer.DaemonID)]; cancel != nil {
				cancel()
				delete(m.loops, outboundKey(peer.DaemonID))
			}
			m.state.Peers[index] = peer
			replaced = true
		}
	}
	if !replaced {
		m.state.Peers = append(m.state.Peers, peer)
	}
	if err := saveState(m.dir, m.state); err != nil {
		return Result{}, err
	}
	m.startLoopLocked(peer)
	log.Printf("computers: added %s (%s) at %s, asked by %s (replaced an entry: %v)", peer.Name, shortID(peer.DaemonID), reached, askerOf(req), replaced)
	view := PeerView{Name: peer.Name, DaemonID: peer.DaemonID, Direction: DirectionOutbound}
	m.fillLiveLocked(outboundKey(peer.DaemonID), &view)
	return Result{Computer: &view}, nil
}

// remove forgets a computer. An inbound computer's key is revoked here; an
// outbound one stops being dialed (the other computer still lists this one
// until it is revoked there). With ExpectedDaemonID it forgets that computer
// in both directions, and finding nothing is not an error: the app removes a
// pair from each side, and either side may already be done.
func (m *Manager) remove(req Request) (Result, error) {
	if daemonID := strings.ToLower(strings.TrimSpace(req.ExpectedDaemonID)); daemonID != "" {
		result, err := m.forget(daemonID)
		log.Printf("computers: forgot %s (%d entries), asked by %s: %v", shortID(daemonID), len(result.Computers), askerOf(req), err)
		return result, err
	}
	defer func() {
		log.Printf("computers: removed %q, asked by %s", req.Computer, askerOf(req))
	}()
	m.mu.Lock()
	key, view, err := m.resolveLocked(req.Computer)
	if err != nil {
		m.mu.Unlock()
		return Result{}, err
	}
	if view.Direction == DirectionInbound {
		m.mu.Unlock()
		if _, err := m.opts.Auth.RevokeDevice(view.DeviceID); err != nil {
			return Result{}, err
		}
		return Result{Computer: &view}, nil
	}
	defer m.mu.Unlock()
	m.removeOutboundLocked(key)
	return Result{Computer: &view}, nil
}

// forget removes every entry for one computer: the one this computer dials
// and the key that computer uses to reach this one.
func (m *Manager) forget(daemonID string) (Result, error) {
	device := ""
	if len(daemonID) >= 16 {
		device = "computer-" + daemonID[:16]
	}
	m.mu.Lock()
	var removed, inbound []PeerView
	for _, view := range m.peersLocked() {
		switch {
		case view.Direction == DirectionOutbound && view.DaemonID == daemonID:
			m.removeOutboundLocked(outboundKey(view.DaemonID))
			removed = append(removed, view)
		case view.Direction == DirectionInbound && (view.DaemonID == daemonID || (device != "" && view.DeviceID == device)):
			inbound = append(inbound, view)
		}
	}
	m.mu.Unlock()
	for _, view := range inbound {
		if _, err := m.opts.Auth.RevokeDevice(view.DeviceID); err != nil {
			return Result{}, err
		}
		removed = append(removed, view)
	}
	return Result{Computers: removed}, nil
}

func (m *Manager) removeOutboundLocked(key string) {
	if cancel := m.loops[key]; cancel != nil {
		cancel()
		delete(m.loops, key)
	}
	if conn := m.conns[key]; conn != nil {
		conn.ws.Close()
	}
	delete(m.lastSeen, key)
	delete(m.state.Seen, key)
	kept := m.state.Peers[:0]
	for _, peer := range m.state.Peers {
		if outboundKey(peer.DaemonID) != key {
			kept = append(kept, peer)
		}
	}
	m.state.Peers = kept
	m.releaseLentLocked(key)
	// Its cards say what never arrived.
	for i, h := range m.state.Handoffs {
		if h.PeerKey == key && (h.State == StateQueued || h.State == StateSent) {
			m.state.Handoffs[i].State = StateFailed
		}
	}
	m.dropOutboxLocked(key)
}

// UnreachableError reports a computer none of whose addresses answered, so the
// HTTP layer can tell a bad gateway from a bad request without reading text.
type UnreachableError struct {
	Name  string
	Cause error
}

func (e *UnreachableError) Error() string {
	return fmt.Sprintf("could not reach %s: %v", e.Name, e.Cause)
}

func (e *UnreachableError) Unwrap() error { return e.Cause }

// Name is how this computer introduces itself to the others.
func (m *Manager) Name() string { return m.name() }

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func askerOf(req Request) string {
	if strings.TrimSpace(req.Asker) == "" {
		return "an unnamed caller"
	}
	return req.Asker
}

// releaseLentLocked ends a removed computer's hold on the Workers it started
// here: they keep running as this computer's plain Sessions, which the person
// can use or close, and what they did that never reached it is dropped.
func (m *Manager) releaseLentLocked(key string) {
	for id, record := range m.state.Lent {
		if record.PeerKey == key {
			log.Printf("computers: Worker %s (Session %s) no longer belongs to the removed computer; it keeps running here", id, record.Session)
			delete(m.state.Lent, id)
		}
	}
	kept := m.state.Facts[:0]
	for _, fact := range m.state.Facts {
		if fact.PeerKey != key {
			kept = append(kept, fact)
		}
	}
	m.state.Facts = kept
}
