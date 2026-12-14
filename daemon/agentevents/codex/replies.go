package codex

import (
	"encoding/json"
	"strings"

	"github.com/daoleno/mewla/daemon/livetext"
)

// StreamSource is the source a Codex reply carries in live text and in rows.
const StreamSource = "codex"

// MessageKey names a Codex assistant message by its turn and item id: the
// app-server's turn id and agentMessage item id are the turn_id and response
// item id Codex writes to its rollout, so a reply streaming live and the row
// the rollout gives it are one (the live text's message id and the row's
// stream key, work.CodexStreamKey, are both built from them). The turn keeps
// apart two replies a provider gave one item id.
func MessageKey(turnID, itemID string) string {
	return "codex:" + strings.TrimSpace(turnID) + "/" + strings.TrimSpace(itemID)
}

// MessageItem is the item id of a message key (empty for another source's).
func MessageItem(messageKey string) string {
	rest, ok := strings.CutPrefix(messageKey, "codex:")
	if !ok {
		return ""
	}
	_, item, _ := strings.Cut(rest, "/")
	return item
}

// pendingLimit bounds the text a message keeps while its turn is not known
// to be public yet (the moment between the turn's start and the attach that
// names its prompt).
const pendingLimit = 1 << 20

// turnLimit bounds the turns whose verdict, or end, is remembered: only the
// running turn's ever matters.
const turnLimit = 16

// finishedLimit bounds the finished messages kept to be dropped when the
// Worker's thread changes (the hub keeps fewer per Session).
const finishedLimit = 8

// Replies feeds the text of one Worker's Codex replies, as its app-server
// streams them (item/agentMessage/delta), to the live text hub. A reply is one
// agentMessage item of the Worker's own thread: item/started opens it, each
// delta adds to it, item/completed ends it. Nothing else the server streams
// (reasoning, command output, plans, another thread's messages) is read.
//
// Every notification names its thread, turn and item, and is taken only by
// the message with all three: an earlier turn's late delta, completion, error
// or end never touches the running turn's message, the same item id in
// another turn is another message, and one missing any of the three is not
// read (the message shows as its final row). A turn's end or error ends only
// that turn's messages; a turn that ended starts nothing again.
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
// text goes with it. When the Worker's thread changes, everything of the old
// thread goes, finished messages too, and what was known of its turns: a new
// thread's turn is named by its own prompt and ends by its own end, whatever
// ids the old thread used. Another thread's notification (a subagent's, a
// title's) changes nothing.
//
// Only a turn that can still be running shows. Once the thread's running turn
// is known (turn/started, or the attach naming the turn in progress), a late
// start of any other turn is not read, however old; a turn the attach found
// completed, interrupted or failed is over. Used from one goroutine.
type Replies struct {
	hub     func() *livetext.Hub
	session string
	private func(prompt string) bool
	open    map[messageID]*codexReply
	// finished are the messages that completed, newest last, for a thread
	// change to drop.
	finished []*codexReply
	// thread is the Worker's thread everything here is of.
	thread string
	// turns holds, per turn of the thread, whether its latest prompt is
	// public; ended, the turns that ended.
	turns map[string]bool
	ended map[string]bool
	// active is the thread's running turn once activeKnown: from turn/started,
	// or from the attach (none when it found no turn in progress).
	active      string
	activeKnown bool
}

// messageID is a message's place: its thread, turn and item.
type messageID struct{ thread, turn, item string }

type codexReply struct {
	id messageID
	// stream is nil while the turn's verdict is unknown: text waits in held.
	stream *livetext.Stream
	held   strings.Builder
}

