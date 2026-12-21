// Package livetext keeps the text of the model replies that are streaming
// through Mewla's own gateway to a Session's agent, so Brain Chat can show a
// Claude reply while it is being written instead of only once Claude writes
// it to its transcript. Nothing here is durable: it is the live tail of a
// reply, read by the Brain Chat subscription and gone a minute after the
// reply ends. It is on unless the flag file says off.
package livetext

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// FlagFile is the file, in the daemon's state directory, that holds a
// machine's choice: live text is on unless it reads "off". `mewla brain
// live-text on|off` writes it.
const FlagFile = "brain-live-text"

// FlagOn reads the flag file in stateDir: on without the file (live text is on
// by default) and with any content but "off".
func FlagOn(stateDir string) bool {
	data, err := os.ReadFile(stateDir + string(os.PathSeparator) + FlagFile)
	return err != nil || strings.TrimSpace(string(data)) != "off"
}

// keep is how long an ended reply stays, for its final transcript row to land.
const keep = time.Minute

// maxReplies bounds the replies kept per Session (the main thread's and the
// side calls running beside it).
const maxReplies = 6

// Hub holds the streaming replies by Session.
type Hub struct {
	flagPath string
	now      func() time.Time
	// host names the Brain host Session, the only one whose replies are read.
	host func() string
	// workers, when set and true for a Session, has its replies read too.
	workers func(sessionID string) bool

	flagMu      sync.Mutex
	flagChecked time.Time
	flagOn      bool

	mu       sync.Mutex
	sessions map[string][]*reply
	seq      uint64
	version  atomic.Uint64
}

// NewHub returns a Hub whose flag lives in stateDir. An empty stateDir keeps it
// off (no machine to choose on).
func NewHub(stateDir string) *Hub {
	h := &Hub{now: time.Now, sessions: map[string][]*reply{}}
	if strings.TrimSpace(stateDir) != "" {
		h.flagPath = stateDir + string(os.PathSeparator) + FlagFile
	}
	return h
}

// SetHost names the Brain host Session: the only Session whose replies are
// read. Without it none is.
func (h *Hub) SetHost(host func() string) { h.host = host }

// SetWorkers says whether a Worker Session's replies are read as well: while
// cards are on, an answer is drawn as it is written in any Session's chat, so
// the gateway reads each Worker's main-thread replies as it reads the host's.
func (h *Hub) SetWorkers(read func(sessionID string) bool) { h.workers = read }

// SetClock replaces the Hub's clock (tests).
func (h *Hub) SetClock(now func() time.Time) { h.now = now }

// Enabled reports the flag, read at most once a second.
func (h *Hub) Enabled() bool {
	if h == nil || h.flagPath == "" {
		return false
	}
	h.flagMu.Lock()
	defer h.flagMu.Unlock()
	now := h.now()
	if now.Sub(h.flagChecked) < time.Second && !h.flagChecked.IsZero() {
		return h.flagOn
	}
	h.flagOn, h.flagChecked = FlagOn(filepath.Dir(h.flagPath)), now
	return h.flagOn
}

// Version moves whenever a reply's text or state changes.
func (h *Hub) Version() uint64 {
	if h == nil {
		return 0
	}
	return h.version.Load()
}

// LastUser names the request's last message: the digests of its text blocks
// and the tool_use ids its tool results answer. The main thread's request is
// the one whose last message is the latest user record of the transcript.
type LastUser struct {
	TextSHA256    []string
	ToolResultIDs []string
}

// Block is one text block of a reply.
type Block struct {
	// Ordinal is the block's place among the reply's text blocks, from 1.
	Ordinal int
	// Text is what may show now (Shown, with the hold-back applied).
	Text string
	// Streamed is all of the block's text received so far.
	Streamed string
	// At is when the block's first text arrived: the row's place in the thread,
	// the same while it grows.
	At time.Time
}

// Reply is a snapshot of one streaming reply.
type Reply struct {
	ID        uint64
	MessageID string
	LastUser  LastUser
	Started   time.Time
	Ended     bool
	Complete  bool
	// Compaction marks the agent summarizing its own conversation: its text is
	// the agent's context, never read, and Chat shows only that it runs.
	Compaction bool
	// Source names the agent a reply of its own extension came from ("pi");
	// empty for a Claude reply read off the gateway.
	Source string
	// Trusted marks a reply the agent itself reports (its extension names the
	// Session and the reply), so it needs no match to the transcript's last
	// user record: the gateway's replies do, being read off a wire shared by
	// every thread of the agent.
	Trusted bool
	Blocks  []Block
}

