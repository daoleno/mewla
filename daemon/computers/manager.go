package computers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/daoleno/mewla/daemon/actor"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/gorilla/websocket"
)

// Timings, shortened by tests.
var (
	sendTick  = 5 * time.Second
	redialMin = 2 * time.Second
)

// redialMax is the most a redial delay grows to, in redialMin: 8 s.
const redialMax = 4

const maxFrameBytes = 1 << 20

type Options struct {
	StateDir string
	Auth     *auth.Manager
	Version  string
	// Name is how this computer introduces itself; the hostname by default.
	Name string
	// Addresses lists the URLs other computers may use to reach this one.
	Addresses func() []string
	Caps      func() Caps
	// OpenRequests counts the requests on this computer that wait for the
	// person; the other computers show it ("1 needs you"). Nil means this
	// computer does not report one.
	OpenRequests func() int
	// NoComputers: a daemon started for tests, which never pairs with,
	// dials or lets in another computer (also MEWLA_NO_COMPUTERS).
	NoComputers bool
	// OnChange is called, outside the Manager's lock, when what PeerViews
	// show changes: a channel opens or closes, a computer reports new caps or
	// a new open-request count, a peer is added or removed.
	OnChange func()
	// Load is this computer's resource use, as its own sampler last
	// measured it; the computers that may use it show it (load.go).
	Load func() (Load, bool)
	// Direct is this computer's transport key pin and the "ip:port" it
	// listens on, for other computers on its local network. Nil, or no
	// address: it is not reached that way.
	Direct func() (pin string, addresses []string)
	// Notify tells the person on their phone (signin.go: a computer this
	// one signed in to the account). Nil tells no one.
	Notify func(title, body string)
}

type Manager struct {
	opts Options
	dir  string
	// starting holds the spawns under way here, by owner and spawn key.
	starting map[string]chan struct{}

	mu       sync.Mutex
	state    persisted
	conns    map[string]*peerConn
	hellos   map[string]Hello
	lastSeen map[string]time.Time
	lastErr  map[string]string
	// drops is when each computer's channel ended lately (linkDropWindow).
	drops map[string][]time.Time
	// addrTrouble (kept in state) is when each address of a computer last failed to dial or
	// its channel ended, by peer key then URL (linkDropWindow): dialing tries
	// the address with the least trouble first.
	addrTrouble map[string]map[string][]time.Time
	// turned is when a channel was last let go on purpose for one on another
	// address (choose.go).
	turned map[string]time.Time
	// laneDoor bounds the lanes being opened by callers not yet proven.
	laneDoor chan struct{}
	// dialsLanes: this computer may open a lane (mayDialLANs).
	dialsLanes bool
	// loads is what each computer in use last said of its load (load.go).
	loads  map[string]Load
	loops  map[string]context.CancelFunc
	runCtx context.Context
	// handlers serve calls from the other computers, by method (rpc.go).
	handlers map[string]CallHandler
	// approvals connect held approvals to their Workers' owners.
	approvals ApprovalHooks
	// sessionHooks say more of a lent Session than the watcher (lent.go).
	sessionHooks *SessionHooks
	// lentCalls are the calls under way per lent Worker (HandleLent).
	lentCalls map[string]map[*lentCall]bool
	// contextMu is held while brief folders here are looked over and removed.
	contextMu sync.Mutex
	// here is this computer's Sessions, for which brief folders they use.
	here briefSessions
	// sess runs Workers across computers (sessions.go); nil until Bind.
	sess *sessions
	// snapshots is the last turn each lent Session's owner reported, for the
	// watcher while the owner cannot be asked (ledger.go).
	snapMu    sync.Mutex
	snapshots map[string]watcher.TurnSnapshot
	// signIn is this computer's sign-in started for another computer to
	// approve (signin.go).
	signIn signIns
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
	calls  map[string]*pendingCall
	// serving are the calls under way here for the other side, by call id.
	serving map[string]servedCall
	// seen are the calls that came by lane, should they be asked again.
	seen  laneCalls
	slots callSlots
	// served counts the calls being served; the channel's end waits for them.
	served sync.WaitGroup
	// takesParts: the other computer takes large frames in parts (bulk.go).
	takesParts bool
	bulk       *bulkFlow
	// arrived counts parts not yet told to the other side ("got").
	arrived atomic.Int64
	tellGot chan struct{}
	// pinged is when the oldest ping without an answer left, heard when
	// anything last came in (Unix nanoseconds; pinged 0: none waits).
	pinged atomic.Int64
	heard  atomic.Int64
	// pace is how long the pings took lately (choose.go), move the channel
	// being opened elsewhere to take this one's place.
	pace pace
	move atomic.Pointer[move]
	// name is this computer's own name for the channel, said what the other
	// one said on it of its local network (direct.go).
	name string
	said atomic.Pointer[Direct]
	// ctx ends with the channel. lanePtr is its direct lane, if any
	// (direct.go); lane marks a connection that is one, ponged counts the
	// pings it answered.
	ctx     context.Context
	lanePtr atomic.Pointer[peerConn]
	lane    bool
	ponged  atomic.Int64
	// retired is set when this computer closes the channel on purpose (a
	// newer channel replaced it, or the person chose another address): its
	// end says nothing about the link.
	retired atomic.Bool
}

// pendingCall is a call this computer waits for, and the connection it went by.
type pendingCall struct {
	ctx     context.Context
	call    *call
	via     *peerConn
	waiting chan answer
}

// servedCall is a call under way here: what ends its answer when its caller
// stops waiting ("cancel"), and the connection it came by.
type servedCall struct {
	stop   context.CancelFunc
	method string
	via    *peerConn
}

