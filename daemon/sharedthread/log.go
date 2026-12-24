// Package sharedthread carries a Session's thread from the computer that runs
// it to the one whose Brain started it. The running side keeps a Log of the
// thread as its own apps see it; the owning side keeps a Mirror and asks for
// what changed since the version it holds. A request names what it holds, so
// one whose answer was lost is asked again as it is: nothing is skipped and
// nothing comes twice, whatever the link does.
package sharedthread

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"

	"github.com/daoleno/mewla/daemon/work"
)

const (
	// ReplyBytes is about how much one reply carries: the channel is shared,
	// and one reply of a whole thread would hold back the row being written.
	ReplyBytes = 48 << 10
	// wantAtOnce bounds the ids one request names.
	wantAtOnce = 40
	// growthKept is how many lengths of a growing body are remembered; an
	// owner further behind gets the body whole.
	growthKept = 64
	// goneKept is how many removed ids are remembered; an owner from before
	// the oldest gets the index again.
	goneKept = 2000
)

// Request asks for the changes to a thread after version Since of run Epoch.
type Request struct {
	Epoch string `json:"epoch,omitempty"`
	Since uint64 `json:"since,omitempty"`
	// Want are rows the owner knows of and does not hold as they are now.
	Want []string `json:"want,omitempty"`
}

// Row is one event of the thread in a Reply.
type Row struct {
	ID string `json:"id"`
	// After is the id of the row before it ("" for the first).
	After string `json:"after,omitempty"`
	// Hash names the row's content.
	Hash string `json:"hash"`
	// Event is absent when the row did not fit: the owner asks for it (Want).
	Event *work.CodexConversationEvent `json:"event,omitempty"`
	// BodyFrom says Event's body is only what follows the first BodyFrom
	// bytes, which the owner holds since the version it asked from.
	BodyFrom int `json:"body_from,omitempty"`
}

// Reply brings an owner from its request's version to Version.
type Reply struct {
	Epoch   string `json:"epoch"`
	Version uint64 `json:"version"`
	// Index lists every row, in order, when the owner's version is not of
	// this run (or too old): it keeps the rows whose hash it holds.
	Index []Row `json:"index,omitempty"`
	Reset bool  `json:"reset,omitempty"`
	// Head is the conversation without its events, when it changed.
	Head    *work.CodexConversation `json:"head,omitempty"`
	Rows    []Row                   `json:"rows,omitempty"`
	Removed []string                `json:"removed,omitempty"`
}

type grown struct {
	version uint64
	length  int
}

type entry struct {
	event   work.CodexConversationEvent
	size    int
	hash    string
	version uint64
	// growth is how long the body was at each version since it last changed
	// by anything but growing at its end.
	growth []grown
}

// Log is a thread with the version each row last changed at.
type Log struct {
	mu          sync.Mutex
	epoch       string
	version     uint64
	order       []string
	rows        map[string]*entry
	gone        map[string]uint64
	floor       uint64 // removals up to here are forgotten
	head        work.CodexConversation
	headHash    string
	headVersion uint64
}

func NewLog() *Log {
	return &Log{epoch: newEpoch(), rows: map[string]*entry{}, gone: map[string]uint64{}}
}

func newEpoch() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

func hashOf(v any) (string, int) {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8]), len(raw)
}

// Update takes the thread as it is now and reports whether it changed.
func (l *Log) Update(conversation work.CodexConversation) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.version + 1
	changed := false
	order := make([]string, 0, len(conversation.Events))
	rows := make(map[string]*entry, len(conversation.Events))
	for _, event := range conversation.Events {
		if event.ID == "" {
			continue
		}
		hash, size := hashOf(event)
		held := l.rows[event.ID]
		if _, twice := rows[event.ID]; !twice {
			order = append(order, event.ID)
		}
		if held != nil && held.hash == hash {
			rows[event.ID] = held
			continue
		}
		changed = true
		row := &entry{event: event, size: size, hash: hash, version: next}
		if held != nil && strings.HasPrefix(event.Body, held.event.Body) {
			row.growth = append(row.growth, held.growth...)
			if len(row.growth) >= growthKept {
				row.growth = row.growth[len(row.growth)-growthKept+1:]
			}
		}
		row.growth = append(row.growth, grown{version: next, length: len(event.Body)})
		rows[event.ID] = row
	}
	for id := range l.rows {
		if _, still := rows[id]; !still {
			l.gone[id] = next
			changed = true
		}
	}
	for id := range rows {
		delete(l.gone, id)
	}
	head := conversation
	head.Events = nil
	headHash, _ := hashOf(head)
	if headHash != l.headHash {
		l.head, l.headHash, l.headVersion = head, headHash, next
		changed = true
	}
	moved := !sameOrder(l.order, order, rows, l.rows)
	l.order, l.rows = order, rows
	if moved {
		// Rows changed places: every owner takes the order anew.
		l.epoch, l.floor, l.gone = newEpoch(), next, map[string]uint64{}
		changed = true
	}
	if changed {
		l.version = next
	}
	if len(l.gone) > goneKept {
		l.gone, l.floor = map[string]uint64{}, next
	}
	return changed
}