type arrival struct {
	at  time.Time
	end int
}

type block struct {
	ordinal  int
	text     strings.Builder
	arrivals []arrival
	done     bool
}

type reply struct {
	id       uint64
	session  string
	lastUser LastUser
	started  time.Time
	// compaction: the request asks for the conversation's summary.
	compaction bool
	messageID  string
	source     string
	trusted    bool
	blocks     map[int]*block // by content block index
	order      []int
	ended      time.Time
	complete   bool
}

// Replies returns the Session's replies as they may show now, oldest first.
func (h *Hub) Replies(sessionID string) []Reply {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	kept := h.pruneLocked(sessionID, now)
	if len(kept) == 0 {
		return nil
	}
	out := make([]Reply, 0, len(kept))
	for _, r := range kept {
		out = append(out, r.snapshot(now))
	}
	return out
}

// OldestID is the id of the oldest reply the hub holds, in any Session (0 when
// it holds none). Reply ids only grow and are shared by every Session, so what
// a subscriber kept of replies older than this is never read again.
func (h *Hub) OldestID() uint64 {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var oldest uint64
	for _, list := range h.sessions {
		for _, r := range list {
			if oldest == 0 || r.id < oldest {
				oldest = r.id
			}
		}
	}
	return oldest
}

// pruneLocked drops the Session's replies that ended more than keep ago and
// returns the rest.
func (h *Hub) pruneLocked(sessionID string, now time.Time) []*reply {
	list := h.sessions[sessionID]
	kept := list[:0]
	for _, r := range list {
		if !r.ended.IsZero() && now.Sub(r.ended) > keep {
			continue
		}
		kept = append(kept, r)
	}
	if len(kept) == 0 {
		delete(h.sessions, sessionID)
		return nil
	}
	h.sessions[sessionID] = kept
	return kept
}

func (r *reply) snapshot(now time.Time) Reply {
	snap := Reply{ID: r.id, MessageID: r.messageID, LastUser: r.lastUser, Started: r.started, Ended: !r.ended.IsZero(), Complete: r.complete, Compaction: r.compaction, Source: r.source, Trusted: r.trusted}
	horizon := now.Add(-HoldBack)
	if !r.ended.IsZero() {
		// An ended reply shows nothing that came after it stopped being read.
		if end := r.ended.Add(-HoldBack); end.Before(horizon) {
			horizon = end
		}
	}
	for _, index := range r.order {
		b := r.blocks[index]
		all := b.text.String()
		visible, at := 0, time.Time{}
		if len(b.arrivals) > 0 {
			at = b.arrivals[0].at
		}
		if r.complete || r.trusted {
			// A reply the agent reports is exactly what it holds: a stop
			// (Esc) keeps all of it, so nothing waits out the hold-back.
			visible = len(all)
		} else {
			for _, a := range b.arrivals {
				if a.at.After(horizon) {
					break
				}
				visible = a.end
			}
		}
		snap.Blocks = append(snap.Blocks, Block{Ordinal: b.ordinal, Text: Shown(all[:visible], r.complete), Streamed: all, At: at})
	}
	return snap
}

// OpenReply starts reading one model reply streaming to the Session's agent:
// header and body are the agent's request. It returns nil, and nothing is
// read, unless live text is on, the Session is the Brain host (or a Worker
// while SetWorkers says so) and the request is a main-thread candidate: a
// streamed Messages request with tools, not a subagent's. Any other Worker's
// request is not even parsed. A compaction is read only for when it starts and
// ends: none of its text is kept.
func (h *Hub) OpenReply(sessionID string, header http.Header, body []byte) io.WriteCloser {
	sessionID = strings.TrimSpace(sessionID)
	if h == nil || sessionID == "" || !h.Enabled() {
		return nil
	}
	host := h.host != nil && strings.TrimSpace(h.host()) == sessionID
	if !host && (h.workers == nil || !h.workers(sessionID)) {
		return nil
	}
	if strings.TrimSpace(header.Get("X-Claude-Code-Agent-Id")) != "" {
		return nil
	}
	lastUser, compaction, ok := mainThreadCandidate(body)
	if !ok {
		return nil
	}
	h.mu.Lock()
	h.seq++
	r := &reply{id: h.seq, session: sessionID, lastUser: lastUser, compaction: compaction, started: h.now(), blocks: map[int]*block{}}
	list := append(h.sessions[sessionID], r)
	if len(list) > maxReplies {
		list = list[len(list)-maxReplies:]
	}
	h.sessions[sessionID] = list
	h.mu.Unlock()
	h.version.Add(1)
	return &replyWriter{hub: h, reply: r}
}

