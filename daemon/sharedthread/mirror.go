package sharedthread

import (
	"errors"
	"slices"

	"github.com/daoleno/mewla/daemon/work"
)

// Held is one row as the owner holds it.
type Held struct {
	Hash  string                      `json:"hash"`
	Event work.CodexConversationEvent `json:"event"`
	// Stale: the running computer has a newer one, asked for next.
	Stale bool `json:"stale,omitempty"`
}

// Mirror is the owner's copy of a thread. Its zero value holds nothing. It
// is stored as JSON, so the thread is there at once after a restart.
type Mirror struct {
	Epoch string                 `json:"epoch,omitempty"`
	Since uint64                 `json:"since,omitempty"`
	Head  work.CodexConversation `json:"head"`
	Order []string               `json:"order"`
	Rows  map[string]Held        `json:"rows"`
}

// Heard reports whether the running computer ever answered.
func (m *Mirror) Heard() bool { return m.Epoch != "" }

// Missing are the rows not held as they are now, the newest first.
func (m *Mirror) Missing() []string {
	var want []string
	for i := len(m.Order) - 1; i >= 0; i-- {
		if row, held := m.Rows[m.Order[i]]; !held || row.Stale {
			want = append(want, m.Order[i])
		}
	}
	return want
}

// Next is the request for what the owner lacks.
func (m *Mirror) Next() Request {
	want := m.Missing()
	if len(want) > wantAtOnce {
		want = want[:wantAtOnce]
	}
	return Request{Epoch: m.Epoch, Since: m.Since, Want: want}
}

// ErrOtherRequest refuses a reply that does not continue from what is held.
var ErrOtherRequest = errors.New("the reply does not follow what is held")

// Apply takes the reply to req, which must be what Next last said. It reports
// whether anything a reader sees changed.
func (m *Mirror) Apply(req Request, reply Reply) (bool, error) {
	if reply.Epoch == "" || req.Epoch != m.Epoch || req.Since != m.Since {
		return false, ErrOtherRequest
	}
	if !reply.Reset && (reply.Epoch != m.Epoch || reply.Version < m.Since) {
		return false, ErrOtherRequest
	}
	if m.Rows == nil {
		m.Rows = map[string]Held{}
	}
	changed := false
	if reply.Reset {
		order := make([]string, 0, len(reply.Index))
		rows := make(map[string]Held, len(reply.Index))
		for _, row := range reply.Index {
			order = append(order, row.ID)
			if held, ok := m.Rows[row.ID]; ok {
				held.Stale = held.Hash != row.Hash
				rows[row.ID] = held
			}
		}
		changed = !slices.Equal(order, m.Order)
		m.Order, m.Rows = order, rows
	}
	if reply.Head != nil {
		m.Head = *reply.Head
		m.Head.Events = nil
		changed = true
	}
	for _, id := range reply.Removed {
		if i := slices.Index(m.Order, id); i >= 0 {
			m.Order = slices.Delete(m.Order, i, i+1)
			changed = true
		}
		delete(m.Rows, id)
	}
	for _, row := range reply.Rows {
		m.place(row.ID, row.After)
		held, have := m.Rows[row.ID]
		switch {
		case row.Event == nil:
			if have {
				held.Stale = held.Hash != row.Hash
				m.Rows[row.ID] = held
			}
			continue
		case row.BodyFrom > 0:
			if !have || held.Stale || len(held.Event.Body) < row.BodyFrom {
				// Not what it continues: it stays asked for, whole.
				if have {
					held.Stale = true
					m.Rows[row.ID] = held
				}
				continue
			}
			event := *row.Event
			event.Body = held.Event.Body[:row.BodyFrom] + event.Body
			m.Rows[row.ID] = Held{Hash: row.Hash, Event: event}
		default:
			m.Rows[row.ID] = Held{Hash: row.Hash, Event: *row.Event}
		}
		changed = true
	}
	m.Epoch, m.Since = reply.Epoch, reply.Version
	return changed, nil
}

// place puts id right after the row it follows.
func (m *Mirror) place(id, after string) {
	at := slices.Index(m.Order, id)
	if at > 0 && m.Order[at-1] == after || at == 0 && after == "" {
		return
	}
	if at >= 0 {
		m.Order = slices.Delete(m.Order, at, at+1)
	}
	to := 0
	if after != "" {
		if i := slices.Index(m.Order, after); i >= 0 {
			to = i + 1
		} else {
			to = len(m.Order)
		}
	}
	m.Order = slices.Insert(m.Order, to, id)
}

// Conversation is the thread as held, in order. A row not here yet is left
// out; a stale one shows what it was.
func (m *Mirror) Conversation() work.CodexConversation {
	conversation := m.Head
	conversation.Events = make([]work.CodexConversationEvent, 0, len(m.Order))
	for _, id := range m.Order {
		if row, held := m.Rows[id]; held {
			conversation.Events = append(conversation.Events, row.Event)
		}
	}
	return conversation
}
