package computers

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"time"
)

// FastTimings shortens redial delays for tests.
func FastTimings() func() {
	saved := []time.Duration{sendTick, redialMin, loadEvery, factRetryEvery, signInRetryWait, disownGrace, disownSweep}
	sendTick, redialMin, loadEvery, factRetryEvery, signInRetryWait = 50*time.Millisecond, 50*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond, 200*time.Millisecond
	disownGrace, disownSweep = 1500*time.Millisecond, 100*time.Millisecond
	return func() {
		sendTick, redialMin, loadEvery, factRetryEvery, signInRetryWait = saved[0], saved[1], saved[2], saved[3], saved[4]
		disownGrace, disownSweep = saved[5], saved[6]
	}
}

// ShortLedgerCalls makes an owner that takes longer than d to answer a ledger
// call one that did not answer in time (twice d for a call about an input).
func ShortLedgerCalls(d time.Duration) func() {
	saved := []time.Duration{ledgerCallTimeout, ledgerAdmissionTimeout}
	ledgerCallTimeout, ledgerAdmissionTimeout = d, 2*d
	return func() { ledgerCallTimeout, ledgerAdmissionTimeout = saved[0], saved[1] }
}

// LentWorkers are the Workers this computer runs for others, by id, with
// whether their owner said it does not have them.
func LentWorkers(m *Manager) map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]bool{}
	for id, record := range m.state.Lent {
		out[id] = record.DisownedAt != nil
	}
	return out
}

// FastQuiet shortens how long a link may answer nothing before it is not
// called online, and before it is opened anew.
func FastQuiet(quiet, renew time.Duration) func() {
	saved := []time.Duration{quietAfter, renewAfter, renewBusyAfter}
	quietAfter, renewAfter, renewBusyAfter = quiet, renew, 4*renew
	return func() { quietAfter, renewAfter, renewBusyAfter = saved[0], saved[1], saved[2] }
}

// LoopbackLANs makes this computer's loopback addresses its local network.
func LoopbackLANs() func() {
	nets, inRange, look, saved := lanNets, lanRange, laneLook, []time.Duration{laneIdle, laneYield, laneRetry}
	lanNets = func() []netip.Prefix {
		return []netip.Prefix{netip.MustParsePrefix("127.0.0.2/8"), netip.MustParsePrefix("127.0.0.1/8")}
	}
	lanRange = netip.Addr.IsLoopback
	laneLook, laneYield, laneRetry = 50*time.Millisecond, 300*time.Millisecond, 400*time.Millisecond
	return func() {
		lanNets, lanRange, laneLook = nets, inRange, look
		laneIdle, laneYield, laneRetry = saved[0], saved[1], saved[2]
	}
}

// FastLaneEnd shortens how soon a silent lane is given up, and a channel after
// this computer left the lane's network.
func FastLaneEnd(dead, ask time.Duration) (restore func()) {
	doubt, savedDead, savedAsk := laneDoubt, laneDead, channelAsk
	laneDoubt, laneDead, channelAsk = dead/2, dead, ask
	return func() { laneDoubt, laneDead, channelAsk = doubt, savedDead, savedAsk }
}

// SwitchableLANs is for use before a computer starts; leave takes this one off
// every local network.
func SwitchableLANs() (leave func()) {
	var left atomic.Bool
	on := lanNets
	lanNets = func() []netip.Prefix {
		if left.Load() {
			return nil
		}
		return on()
	}
	return func() { left.Store(true) }
}

// DialsLanes says whether this computer may open a lane (a Mac may not).
func DialsLanes(m *Manager, may bool) { m.dialsLanes = may }

func DirectFor(m *Manager, peerID string) *Direct                { return m.directFor(peerID, "a channel") }
func CheckedDirect(m *Manager, key string, said *Direct) *Direct { return m.checkedDirect(key, said) }

