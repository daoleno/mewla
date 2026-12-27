package computers

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/daoleno/mewla/daemon/actor"
	"os"
	"path/filepath"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// outboundPeer is a computer this one paired with and dials.
type outboundPeer struct {
	Name            string    `json:"name"`
	DaemonID        string    `json:"daemon_id"`
	DaemonPublicKey string    `json:"daemon_public_key"`
	URLs            []string  `json:"urls"`
	DeviceID        string    `json:"device_id"`
	ClientSeedHex   string    `json:"client_seed_hex"`
	AddedAt         time.Time `json:"added_at"`
	// Prefer is the address the person asked to dial first (mewla computers
	// prefer); the others are tried when it fails.
	Prefer string `json:"prefer,omitempty"`
	// AddedBy is the Session that added it; zero when the person did.
	AddedBy actor.Actor `json:"added_by,omitzero"`
}

type persisted struct {
	Peers []outboundPeer `json:"peers"`
	// Removed are the computers Sessions removed, oldest first.
	Removed []RemovedPeer `json:"removed,omitempty"`
	// Seen is when each computer's channel last opened or closed, by peer
	// key, and the daemon id it said hello with, so "last seen" (and which
	// computer an inbound peer is) outlive a restart of this daemon.
	Seen map[string]seenRecord `json:"seen,omitempty"`
	// Remote are this computer's Workers on other computers; Lent the
	// Sessions this computer runs for other computers' Brains (sessions.go).
	Remote map[string]remoteWorker `json:"remote,omitempty"`
	Lent   map[string]lentSession  `json:"lent,omitempty"`
	// LeftBriefs are the brief folders of Sessions that stopped being lent and
	// run on as this computer's own, by folder: kept while the Session is here.
	LeftBriefs map[string]string `json:"left_briefs,omitempty"`
	// Facts are ledger facts of lent Sessions whose owner could not be told
	// yet, in the order they happened (ledger.go).
	Facts []queuedFact `json:"facts,omitempty"`
	// Allowed is the person's yes per computer, by its pinned daemon id
	// (consent.go).
	Allowed map[string]allowRecord `json:"allowed,omitempty"`
	// AddrTrouble is when each address of a computer last failed, by peer
	// key then URL (addresses.go), so a restart still dials the address that
	// held rather than the one that kept dropping.
	AddrTrouble map[string]map[string][]time.Time `json:"addr_trouble,omitempty"`
	// Using is the address each computer's channel is on, by peer key: a
	// restart goes back to it. It is forgotten when the link itself fails.
	Using map[string]string `json:"using,omitempty"`
	// BadPaths are the addresses left because they were bad, by peer key then
	// URL (choose.go).
	BadPaths map[string]map[string]*badPath `json:"bad_paths,omitempty"`
}

type seenRecord struct {
	At       time.Time `json:"at"`
	DaemonID string    `json:"daemon_id,omitempty"`
}

const (
	stateFile = "computers.json"
)

func loadState(dir string) (persisted, error) {
	raw, err := os.ReadFile(filepath.Join(dir, stateFile))
	if errors.Is(err, os.ErrNotExist) {
		return persisted{}, nil
	}
	if err != nil {
		return persisted{}, err
	}
	var state persisted
	if err := json.Unmarshal(raw, &state); err != nil {
		return persisted{}, fmt.Errorf("decode %s: %w", stateFile, err)
	}
	return state, nil
}

// saveState writes the peers (with their client keys) and the Workers. The
// file holds credentials, so it is private to this user.
func saveState(dir string, state persisted) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(dir, stateFile), payload, 0o600)
}