// underWay counts the calls in both directions, and the commands among them.
// Those that only wait for news are left out (waitsForNews).
func (c *peerConn) underWay() (calls, commands int) {
	c.callMu.Lock()
	defer c.callMu.Unlock()
	count := func(method string) {
		if !waitsForNews[method] {
			calls++
		}
		if method == methodRun {
			commands++
		}
	}
	for _, pending := range c.calls {
		count(pending.call.Method)
	}
	for _, served := range c.serving {
		count(served.method)
	}
	return calls, commands
}

func newPeerConn(ws *websocket.Conn, url string) *peerConn {
	return &peerConn{ws: ws, url: url, wake: make(chan struct{}, 1), closed: make(chan struct{}),
		calls: map[string]*pendingCall{}, serving: map[string]servedCall{}, name: newNonce(), bulk: newBulkFlow(), tellGot: make(chan struct{}, 1)}
}

func (c *peerConn) write(f frame) error {
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return c.writeRaw(context.Background(), websocket.TextMessage, raw)
}

// writeRaw writes one message, unless ctx ended while it waited its turn.
func (c *peerConn) writeRaw(ctx context.Context, kind int, message []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.writeLocked(kind, message)
}

func (c *peerConn) writeLocked(kind int, message []byte) error {
	_ = c.ws.SetWriteDeadline(time.Now().Add(writeWait))
	return c.ws.WriteMessage(kind, message)
}

// A channel can stay open and carry nothing back: a path that swallows what
// it is given, a computer that hangs. The websocket ping says so, since the
// other side's read loop answers it. Without an answer for quietAfter the
// computer is not called online; the channel is closed and dialed again once
// nothing at all came in for renewAfter, or, while something still does (a
// computer that predates parts, sending a long queue), after renewBusyAfter.
// A lossy link stalls for 10-20 s and comes back (see writeWait), so the
// first two are longer than that.
var (
	quietAfter     = 25 * time.Second
	renewAfter     = 45 * time.Second
	renewBusyAfter = 2 * time.Minute
	stoodStill     = 5 * time.Second
)

// unanswered is how long the oldest ping has waited for its answer.
func (c *peerConn) unanswered(now time.Time) time.Duration {
	if at := c.pinged.Load(); at != 0 {
		return now.Sub(time.Unix(0, at))
	}
	return 0
}

// pingWithin asks for an answer. The ping carries when it left and its answer
// brings that back, so a late answer is not taken for one to a later ping.
func (c *peerConn) pingWithin(d time.Duration) error {
	now := time.Now()
	c.pinged.CompareAndSwap(0, now.UnixNano())
	return c.ws.WriteControl(websocket.PingMessage, []byte(strconv.FormatInt(now.UnixNano(), 10)), now.Add(d))
}

func (c *peerConn) pong(sent string) {
	now := time.Now()
	c.heard.Store(now.UnixNano())
	at, err := strconv.ParseInt(sent, 10, 64)
	if err != nil {
		return // no answer to a ping of ours
	}
	c.pace.took(now.Sub(time.Unix(0, at)), now)
	if oldest := c.pinged.Load(); oldest <= at {
		c.pinged.CompareAndSwap(oldest, 0)
	}
}

func (c *peerConn) quiet(now time.Time) bool { return c.unanswered(now) >= quietAfter }

func (c *peerConn) needsRenewal(now time.Time) bool {
	waited := c.unanswered(now)
	return waited >= renewBusyAfter || waited >= renewAfter && now.Sub(time.Unix(0, c.heard.Load())) >= renewAfter
}

// read is the next frame of the channel; false when the message was a part of
// one still under way.
func (c *peerConn) read(parts partials) (frame, bool, error) {
	var incoming frame
	kind, reader, err := c.ws.NextReader()
	if err != nil {
		return incoming, false, err
	}
	raw, err := io.ReadAll(heardReader{reader, c})
	if err != nil {
		return incoming, false, err
	}
	if kind == websocket.BinaryMessage {
		whole, counts, err := parts.add(raw)
		if err != nil {
			return incoming, false, err
		}
		if counts {
			c.arrived.Add(1)
			select {
			case c.tellGot <- struct{}{}:
			default:
			}
		}
		if whole == nil {
			return incoming, false, nil
		}
		raw = whole
	}
	if err := json.Unmarshal(raw, &incoming); err != nil {
		return incoming, false, err
	}
	return incoming, true, nil
}

// heardReader notes that bytes came in, also in the middle of a long message.
type heardReader struct {
	io.Reader
	conn *peerConn
}

func (r heardReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.conn.heard.Store(time.Now().UnixNano())
	}
	return n, err
}

// gotLoop tells the other side which parts arrived. It is not the read loop
// that does: two read loops waiting to write would stop both ends.
func (c *peerConn) gotLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.tellGot:
		}
		if n := c.arrived.Swap(0); n > 0 {
			if err := c.write(frame{Type: "got", Got: int(n)}); err != nil {
				c.ws.Close()
				return
			}
		}
	}
}

// writeWait is how long one frame may take to leave. A write that times out
// ends the channel (the socket is unusable after it), so it covers a lossy
// link's stalls: on 12-11 the path to two Macs lost 60% of its packets at
// peak hours, TCP backed off for 10-20 s at a time, and a 15 s deadline
// ended the channel every half minute, with every call on it.
var writeWait = 60 * time.Second

// linkDropWindow is how far back the drops a computer is told by reach.
const linkDropWindow = 10 * time.Minute

// redialWait is how long a call waits for a channel that just dropped to
// come back (a redial takes 2-8 s) before it says the computer is offline.
var redialWait = 15 * time.Second