// sameOrder reports whether the rows in both lists stand in the same order.
func sameOrder(before, after []string, now, old map[string]*entry) bool {
	i := 0
	for _, id := range after {
		if _, known := old[id]; !known {
			continue
		}
		for i < len(before) {
			if _, still := now[before[i]]; still {
				break
			}
			i++
		}
		if i >= len(before) || before[i] != id {
			return false
		}
		i++
	}
	return true
}

// Behind reports whether an Answer to req would say anything.
func (l *Log) Behind(req Request) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.strangerLocked(req) || req.Since < l.version || len(req.Want) > 0
}

func (l *Log) strangerLocked(req Request) bool {
	return req.Epoch != l.epoch || req.Since > l.version || req.Since < l.floor
}

// Answer is what brings the owner from req to the thread as it is now, with
// the newest rows first when not all fit.
func (l *Log) Answer(req Request) Reply {
	l.mu.Lock()
	defer l.mu.Unlock()
	reply := Reply{Epoch: l.epoch, Version: l.version}
	at := make(map[string]int, len(l.order))
	for i, id := range l.order {
		at[id] = i
	}
	after := func(i int) string {
		if i == 0 {
			return ""
		}
		return l.order[i-1]
	}
	room := ReplyBytes
	send := map[int]Row{}
	take := func(i int, since uint64) bool {
		id := l.order[i]
		row := l.rows[id]
		event, size, from := row.event, row.size, 0
		if since > 0 {
			for _, g := range row.growth {
				if g.version > since {
					break
				}
				from = g.length
			}
			event.Body = event.Body[from:]
			size -= from
		}
		if size > room && room < ReplyBytes {
			return false
		}
		room -= size
		send[i] = Row{ID: id, After: after(i), Hash: row.hash, Event: &event, BodyFrom: from}
		return true
	}
	if l.strangerLocked(req) {
		head := l.head
		reply.Reset, reply.Head = true, &head
		reply.Index = make([]Row, len(l.order))
		for i, id := range l.order {
			reply.Index[i] = Row{ID: id, Hash: l.rows[id].hash}
		}
		for i := len(l.order) - 1; i >= 0 && take(i, 0); i-- {
		}
	} else {
		if l.headVersion > req.Since {
			head := l.head
			reply.Head = &head
		}
		for id, version := range l.gone {
			if version > req.Since {
				reply.Removed = append(reply.Removed, id)
			}
		}
		full := false
		for i := len(l.order) - 1; i >= 0; i-- {
			row := l.rows[l.order[i]]
			if row.version <= req.Since {
				continue
			}
			if full = full || !take(i, req.Since); full {
				send[i] = Row{ID: l.order[i], After: after(i), Hash: row.hash}
			}
		}
		// The rows asked for by id go whole: what the owner holds of them, if
		// anything, is not what it held at Since. One goes however full the
		// reply is, so a busy thread still fills in.
		first := true
		for _, id := range req.Want {
			i, here := at[id]
			if !here {
				reply.Removed = append(reply.Removed, id)
				continue
			}
			if row, sent := send[i]; sent && row.Event != nil && row.BodyFrom == 0 {
				continue
			}
			if first {
				room = ReplyBytes
			}
			if !take(i, 0) {
				break
			}
			first = false
		}
	}
	for i := range l.order {
		if row, ok := send[i]; ok {
			reply.Rows = append(reply.Rows, row)
		}
	}
	return reply
}
