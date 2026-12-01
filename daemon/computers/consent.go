package computers

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
)

// Two paired computers work as one only once the person said yes to that
// pair: then each can start Workers, read files and run commands on the
// other, as the person (review M1). Without that yes the channel stays up for
// presence (online, last seen, counts) and nothing else crosses. Every pair
// starts without it, including every pair carried over from before; the app
// asks once per pair, on the phone. The yes is kept here, by the other
// computer's pinned daemon id, and checked by the computer that serves the
// call: whatever the other side says, this one decides.

// allowRecord is the person's yes for one computer.
type allowRecord struct {
	At time.Time `json:"at"`
	By string    `json:"by"`
}

// gatedMethods are what a computer serves only to one the person allowed.
// worker.session, worker.event and worker.ledger act only on Workers the
// caller already started here (or here for it), so they need no new yes.
var gatedMethods = map[string]bool{
	methodSpawn:      true,
	methodRead:       true,
	methodStat:       true,
	methodRun:        true,
	methodContextPut: true,
}

// ErrNoComputers refuses computer pairing on a daemon started for tests
// (MEWLA_NO_COMPUTERS): it never pairs with, dials or lets in a computer.
var ErrNoComputers = errors.New("this Mewla was started for tests (MEWLA_NO_COMPUTERS) and does not pair with other computers")

// computersOff says whether this daemon refuses other computers.
func (m *Manager) computersOff() bool {
	return m.opts.NoComputers || strings.TrimSpace(os.Getenv("MEWLA_NO_COMPUTERS")) != ""
}

func (m *Manager) allowedLocked(daemonID string) bool {
	if daemonID == "" {
		return false
	}
	_, ok := m.state.Allowed[daemonID]
	return ok
}

// notAllowed is what a computer the person has not said yes to hears.
func (m *Manager) notAllowed(peer Peer) error {
	return CodedError("not_allowed", "%s does not work with %s yet: the person says yes to the two once, in the Mewla app (its computer page)", m.name(), peerNameOr(peer))
}

func peerNameOr(peer Peer) string {
	if peer.Name != "" {
		return peer.Name
	}
	return "this computer"
}

// allow records the person's yes (or, with allow false, takes it back) for
// the computer named by req: by its id when given, else by name.
func (m *Manager) allow(req Request) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var view PeerView
	var err error
	if id := strings.ToLower(strings.TrimSpace(req.ExpectedDaemonID)); id != "" {
		view, err = m.viewByDaemonIDLocked(id)
	} else {
		_, view, err = m.resolveLocked(req.Computer)
	}
	if err != nil {
		return Result{}, err
	}
	if view.DaemonID == "" {
		return Result{}, fmt.Errorf("%s has not proven which computer it is yet; open the app's computer page while both are online", view.Name)
	}
	if m.state.Allowed == nil {
		m.state.Allowed = map[string]allowRecord{}
	}
	if req.Deny {
		delete(m.state.Allowed, view.DaemonID)
		log.Printf("computers: %s no longer works with %s (%s), asked by %s", m.name(), view.Name, shortID(view.DaemonID), askerOf(req))
	} else {
		m.state.Allowed[view.DaemonID] = allowRecord{At: time.Now().UTC(), By: askerOf(req)}
		log.Printf("computers: the person said yes: %s works with %s (%s), asked by %s", m.name(), view.Name, shortID(view.DaemonID), askerOf(req))
	}
	m.saveLocked()
	view.Allowed = !req.Deny
	go m.tellCaps()
	return Result{Computer: &view}, nil
}

// viewByDaemonIDLocked is the entry of one computer by its full id: the one
// this computer dials when there is one.
func (m *Manager) viewByDaemonIDLocked(daemonID string) (PeerView, error) {
	var found []PeerView
	for _, view := range m.peersLocked() {
		if view.DaemonID == daemonID {
			found = append(found, view)
		}
	}
	if len(found) == 0 {
		return PeerView{}, fmt.Errorf("no computer %s here; see mewla computers list", shortID(daemonID))
	}
	for _, view := range found {
		if view.Direction == DirectionOutbound {
			return view, nil
		}
	}
	return found[0], nil
}