// dropsLocked counts key's channel ends within linkDropWindow before now.
func (m *Manager) dropsLocked(key string, now time.Time) int {
	kept := m.drops[key][:0]
	for _, at := range m.drops[key] {
		if now.Sub(at) < linkDropWindow {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		delete(m.drops, key)
	} else {
		m.drops[key] = kept
	}
	return len(kept)
}

// connAfterRedial is key's live channel; when it has none because it
// dropped moments ago, it waits up to redialWait (within ctx) for the
// redial instead of failing what would have worked seconds later.
func (m *Manager) connAfterRedial(ctx context.Context, key string) *peerConn {
	m.mu.Lock()
	conn := m.conns[key]
	if conn != nil && conn.move.Load() != nil {
		conn = nil // its place is being taken by a better one
	}
	recent := false
	if n := len(m.drops[key]); n > 0 {
		recent = time.Since(m.drops[key][n-1]) < time.Minute
	}
	recent = recent || time.Since(m.turned[key]) < time.Minute || conn == nil && m.conns[key] != nil
	m.mu.Unlock()
	if conn != nil || !recent {
		return conn
	}
	deadline := time.NewTimer(redialWait)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-deadline.C:
			return nil
		case <-tick.C:
			m.mu.Lock()
			conn = m.conns[key]
			m.mu.Unlock()
			if conn != nil && conn.move.Load() == nil {
				return conn
			}
		}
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
		lastSeen: map[string]time.Time{}, lastErr: map[string]string{}, drops: map[string][]time.Time{}, loads: map[string]Load{},
		loops:  map[string]context.CancelFunc{},
		turned: map[string]time.Time{}, laneDoor: make(chan struct{}, 8), dialsLanes: mayDialLANs,
	}
	for key, seen := range m.state.Seen {
		m.lastSeen[key] = seen.At
	}
	m.unsubscribe = opts.Auth.SubscribeRevocations(m.forgetInbound)
	m.SetHandler(methodSignIn, m.serveSignIn)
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
	ticker := time.NewTicker(disownSweep)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				m.closeDisowned(now)
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			m.collectContext(time.Now())
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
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
	if m.runCtx == nil || m.computersOff() {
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
	down := false
	for ctx.Err() == nil {
		m.mu.Lock()
		peer, ok := m.outboundPeerLocked(daemonID)
		m.mu.Unlock()
		if !ok {
			return
		}
		peer.URLs = m.dialOrder(key, peer.URLs)
		ws, remote, url, err := dial(ctx, peer, m.helloFor(key), m.opts.Auth, func(failed string) { m.noteAddrTrouble(key, failed) })
		if err != nil {
			if !down {
				down = true
				logger.Warn("computer link is down, redialing", applog.Computer(peer.Name), applog.Err(err))
			}
			m.setError(key, err)
			if !sleepCtx(ctx, backoff) {
				return
			}
			// A computer away (asleep, rebooting) is dialed again every few
			// seconds: a relay refuses a route that is not connected in one
			// round trip, and a backoff grown to a minute kept the link down
			// that long after the computer answered again.
			if backoff < redialMax*redialMin {
				backoff *= 2
			}
			continue
		}
		if down {
			down = false
			logger.Info("computer link is back", applog.Computer(peer.Name), slog.String("addr", url))
		}
		backoff = redialMin
		m.learnAddresses(daemonID, remote.Addresses)
		for {
			conn := newPeerConn(ws, url)
			m.serve(ctx, key, conn, remote)
			next := conn.move.Load()
			if next == nil {
				break
			}
			// Another address is being opened, or already is, in its place.
			<-next.done
			if next.ws == nil {
				break
			}
			ws, remote, url = next.ws, next.remote, next.url
			m.learnAddresses(daemonID, remote.Addresses)
		}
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
	if m.computersOff() {
		_ = conn.write(frame{Type: "error", Error: ErrNoComputers.Error()})
		ws.Close()
		return
	}
	if first.Hello.Protocol != ProtocolVersion {
		_ = conn.write(frame{Type: "error", Error: versionMismatch(ProtocolVersion, m.opts.Version).Error()})
		ws.Close()
		return
	}
	// The dialling computer proves the identity its device id names; that
	// proven id, never the one its hello states, is the computer's id here.
	daemonID, proven := auth.VerifyComputerBinding(first.Hello.DaemonPublicKey, m.opts.Auth.DaemonID(), device.ID, device.PublicKeyHex, first.Hello.Binding)
	if !proven || m.opts.Auth.PinComputerIdentity(device.ID, daemonID, first.Hello.DaemonPublicKey) != nil {
		_ = conn.write(frame{Type: "error", Error: "this computer did not prove its identity; add it again"})
		ws.Close()
		return
	}
	first.Hello.DaemonID = daemonID
	hello := m.helloFor(inboundKey(device.ID))
	// Signed over the nonce the dialler chose and the identity it proved: a
	// recorded answer is no use, and neither is one relayed by another
	// computer paired with both (re-review N3).
	if len(normalizeNonce(first.Hello.Nonce)) != 32 {
		_ = conn.write(frame{Type: "error", Error: "the hello has no nonce"})
		ws.Close()
		return
	}
	assertion, err := m.opts.Auth.CreateChallengeAssertionFor(auth.ComputerHelloPurpose, helloChallenge(first.Hello.Nonce, daemonID))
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
	caps.Rules, caps.RulesBy = m.Rules(), m.RulesBy()
	return Hello{
		Protocol:     ProtocolVersion,
		Version:      m.opts.Version,
		Name:         m.name(),
		DaemonID:     m.opts.Auth.DaemonID(),
		Caps:         caps,
		OpenRequests: m.openRequests(),
		SpawnKeys:    true,
		Parts:        true,
		Shares:       m.shares(),
		Addresses:    m.ownAddresses(),
	}
}

// shares: this computer gives the owner of a Worker it runs the Worker's
// thread and terminal (lent.go).
func (m *Manager) shares() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessionHooks != nil
}

