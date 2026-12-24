package computers

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/daoleno/mewla/daemon/actor"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/auth"
)

// The person's yes is per direction: "let Desk use Studio" lets Desk start
// Workers, read files and run commands on Studio, as the person (review M1),
// and gives Studio nothing on Desk. The yes is kept on the computer being
// used, by the user's pinned daemon id, and checked by the computer that
// serves the call: whatever the other side says, this one decides. Without it
// the channel stays up for presence (online, last seen) and the result flow of
// Workers the other side already runs for this one (worker.event, .ledger,
// .approval, each checked against that Worker's owner); the hello it gets
// says who this is and nothing of what it offers (helloFor). Taken back, it
// ends that computer's hold on the Workers it started here too
// (releaseLentLocked): they run on as this computer's own. Every pair
// starts without a yes either way, including every pair carried over from
// before; the app asks once per pair, on the phone, naming one direction.

// allowRecord is the person's yes for one computer.
type allowRecord struct {
	At time.Time `json:"at"`
	By string    `json:"by"`
	// Session is the Session that said it; zero when the person did.
	Session actor.Actor `json:"session,omitzero"`
	// Pairing is the pairing the yes was said for (pairingOfLocked). A pair
	// removed on either side and paired again is a new pairing: it waits for
	// a new yes (re-review N1).
	Pairing string `json:"pairing,omitempty"`
}

// gatedMethods are what a computer serves only to one the person allowed.
// What acts on a Worker the caller started here (worker.session, .thread,
// .terminal and the rest) needs the same yes and is checked with its owner
// (lentFor); worker.event, .ledger and .approval are about Workers this
// computer has there.
var gatedMethods = map[string]bool{
	methodSpawn:      true,
	methodRead:       true,
	methodStat:       true,
	methodRun:        true,
	methodContextPut: true,
	methodLoad:       true,
	methodSignIn:     true,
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
	record, ok := m.state.Allowed[daemonID]
	return ok && record.Pairing != "" && record.Pairing == m.pairingOfLocked(daemonID)
}

// holdsLocked reports whether the computer behind key may still act on the
// Workers it started here: it is paired, and the person's yes stands.
func (m *Manager) holdsLocked(key string) bool {
	return m.knownKeyLocked(key) && m.allowedLocked(m.peerDaemonIDLocked(key))
}

// pairingOfLocked names this computer's present pairing with one computer:
// the entry it dials (its own device there and when it was added) and that
// computer's key here. Removing either, or pairing again (a new device key on
// the side that made the invite, a new entry on the side that added it),
// changes it.
func (m *Manager) pairingOfLocked(daemonID string) string {
	var marks []string
	for _, peer := range m.state.Peers {
		if peer.DaemonID == daemonID {
			marks = append(marks, "out:"+peer.DeviceID+":"+peer.AddedAt.UTC().Format(time.RFC3339Nano))
		}
	}
	if m.opts.Auth != nil {
		for _, info := range m.opts.Auth.ListDevices() {
			if info.Kind != auth.DeviceKindComputer || info.DaemonID != daemonID {
				continue
			}
			if device, ok := m.opts.Auth.Device(info.ID); ok {
				marks = append(marks, "in:"+device.ID+":"+device.PublicKeyHex)
			}
		}
	}
	if len(marks) == 0 {
		return ""
	}
	sort.Strings(marks)
	sum := sha256.Sum256([]byte(strings.Join(marks, "\n")))
	return hex.EncodeToString(sum[:16])
}

// dropYesLocked forgets the person's yes for every computer whose id starts
// with prefix (a full id, or the 16 hex a computer's device id carries): a
// removed, forgotten or revoked computer is asked again if it comes back.
func (m *Manager) dropYesLocked(prefix string) {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	if len(prefix) < 16 {
		return
	}
	for id := range m.state.Allowed {
		if strings.HasPrefix(id, prefix) {
			delete(m.state.Allowed, id)
			logger.Info("a computer's allowance ends with its pairing", "daemon", shortID(id))
		}
	}
}

// notAllowed is what a computer the person has not let use this one hears.
func (m *Manager) notAllowed(peer Peer) error {
	return CodedError("not_allowed", "%s may not use %s: only the person lets it, in the Mewla app (Settings › Permissions for %s)", peerNameOr(peer), m.name(), m.name())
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
		m.releaseLentLocked(func(key string) bool { return m.peerDaemonIDLocked(key) == view.DaemonID })
		logger.Info("computer no longer works with this one", applog.Computer(view.Name), "daemon", shortID(view.DaemonID), "asked_by", askerOf(req))
	} else {
		pairing := m.pairingOfLocked(view.DaemonID)
		if pairing == "" {
			return Result{}, fmt.Errorf("%s is not paired with %s", view.Name, m.name())
		}
		m.state.Allowed[view.DaemonID] = allowRecord{At: time.Now().UTC(), By: askerOf(req), Session: req.By, Pairing: pairing}
		logger.Info("the person allowed a computer to work with this one", applog.Computer(view.Name), "daemon", shortID(view.DaemonID), "asked_by", askerOf(req))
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