// compactionPrompt opens each of the instructions Claude Code (2.1.337) sends
// to have the conversation summarized (whole, its recent part, or for a
// continuing session). The request is otherwise a turn like any other: same
// tools, headers and system, the instructions appended to the last user
// message, after the tool results of the latest call when compaction comes
// mid-turn, so by its last message alone it continues the transcript.
const compactionPrompt = "Your task is to create a detailed summary of "

// mainThreadCandidate reads what of the request decides whether its reply may
// be the main thread's, and whether it is a compaction.
func mainThreadCandidate(body []byte) (LastUser, bool, bool) {
	var req struct {
		Stream   bool              `json:"stream"`
		Tools    []json.RawMessage `json:"tools"`
		System   json.RawMessage   `json:"system"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &req) != nil || !req.Stream || len(req.Tools) == 0 || len(req.Messages) == 0 {
		return LastUser{}, false, false
	}
	if bytes.Contains(req.System, []byte("cc_is_subagent=true")) {
		return LastUser{}, false, false
	}
	// Claude Code (2.1.337) may end a request with its own mid-conversation
	// system messages (the deferred tools, the permission mode's notes): the
	// request's last message is the user message before them.
	end := len(req.Messages) - 1
	for end > 0 && req.Messages[end].Role == "system" {
		end--
	}
	last := req.Messages[end]
	if last.Role != "user" {
		return LastUser{}, false, false
	}
	var out LastUser
	var text string
	if json.Unmarshal(last.Content, &text) == nil {
		out.TextSHA256 = append(out.TextSHA256, digest(text))
		return out, strings.Contains(text, compactionPrompt), true
	}
	var blocks []struct {
		Type      string `json:"type"`
		Text      string `json:"text"`
		ToolUseID string `json:"tool_use_id"`
	}
	if json.Unmarshal(last.Content, &blocks) != nil {
		return LastUser{}, false, false
	}
	compaction := false
	for _, b := range blocks {
		switch b.Type {
		case "text":
			compaction = compaction || strings.Contains(b.Text, compactionPrompt)
			out.TextSHA256 = append(out.TextSHA256, digest(b.Text))
		case "tool_result":
			if id := strings.TrimSpace(b.ToolUseID); id != "" {
				out.ToolResultIDs = append(out.ToolResultIDs, id)
			}
		}
	}
	if len(out.TextSHA256) == 0 && len(out.ToolResultIDs) == 0 {
		return LastUser{}, false, false
	}
	return out, compaction, true
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// replyWriter takes the reply's bytes as the agent gets them (after any
// translation) and reads the server-sent events out of them.
type replyWriter struct {
	hub     *Hub
	reply   *reply
	pending []byte
	off     bool
}

func (w *replyWriter) Write(p []byte) (int, error) {
	if w.off {
		return len(p), nil
	}
	w.pending = append(w.pending, p...)
	for {
		end, skip := eventEnd(w.pending)
		if end < 0 {
			break
		}
		w.event(w.pending[:end])
		w.pending = w.pending[end+skip:]
	}
	if len(w.pending) > 1<<20 {
		// Not a stream of events: stop reading it.
		w.off, w.pending = true, nil
	}
	return len(p), nil
}

func eventEnd(b []byte) (int, int) {
	if i := bytes.Index(b, []byte("\n\n")); i >= 0 {
		if j := bytes.Index(b, []byte("\r\n\r\n")); j >= 0 && j < i {
			return j, 4
		}
		return i, 2
	}
	if j := bytes.Index(b, []byte("\r\n\r\n")); j >= 0 {
		return j, 4
	}
	return -1, 0
}

func (w *replyWriter) event(raw []byte) {
	var data []byte
	for _, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimRight(line, "\r")
		if rest, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			data = append(data, bytes.TrimPrefix(rest, []byte(" "))...)
		}
	}
	if len(data) == 0 {
		return
	}
	var ev struct {
		Type    string `json:"type"`
		Index   int    `json:"index"`
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
		ContentBlock struct {
			Type string `json:"type"`
		} `json:"content_block"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	}
	if json.Unmarshal(data, &ev) != nil {
		return
	}
	h, r := w.hub, w.reply
	now := h.now()
	h.mu.Lock()
	changed := false
	switch ev.Type {
	case "message_start":
		if r.messageID == "" {
			r.messageID = strings.TrimSpace(ev.Message.ID)
			changed = true
		}
	case "content_block_start":
		if ev.ContentBlock.Type == "text" && r.blocks[ev.Index] == nil && !r.compaction {
			r.blocks[ev.Index] = &block{ordinal: len(r.order) + 1}
			r.order = append(r.order, ev.Index)
			changed = true
		}
	case "content_block_delta":
		if b := r.blocks[ev.Index]; b != nil && ev.Delta.Type == "text_delta" && ev.Delta.Text != "" {
			b.text.WriteString(ev.Delta.Text)
			b.arrivals = append(b.arrivals, arrival{at: now, end: b.text.Len()})
			changed = true
		}
	case "content_block_stop":
		if b := r.blocks[ev.Index]; b != nil {
			b.done = true
		}
	case "message_stop":
		r.complete = true
		changed = true
	case "error":
		w.off = true
	}
	h.mu.Unlock()
	if changed {
		h.version.Add(1)
	}
}