func (m *Manager) ownAddresses() []string {
	if m.opts.Addresses == nil {
		return nil
	}
	return usableURLs(m.opts.Addresses())
}

// helloFor is the hello for the computer behind key: whether the person
// allowed it here rides along, so the other side can say it too. A computer
// the person has not let use this one learns only who this is (name, version,
// OS): what this computer offers, its rules and its open requests are for a
// computer that may use it.
func (m *Manager) helloFor(key string) Hello {
	hello := m.hello()
	m.mu.Lock()
	hello.AllowsYou = m.allowedLocked(m.peerDaemonIDLocked(key))
	m.mu.Unlock()
	if !hello.AllowsYou {
		hello.Caps = Caps{OS: hello.Caps.OS, Arch: hello.Caps.Arch, Distro: hello.Caps.Distro}
		hello.OpenRequests = nil
	}
	return hello
}

// helloOn is helloFor said on a live channel: also where this computer is on
// its local network, for a lane that belongs to this channel.
func (m *Manager) helloOn(key string, conn *peerConn) Hello {
	hello := m.helloFor(key)
	m.mu.Lock()
	peerID, _ := m.peerIdentityLocked(key)
	m.mu.Unlock()
	hello.Direct = m.directFor(peerID, conn.name)
	return hello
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
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	conn.ctx = ctx
	m.mu.Lock()
	if old := m.conns[key]; old != nil {
		old.retired.Store(true)
		old.ws.Close()
	}
	conn.takesParts = remote.Parts
	conn.heard.Store(time.Now().UnixNano())
	m.conns[key] = conn
	m.hellos[key] = remote
	name := m.peerNameLocked(key)
	m.lastSeen[key] = time.Now().UTC()
	delete(m.lastErr, key)
	if conn.url != "" {
		if m.state.Using == nil {
			m.state.Using = map[string]string{}
		}
		m.state.Using[key] = conn.url
	}
	m.saveSeenLocked(key)
	m.mu.Unlock()
	// Which address a channel rides (tailnet, LAN or relay) is what a delivery proof and a flapping link turn on.
	address := conn.url
	if address == "" {
		address = "inbound"
	}
	logger.Info("computer channel opened", applog.Computer(name), "address", address)
	m.changed()
	// Closing the socket is what unblocks the read below. When this computer
	// stops (a restart, an update) it says so first, so the other end does
	// not count a link drop against the address.
	stopClose := context.AfterFunc(ctx, func() {
		if parent.Err() != nil {
			_ = conn.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, "stopping"), time.Now().Add(time.Second))
		}
		conn.ws.Close()
	})
	defer stopClose()
	var workers sync.WaitGroup
	opened := time.Now()
	var readErr error
	defer func() {
		logger.Info("computer channel closed", applog.Computer(name), slog.Duration("lasted", time.Since(opened).Round(time.Second)), applog.Err(readErr))
		cancel()
		conn.ws.Close()
		close(conn.closed)
		if lane := conn.lane_(); lane != nil {
			<-lane.closed // it ends with ctx, and brings no call after this
		}
		workers.Wait()
		// A call that ignores its ended context does not hold the channel's
		// end: its answer has nowhere to go, and the computer is offline now.
		waitAtMost(&conn.served, callDrain)
		m.mu.Lock()
		if m.conns[key] == conn {
			delete(m.conns, key)
			// A channel either end ended on purpose is no trouble of the link:
			// counted, a restart of either daemon made a good address look as bad
			// as a lossy one, and the tie went back to the lossy one.
			if parent.Err() == nil && !conn.retired.Load() && !websocket.IsCloseError(readErr, websocket.CloseGoingAway) {
				m.drops[key] = append(m.drops[key], time.Now())
				m.dropsLocked(key, time.Now())
				delete(m.state.Using, key)
				m.noteAddrTroubleLocked(key, conn.url)
			}
		}
		m.lastSeen[key] = time.Unix(0, conn.heard.Load()).UTC()
		m.saveSeenLocked(key)
		quiet := m.lastSeen[key]
		m.mu.Unlock()
		m.markRemoteQuiet(key, quiet)
		m.changed()
	}()

	workers.Add(1)
	go func() {
		defer workers.Done()
		m.sendLoop(ctx, key, conn)
	}()
	workers.Add(1)
	go func() {
		defer workers.Done()
		m.loadLoop(ctx, key)
	}()
	// The owner of Workers here hears first what they did while it could not
	// be told, in order, then how they are now; Workers of this computer
	// there are heard from again.
	workers.Add(1)
	go func() {
		defer workers.Done()
		m.factLoop(ctx, key)
	}()
	workers.Add(1)
	go func() {
		defer workers.Done()
		conn.gotLoop(ctx)
	}()
	workers.Add(2)
	go func() {
		defer workers.Done()
		m.chooseLoop(ctx, key, conn)
	}()
	go func() {
		defer workers.Done()
		m.laneLoop(ctx, key, conn)
	}()
	conn.ws.SetPongHandler(func(sent string) error {
		if conn.quiet(time.Now()) {
			defer m.changed()
		}
		conn.pong(sent)
		_ = conn.ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		return nil
	})
	readErr = m.readFrames(ctx, key, conn, conn)
}

