package computers

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// addrMemory is how long an address's trouble counts against it when
// choosing what to dial first: a path that is lossy at the evening peak stays
// lossy for hours, so a quiet ten minutes on the other path is no reason to
// go back to it.
const addrMemory = time.Hour

// maxPeerURLs bounds the addresses kept for one computer: what it was paired
// with and what it said since.
const maxPeerURLs = 8

// learnAddresses keeps the addresses a dialed computer says it has (its
// hello, after the computer was proven to be the paired one), so a path it
// gained since the pairing (Mewla remote access) can be dialed.
func (m *Manager) learnAddresses(daemonID string, addresses []string) {
	addresses = usableURLs(addresses)
	if len(addresses) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, peer := range m.state.Peers {
		if peer.DaemonID != daemonID {
			continue
		}
		learned := []string{}
		for _, address := range addresses {
			if len(peer.URLs) >= maxPeerURLs {
				break
			}
			if !slices.Contains(peer.URLs, address) {
				peer.URLs = append(peer.URLs, address)
				learned = append(learned, address)
			}
		}
		if len(learned) == 0 {
			return
		}
		m.state.Peers[i] = peer
		m.saveLocked()
		logger.Info("learned where another computer can be reached", applog.Computer(peer.Name), "addresses", learned)
		return
	}
}

func (m *Manager) noteAddrTrouble(key, address string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.noteAddrTroubleLocked(key, address)
}

func (m *Manager) noteAddrTroubleLocked(key, address string) {
	if address == "" {
		return
	}
	if m.state.AddrTrouble == nil {
		m.state.AddrTrouble = map[string]map[string][]time.Time{}
	}
	if m.state.AddrTrouble[key] == nil {
		m.state.AddrTrouble[key] = map[string][]time.Time{}
	}
	now := time.Now().UTC()
	times := m.state.AddrTrouble[key][address]
	// Trouble within a minute of the last is the same trouble: a computer
	// that is away fails every redial, and each would write the state.
	if n := len(times); n > 0 && now.Sub(times[n-1]) < time.Minute {
		return
	}
	m.state.AddrTrouble[key][address] = append(times, now)
	m.saveLocked()
}

// dialOrder puts the address the person prefers first, else the one the channel
// was on when it last ended for no fault of the link (Using), those left as bad
// ones lately (choose.go) last, and between them the one with
// the least trouble (dial failures and channel ends) in the last addrMemory;
// ties keep the stored order.
func (m *Manager) dialOrder(key string, urls []string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	trouble := map[string]int{}
	for address, times := range m.state.AddrTrouble[key] {
		kept := times[:0]
		for _, at := range times {
			if now.Sub(at) < addrMemory {
				kept = append(kept, at)
			}
		}
		if len(kept) == 0 {
			delete(m.state.AddrTrouble[key], address)
			continue
		}
		m.state.AddrTrouble[key][address] = kept
		trouble[address] = len(kept)
	}
	if len(m.state.AddrTrouble[key]) == 0 {
		delete(m.state.AddrTrouble, key)
	}
	for _, address := range urls {
		if m.badLocked(key, address, now) {
			trouble[address] += 1 << 20 // up perhaps, but no use (choose.go)
		}
	}
	ordered := append([]string{}, urls...)
	sort.SliceStable(ordered, func(i, j int) bool { return trouble[ordered[i]] < trouble[ordered[j]] })
	first := m.state.Using[key]
	if m.badLocked(key, first, now) {
		first = "" // it was the only one to answer
	}
	if peer, ok := m.outboundPeerLocked(strings.TrimPrefix(key, "out:")); ok && peer.Prefer != "" {
		first = peer.Prefer
	}
	if i := slices.Index(ordered, first); i > 0 {
		ordered = append([]string{first}, slices.Delete(ordered, i, i+1)...)
	}
	return ordered
}

// prefer makes one of a computer's known addresses the one dialed first (an
// empty address goes back to choosing by trouble). A channel open on another
// address is closed, so the next dial takes the preferred one.
func (m *Manager) prefer(req Request) (Result, error) {
	address := ""
	if len(req.URLs) > 0 && !req.Deny {
		parsed, err := checkTransport(req.URLs[0])
		if err != nil {
			return Result{}, err
		}
		address = parsed.Scheme + "://" + parsed.Host
	}
	m.mu.Lock()
	key, view, err := m.resolveLocked(req.Computer)
	if err != nil {
		m.mu.Unlock()
		return Result{}, err
	}
	if view.Direction == DirectionInbound {
		m.mu.Unlock()
		return Result{}, fmt.Errorf("%s dials this computer; choose the address on %s", view.Name, view.Name)
	}
	daemonID := strings.TrimPrefix(key, "out:")
	i := slices.IndexFunc(m.state.Peers, func(p outboundPeer) bool { return p.DaemonID == daemonID })
	if i < 0 {
		m.mu.Unlock()
		return Result{}, fmt.Errorf("no computer named %q", req.Computer)
	}
	peer := m.state.Peers[i]
	if address != "" && !slices.Contains(peer.URLs, address) {
		m.mu.Unlock()
		return Result{}, fmt.Errorf("%s has no address %s; it has %s", view.Name, address, strings.Join(peer.URLs, ", "))
	}
	peer.Prefer = address
	m.state.Peers[i] = peer
	m.saveLocked()
	conn := m.conns[key]
	m.mu.Unlock()
	logger.Info("dial address chosen for a computer", applog.Computer(view.Name), "address", address, "asked_by", askerOf(req))
	switching := conn != nil && address != "" && conn.url != address
	if switching {
		m.mu.Lock()
		m.turned[key] = time.Now()
		m.mu.Unlock()
		conn.retired.Store(true)
		conn.ws.Close()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.peersLocked() {
		if v.Name == view.Name {
			view = v
		}
	}
	if switching {
		// The closed channel may not have left the list yet; don't report its address as the one in use.
		view.URL = ""
	}
	return Result{Computer: &view}, nil
}
