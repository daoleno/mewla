package server

import (
	"fmt"
	"sort"
	"strings"
	"time"

	codexadapter "github.com/daoleno/mewla/daemon/agentevents/codex"
	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/livetext"
	"github.com/daoleno/mewla/daemon/work"
)

// SetLiveText gives Brain Chat the replies streaming to the Brain host.
func (s *Server) SetLiveText(hub *livetext.Hub) { s.liveText = hub }

// liveRowPrefix starts the id of a reply text block's live row.
const liveRowPrefix = "live:"

// liveTextInterval is how often, at most, a reply's growth alone is sent: every
// subscription tick (220 ms), a few words each; the app types them out at the
// reply's pace (client/core/timeline/reveal.ts), so they come steadily, not a
// run at a time (owner 12-04).
//
// It is below the tick with room to spare: a tick the ticker fires early (it
// keeps its phase after a slow publish) must not skip a growth, which left
// the app 0.44-1.1 s without words (12-04).
const liveTextInterval = 150 * time.Millisecond

// brainLiveRows are the Brain host's reply text blocks still being written,
// as partial assistant rows, for a subscriber that takes live text. provider is
// the host's own conversation (its transcript): a reply shows only when it is
// the main thread's — its request's last message is the transcript's latest
// user record — and a block shows until its final row is in the transcript.
// Anything unsure shows nothing.
func (s *Server) brainLiveRows(provider []work.CodexConversationEvent) []work.CodexConversationEvent {
	if s.liveText == nil || s.brain == nil || !s.liveText.Enabled() {
		return nil
	}
	hostID := s.brain.CurrentHostSessionID()
	if hostID == "" {
		return nil
	}
	rows := s.sessionLiveRows(hostID, provider)
	shown := rows[:0]
	for _, row := range rows {
		// Its closing word on what it needs from the person is not text (package asks).
		if row.Kind == "assistant_message" {
			if row.Body = asks.Shown(row.Body, true); strings.TrimSpace(row.Body) == "" {
				continue
			}
		}
		shown = append(shown, row)
	}
	return shown
}

// asideWhileOnEvent keeps out of the chat what Brain is writing on a Work's
// event: whether it is for the person is known when the turn ends.
func asideWhileOnEvent(rows []work.CodexConversationEvent, activity *work.ProviderActivity) {
	if activity == nil || !activity.Aside {
		return
	}
	for index := range rows {
		rows[index].Aside = true
	}
}