// readFrames takes what the other computer sends over via, which is channel
// itself or its lane, until via ends. Calls belong to the channel: one that
// came by lane outlives it.
func (m *Manager) readFrames(ctx context.Context, key string, channel, via *peerConn) error {
	parts := partials{}
	for {
		_ = via.ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		incoming, whole, err := via.read(parts)
		if err != nil {
			return err
		}
		if !whole {
			continue
		}
		m.mu.Lock()
		m.lastSeen[key] = time.Now().UTC()
		m.mu.Unlock()
		switch incoming.Type {
		case "call":
			if incoming.Call == nil {
				continue
			}
			// The read loop never waits for a slot: answers, cancels and
			// pings come through it too.
			id := incoming.Call.ID
			callCtx, stop := context.WithCancel(ctx)
			channel.callMu.Lock()
			var known *answer
			first := true
			if via != channel || incoming.Call.Again {
				first, known = channel.seen.first(id, incoming.Call.Again, time.Now())
			}
			busy := first && len(channel.serving) >= maxConcurrentCalls+maxWaitingCalls
			switch {
			case busy:
				channel.seen.never(id) // it never started here
			case first:
				channel.serving[id] = servedCall{stop: stop, method: incoming.Call.Method, via: via}
			default:
				// Asked again after the lane it came by died: from now on its
				// answer goes the way it was asked last.
				if served, ok := channel.serving[id]; ok {
					served.via = via
					channel.serving[id] = served
				}
			}
			channel.callMu.Unlock()
			if !first {
				stop()
				if known != nil {
					go channel.send(ctx, frame{Type: "answer", Answer: known})
				}
				continue
			}
			channel.served.Add(1)
			go func(incoming call) {
				defer channel.served.Done()
				defer stop()
				if busy {
					_ = via.write(frame{Type: "answer", Answer: &answer{ID: id, Code: codeBusy, Error: m.name() + " has too many requests under way; ask again later"}})
					return
				}
				defer func() {
					channel.callMu.Lock()
					delete(channel.serving, id)
					channel.seen.done(id, nil, false, time.Now()) // it got no turn
					channel.callMu.Unlock()
				}()
				if !channel.slots.acquire(callCtx) {
					return
				}
				defer channel.slots.release()
				m.serveCall(ctx, callCtx, key, channel, incoming)
			}(*incoming.Call)
		case "cancel":
			channel.callMu.Lock()
			served, ok := channel.serving[incoming.Cancel]
			channel.callMu.Unlock()
			if ok {
				served.stop()
			}
		case "got":
			via.bulk.got(incoming.Got, time.Now())
		case "answer":
			if incoming.Answer != nil {
				channel.takeAnswer(*incoming.Answer)
			}
		case "hello":
			// A later hello only brings new caps; who is at the other end
			// was settled by the first.
			if incoming.Hello != nil && via == channel {
				channel.said.Store(m.checkedDirect(key, incoming.Hello.Direct))
				m.mu.Lock()
				moved := false
				if hello, ok := m.hellos[key]; ok {
					moved = !reflect.DeepEqual(hello.Caps, incoming.Hello.Caps) || !sameCount(hello.OpenRequests, incoming.Hello.OpenRequests) || hello.AllowsYou != incoming.Hello.AllowsYou
					hello.AllowsYou = incoming.Hello.AllowsYou
					hello.Caps = incoming.Hello.Caps
					hello.OpenRequests = incoming.Hello.OpenRequests
					m.hellos[key] = hello
				}
				m.mu.Unlock()
				if daemonID, outbound := strings.CutPrefix(key, "out:"); outbound {
					m.learnAddresses(daemonID, incoming.Hello.Addresses)
				}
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
	sentAddresses := m.ownAddresses()
	// Where it is on its local network is said on the open channel only: a lane
	// belongs to this one.
	var sentDirect []string
	if hello := m.helloOn(key, conn); hello.Direct != nil {
		if err := conn.write(frame{Type: "hello", Hello: &hello}); err != nil {
			conn.ws.Close()
			return
		}
		sentDirect = hello.Direct.addresses()
	}
	// The open-request count is told as soon as it moves (checked every
	// tick); it rides a hello with the caps last sent.
	sentCount := m.openRequests()
	sentAllows := false
	wasQuiet, ticked := false, time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-conn.wake:
		case <-ticker.C:
			pings++
			now := time.Now()
			// A tick that comes late: this computer itself stood still, and what
			// came in meanwhile is not read yet. The next tick judges the link.
			stood := now.Sub(ticked) > sendTick+stoodStill
			ticked = now
			if !stood && conn.needsRenewal(now) {
				logger.Warn("a computer's link is open but answers nothing; opening it anew", applog.Computer(m.PeerName(key)), slog.Duration("unanswered", conn.unanswered(now).Round(time.Second)))
				conn.ws.Close()
				return
			}
			if quiet := conn.quiet(now); quiet != wasQuiet {
				wasQuiet = quiet
				// Its Workers' chats say since when, not only once the link is given up.
				var since time.Time
				if quiet {
					since = time.Unix(0, conn.heard.Load()).UTC()
				}
				m.markRemoteQuiet(key, since)
				m.changed()
			}
			if pings%2 == 0 || conn.pace.doubted(now) {
				// The library lets a ping go out beside the writer, so it
				// does not wait behind what is being written.
				if err := conn.pingWithin(writeWait); err != nil {
					logger.Info("a ping to a computer could not be written; the channel ends", applog.Err(err))
					conn.ws.Close()
					return
				}
			}
			if pings%6 != 0 && !sameCount(m.openRequests(), sentCount) {
				hello := m.helloOn(key, conn)
				if err := conn.write(frame{Type: "hello", Hello: &hello}); err != nil {
					logger.Info("a hello to a computer could not be written; the channel ends", applog.Err(err))
					conn.ws.Close()
					return
				}
				sentCaps, sentCount = hello.Caps, hello.OpenRequests
			}
			if pings%6 == 0 {
				if hello := m.helloOn(key, conn); !reflect.DeepEqual(hello.Caps, sentCaps) || !sameCount(hello.OpenRequests, sentCount) || hello.AllowsYou != sentAllows || !slices.Equal(hello.Addresses, sentAddresses) || !slices.Equal(hello.Direct.addresses(), sentDirect) {
					if err := conn.write(frame{Type: "hello", Hello: &hello}); err != nil {
						logger.Info("a hello to a computer could not be written; the channel ends", applog.Err(err))
						conn.ws.Close()
						return
					}
					sentCaps = hello.Caps
					sentCount = hello.OpenRequests
					sentAllows = hello.AllowsYou
					sentAddresses = hello.Addresses
					sentDirect = hello.Direct.addresses()
				}
			}
		}
	}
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
	record := seenRecord{At: m.lastSeen[key], DaemonID: m.peerDaemonIDLocked(key)}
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
		logger.Error("computers state was not saved", applog.Err(err))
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

// forgetInbound drops a revoked computer: its channel, what it holds here, and
// the channel this computer dials to it. One that paired again with a new key
// only loses what its old key held.
func (m *Manager) forgetInbound(deviceID string) {
	key := inboundKey(deviceID)
	m.mu.Lock()
	defer m.mu.Unlock()
	if conn := m.conns[key]; conn != nil {
		conn.ws.Close()
	}
	// Its Workers here stop being its own, also when it paired again with a
	// new key: whatever holds the new key starts afresh (review fix 1).
	m.releaseLentLocked(func(of string) bool { return of == key })
	m.dropYesLocked(strings.TrimPrefix(deviceID, "computer-"))
	if !m.knownKeyLocked(key) {
		// Revoked, not paired again: this computer does not dial it any more
		// either, or what it asked over that channel would run on.
		for _, peer := range slices.Clone(m.state.Peers) {
			if len(peer.DaemonID) >= 16 && deviceID == "computer-"+peer.DaemonID[:16] {
				m.removeOutboundLocked(outboundKey(peer.DaemonID), actor.Actor{})
			}
		}
		delete(m.lastSeen, key)
		delete(m.state.Seen, key)
	}
	m.saveLocked()
}

// peers lists every computer this one can message.
func (m *Manager) peersLocked() []PeerView {
	var views []PeerView
	for _, peer := range m.state.Peers {
		key := outboundKey(peer.DaemonID)
		view := PeerView{Name: peer.Name, DaemonID: peer.DaemonID, Direction: DirectionOutbound, added: peer.AddedAt, AddedBy: peer.AddedBy}
		m.fillLiveLocked(key, &view)
		views = append(views, view)
	}
	for _, device := range m.opts.Auth.ListDevices() {
		if device.Kind != auth.DeviceKindComputer {
			continue
		}
		key := inboundKey(device.ID)
		view := PeerView{Name: device.Name, DeviceID: device.ID, DaemonID: device.DaemonID, Direction: DirectionInbound, added: device.AddedAt, AddedBy: device.PairedBy}
		if !device.LastSeenAt.IsZero() {
			seen := device.LastSeenAt
			view.LastSeen = &seen
		}
		m.fillLiveLocked(key, &view)
		views = append(views, view)
	}
	sort.SliceStable(views, func(i, j int) bool { return strings.ToLower(views[i].Name) < strings.ToLower(views[j].Name) })
	markReplaced(views)
	return views
}

// markReplaced marks an offline entry that another entry of the same name
// and system took over: that one was paired after this one was last heard
// from, so it is the same computer under a new identity. Two live computers
// of one name are both kept (a test daemon beside the real one); resolving
// that name then asks for an id.
func markReplaced(views []PeerView) {
	for i := range views {
		old := &views[i]
		if old.Online {
			continue
		}
		last := old.added
		if old.LastSeen != nil && old.LastSeen.After(last) {
			last = *old.LastSeen
		}
		for j := range views {
			newer := views[j]
			if i == j || !strings.EqualFold(newer.Name, old.Name) || newer.added.IsZero() || !newer.added.After(last) {
				continue
			}
			if newer.DaemonID != "" && newer.DaemonID == old.DaemonID {
				continue
			}
			if old.Caps != nil && newer.Caps != nil && old.Caps.OS != newer.Caps.OS {
				continue
			}
			old.ReplacedBy = shortID(newer.DaemonID + newer.DeviceID)
			break
		}
	}
}

// listed leaves out replaced identities unless all are asked for.
func listed(views []PeerView, all bool) []PeerView {
	if all {
		return views
	}
	out := views[:0:0]
	for _, view := range views {
		if view.ReplacedBy == "" {
			out = append(out, view)
		}
	}
	return out
}

func (m *Manager) fillLiveLocked(key string, view *PeerView) {
	if conn := m.conns[key]; conn != nil {
		view.NotAnswering = conn.quiet(time.Now())
		view.Online = !view.NotAnswering
		view.URL = conn.url
		if lane := conn.lane_(); lane != nil && lane.ponged.Load() >= int64(laneTries) {
			view.Direct = lane.url
		}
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

	}

	if seen, ok := m.lastSeen[key]; ok {
		seenCopy := seen
		view.LastSeen = &seenCopy
	}
	view.LastError = m.lastErr[key]
	if !view.AddedBy.IsZero() && !view.added.IsZero() {
		added := view.added
		view.AddedAt = &added
	}
	view.Allowed = m.allowedLocked(view.DaemonID)
	if view.Allowed {
		if record := m.state.Allowed[view.DaemonID]; !record.Session.IsZero() {
			at := record.At
			view.AllowedBy, view.AllowedAt = record.Session, &at
		}
	}
	if hello, ok := m.hellos[key]; ok && view.Online {
		there := hello.AllowsYou
		view.AllowedThere = &there
	}
	if load, ok := m.loads[key]; ok && view.Online {
		view.Load = &load
	}
	view.Drops = m.dropsLocked(key, time.Now())
}

// linkedBothWaysLocked is the id of the one computer that name, or the start of
// its id, stands for when it is listed twice: it dials here and is dialed.
func (m *Manager) linkedBothWaysLocked(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	matches := func(match func(PeerView) bool) (id string, count int) {
		for _, view := range m.peersLocked() {
			if !match(view) {
				continue
			}
			if count++; count > 1 && view.DaemonID != id {
				return "", count
			}
			id = view.DaemonID
		}
		return id, count
	}
	id, count := matches(func(view PeerView) bool { return strings.ToLower(view.Name) == lower })
	if count == 0 && lower != "" {
		id, count = matches(func(view PeerView) bool {
			return strings.HasPrefix(strings.ToLower(view.Name), lower) || len(lower) >= 6 && strings.HasPrefix(view.DaemonID, lower)
		})
	}
	if count < 2 {
		return ""
	}
	return id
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
	if daemonID := m.linkedBothWaysLocked(name); daemonID != "" {
		view, err := m.viewByDaemonIDLocked(daemonID)
		return keyOf(view), view, err
	}
	lower := strings.ToLower(name)
	// A full id names one computer whatever the names say (review fix 4).
	if len(lower) == 64 && isHex(lower) {
		view, err := m.viewByDaemonIDLocked(lower)
		if err != nil {
			return "", PeerView{}, err
		}
		return keyOf(view), view, nil
	}
	// One name can stand for more than one entry: an identity the computer
	// replaced, or two daemons of one name (a test daemon beside the real
	// one). Only an id tells them apart; neither being online nor being newer
	// picks one, since the wrong one would get the Worker, the file or the
	// command.
	var exact []PeerView
	for _, view := range views {
		if strings.ToLower(view.Name) == lower {
			exact = append(exact, view)
		}
	}
	if len(exact) == 1 {
		return keyOf(exact[0]), exact[0], nil
	}
	if len(exact) > 1 {
		ids := make([]string, 0, len(exact))
		for _, view := range exact {
			id := shortID(view.DaemonID)
			if id == "" {
				id = view.DeviceID
			}
			if view.ReplacedBy != "" {
				id += " (replaced, remove it)"
			}
			ids = append(ids, id)
		}
		return "", PeerView{}, fmt.Errorf("more than one computer is named %q (%s); name it by the start of its id, or remove the one you no longer use (mewla computers remove <id>)", name, strings.Join(ids, ", "))
	}
	var prefix []PeerView
	for _, view := range views {
		if strings.HasPrefix(strings.ToLower(view.Name), lower) ||
			(len(lower) >= 6 && (strings.HasPrefix(view.DaemonID, lower) || strings.HasPrefix(view.DeviceID, lower) || strings.HasPrefix(view.DeviceID, "computer-"+lower))) {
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

// Handle serves the control socket and the app's admin routes.
func (m *Manager) Handle(ctx context.Context, req Request) (Result, error) {
	switch strings.TrimSpace(req.Action) {
	case "list", "":
		m.mu.Lock()
		defer m.mu.Unlock()
		rules := m.Rules()
		return Result{Computers: listed(m.peersLocked(), req.All), Rules: &rules, Removed: m.removedPeersLocked()}, nil
	case "send", "status":
		// The Brain-to-Brain messages are gone: another computer is reached
		// through its Workers, files and commands.
		return Result{}, fmt.Errorf("mewla computers %s is gone: start a Worker there (mewla worker spawn -computer %s), read its files (mewla computers read %s:<path>) or run a command (mewla computers run %s -- …)", req.Action, nameOr(req.Computer), nameOr(req.Computer), nameOr(req.Computer))
	case "invite", "add", "allow":
		if m.computersOff() {
			return Result{}, ErrNoComputers
		}
	}
	switch strings.TrimSpace(req.Action) {
	case "invite":
		return m.invite(req.By)
	case "add":
		return m.add(ctx, req)
	case "remove":
		return m.remove(req)
	case "read", "ls":
		return m.handleFile(ctx, req)
	case "rules":
		return m.handleRules(ctx, req)
	case "allow":
		return m.allow(req)
	case "prefer":
		return m.prefer(req)
	case "login":
		signedIn, err := m.SignInComputer(ctx, req.Computer, req.Name)
		if err != nil {
			return Result{}, err
		}
		return Result{SignIn: &signedIn}, nil
	case "run":
		out, err := m.RunCommand(ctx, req.Computer, RunRequest{Argv: req.Argv, Dir: req.Dir, Stdin: req.Stdin, Timeout: time.Duration(req.TimeoutSeconds) * time.Second})
		if err != nil {
			return Result{}, err
		}
		return Result{Run: &out}, nil
	}
	return Result{}, fmt.Errorf("unknown computers action %q", req.Action)
}

// invite issues a one-time invite another computer uses to pair with this
// one as a computer-kind device.
func (m *Manager) invite(by actor.Actor) (Result, error) {
	token, err := m.opts.Auth.IssuePairingTokenForKind(auth.DefaultPairingTTL, auth.DeviceKindComputer, by)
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
		lastErr = pair(pairCtx, base, invite, deviceID, m.name(), key, m.opts.Auth)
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
		DeviceID: deviceID, ClientSeedHex: seed, AddedAt: time.Now().UTC(), AddedBy: req.By,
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
	logger.Info("computer added", applog.Computer(peer.Name), "daemon", shortID(peer.DaemonID), "addr", reached, "asked_by", askerOf(req), "replaced", replaced)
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
		result, err := m.forget(daemonID, req.By)
		if err != nil {
			logger.Warn("computer could not be forgotten", "daemon", shortID(daemonID), "asked_by", askerOf(req), applog.Err(err))
		} else {
			logger.Info("computer forgotten", "daemon", shortID(daemonID), "count", len(result.Computers), "asked_by", askerOf(req))
		}
		return result, err
	}
	defer func() {
		logger.Info("computer removed", applog.Computer(req.Computer), "asked_by", askerOf(req))
	}()
	m.mu.Lock()
	if daemonID := m.linkedBothWaysLocked(req.Computer); daemonID != "" {
		view, _ := m.viewByDaemonIDLocked(daemonID)
		m.mu.Unlock()
		// Stopping with a computer ends it both ways.
		result, err := m.forget(daemonID, req.By)
		result.Computer = &view
		return result, err
	}
	key, view, err := m.resolveLocked(req.Computer)
	if err != nil {
		m.mu.Unlock()
		return Result{}, err
	}
	if view.Direction == DirectionInbound {
		m.mu.Unlock()
		if _, err := m.opts.Auth.RevokeDeviceBy(view.DeviceID, req.By); err != nil {
			return Result{}, err
		}
		return Result{Computer: &view}, nil
	}
	defer m.mu.Unlock()
	m.removeOutboundLocked(key, req.By)
	return Result{Computer: &view}, nil
}

// forget removes every entry for one computer: the one this computer dials
// and the key that computer uses to reach this one.
func (m *Manager) forget(daemonID string, by actor.Actor) (Result, error) {
	device := ""
	if len(daemonID) >= 16 {
		device = "computer-" + daemonID[:16]
	}
	m.mu.Lock()
	var removed, inbound []PeerView
	for _, view := range m.peersLocked() {
		switch {
		case view.Direction == DirectionOutbound && view.DaemonID == daemonID:
			m.removeOutboundLocked(outboundKey(view.DaemonID), by)
			removed = append(removed, view)
		case view.Direction == DirectionInbound && (view.DaemonID == daemonID || (device != "" && view.DeviceID == device)):
			inbound = append(inbound, view)
		}
	}
	m.mu.Unlock()
	for _, view := range inbound {
		if _, err := m.opts.Auth.RevokeDeviceBy(view.DeviceID, by); err != nil {
			return Result{}, err
		}
		removed = append(removed, view)
	}
	return Result{Computers: removed}, nil
}

func (m *Manager) removeOutboundLocked(key string, by actor.Actor) {
	if !by.IsZero() {
		for _, peer := range m.state.Peers {
			if outboundKey(peer.DaemonID) == key {
				m.state.Removed = append(m.state.Removed, RemovedPeer{Name: peer.Name, DaemonID: peer.DaemonID, RemovedAt: time.Now().UTC(), RemovedBy: by})
				if len(m.state.Removed) > removedKeep {
					m.state.Removed = m.state.Removed[len(m.state.Removed)-removedKeep:]
				}
			}
		}
	}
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
	m.releaseLentLocked(func(of string) bool { return of == key })
	m.dropYesLocked(strings.TrimPrefix(key, "out:"))
	m.saveLocked()
}

// removedPeersLocked is the computers Sessions removed, newest first, less any
// paired again since.
func (m *Manager) removedPeersLocked() []RemovedPeer {
	var out []RemovedPeer
	for i := len(m.state.Removed) - 1; i >= 0; i-- {
		removed := m.state.Removed[i]
		if removed.DaemonID != "" && slices.ContainsFunc(m.state.Peers, func(peer outboundPeer) bool { return peer.DaemonID == removed.DaemonID }) {
			continue
		}
		out = append(out, removed)
	}
	return out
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

// releaseLentLocked ends the hold of the computer whose keys of names, one
// that was removed or that the person lets work here no more, on the Workers
// it started here: they keep running as this computer's plain Sessions, which
// the person can use or close, what it reads of them now ends, and what they
// did that never reached it is dropped.
func (m *Manager) releaseLentLocked(of func(key string) bool) {
	for id, record := range m.state.Lent {
		if of(record.PeerKey) {
			logger.Info("Worker no longer belongs to the computer that started it; it keeps running here", applog.Computer(m.peerNameLocked(record.PeerKey)), applog.Session(record.Session), "worker", id)
			delete(m.state.Lent, id)
			if record.ContextDir != "" {
				// The Session runs on, with the folder its brief named.
				if m.state.LeftBriefs == nil {
					m.state.LeftBriefs = map[string]string{}
				}
				m.state.LeftBriefs[filepath.Dir(record.ContextDir)] = record.Session
			}
			for call := range m.lentCalls[id] {
				call.end()
			}
			go m.afterRelease(record)
		}
	}
	kept := m.state.Facts[:0]
	for _, fact := range m.state.Facts {
		if !of(fact.PeerKey) {
			kept = append(kept, fact)
		}
	}
	m.state.Facts = kept
}

func nameOr(computer string) string {
	if strings.TrimSpace(computer) == "" {
		return "<computer>"
	}
	return strings.TrimSpace(computer)
}

// callDrain is how long a channel that ended waits for its calls to finish.
var callDrain = 5 * time.Second

// waitAtMost waits for wg, or for d, whichever comes first.
func waitAtMost(wg *sync.WaitGroup, d time.Duration) {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		logger.Warn("a call still runs after its channel ended; not waiting for it")
	}
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return s != ""
}

func normalizeNonce(nonce string) string {
	nonce = strings.ToLower(strings.TrimSpace(nonce))
	if !isHex(nonce) {
		return ""
	}
	return nonce
}
