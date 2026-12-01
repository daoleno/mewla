package computers

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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
}

type outboxItem struct {
	PeerKey       string    `json:"peer_key"`
	Message       Message   `json:"message"`
	State         string    `json:"state"`
	Disposition   string    `json:"disposition,omitempty"`
	Error         string    `json:"error,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
	NextAttemptAt time.Time `json:"next_attempt_at"`
}

// handoff remembers a message this computer's Brain sent, for its
// conversation: outbox items go once delivered, the card stays.
type handoff struct {
	ID        string    `json:"id"`
	Thread    string    `json:"thread"`
	PeerKey   string    `json:"peer_key"`
	Computer  string    `json:"computer"`
	Kind      string    `json:"kind"`
	ReplyTo   string    `json:"reply_to,omitempty"`
	UserSaid  string    `json:"user_said,omitempty"`
	Text      string    `json:"text"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
}

type deliveryRecord struct {
	Pending     *Delivery `json:"pending,omitempty"`
	Disposition string    `json:"disposition"`
	Error       string    `json:"error,omitempty"`
	// What was taken and when, for status on this computer.
	Kind    string    `json:"kind,omitempty"`
	ReplyTo string    `json:"reply_to,omitempty"`
	At      time.Time `json:"at,omitempty"`
}

type persisted struct {
	// Routing and delivery identities outlive the bounded presentation history.
	Origins    map[string]Origin         `json:"origins,omitempty"`
	Deliveries map[string]deliveryRecord `json:"deliveries,omitempty"`
	Peers      []outboundPeer            `json:"peers"`
	Outbox     []outboxItem              `json:"outbox"`
	Handoffs   []handoff                 `json:"handoffs,omitempty"`
	// Seen is when each computer's channel last opened or closed, by peer
	// key, and the daemon id it said hello with, so "last seen" (and which
	// computer an inbound peer is) outlive a restart of this daemon.
	Seen map[string]seenRecord `json:"seen,omitempty"`
	// Remote are this computer's Workers on other computers; Lent the
	// Sessions this computer runs for other computers' Brains (sessions.go).
	Remote map[string]remoteWorker `json:"remote,omitempty"`
	Lent   map[string]lentSession  `json:"lent,omitempty"`
	// Facts are ledger facts of lent Sessions whose owner could not be told
	// yet, in the order they happened (ledger.go).
	Facts []queuedFact `json:"facts,omitempty"`
}

type seenRecord struct {
	At       time.Time `json:"at"`
	DaemonID string    `json:"daemon_id,omitempty"`
}

const (
	stateFile      = "computers.json"
	keepFinished   = 7 * 24 * time.Hour
	maxOutboxItems = 500
	maxHandoffs    = 300
	handoffText    = 2000
	giveUpAfter    = 24 * time.Hour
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
	state.Outbox = dedupeOutbox(state.Outbox)
	return state, nil
}

// dedupeOutbox keeps one item per message. Before pruneOutbox stopped
// compacting the live slice in place, every save could leave stale copies
// behind; the copy that got furthest wins, so a finished message is never
// sent again because a stale "sent" copy of it was requeued.
func dedupeOutbox(items []outboxItem) []outboxItem {
	kept := make([]outboxItem, 0, len(items))
	at := map[string]int{}
	for _, item := range items {
		index, seen := at[item.Message.ID]
		if !seen {
			at[item.Message.ID] = len(kept)
			kept = append(kept, item)
			continue
		}
		if outboxProgress(item) > outboxProgress(kept[index]) {
			kept[index] = item
		}
	}
	return kept
}

// outboxProgress orders copies of one message: a finished delivery beats a
// later attempt, which beats an earlier one.
func outboxProgress(item outboxItem) int {
	progress := item.Message.Attempt
	switch item.State {
	case StateDelivered, StateUncertain, StateFailed:
		progress += 1 << 20
	}
	return progress
}

// saveState writes the peers (with their client keys) and the outbox. The
// file holds credentials, so it is private to this user.
func saveState(dir string, state persisted) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	syncHandoffs(&state)
	pruneOutbox(&state, time.Now().UTC())
	payload, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(dir, stateFile), payload, 0o600)
}

// syncHandoffs copies each sent message's delivery onto its card and keeps
// the newest cards.
func syncHandoffs(state *persisted) {
	states := make(map[string]string, len(state.Outbox))
	for _, item := range state.Outbox {
		states[item.Message.ID] = item.State
	}
	for i := range state.Handoffs {
		if current, ok := states[state.Handoffs[i].ID]; ok {
			state.Handoffs[i].State = current
		}
	}
	if extra := len(state.Handoffs) - maxHandoffs; extra > 0 {
		state.Handoffs = append([]handoff(nil), state.Handoffs[extra:]...)
	}
}

// pruneOutbox works on a fresh slice: state is a copy of the Manager's, and
// compacting in place would shift items inside the live outbox.
func pruneOutbox(state *persisted, now time.Time) {
	kept := make([]outboxItem, 0, len(state.Outbox))
	for _, item := range state.Outbox {
		finished := item.State == StateDelivered || item.State == StateUncertain || item.State == StateFailed
		if finished && now.Sub(item.UpdatedAt) > keepFinished {
			continue
		}
		kept = append(kept, item)
	}
	state.Outbox = kept
	if len(state.Outbox) > maxOutboxItems {
		sort.SliceStable(state.Outbox, func(i, j int) bool {
			return state.Outbox[i].UpdatedAt.Before(state.Outbox[j].UpdatedAt)
		})
		state.Outbox = state.Outbox[len(state.Outbox)-maxOutboxItems:]
	}
}