// Close ends the reply: complete when the model finished it, otherwise cut
// off (Esc, a lost connection, an error) and frozen at what came before.
func (w *replyWriter) Close() error {
	h := w.hub
	h.mu.Lock()
	if w.reply.ended.IsZero() {
		w.reply.ended = h.now()
	}
	h.mu.Unlock()
	h.version.Add(1)
	return nil
}

// Stream is one reply the agent itself reports, text block by text block as it
// writes them (Pi's extension). Unlike a reply read off the gateway it is
// bound to its Session by the agent, and ends when the agent says so.
type Stream struct {
	hub   *Hub
	reply *reply
}

// OpenStream starts a reply of the named agent for the Session. messageID
// names it (the agent's own id for the message, the same one the transcript's
// stream keys carry). It returns nil, and nothing is kept, while live text is
// off. Any Session may stream, not only the Brain host: Worker chat shows its
// Pi replies the same way.
func (h *Hub) OpenStream(sessionID, source, messageID string) *Stream {
	sessionID = strings.TrimSpace(sessionID)
	if h == nil || sessionID == "" || !h.Enabled() {
		return nil
	}
	h.mu.Lock()
	now := h.now()
	// Nobody may be reading this Session or the others: ended replies go as
	// new ones come, not only when a subscriber looks.
	for id := range h.sessions {
		h.pruneLocked(id, now)
	}
	h.seq++
	r := &reply{id: h.seq, session: sessionID, started: now, messageID: strings.TrimSpace(messageID),
		source: strings.TrimSpace(source), trusted: true, blocks: map[int]*block{}}
	list := append(h.sessions[sessionID], r)
	if len(list) > maxReplies {
		list = list[len(list)-maxReplies:]
	}
	h.sessions[sessionID] = list
	h.mu.Unlock()
	h.version.Add(1)
	return &Stream{hub: h, reply: r}
}

// Text adds delta to the reply's text block at index (the agent's content
// index). An empty delta only opens the block.
func (s *Stream) Text(index int, delta string) {
	if s == nil {
		return
	}
	h, r := s.hub, s.reply
	h.mu.Lock()
	changed := false
	if !r.ended.IsZero() {
		h.mu.Unlock()
		return
	}
	b := r.blocks[index]
	if b == nil {
		b = &block{ordinal: len(r.order) + 1}
		r.blocks[index] = b
		r.order = append(r.order, index)
		changed = true
	}
	if delta != "" {
		b.text.WriteString(delta)
		b.arrivals = append(b.arrivals, arrival{at: h.now(), end: b.text.Len()})
		changed = true
	}
	h.mu.Unlock()
	if changed {
		h.version.Add(1)
	}
}

// Close ends the reply: complete when the agent finished the message, frozen at
// what came otherwise (its connection was lost).
func (s *Stream) Close(complete bool) {
	if s == nil {
		return
	}
	h, r := s.hub, s.reply
	h.mu.Lock()
	if r.ended.IsZero() {
		r.ended = h.now()
		r.complete = complete
	}
	h.mu.Unlock()
	h.version.Add(1)
}

// Discard drops the reply at once, its row with it: the agent abandoned the
// message and keeps none of it (Codex on a Stop, or on a stream it retries as a
// new message), so nothing of it may stay beside what the agent does keep.
func (s *Stream) Discard() {
	if s == nil {
		return
	}
	h, r := s.hub, s.reply
	h.mu.Lock()
	list := h.sessions[r.session]
	for index, held := range list {
		if held == r {
			list = append(list[:index:index], list[index+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(h.sessions, r.session)
	} else {
		h.sessions[r.session] = list
	}
	if r.ended.IsZero() {
		r.ended = h.now()
	}
	h.mu.Unlock()
	h.version.Add(1)
}
