package computers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/link"
	"github.com/gorilla/websocket"
)

// Two computers on one local network also talk directly. Their channel (over
// the relay, or a tailnet) stays what it is: it says who the other one is,
// whether it is online, and ends everything when it ends. Beside it runs a
// lane: a second connection over the local network that carries calls and
// answers while it answers promptly. Without it everything crosses the
// channel, as before.
//
// Trust. Each computer says in its hello where it listens on its local network
// and the SHA-256 of its transport key (the pin the phone app uses too),
// signed with its identity key for this one other computer. The other checks
// that with the key it kept at pairing, never with one it is told now. It
// dials only TLS that shows that transport key; until it has, nothing about
// this computer has been sent. Inside, both sign the other's fresh nonce with
// their identity keys, so which of them dials does not matter and no secret is
// handed over beforehand. An address is only a hint: a wrong one fails. There
// is no fallback to plain HTTP; the fallback is the channel.

// DirectPath is the route of a lane on the daemon's listeners.
const DirectPath = "/computer/direct"

// Direct is where a computer can be reached on its local network.
type Direct struct {
	// Addresses are "ip:port", IPv4 of its local networks only.
	Addresses []string `json:"addresses,omitempty"`
	// Pin is the SHA-256 of its transport key (hex).
	Pin string `json:"pin,omitempty"`
	// Dials: it may dial the other one. A Mac does not: macOS asks the person
	// when a program first dials the local network, and nothing tells
	// beforehand whether it would.
	Dials     bool                  `json:"dials,omitempty"`
	Assertion *auth.ServerAssertion `json:"assertion,omitempty"`
}

// laneHello are the three messages that open a lane: who dials and its nonce;
// the answerer's nonce and its proof; the dialler's proof.
type laneHello struct {
	DaemonID  string                `json:"daemon_id,omitempty"`
	Nonce     string                `json:"nonce,omitempty"`
	Assertion *auth.ServerAssertion `json:"assertion,omitempty"`
}

var (
	// laneDoubt is how long a ping may wait before new calls take the channel,
	// laneDead before the lane is given up.
	laneDoubt = 600 * time.Millisecond
	laneDead  = 2 * time.Second
	laneBusy  = 500 * time.Millisecond // between pings while something crosses
	laneIdle  = 10 * time.Second       // and while nothing does
	// laneFresh is how lately a lane was heard to need no question first, and
	// laneAsk how long the first call after a quiet time waits for its answer.
	laneFresh = 2 * time.Second
	laneAsk   = time.Second
	// laneTries is how many pings in a row a new lane answers before it is used.
	laneTries = 3
	// laneRetry is the wait after a lane failed, doubled to laneRetryMax.
	laneRetry    = 15 * time.Second
	laneRetryMax = 5 * time.Minute
	laneLook     = 5 * time.Second // between looks at the networks
	// laneYield is how long the computer that need not dial leaves it to the
	// other, when both may.
	laneYield = 10 * time.Second
	// channelAsk is how long the channel may take to answer once the lane
	// died: both ends of a computer that changed networks die together.
	channelAsk = 4 * time.Second

	lanNets  = systemLANs
	lanRange = netip.Addr.IsPrivate
)

func shortHash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

// directClaim is what a Direct's Assertion signs: every field, who says it and
// to whom.
func directClaim(d Direct, from, to string) string {
	dials := "waits"
	if d.Dials {
		dials = "dials"
	}
	return shortHash(append([]string{"mewla-computer-lan", strings.ToLower(from), strings.ToLower(to), strings.ToLower(d.Pin), dials}, d.Addresses...)...)
}

// laneChallenge is what either end of a lane signs: its role, the nonce the
// other chose, both identities and the transport key the lane runs under.
func laneChallenge(role, nonce, answerer, dialler, pin string) string {
	return shortHash("mewla-computer-lane", role, strings.ToLower(nonce), strings.ToLower(answerer), strings.ToLower(dialler), strings.ToLower(pin))
}