// DialLaneAs opens a lane to address the way m does, and reports whether it
// was let in: a refused one is closed at once.
func DialLaneAs(ctx context.Context, m *Manager, address, peerID, publicKey, pin, channel string) error {
	lane, err := m.dialLane(ctx, laneTarget{to: netip.MustParseAddrPort(address), from: netip.MustParseAddrPort("127.0.0.2:0")}, peerID, publicKey, Direct{Pin: pin, Channel: channel})
	if err != nil {
		return err
	}
	defer lane.ws.Close()
	pong := make(chan struct{})
	lane.ws.SetPongHandler(func(string) error { close(pong); return nil })
	refused := make(chan error, 1)
	go func() { _, _, err := lane.ws.ReadMessage(); refused <- err }()
	_ = lane.ping()
	select {
	case <-pong:
		return nil
	case err := <-refused:
		return err
	case <-time.After(3 * time.Second):
		return errors.New("no answer")
	}
}

// FastChoice shortens how long a slow path is watched and measured.
func FastChoice() func() {
	d := []*time.Duration{&slowPing, &slowWindow, &slowSilence, &urgentGap, &calmGap, &probeLimit, &lookEvery, &badFor, &measureAgain, &idleWait, &chooseTick}
	saved := []time.Duration{}
	for _, v := range d {
		saved = append(saved, *v)
	}
	for i, v := range []time.Duration{100, 5000, 2000, 20, 20, 1500, 1500, 1500, 300, 300, 50} {
		*d[i] = v * time.Millisecond
	}
	return func() {
		for i, v := range d {
			*v = saved[i]
		}
	}
}

var (
	Better        = better
	AddressMemory = addrMemory
)

// LANs is lansOf for interfaces described by hand.
func LANs(name string, flags net.Flags, mac bool, prefix string) int {
	return len(lansOf([]netInterface{{Name: name, Flags: flags, MAC: mac, Nets: []netip.Prefix{netip.MustParsePrefix(prefix)}}}))
}

func LaneTargets(address, own string) int {
	return len(laneTargets([]string{address}, []netip.Prefix{netip.MustParsePrefix(own)}))
}

func DialOrder(m *Manager, key string, urls []string) []string { return m.dialOrder(key, urls) }

// KnowAddress adds an address to a paired computer's, as its hello would
// (which leaves loopback ones out).
func KnowAddress(m *Manager, address string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.Peers[0].URLs = append(m.state.Peers[0].URLs, address)
}

// ChannelName is what m calls its channel to key's computer, or "".
func ChannelName(m *Manager, key string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if conn := m.conns[key]; conn != nil {
		return conn.name
	}
	return ""
}

// ChannelsWithLane are the keys of m's channels with a lane.
func ChannelsWithLane(m *Manager) (keys []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, conn := range m.conns {
		if conn.lane_() != nil {
			keys = append(keys, key)
		}
	}
	return
}

// Remembered is how many calls and bytes of answers m keeps for its lanes.
func Remembered(m *Manager) (calls, bytes int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, conn := range m.conns {
		conn.callMu.Lock()
		calls += len(conn.seen.byID)
		for _, one := range conn.seen.byID {
			bytes += one.out.size()
		}
		conn.callMu.Unlock()
	}
	return
}

var Probe = probe

// LaneChallenge is what each end of a lane signs.
var LaneChallenge = laneChallenge

// InboundKeyOf is the key of the channel the computer daemonID dials in on.
func InboundKeyOf(daemonID string) string { return inboundKey("computer-" + daemonID[:16]) }

// PredatesSharing makes m a computer whose Mewla is from before it gave the
// owners of the Workers it runs their threads and terminals.
func PredatesSharing(m *Manager) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessionHooks = nil
	for _, method := range []string{MethodThread, MethodTerminal, MethodTerminalRead, MethodModels, MethodAttach} {
		delete(m.handlers, method)
	}
}

// LapseYes makes the yes for a computer one said for links there are no more.
func LapseYes(m *Manager, daemonID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record := m.state.Allowed[daemonID]
	record.Pairing, record.Links = "other", map[string]string{"out:" + daemonID: "out:gone"}
	m.state.Allowed[daemonID] = record
}