// sessionLiveRows are the Session's reply text blocks still being written, as
// partial assistant rows. A reply the agent reports itself (Pi's extension)
// is the Session's by that; one read off the gateway shows only when it
// continues the transcript.
func (s *Server) sessionLiveRows(sessionID string, provider []work.CodexConversationEvent) []work.CodexConversationEvent {
	replies := s.liveText.Replies(sessionID)
	s.forgetAdmitted(replies)
	if len(replies) == 0 {
		return nil
	}
	finals := map[string]bool{}
	// unplaced are the item ids of Codex replies whose turn the read could not
	// name: a live reply of one of them is held back (it may be that row).
	var keyless, unplaced map[string]bool
	var newest, oldest time.Time
	for _, event := range provider {
		if at, ok := parseConversationEventTime(event.Timestamp); ok {
			if at.After(newest) {
				newest = at
			}
			// The read's own first row: the answered requests and Stop lines
			// laid over a Session's thread keep their own (older) times.
			if fromRead := event.Source != answeredConversationKind && event.Source != stoppedCommandsSource; fromRead && (oldest.IsZero() || at.Before(oldest)) {
				oldest = at
			}
		}
		if event.StreamKey != "" {
			finals[event.StreamKey] = true
		} else if event.CodexItemID != "" {
			if unplaced == nil {
				unplaced = map[string]bool{}
			}
			unplaced[event.CodexItemID] = true
		} else if event.Kind == "assistant_message" && !event.Partial {
			if keyless == nil {
				keyless = map[string]bool{}
			}
			keyless[work.CleanCodexDisplayText(event.Body)] = true
		}
	}
	var rows []work.CodexConversationEvent
	for _, reply := range replies {
		if reply.Compaction {
			if !reply.Ended {
				rows = append(rows, compactingRow(reply))
			}
			continue
		}
		if reply.MessageID == "" || !(reply.Trusted || s.liveReplyAdmitted(reply, provider)) {
			continue
		}
		if reply.Source == codexadapter.StreamSource && len(provider) == 0 {
			// No conversation to show it in: a Brain thread that is not the
			// current one reads no host transcript, and its rows are history.
			// (A Codex reply streams only once its rollout exists; a Pi
			// Worker's first reply may stream before its file is found.)
			continue
		}
		if reply.Source == codexadapter.StreamSource && unplaced[codexadapter.MessageItem(reply.MessageID)] {
			continue
		}
		if reply.Source == codexadapter.StreamSource && reply.Ended && !oldest.IsZero() && reply.Started.Before(oldest) {
			// An ended reply that began before anything this read shows: its
			// final row, written as it ended, is behind the read's start (a
			// long rollout is read from its last 4 MiB), not still to come.
			// The hub keeps it a minute; it must not come back as a live row.
			continue
		}
		source := reply.Source
		if source == "" {
			source = "claude"
		}
		for _, block := range reply.Blocks {
			key := work.ClaudeStreamKey(reply.MessageID, block.Ordinal)
			if finals[key] {
				continue
			}
			body := work.CleanCodexDisplayText(block.Text)
			if reply.Complete && source == codexadapter.StreamSource && keyless[body] {
				// A finished Codex reply whose row has no item id to key it by
				// (its provider sent none): the row with its text is its final.
				continue
			}
			if body == "" || !strings.HasPrefix(work.CleanCodexDisplayText(block.Streamed), body) {
				// Unsure of this text: the row keeps what it showed, or does not show yet.
				held, ok := s.liveShown.Load(liveShownKey{reply: reply.ID, stream: key})
				if !ok {
					continue
				}
				body = held.(liveShownBody).body
			} else {
				s.liveShown.Store(liveShownKey{reply: reply.ID, stream: key}, liveShownBody{reply: reply.ID, body: body})
			}
			rows = append(rows, work.CodexConversationEvent{
				ID:        liveRowPrefix + key,
				Timestamp: liveRowTime(source, block.At, newest).UTC().Format(time.RFC3339Nano),
				Kind:      "assistant_message",
				Role:      "assistant",
				Body:      body,
				Partial:   true,
				Source:    source,
				StreamKey: key,
			})
		}
	}
	return rows
}

// liveRowTime places a reply's live row. A Codex reply's final row is stamped
// when the message completes, after every record Codex wrote while it streamed
// (its reasoning record lands a few milliseconds after the first words): the
// live row sits after the transcript's newest row too, a millisecond later
// (the apps order by milliseconds, then seq, where a live row has none), so
// the final takes its place without the row moving. Claude's and Pi's rows keep
// their first words' time.
func liveRowTime(source string, at, newest time.Time) time.Time {
	if source != codexadapter.StreamSource || newest.IsZero() {
		return at
	}
	if after := newest.Truncate(time.Millisecond).Add(time.Millisecond); at.Before(after) {
		return after
	}
	return at
}

// compactingRow is the one row a running compaction shows: the summary it
// streams is the agent's own context, never Chat's text. When it ends, the
// transcript's compacted conversation opens with the summary record, shown as
// "Conversation compacted" (client/core/timeline/model.ts).
func compactingRow(reply livetext.Reply) work.CodexConversationEvent {
	return work.CodexConversationEvent{
		ID:        fmt.Sprintf("%scompact:%d", liveRowPrefix, reply.ID),
		Timestamp: reply.Started.UTC().Format(time.RFC3339Nano),
		Kind:      "status",
		Title:     "Compacting conversation…",
		Status:    "running",
		Source:    "claude",
	}
}

// forgetAdmitted drops the admissions of replies older than the oldest the
// hub holds: those never come back. Reply ids only grow, so a reply opened
// after held was read (and admitted by another subscriber) is never dropped.
func (s *Server) forgetAdmitted(held []livetext.Reply) {
	if len(held) == 0 {
		return
	}
	oldest := held[0].ID
	for _, reply := range held[1:] {
		oldest = min(oldest, reply.ID)
	}
	// Reply ids are shared by every Session the hub holds (Brain's host and any
	// Pi Worker): a Session's own replies alone would call the others' old.
	if any := s.liveText.OldestID(); any != 0 {
		oldest = min(oldest, any)
	}
	s.liveAdmitted.Range(func(key, _ any) bool {
		if id, ok := key.(uint64); ok && id < oldest {
			s.liveAdmitted.Delete(key)
		}
		return true
	})
	s.liveShown.Range(func(key, value any) bool {
		if value.(liveShownBody).reply < oldest {
			s.liveShown.Delete(key)
		}
		return true
	})
}