// directFor is this computer's Direct for the computer peerID.
func (m *Manager) directFor(peerID string) *Direct {
	if m.opts.Direct == nil || peerID == "" {
		return nil
	}
	pin, addresses := m.opts.Direct()
	if pin == "" {
		return nil
	}
	direct := Direct{Pin: pin, Dials: m.dialsLanes}
	lans := lanNets()
	for _, address := range addresses {
		at, ok := lanAddress(address)
		if ok && slices.ContainsFunc(lans, func(lan netip.Prefix) bool { return lan.Addr() == at.Addr() }) {
			direct.Addresses = append(direct.Addresses, at.String())
		}
	}
	slices.Sort(direct.Addresses)
	assertion, err := m.opts.Auth.CreateChallengeAssertionFor(auth.ComputerDirectPurpose, directClaim(direct, m.opts.Auth.DaemonID(), peerID))
	if err != nil {
		return nil
	}
	direct.Assertion = &assertion
	return &direct
}

// checkedDirect is what the computer behind key says of its local network, or
// nil unless the key kept at its pairing signed it, for this computer, lately.
func (m *Manager) checkedDirect(key string, said *Direct) *Direct {
	if said == nil || said.Assertion == nil {
		return nil
	}
	m.mu.Lock()
	peerID, publicKey := m.peerIdentityLocked(key)
	m.mu.Unlock()
	at, err := time.Parse(time.RFC3339, said.Assertion.Timestamp)
	if err != nil || time.Since(at).Abs() > 10*time.Minute || publicKey == "" ||
		!auth.VerifyChallengeAssertionFor(publicKey, auth.ComputerDirectPurpose, directClaim(*said, peerID, m.opts.Auth.DaemonID()), *said.Assertion) {
		logger.Warn("a computer's local address was not signed by it; not used", applog.Computer(m.PeerName(key)))
		return nil
	}
	return said
}

// peerIdentityLocked is the identity kept at the pairing of key's computer.
func (m *Manager) peerIdentityLocked(key string) (daemonID, publicKeyHex string) {
	if id, ok := strings.CutPrefix(key, "out:"); ok {
		if peer, ok := m.outboundPeerLocked(id); ok {
			return peer.DaemonID, peer.DaemonPublicKey
		}
	}
	if id, ok := strings.CutPrefix(key, "in:"); ok {
		if device, ok := m.opts.Auth.Device(id); ok {
			return device.DaemonID, device.DaemonPublicKeyHex
		}
	}
	return "", ""
}

// lanAddress accepts "ip:port" with an IPv4 address of a home or office range.
func lanAddress(value string) (netip.AddrPort, bool) {
	at, err := netip.ParseAddrPort(value)
	return at, err == nil && at.Port() != 0 && at.Addr().Is4() && lanRange(at.Addr())
}

// netInterface is what lansOf needs of a net.Interface.
type netInterface struct {
	Name  string
	Flags net.Flags
	MAC   bool
	Nets  []netip.Prefix
}

// mayDialLANs is false on a Mac: macOS asks the person before a program may
// dial the local network, and no question put to it beforehand is silent.
const mayDialLANs = runtime.GOOS != "darwin"