// NewReplies returns the feed of the Worker's Session. hub is read as each
// message shows (the daemon gives it after its followers start); while it
// returns nil nothing is read. private says a prompt opens a turn Chat never
// shows; nil calls none private.
func NewReplies(hub func() *livetext.Hub, session string, private func(prompt string) bool) *Replies {
	return &Replies{hub: hub, session: session, private: private, open: map[messageID]*codexReply{},
		turns: map[string]bool{}, ended: map[string]bool{}}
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
	r.follow(thread)
	switch method {
	case "item/started", "item/completed":
		var p itemParams
		var item threadItem
		if json.Unmarshal(params, &p) != nil || json.Unmarshal(p.Item, &item) != nil {
			return
		}
		id := messageID{thread: p.ThreadID, turn: strings.TrimSpace(p.TurnID), item: strings.TrimSpace(item.ID)}
		if thread == "" || id.thread != thread || id.turn == "" {
			return
		}
		switch item.Type {
		case "userMessage":
			r.verdict(thread, id.turn, item)
		case "agentMessage":
			if id.item == "" {
				return
			}
			if method == "item/started" {
				r.start(id)
				return
			}
			if open := r.open[id]; open != nil {
				delete(r.open, id)
				if open.stream != nil {
					open.stream.Close(true)
					r.finish(open)
				}
				// A message that completes before its turn was named shows
				// only as its final row.
			}
		}
	case "item/agentMessage/delta":
		var p struct {
			ThreadID string `json:"threadId"`
			TurnID   string `json:"turnId"`
			ItemID   string `json:"itemId"`
			Delta    string `json:"delta"`
		}
		if json.Unmarshal(params, &p) != nil || p.Delta == "" {
			return
		}
		id := messageID{thread: p.ThreadID, turn: strings.TrimSpace(p.TurnID), item: strings.TrimSpace(p.ItemID)}
		open := r.open[id]
		if open == nil {
			return
		}
		if open.stream != nil {
			open.stream.Text(0, p.Delta)
		} else if open.held.Len()+len(p.Delta) <= pendingLimit {
			open.held.WriteString(p.Delta)
		} else {
			delete(r.open, id)
		}
	case "turn/started":
		// A turn starting means the thread's earlier turns ended: what they
		// left open was cut off.
		var p struct {
			ThreadID string `json:"threadId"`
			Turn     struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		turn := ""
		if json.Unmarshal(params, &p) == nil {
			turn = strings.TrimSpace(p.Turn.ID)
		}
		if thread == "" || p.ThreadID != thread || turn == "" || r.ended[turn] {
			return
		}
		r.active, r.activeKnown = turn, true
		r.discard(func(open *codexReply) bool { return open.id.turn != turn })
	case "error", "turn/completed":
		// An error ends the message being written (Codex retries the request
		// as a new message, or fails the turn); a turn that ended leaves no
		// message of it open. Either way an open message of that turn was not
		// kept; another turn's is not touched. An error that names no turn
		// cannot be placed: the thread's open messages show as final rows.
		var p struct {
			ThreadID string `json:"threadId"`
			TurnID   string `json:"turnId"`
			Turn     struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		if json.Unmarshal(params, &p) != nil || thread == "" || p.ThreadID != thread {
			return
		}
		turn := strings.TrimSpace(p.TurnID)
		if method == "turn/completed" {
			turn = strings.TrimSpace(p.Turn.ID)
		}
		r.discard(func(open *codexReply) bool { return turn == "" || open.id.turn == turn })
		if method == "turn/completed" && turn != "" {
			delete(r.turns, turn)
			r.remember(r.ended, turn, true)
		}
	}
}

// follow makes thread the one everything here is of: when the Worker's
// thread changes, nothing of the old one stays, a finished message included
// (its id may come again in the new thread, with other words), nor what was
// known of its turns (the new thread's turn ids are its own).
func (r *Replies) follow(thread string) {
	if thread == "" || thread == r.thread {
		return
	}
	r.discard(func(*codexReply) bool { return true })
	for _, done := range r.finished {
		done.stream.Discard()
	}
	r.finished = nil
	clear(r.turns)
	clear(r.ended)
	r.active, r.activeKnown = "", false
	r.thread = thread
}

// live says a turn of the thread can still be running: it has an id, has not
// ended, and is the running turn when that is known.
func (r *Replies) live(turn string) bool {
	return turn != "" && !r.ended[turn] && (!r.activeKnown || turn == r.active)
}

// Resumed takes the thread an attach returned ({"thread": Thread}): which of
// its turns is in progress, and that turn's prompt, for a turn that started
// before this connection could see it. A turn the thread reports completed,
// interrupted or failed (or with no status) is over: a late start of it is
// not read. The attach can answer after this connection already saw a newer
// turn start; that turn stays the running one.
func (r *Replies) Resumed(threadJSON json.RawMessage, thread string) {
	thread = strings.TrimSpace(thread)
	if r == nil || thread == "" {
		return
	}
	var described struct {
		Thread struct {
			ID    string `json:"id"`
			Turns []struct {
				ID     string       `json:"id"`
				Status string       `json:"status"`
				Items  []threadItem `json:"items"`
			} `json:"turns"`
		} `json:"thread"`
	}
	if json.Unmarshal(threadJSON, &described) != nil || described.Thread.ID != thread {
		return
	}
	r.follow(thread)
	running := ""
	for _, turn := range described.Thread.Turns {
		id := strings.TrimSpace(turn.ID)
		if id == "" {
			continue
		}
		if turn.Status == "inProgress" {
			running = id
			continue
		}
		if !(r.activeKnown && id == r.active) {
			delete(r.turns, id)
			r.remember(r.ended, id, true)
		}
	}
	if !r.activeKnown {
		r.active, r.activeKnown = running, true
	}
	r.discard(func(open *codexReply) bool { return !r.live(open.id.turn) })
	for _, turn := range described.Thread.Turns {
		if strings.TrimSpace(turn.ID) != running || running == "" {
			continue
		}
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
	if !r.live(turn) {
		return
	}
	public := r.private == nil || !r.private(item.prompt())
	r.remember(r.turns, turn, public)
	for id, open := range r.open {
		if id.thread != thread || id.turn != turn {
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
			r.show(open)
		}
	}
}

// remember sets one turn's entry, bounding the map.
func (r *Replies) remember(turns map[string]bool, turn string, value bool) {
	if _, known := turns[turn]; !known && len(turns) >= turnLimit {
		clear(turns)
	}
	turns[turn] = value
}

func (r *Replies) start(id messageID) {
	if !r.live(id.turn) {
		return
	}
	if open := r.open[id]; open != nil {
		return
	}
	// Codex writes one message at a time: the turn's message still open when
	// the next starts was cut off.
	r.discard(func(open *codexReply) bool { return open.id.thread == id.thread && open.id.turn == id.turn })
	public, known := r.turns[id.turn]
	if known && !public {
		return
	}
	open := &codexReply{id: id}
	r.open[id] = open
	if known {
		r.show(open)
	}
}

// show opens the message's live text, with what it held.
func (r *Replies) show(open *codexReply) {
	var hub *livetext.Hub
	if r.hub != nil {
		hub = r.hub()
	}
	stream := hub.OpenStream(r.session, StreamSource, MessageKey(open.id.turn, open.id.item))
	if stream == nil {
		// Live text is off: nothing of this message is read.
		delete(r.open, open.id)
		return
	}
	open.stream = stream
	stream.Text(0, open.held.String())
	open.held.Reset()
}

// finish keeps a completed message for a thread change to drop.
func (r *Replies) finish(done *codexReply) {
	r.finished = append(r.finished, done)
	if len(r.finished) > finishedLimit {
		r.finished = r.finished[len(r.finished)-finishedLimit:]
	}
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