// liveShownKey names what one reply's text block last showed: the hub's own
// id of the reply, unique across every Session, and the block's stream key.
// Two replies with the same stream key (two Sessions whose providers gave a
// message the same id, or a message read again) never share it.
type liveShownKey struct {
	reply  uint64
	stream string
}

// liveShownBody is what a live row last showed, and the reply it is of.
type liveShownBody struct {
	reply uint64
	body  string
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
		case event.CallID != "" && event.Status != "" && (event.Status != "running" || event.Background) && event.Status != "pending":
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
		if held, ok := previous[id]; ok && isLiveRow(held) {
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
		if held, ok = previous[event.ID]; ok && isLiveRow(held) && held.Timestamp != event.Timestamp {
			// The row moved (a Codex row after a record that landed later):
			// sent whole, its new time with it.
			continue
		}
		if held, ok = previous[event.ID]; !ok || !isLiveRow(held) {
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

// isLiveRow reports a Brain Chat live text row: only those, and the final row
// that takes one's place, go in the short form. Every other row, a Codex, Grok
// or Pi Brain's own partial included, goes whole as before.
func isLiveRow(event work.CodexConversationEvent) bool {
	return event.Partial && event.StreamKey != "" && strings.HasPrefix(event.ID, liveRowPrefix)
}

// liveRowsMoved reports, for a subscriber that takes live text, whether Brain
// Chat's live rows differ from the ones last sent. Off, or with no reply to
// show and none shown, it reads nothing.
func (s *Server) liveRowsMoved(live bool, last *codexConversationSubscriptionSnapshot) bool {
	if !live || last == nil {
		return false
	}
	if time.Since(last.liveSentAt) < liveTextInterval {
		// The next tick sends it: a reply's growth goes out at most this often.
		return false
	}
	if last.liveSig == "" && !s.liveText.Enabled() {
		return false
	}
	return liveRowsSignature(s.brainLiveRows(last.liveProvider)) != last.liveSig
}

// compactDeltaMetadata leaves out of a delta, for a subscriber that takes live
// text, the conversation facts it already holds unchanged (the client keeps
// what a delta does not name): a reply's growth goes out as its text and the
// row, not the thread's path and folder every time.
func compactDeltaMetadata(delta map[string]any, held work.CodexConversation) {
	next := func(key string) any { return delta[key] }
	same := map[string]bool{
		"available": next("available") == held.Available,
		"reason":    next("reason") == held.Reason,
		"source":    next("source") == held.Source,
		"path":      next("path") == held.Path,
		"cwd":       next("cwd") == held.CWD,
	}
	if updated, ok := delta["updated_at"].(*time.Time); ok && held.Updated != nil && updated != nil && updated.Equal(*held.Updated) {
		same["updated_at"] = true
	}
	if id, ok := delta["session_id"].(string); ok && id == held.SessionID {
		same["session_id"] = true
	}
	for key, unchanged := range same {
		if unchanged {
			delete(delta, key)
		}
	}
	if deletes, ok := delta["deletes"].([]string); ok && len(deletes) == 0 {
		delete(delta, "deletes")
	}
	if id, ok := delta["conversation_id"].(string); ok && id == codexConversationIdentity(held) {
		// The client takes the conversation it holds.
		delete(delta, "conversation_id")
	}
	if upserts, ok := delta["upserts"].([]work.CodexConversationEvent); ok {
		delta["upserts"] = growthOnly(upserts)
	}
}

// growthOnly sends a partial row that only grew as its id, its kind and the
// text after what the client holds; the client keeps the rest of the row.
func growthOnly(upserts []work.CodexConversationEvent) []any {
	out := make([]any, len(upserts))
	for i, event := range upserts {
		if event.BodyFrom != "" && event.BodyFrom == event.ID && isLiveRow(event) {
			grown := map[string]any{"id": event.ID, "kind": event.Kind, "partial": true, "body_from": event.BodyFrom}
			if event.BodyAppend != "" {
				grown["body_append"] = event.BodyAppend
			}
			out[i] = grown
			continue
		}
		out[i] = event
	}
	return out
}