// virtualInterface reports interfaces that lead to containers, virtual
// machines or a VPN on this computer, not to a network it shares with others.
func virtualInterface(name string) bool {
	name = strings.ToLower(name)
	for _, prefix := range []string{"docker", "br-", "veth", "virbr", "cni", "podman", "kube", "flannel", "calico", "cali", "lxc", "lxd", "vmnet", "vboxnet", "vnet",
		"tap", "tun", "utun", "wg", "zt", "tailscale", "ppp", "ipsec", "bridge", "awdl", "llw", "anpi", "ap1", "vethernet", "virtualbox", "vmware", "meta"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// lansOf are this computer's own addresses, with their networks, on local
// networks it shares with others. A VPN is point to point, or has no hardware
// address, or a name that says so.
func lansOf(interfaces []netInterface) []netip.Prefix {
	var out []netip.Prefix
	for _, i := range interfaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagBroadcast == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 || !i.MAC || virtualInterface(i.Name) {
			continue
		}
		for _, p := range i.Nets {
			if p.Addr().Is4() && p.Addr().IsPrivate() && p.Bits() >= 8 && p.Bits() <= 30 {
				out = append(out, p)
			}
		}
	}
	return out
}

func systemLANs() []netip.Prefix {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var seen []netInterface
	for _, i := range interfaces {
		one := netInterface{Name: i.Name, Flags: i.Flags, MAC: len(i.HardwareAddr) > 0}
		addresses, _ := i.Addrs()
		for _, a := range addresses {
			if p, err := netip.ParsePrefix(a.String()); err == nil {
				one.Nets = append(one.Nets, p)
			}
		}
		seen = append(seen, one)
	}
	return lansOf(seen)
}

func (d *Direct) addresses() []string {
	if d == nil {
		return nil
	}
	return d.Addresses
}

func (m *Manager) directAddresses() []string {
	return m.directFor(m.opts.Auth.DaemonID()).addresses()
}

// answerCall sends the answer of a call the way it was asked last: by lane
// while that lives, else over the channel. One that came by lane is kept for
// a while if small: it may be on its way as the lane dies.
func (c *peerConn) answerCall(wanted context.Context, out *answer) error {
	c.callMu.Lock()
	via := c
	if served, ok := c.serving[out.ID]; ok {
		via = served.via
	}
	if known, ok := c.seen[out.ID]; ok {
		known.done, known.at = true, time.Now()
		if len(out.Result) <= laneAnswerBytes {
			known.out = out
		}
	}
	c.callMu.Unlock()
	if via != c {
		if via.unanswered(time.Now()) < laneDoubt {
			if err := via.send(wanted, frame{Type: "answer", Answer: out}); err == nil || wanted.Err() != nil {
				return err
			}
		}
		via.ws.Close()
	}
	return c.send(wanted, frame{Type: "answer", Answer: out})
}

type laneTarget struct{ to, from netip.AddrPort }

// laneTargets are the addresses that lie in one of lans, each with this
// computer's own address there. A computer elsewhere has none, so away from
// home it does not try strangers' machines, unless their network is numbered
// like it.
func laneTargets(addresses []string, lans []netip.Prefix) []laneTarget {
	var out []laneTarget
	for _, address := range addresses {
		to, ok := lanAddress(address)
		if !ok {
			continue
		}
		for _, lan := range lans {
			if lan.Contains(to.Addr()) && lan.Addr() != to.Addr() && len(out) < maxPeerURLs {
				out = append(out, laneTarget{to: to, from: netip.AddrPortFrom(lan.Addr(), 0)})
				break
			}
		}
	}
	return out
}

func newNonce() string {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

func (c *peerConn) sayLane(hello laneHello) error {
	_ = c.ws.SetWriteDeadline(time.Now().Add(3 * time.Second))
	return c.ws.WriteJSON(frame{Type: "lane", Lane: &hello})
}

func (c *peerConn) hearLane() (laneHello, error) {
	_ = c.ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	var got frame
	if err := c.ws.ReadJSON(&got); err != nil {
		return laneHello{}, err
	}
	if got.Type != "lane" || got.Lane == nil {
		return laneHello{}, errors.New("unexpected message while opening a lane")
	}
	return *got.Lane, nil
}

func newLane(ws *websocket.Conn, address string) *peerConn {
	lane := newPeerConn(ws, address)
	lane.takesParts, lane.lane = true, true
	return lane
}

// dialLane opens a lane to the computer peerID at target. Only TLS that shows
// pin is spoken to; the first word about this computer goes out after that.
func (m *Manager) dialLane(ctx context.Context, target laneTarget, peerID, publicKey, pin string) (*peerConn, error) {
	config, err := link.PinnedClientTLSConfig("", pin)
	if err != nil {
		return nil, err
	}
	network := net.Dialer{Timeout: 2 * time.Second, LocalAddr: net.TCPAddrFromAddrPort(target.from)}
	dialer := websocket.Dialer{TLSClientConfig: config, HandshakeTimeout: 4 * time.Second, NetDialContext: network.DialContext}
	ws, _, err := dialer.DialContext(ctx, "wss://"+target.to.String()+DirectPath, nil)
	if err != nil {
		return nil, err
	}
	lane := newLane(ws, target.to.String())
	ws.SetReadLimit(4 << 10)
	me, nonce := m.opts.Auth.DaemonID(), newNonce()
	fail := func(err error) (*peerConn, error) { ws.Close(); return nil, err }
	if err := lane.sayLane(laneHello{DaemonID: me, Nonce: nonce}); err != nil {
		return fail(err)
	}
	answer, err := lane.hearLane()
	if err != nil {
		return fail(err)
	}
	if answer.Assertion == nil || !auth.VerifyChallengeAssertionFor(publicKey, auth.ComputerLanePurpose, laneChallenge("answers", nonce, peerID, me, pin), *answer.Assertion) {
		return fail(errors.New("the computer at this address did not prove it is the paired one"))
	}
	if len(normalizeNonce(answer.Nonce)) != 32 {
		return fail(errors.New("the lane's answer has no nonce"))
	}
	proof, err := m.opts.Auth.CreateChallengeAssertionFor(auth.ComputerLanePurpose, laneChallenge("dials", answer.Nonce, peerID, me, pin))
	if err != nil {
		return fail(err)
	}
	if err := lane.sayLane(laneHello{Assertion: &proof}); err != nil {
		return fail(err)
	}
	return lane, nil
}

// ServeDirect answers a lane another computer opens. Nobody is named or
// refused by name before it proved who it is: every caller gets the same
// answer up to then.
func (m *Manager) ServeDirect(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || m.opts.Direct == nil || m.computersOff() {
		http.NotFound(w, r)
		return
	}
	select {
	case m.laneDoor <- struct{}{}:
	default:
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return
	}
	lane, key, channel := m.answerLane(w, r)
	<-m.laneDoor
	if lane == nil {
		return
	}
	m.mu.Lock()
	runCtx := m.runCtx
	if runCtx == nil || runCtx.Err() != nil {
		m.mu.Unlock()
		lane.ws.Close()
		return
	}
	m.running.Add(1)
	m.mu.Unlock()
	defer m.running.Done()
	m.runLane(key, channel, lane)
}

func (m *Manager) answerLane(w http.ResponseWriter, r *http.Request) (*peerConn, string, *peerConn) {
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return nil, "", nil
	}
	lane := newLane(ws, "from "+r.RemoteAddr)
	ws.SetReadLimit(4 << 10)
	pin, _ := m.opts.Direct()
	me, nonce := m.opts.Auth.DaemonID(), newNonce()
	hello, err := lane.hearLane()
	if err == nil && len(normalizeNonce(hello.Nonce)) == 32 {
		var proof auth.ServerAssertion
		proof, err = m.opts.Auth.CreateChallengeAssertionFor(auth.ComputerLanePurpose, laneChallenge("answers", hello.Nonce, me, hello.DaemonID, pin))
		if err == nil && lane.sayLane(laneHello{Nonce: nonce, Assertion: &proof}) == nil {
			var answer laneHello
			if answer, err = lane.hearLane(); err == nil && answer.Assertion != nil {
				key, publicKey, channel := m.channelTo(hello.DaemonID)
				if channel != nil && auth.VerifyChallengeAssertionFor(publicKey, auth.ComputerLanePurpose, laneChallenge("dials", nonce, me, hello.DaemonID, pin), *answer.Assertion) {
					return lane, key, channel
				}
			}
		}
	}
	ws.Close()
	return nil, "", nil
}

// channelTo is the live channel of the paired computer daemonID.
func (m *Manager) channelTo(daemonID string) (key, publicKey string, channel *peerConn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, conn := range m.conns {
		if id, publicKey := m.peerIdentityLocked(key); id != "" && publicKey != "" && strings.EqualFold(id, daemonID) && m.knownKeyLocked(key) {
			return key, publicKey, conn
		}
	}
	return "", "", nil
}

// laneLoop opens a lane beside channel whenever the two computers share a
// network, for as long as the channel lives.
func (m *Manager) laneLoop(ctx context.Context, key string, channel *peerConn) {
	if m.opts.Direct == nil || !m.dialsLanes {
		return
	}
	opened, wait, next, was := time.Now(), laneRetry, time.Time{}, ""
	for sleepCtx(ctx, min(laneLook, time.Second)) {
		m.mu.Lock()
		said := m.hellos[key].Direct
		peerID, publicKey := m.peerIdentityLocked(key)
		m.mu.Unlock()
		if channel.lane_() != nil || said == nil || publicKey == "" {
			continue
		}
		targets := laneTargets(said.Addresses, lanNets())
		where := ""
		for _, t := range targets {
			where += t.from.String() + ">" + t.to.String() + " "
		}
		if where != was {
			// Another network, on either side: what failed before says nothing.
			was, wait, next = where, laneRetry, time.Time{}
		}
		if len(targets) == 0 || time.Now().Before(next) {
			continue
		}
		if said.Dials && peerID < m.opts.Auth.DaemonID() && time.Since(opened) < laneYield {
			continue
		}
		for _, target := range targets {
			lane, err := m.dialLane(ctx, target, peerID, publicKey, said.Pin)
			if err != nil {
				logger.Debug("no direct way to a computer on this network", applog.Computer(m.PeerName(key)), "address", target.to.String(), applog.Err(err))
				continue
			}
			began := time.Now()
			m.runLane(key, channel, lane)
			if time.Since(began) > 2*time.Minute {
				wait = laneRetry
			}
			break
		}
		next = time.Now().Add(wait)
		wait = min(2*wait, laneRetryMax)
	}
}

// runLane serves a proven lane until it ends or its channel does.
func (m *Manager) runLane(key string, channel, lane *peerConn) {
	lane.ws.SetReadLimit(maxFrameBytes)
	now := time.Now()
	lane.heard.Store(now.UnixNano())
	if !channel.lanePtr.CompareAndSwap(nil, lane) {
		lane.ws.Close()
		return
	}
	name := m.PeerName(key)
	ctx, cancel := context.WithCancel(channel.ctx)
	stop := context.AfterFunc(ctx, func() { lane.ws.Close() })
	var workers sync.WaitGroup
	workers.Add(2)
	go func() { defer workers.Done(); lane.gotLoop(ctx) }()
	go func() { defer workers.Done(); m.laneHealth(ctx, name, channel, lane) }()
	lane.ws.SetPongHandler(func(sent string) error {
		lane.pong(sent)
		if lane.ponged.Add(1) == int64(laneTries) {
			logger.Info("computers talk directly on their local network", applog.Computer(name), "address", lane.url)
			m.changed()
		}
		return nil
	})
	err := m.readFrames(channel.ctx, key, channel, lane)
	cancel()
	stop()
	lane.ws.Close()
	channel.lanePtr.CompareAndSwap(lane, nil)
	close(lane.closed)
	workers.Wait()
	if channel.ctx.Err() != nil {
		return
	}
	logger.Info("the direct way to a computer ended; back to its channel", applog.Computer(name), slog.Duration("lasted", time.Since(now).Round(time.Second)), applog.Err(err))
	channel.leaveLane(lane)
	m.changed()
	if !websocket.IsCloseError(err, websocket.CloseGoingAway) {
		go channel.answerOrEnd(channelAsk)
	}
}

// laneHealth pings a lane, often while something crosses it, and ends it once
// one ping has no answer for laneDead.
func (m *Manager) laneHealth(ctx context.Context, name string, channel, lane *peerConn) {
	ticker := time.NewTicker(laneBusy / 4)
	defer ticker.Stop()
	var last time.Time
	for {
		now := time.Now()
		every := laneIdle
		if lane.ponged.Load() < int64(laneTries) || channel.busy() {
			every = laneBusy
		}
		if lane.unanswered(now) >= laneDead {
			lane.ws.Close()
			return
		}
		if now.Sub(last) >= every {
			last = now
			if lane.ping() != nil {
				lane.ws.Close()
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *peerConn) ping() error { return c.pingWithin(time.Second) }

// answerOrEnd closes a channel that stays silent for d although it is asked:
// it is then dialed again now, not when its own patience ends (renewAfter).
func (c *peerConn) answerOrEnd(d time.Duration) {
	asked := time.Now().UnixNano()
	if c.ping() != nil {
		return
	}
	select {
	case <-c.closed:
	case <-time.After(d):
		if c.heard.Load() < asked {
			logger.Info("a computer's channel is silent too; opening it anew")
			c.ws.Close()
		}
	}
}

// busy reports whether a call is under way in either direction.
func (c *peerConn) busy() bool {
	c.callMu.Lock()
	defer c.callMu.Unlock()
	return len(c.calls)+len(c.serving) > 0
}

// lane_ is the channel's lane, used or still on trial.
func (c *peerConn) lane_() *peerConn { return c.lanePtr.Load() }

// path is where a new call goes: the lane while it answers, else the channel.
func (c *peerConn) path(ctx context.Context) *peerConn {
	lane := c.lane_()
	if lane == nil || lane.ponged.Load() < int64(laneTries) || lane.unanswered(time.Now()) >= laneDoubt {
		return c
	}
	since := time.Now()
	if since.Sub(time.Unix(0, lane.heard.Load())) < laneFresh {
		return lane
	}
	// Quiet for a while: the other computer may have left. Asking first costs
	// a round trip on a local network; a call sent into nothing costs seconds.
	if lane.ping() != nil {
		return c
	}
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for time.Since(since) < laneAsk {
		if lane.heard.Load() >= since.UnixNano() {
			return lane
		}
		select {
		case <-ctx.Done():
			return c
		case <-lane.closed:
			return c
		case <-tick.C:
		}
	}
	return c
}

// leaveLane asks again, over the channel, for every call that went by lane and
// has no answer yet. The other computer knows a call by its id: one it runs
// goes on, one it finished is answered again, one it never got runs now.
func (c *peerConn) leaveLane(lane *peerConn) {
	c.callMu.Lock()
	var again []*pendingCall
	for _, pending := range c.calls {
		if pending.via == lane {
			pending.via = c
			again = append(again, pending)
		}
	}
	c.callMu.Unlock()
	for _, pending := range again {
		repeated := *pending.call
		repeated.Again = true
		go c.send(pending.ctx, frame{Type: "call", Call: &repeated})
	}
}

// laneCall is what a computer remembers of a call that came by lane, in case
// it is asked again.
type laneCall struct {
	at   time.Time
	done bool
	out  *answer // when it is small
}

const (
	laneMemory      = 10 * time.Minute
	laneMemoryFull  = 512
	laneAnswerBytes = 32 << 10
	// codeAnswerLost: it ran, and its answer was lost with the lane.
	codeAnswerLost = "answer_lost"
)

// firstSeen notes a call that came by lane, or again. When it is known it says
// what to answer (nil: nothing yet, it still runs); the caller holds callMu.
func (c *peerConn) firstSeenLocked(id string) (first bool, out *answer) {
	if known, ok := c.seen[id]; ok {
		if !known.done {
			return false, nil
		}
		if known.out != nil {
			return false, known.out
		}
		return false, &answer{ID: id, Code: codeAnswerLost, Error: "it ran, but its answer was lost with the connection"}
	}
	if len(c.seen) >= laneMemoryFull {
		for old, call := range c.seen {
			if call.done && time.Since(call.at) > laneMemory {
				delete(c.seen, old)
			}
		}
	}
	c.seen[id] = &laneCall{at: time.Now()}
	return true, nil
}
