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

// pendingLimit bounds the text a message keeps while its turn is not known
// to be public yet (the moment between the turn's start and the attach that
// names its prompt).
const pendingLimit = 1 << 20

// turnLimit bounds the turns whose verdict is remembered: only the running
// turn's ever matters.
const turnLimit = 16

// Replies feeds the text of one Worker's Codex replies, as its app-server
// streams them (item/agentMessage/delta), to the live text hub. A reply is one
// agentMessage item of the Worker's own thread: item/started opens it, each
// delta adds to it, item/completed ends it. Nothing else the server streams
// (reasoning, command output, plans, another thread's messages) is read.
//
// A message shows only in a turn whose prompt is known and is not private
// (Brain's activation, bootstrap and handoff prompts: the private predicate),
// the same turns Chat shows once final (work.SuppressPrivateHostTurns). The
// prompt is the turn's userMessage item, seen as it starts or, for a turn that
// started before this connection was attached, in the thread the attach
// returned; until then the message's text waits here, shown to no one. A
// message is read only from its start: one whose start came before this
// connection was attached shows when its final row lands, never as text
// missing its beginning. A message Codex abandons (a Stop, an error, a stream
// it retries as a new message) is never written to its rollout, so its live
// text goes with it. Used from one goroutine.
type Replies struct {
	hub     func() *livetext.Hub
	session string
	private func(prompt string) bool
	open    map[string]*codexReply
	// turns holds, per turn of the Worker's thread, whether its latest prompt
	// is public.
	turns map[string]bool
}

type codexReply struct {
	thread, turn string
	// stream is nil while the turn's verdict is unknown: text waits in held.
	stream *livetext.Stream
	held   strings.Builder
}

// NewReplies returns the feed of the Worker's Session. hub is read as each
// message shows (the daemon gives it after its followers start); while it
// returns nil nothing is read. private says a prompt opens a turn Chat never
// shows; nil calls none private.
func NewReplies(hub func() *livetext.Hub, session string, private func(prompt string) bool) *Replies {
	return &Replies{hub: hub, session: session, private: private, open: map[string]*codexReply{}, turns: map[string]bool{}}
}

type itemParams struct {
	ThreadID string          `json:"threadId"`
	TurnID   string          `json:"turnId"`
	Item     json.RawMessage `json:"item"`
}

type threadItem struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

func (i threadItem) prompt() string {
	var parts []string
	for _, c := range i.Content {
		if c.Type == "text" && c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n")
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
		var p itemParams
		var item threadItem
		if json.Unmarshal(params, &p) != nil || json.Unmarshal(p.Item, &item) != nil {
			return
		}
		if thread == "" || p.ThreadID != thread {
			return
		}
		switch item.Type {
		case "userMessage":
			r.verdict(thread, p.TurnID, item)
		case "agentMessage":
			id := strings.TrimSpace(item.ID)
			if id == "" {
				return
			}
			if method == "item/started" {
				r.start(thread, p.TurnID, id)
				return
			}
			if open := r.open[id]; open != nil {
				if open.stream != nil {
					open.stream.Close(true)
				}
				// A message that completes before its turn was named shows
				// only as its final row.
				delete(r.open, id)
			}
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
		open := r.open[strings.TrimSpace(p.ItemID)]
		if open == nil || open.thread != p.ThreadID {
			return
		}
		if open.stream != nil {
			open.stream.Text(0, p.Delta)
		} else if open.held.Len()+len(p.Delta) <= pendingLimit {
			open.held.WriteString(p.Delta)
		} else {
			delete(r.open, strings.TrimSpace(p.ItemID))
		}
	case "error", "turn/completed":
		// An error ends the message being written (Codex retries the request
		// as a new message, or fails the turn); a turn that ended leaves no
		// message of it open. Either way an open message was not kept.
		var p struct {
			ThreadID string `json:"threadId"`
			TurnID   string `json:"turnId"`
			Turn     struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		r.discard(func(open *codexReply) bool { return open.thread == p.ThreadID })
		if method == "turn/completed" && p.ThreadID == thread {
			delete(r.turns, p.Turn.ID)
		}
	case "thread/started":
		// Another thread is the Worker's now: the old one's messages are not.
		r.discard(func(open *codexReply) bool { return open.thread != thread })
	}
}

// Resumed takes the thread an attach returned ({"thread": Thread}): the
// prompts of a turn that started before this connection could see it.
func (r *Replies) Resumed(threadJSON json.RawMessage, thread string) {
	if r == nil || strings.TrimSpace(thread) == "" {
		return
	}
	var described struct {
		Thread struct {
			ID    string `json:"id"`
			Turns []struct {
				ID    string       `json:"id"`
				Items []threadItem `json:"items"`
			} `json:"turns"`
		} `json:"thread"`
	}
	if json.Unmarshal(threadJSON, &described) != nil || described.Thread.ID != thread {
		return
	}
	turns := described.Thread.Turns
	if len(turns) > turnLimit {
		turns = turns[len(turns)-turnLimit:]
	}
	for _, turn := range turns {
		for _, item := range turn.Items {
			if item.Type == "userMessage" {
				r.verdict(thread, turn.ID, item)
			}
		}
	}
}

// verdict records whether the turn's latest prompt is public, and shows or
// drops the messages that waited for it.
func (r *Replies) verdict(thread, turn string, item threadItem) {
	turn = strings.TrimSpace(turn)
	if turn == "" {
		return
	}
	public := r.private == nil || !r.private(item.prompt())
	if _, known := r.turns[turn]; !known && len(r.turns) >= turnLimit {
		clear(r.turns)
	}
	r.turns[turn] = public
	for id, open := range r.open {
		if open.thread != thread || open.turn != turn {
			continue
		}
		if !public {
			if open.stream != nil {
				open.stream.Discard()
			}
			delete(r.open, id)
			continue
		}
		if open.stream == nil {
			r.show(id, open)
		}
	}
}

func (r *Replies) start(thread, turn, id string) {
	if r.open[id] != nil {
		return
	}
	// Codex writes one message at a time: one still open when the next starts
	// was cut off.
	r.discard(func(open *codexReply) bool { return open.thread == thread })
	public, known := r.turns[strings.TrimSpace(turn)]
	if known && !public {
		return
	}
	open := &codexReply{thread: thread, turn: strings.TrimSpace(turn)}
	r.open[id] = open
	if known {
		r.show(id, open)
	}
}

// show opens the message's live text, with what it held.
func (r *Replies) show(id string, open *codexReply) {
	var hub *livetext.Hub
	if r.hub != nil {
		hub = r.hub()
	}
	stream := hub.OpenStream(r.session, StreamSource, MessageKey(id))
	if stream == nil {
		// Live text is off: nothing of this message is read.
		delete(r.open, id)
		return
	}
	open.stream = stream
	stream.Text(0, open.held.String())
	open.held.Reset()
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
			if open.stream != nil {
				open.stream.Discard()
			}
			delete(r.open, id)
		}
	}
}
