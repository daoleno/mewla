package computers

import (
	"slices"
	"sort"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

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
	if m.addrTrouble[key] == nil {
		m.addrTrouble[key] = map[string][]time.Time{}
	}
	m.addrTrouble[key][address] = append(m.addrTrouble[key][address], time.Now())
}

// dialOrder puts the address with the least trouble (dial failures and
// channel ends) in the last linkDropWindow first; ties keep the stored order.
func (m *Manager) dialOrder(key string, urls []string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	trouble := map[string]int{}
	for address, times := range m.addrTrouble[key] {
		kept := times[:0]
		for _, at := range times {
			if now.Sub(at) < linkDropWindow {
				kept = append(kept, at)
			}
		}
		if len(kept) == 0 {
			delete(m.addrTrouble[key], address)
			continue
		}
		m.addrTrouble[key][address] = kept
		trouble[address] = len(kept)
	}
	ordered := append([]string{}, urls...)
	sort.SliceStable(ordered, func(i, j int) bool { return trouble[ordered[i]] < trouble[ordered[j]] })
	return ordered
}
