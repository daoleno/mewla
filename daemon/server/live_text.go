package server

import (
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/livetext"
	"github.com/daoleno/mewla/daemon/work"
)

// SetLiveText gives Brain Chat the replies streaming to the Brain host.
func (s *Server) SetLiveText(hub *livetext.Hub) { s.liveText = hub }

// liveRowPrefix starts the id of a reply text block's live row.
const liveRowPrefix = "live:"

// brainLiveRows are the Brain host's reply text blocks still being written,
// as partial assistant rows, for a subscriber that takes live text. provider is
// the host's own conversation (its transcript): a reply shows only when it is
// the main thread's — its request's last message is the transcript's latest
// user record — and a block shows until its final row is in the transcript.
// Anything unsure shows nothing.
func (s *Server) brainLiveRows(provider []work.CodexConversationEvent) []work.CodexConversationEvent {
	if s.liveText == nil || s.brain == nil || len(provider) == 0 || !s.liveText.Enabled() {
		return nil
	}
	hostID := s.brain.HostSessionID()
	if hostID == "" {
		return nil
	}
	replies := s.liveText.Replies(hostID)
	if len(replies) == 0 {
		return nil
	}
	finals := map[string]bool{}
	for _, event := range provider {
		if event.StreamKey != "" {
			finals[event.StreamKey] = true
		}
	}
	var rows []work.CodexConversationEvent
	for _, reply := range replies {
		if reply.MessageID == "" || !s.liveReplyAdmitted(reply, provider) {
			continue
		}
		for _, block := range reply.Blocks {
			key := work.ClaudeStreamKey(reply.MessageID, block.Ordinal)
			if finals[key] {
				continue
			}
			body := work.CleanCodexDisplayText(block.Text)
			if body == "" || !strings.HasPrefix(work.CleanCodexDisplayText(block.Streamed), body) {
				continue
			}
			rows = append(rows, work.CodexConversationEvent{
				ID:        liveRowPrefix + key,
				Timestamp: block.At.UTC().Format(time.RFC3339Nano),
				Kind:      "assistant_message",
				Role:      "assistant",
				Body:      body,
				Partial:   true,
				Source:    "claude",
				StreamKey: key,
			})
		}
	}
	return rows
}

// liveReplyAdmitted decides once whether a reply is the main thread's and
// keeps the yes: a row that showed never goes because the transcript moved on.
func (s *Server) liveReplyAdmitted(reply livetext.Reply, provider []work.CodexConversationEvent) bool {
	if _, ok := s.liveAdmitted.Load(reply.ID); ok {
		return true
	}
	if !continuesTranscript(reply.LastUser, provider) {
		return false
	}
	s.liveAdmitted.Store(reply.ID, true)
	return true
}

// continuesTranscript reports a request whose last message is the
// transcript's latest user record: the prompt (by the digest of its native
// text) or the tool results (by the calls they answer).
func continuesTranscript(last livetext.LastUser, provider []work.CodexConversationEvent) bool {
	for index := len(provider) - 1; index >= 0; index-- {
		event := provider[index]
		switch {
		case event.Kind == "user_message":
			if event.AdmissionSHA256 == "" {
				return false
			}
			for _, sum := range last.TextSHA256 {
				if sum == event.AdmissionSHA256 {
					return true
				}
			}
			return false
		case event.CallID != "" && event.Status != "" && event.Status != "running" && event.Status != "pending":
			for _, id := range last.ToolResultIDs {
				if id == event.CallID {
					return true
				}
			}
			return false
		}
	}
	return false
}

// withLiveRows places live rows among events in Brain Chat's order.
func withLiveRows(events, rows []work.CodexConversationEvent) []work.CodexConversationEvent {
	if len(rows) == 0 {
		return events
	}
	out := make([]work.CodexConversationEvent, 0, len(events)+len(rows))
	out = append(out, events...)
	for _, row := range rows {
		at := sort.Search(len(out), func(i int) bool { return brainConversationEventLess(row, out[i]) })
		out = append(out, work.CodexConversationEvent{})
		copy(out[at+1:], out[at:])
		out[at] = row
	}
	return out
}

// liveRowsSignature names a set of live rows by what a subscriber sees of them.
func liveRowsSignature(rows []work.CodexConversationEvent) string {
	var b strings.Builder
	for _, row := range rows {
		b.WriteString(row.ID)
		b.WriteByte(0)
		b.WriteString(row.Timestamp)
		b.WriteByte(0)
		b.WriteString(row.Body)
		b.WriteByte(0)
	}
	return b.String()
}

// shortBodies sends a body the subscriber can build from one it holds as the
// short form: a partial row that grew, or a final row taking over the partial
// row of its stream key (deleted in the same delta), is the held body plus the
// text after it. Every other upsert is sent whole.
func shortBodies(previous map[string]work.CodexConversationEvent, upserts []work.CodexConversationEvent, deletes []string) []work.CodexConversationEvent {
	var partialByKey map[string]work.CodexConversationEvent
	for _, id := range deletes {
		if held, ok := previous[id]; ok && held.Partial && held.StreamKey != "" {
			if partialByKey == nil {
				partialByKey = map[string]work.CodexConversationEvent{}
			}
			partialByKey[held.StreamKey] = held
		}
	}
	out := upserts
	copied := false
	for index, event := range upserts {
		var held work.CodexConversationEvent
		var ok bool
		if held, ok = previous[event.ID]; !ok || !held.Partial {
			if event.StreamKey == "" {
				continue
			}
			if held, ok = partialByKey[event.StreamKey]; !ok {
				continue
			}
		}
		if held.Body == "" || !strings.HasPrefix(event.Body, held.Body) {
			continue
		}
		if !copied {
			out = append([]work.CodexConversationEvent(nil), upserts...)
			copied = true
		}
		short := event
		short.BodyFrom, short.BodyAppend, short.Body = held.ID, event.Body[len(held.Body):], ""
		out[index] = short
	}
	return out
}

// liveRowsMoved reports, for a subscriber that takes live text, whether Brain
// Chat's live rows differ from the ones last sent. Off, or with no reply to
// show and none shown, it reads nothing.
func (s *Server) liveRowsMoved(live bool, last *codexConversationSubscriptionSnapshot) bool {
	if !live || last == nil {
		return false
	}
	if last.liveSig == "" && !s.liveText.Enabled() {
		return false
	}
	return liveRowsSignature(s.brainLiveRows(last.liveProvider)) != last.liveSig
}
