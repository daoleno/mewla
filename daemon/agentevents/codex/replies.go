package codex

import (
	"encoding/json"
	"strings"

	"github.com/daoleno/mewla/daemon/livetext"
)

// StreamSource is the source a Codex reply carries in live text and in rows.
const StreamSource = "codex"

// MessageKey names a Codex assistant message by its item id: the app-server's
// agentMessage item id is the id of the response item Codex writes to its
// rollout, so a reply streaming live and the row the rollout gives it are one
// (the live text's message id and the row's stream key, work.CodexStreamKey,
// are both built from it).
func MessageKey(itemID string) string {
	return "codex:" + strings.TrimSpace(itemID)
}

// Replies feeds the text of one Worker's Codex replies, as its app-server
// streams them (item/agentMessage/delta), to the live text hub. A reply is one
// agentMessage item of the Worker's own thread: item/started opens it, each
// delta adds to it, item/completed ends it. Nothing else the server streams
// (reasoning, command output, plans, another thread's messages) is read.
//
// A message is read only from its start: one whose start came before this
// connection was attached shows when its final row lands, never as text
// missing its beginning. A message Codex abandons (a Stop, an error, a stream
// it retries as a new message) is never written to its rollout, so its live
// text goes with it. Used from one goroutine.
type Replies struct {
	hub     func() *livetext.Hub
	session string
	open    map[string]*codexReply
}

type codexReply struct {
	thread string
	stream *livetext.Stream
}

// NewReplies returns the feed of the Worker's Session. hub is read as each
// message starts (the daemon gives it after its followers start); while it
// returns nil nothing is read.
func NewReplies(hub func() *livetext.Hub, session string) *Replies {
	return &Replies{hub: hub, session: session, open: map[string]*codexReply{}}
}

// Notification takes one app-server notification; thread is the Worker's own
// thread (empty until the server named it: then nothing is read).
func (r *Replies) Notification(method string, params json.RawMessage, thread string) {
	if r == nil {
		return
	}
	thread = strings.TrimSpace(thread)
	switch method {
	case "item/started", "item/completed":
		var p struct {
			ThreadID string `json:"threadId"`
			Item     struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			} `json:"item"`
		}
		if json.Unmarshal(params, &p) != nil || p.Item.Type != "agentMessage" {
			return
		}
		id := strings.TrimSpace(p.Item.ID)
		if id == "" || thread == "" || p.ThreadID != thread {
			return
		}
		if method == "item/started" {
			r.start(thread, id)
			return
		}
		if open := r.open[id]; open != nil {
			open.stream.Close(true)
			delete(r.open, id)
		}
	case "item/agentMessage/delta":
		var p struct {
			ThreadID string `json:"threadId"`
			ItemID   string `json:"itemId"`
			Delta    string `json:"delta"`
		}
		if json.Unmarshal(params, &p) != nil || p.Delta == "" {
			return
		}
		if open := r.open[strings.TrimSpace(p.ItemID)]; open != nil && open.thread == p.ThreadID {
			open.stream.Text(0, p.Delta)
		}
	case "error", "turn/completed":
		// An error ends the message being written (Codex retries the request
		// as a new message, or fails the turn); a turn that ended leaves no
		// message of it open. Either way an open message was not kept.
		var p struct {
			ThreadID string `json:"threadId"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		r.discard(func(open *codexReply) bool { return open.thread == p.ThreadID })
	case "thread/started":
		// Another thread is the Worker's now: the old one's messages are not.
		r.discard(func(open *codexReply) bool { return open.thread != thread })
	}
}

func (r *Replies) start(thread, id string) {
	if r.open[id] != nil {
		return
	}
	// Codex writes one message at a time: one still open when the next starts
	// was cut off.
	r.discard(func(open *codexReply) bool { return open.thread == thread })
	var stream *livetext.Stream
	if r.hub != nil {
		stream = r.hub().OpenStream(r.session, StreamSource, MessageKey(id))
	}
	if stream == nil {
		return
	}
	r.open[id] = &codexReply{thread: thread, stream: stream}
}

// Close drops what is still open when the connection goes: a message whose
// end this feed cannot see shows when its final row lands.
func (r *Replies) Close() {
	if r == nil {
		return
	}
	r.discard(func(*codexReply) bool { return true })
}

func (r *Replies) discard(match func(*codexReply) bool) {
	for id, open := range r.open {
		if match(open) {
			open.stream.Discard()
			delete(r.open, id)
		}
	}
}
