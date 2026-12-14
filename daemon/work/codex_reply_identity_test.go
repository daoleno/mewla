package work

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// A Codex reply is identified by its record, not its words: the reader used to
// drop a reply equal to the previous assistant message within 12 lines or
// 15 s, so two "Done." replies in a row lost one and a first reply equal to
// the private activation reply never reached Chat. Only a reply's mirror (the
// adjacent record of its other form) or an item id already shown is dropped.

type codexRolloutWriter struct {
	at     time.Time
	lines  []string
	nextID int
}

func (w *codexRolloutWriter) record(kind string, payload map[string]any) {
	w.at = w.at.Add(time.Second)
	raw, _ := json.Marshal(map[string]any{"type": kind, "timestamp": w.at.Format(time.RFC3339), "payload": payload})
	w.lines = append(w.lines, string(raw))
}

func (w *codexRolloutWriter) turn(id, prompt string) {
	w.record("event_msg", map[string]any{"type": "task_started", "turn_id": id})
	w.record("event_msg", map[string]any{"type": "user_message", "message": prompt})
}

func (w *codexRolloutWriter) end(id string) {
	w.record("event_msg", map[string]any{"type": "task_complete", "turn_id": id})
}

func (w *codexRolloutWriter) event(text string) {
	w.record("event_msg", map[string]any{"type": "agent_message", "message": text})
}

func (w *codexRolloutWriter) response(text string) string {
	w.nextID++
	id := fmt.Sprintf("msg_%04d", w.nextID)
	w.responseWithID(id, text)
	return id
}

func (w *codexRolloutWriter) responseWithID(id, text string) {
	w.record("response_item", map[string]any{
		"type": "message", "role": "assistant", "id": id,
		"content": []map[string]any{{"type": "output_text", "text": text}},
	})
}

func (w *codexRolloutWriter) tokens() {
	w.record("event_msg", map[string]any{"type": "token_count", "info": nil})
}

func (w *codexRolloutWriter) command(callID string) {
	w.record("event_msg", map[string]any{"type": "exec_command_end", "call_id": callID, "command": []string{"ls"}, "exit_code": 0})
}

func (w *codexRolloutWriter) parse(t interface{ Fatal(...any) }, dir string, lines int) CodexConversation {
	path := filepath.Join(dir, "rollout.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(w.lines[:lines], "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := parseCodexConversation(path)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func codexReplies(conversation CodexConversation) []CodexConversationEvent {
	var replies []CodexConversationEvent
	for _, event := range conversation.Events {
		if event.Kind == "assistant_message" {
			replies = append(replies, event)
		}
	}
	return replies
}

func codexReplyBodies(conversation CodexConversation) []string {
	var bodies []string
	for _, event := range codexReplies(conversation) {
		bodies = append(bodies, event.Body)
	}
	return bodies
}

func newCodexRolloutWriter() *codexRolloutWriter {
	w := &codexRolloutWriter{at: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)}
	w.record("session_meta", map[string]any{"id": "codex-identity", "cwd": "/repo"})
	return w
}

func TestParseCodexConversation_RepeatedRepliesInSeparateTurnsAllShow(t *testing.T) {
	for _, shape := range []string{"response only", "event then response", "response then event", "event only"} {
		t.Run(shape, func(t *testing.T) {
			w := newCodexRolloutWriter()
			reply := func(text string) {
				switch shape {
				case "response only":
					w.response(text)
				case "event then response":
					w.event(text)
					w.response(text)
				case "response then event":
					w.response(text)
					w.event(text)
				case "event only":
					w.event(text)
				}
			}
			// The private activation turn, then the person's first message
			// answered with the same words, then "Done." in two turns.
			w.turn("t0", "activate")
			reply("Ready.")
			w.end("t0")
			w.turn("t1", "hi")
			reply("Ready.")
			w.end("t1")
			w.turn("t2", "fix it")
			reply("Done.")
			w.end("t2")
			w.turn("t3", "and that one")
			reply("Done.")
			w.end("t3")
			got := codexReplyBodies(w.parse(t, t.TempDir(), len(w.lines)))
			want := []string{"Ready.", "Ready.", "Done.", "Done."}
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Fatalf("replies = %q, want %q", got, want)
			}
		})
	}
}

func TestParseCodexConversation_RepeatedRepliesInOneTurnAllShow(t *testing.T) {
	w := newCodexRolloutWriter()
	w.turn("t1", "go")
	w.event("Done.")
	w.response("Done.")
	w.event("Done.")
	w.response("Done.")
	w.response("Done.")
	w.end("t1")
	if got := codexReplyBodies(w.parse(t, t.TempDir(), len(w.lines))); len(got) != 3 {
		t.Fatalf("replies = %q, want three Done.", got)
	}
}

func TestParseCodexConversation_RereadItemIDShowsOnce(t *testing.T) {
	w := newCodexRolloutWriter()
	w.turn("t1", "go")
	id := w.response("Done.")
	w.command("call-1")
	w.responseWithID(id, "Done.")
	w.end("t1")
	if got := codexReplyBodies(w.parse(t, t.TempDir(), len(w.lines))); len(got) != 1 {
		t.Fatalf("replies = %q, want one Done.", got)
	}
}

// The mirror keeps the first form's event ID, as the reader always did:
// Brain's Chat rows are keyed by it, so an upgrade appends no copies.
func TestParseCodexConversation_MirrorKeepsFirstFormID(t *testing.T) {
	w := newCodexRolloutWriter()
	w.turn("t1", "go")
	w.event("First.")
	firstLine := len(w.lines)
	w.response("First.")
	w.response("Second.")
	secondLine := len(w.lines)
	w.event("Second.")
	w.end("t1")
	dir := t.TempDir()
	first := codexReplies(w.parse(t, dir, firstLine))
	second := codexReplies(w.parse(t, dir, secondLine))
	replies := codexReplies(w.parse(t, dir, len(w.lines)))
	if len(replies) != 2 || len(first) != 1 || len(second) != 2 {
		t.Fatalf("replies = %#v, want 2", replies)
	}
	if replies[0].ID != first[0].ID || replies[1].ID != second[1].ID {
		t.Fatalf("ids = %s, %s; want first forms %s, %s", replies[0].ID, replies[1].ID, first[0].ID, second[1].ID)
	}
}

// Property: for any sequence of turns whose replies repeat each other's words,
// written in any of Codex's shapes (legacy: paired either way, telemetry
// between the forms, or event only; current: response only, an item
// re-written under its id; tool or telemetry records between replies), each
// turn's replies appear exactly once and in order; and reading any
// prefix of the file (the reader re-reads a growing tail) never changes or
// repeats an ID an earlier read showed.
func TestPropCodexRepliesAppearExactlyOnce(t *testing.T) {
	dir := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		w := newCodexRolloutWriter()
		// One rollout is one Codex generation. A legacy reply is its event,
		// with or without its response mirror; a current reply is a response
		// with its item id. (An event-only reply right before a response-only
		// one with the same words would read as one mirrored reply: an event
		// has no id. No Codex writes that mix.)
		legacy := rapid.Bool().Draw(t, "legacy")
		texts := []string{"Done.", "OK.", "Ready.", "Working on it."}
		var want []string
		turns := rapid.IntRange(1, 5).Draw(t, "turns")
		for turn := 0; turn < turns; turn++ {
			id := fmt.Sprintf("t%d", turn)
			w.turn(id, fmt.Sprintf("message %d", turn))
			replies := rapid.IntRange(0, 4).Draw(t, "replies")
			for reply := 0; reply < replies; reply++ {
				text := rapid.SampledFrom(texts).Draw(t, "text")
				want = append(want, text)
				shape := 3
				if legacy {
					shape = rapid.IntRange(0, 2).Draw(t, "legacy shape")
				}
				switch shape {
				case 0:
					w.event(text)
					if rapid.Bool().Draw(t, "tokens between forms") {
						w.tokens()
					}
					w.response(text)
				case 1:
					w.response(text)
					w.event(text)
				case 2:
					w.event(text)
				case 3:
					itemID := w.response(text)
					if rapid.Bool().Draw(t, "rewritten") {
						w.command(fmt.Sprintf("call-%d-%d", turn, reply))
						w.responseWithID(itemID, text)
					}
				}
				switch rapid.IntRange(0, 2).Draw(t, "after reply") {
				case 1:
					w.tokens()
				case 2:
					w.command(fmt.Sprintf("call-%d-%d-after", turn, reply))
				}
			}
			if turn < turns-1 || rapid.Bool().Draw(t, "last turn ends") {
				w.end(id)
			}
		}
		got := codexReplyBodies(w.parse(t, dir, len(w.lines)))
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("replies = %q, want %q\n%s", got, want, strings.Join(w.lines, "\n"))
		}
		shown := map[string]string{}
		for lines := 1; lines <= len(w.lines); lines++ {
			seen := map[string]bool{}
			for _, reply := range codexReplies(w.parse(t, dir, lines)) {
				if seen[reply.ID] {
					t.Fatalf("prefix %d repeats %s", lines, reply.ID)
				}
				seen[reply.ID] = true
				if body, ok := shown[reply.ID]; ok && body != reply.Body {
					t.Fatalf("prefix %d changed %s: %q -> %q", lines, reply.ID, body, reply.Body)
				}
				shown[reply.ID] = reply.Body
			}
			for id := range shown {
				if !seen[id] {
					t.Fatalf("prefix %d lost %s shown earlier", lines, id)
				}
			}
		}
	})
}

// A response item's row carries its item id as its stream key, the key the
// app-server streamed it under (live text), so the live row and the final row
// are one. An event form has no id: its row, and the response mirror after it,
// stay keyless.
func TestParseCodexConversation_ResponseRowKeyedByItemID(t *testing.T) {
	w := newCodexRolloutWriter()
	w.turn("t1", "go")
	w.responseWithID("msg_abc", "Checking first.")
	w.command("call-1")
	w.responseWithID("msg_def", "最终答复。")
	w.event("Legacy.")
	w.responseWithID("msg_legacy", "Legacy.")
	w.end("t1")
	replies := codexReplies(w.parse(t, t.TempDir(), len(w.lines)))
	if len(replies) != 3 {
		t.Fatalf("replies = %#v", replies)
	}
	want := []string{CodexStreamKey("t1", "msg_abc"), CodexStreamKey("t1", "msg_def"), ""}
	for i, reply := range replies {
		if reply.StreamKey != want[i] {
			t.Fatalf("reply %d %q key = %q, want %q", i, reply.Body, reply.StreamKey, want[i])
		}
	}
	if CodexStreamKey("t1", "msg_abc") != "codex:t1/msg_abc:1" || CodexStreamKey("", "msg_abc") != "" {
		t.Fatalf("key = %q", CodexStreamKey("t1", "msg_abc"))
	}
}

// Two finished turns whose replies a provider gave the same id are two
// replies, each keyed by its own turn, and a reread in a turn still shows
// once; no read of a prefix renames a row (REVIEW-c8bbeef0e #3).
func TestParseCodexConversation_SameItemIDInTwoFinishedTurnsShowsBoth(t *testing.T) {
	w := newCodexRolloutWriter()
	w.turn("t1", "first question")
	w.responseWithID("msg_same", "first answer")
	w.end("t1")
	w.turn("t2", "second question")
	w.responseWithID("msg_same", "second answer")
	w.command("call-1")
	w.responseWithID("msg_same", "second answer")
	w.end("t2")
	var previous []CodexConversationEvent
	for lines := 1; lines <= len(w.lines); lines++ {
		got := codexReplies(w.parse(t, t.TempDir(), lines))
		for index, row := range previous {
			if index >= len(got) || got[index].ID != row.ID || got[index].StreamKey != row.StreamKey {
				t.Fatalf("read of %d lines renamed row %d: %+v -> %+v", lines, index, row, got)
			}
		}
		previous = got
	}
	if len(previous) != 2 || previous[0].Body != "first answer" || previous[1].Body != "second answer" {
		t.Fatalf("replies = %+v", previous)
	}
	if previous[0].StreamKey != CodexStreamKey("t1", "msg_same") || previous[1].StreamKey != CodexStreamKey("t2", "msg_same") || previous[0].ID == previous[1].ID {
		t.Fatalf("keys = %q %q ids %q %q", previous[0].StreamKey, previous[1].StreamKey, previous[0].ID, previous[1].ID)
	}
}

// reply writes an agent message as Codex 0.177 does: its item_completed record
// (with its turn), then its response item.
func (w *codexRolloutWriter) reply(turn, id, text string) {
	w.record("event_msg", map[string]any{"type": "item_completed", "turn_id": turn, "thread_id": "th",
		"item": map[string]any{"type": "AgentMessage", "id": id, "content": []map[string]any{{"type": "Text", "text": text}}}})
	w.responseWithID(id, text)
}

// pad writes metadata only (token counts), about bytes long in all.
func (w *codexRolloutWriter) pad(bytes int) {
	for written := 0; written < bytes; written += 1 << 16 {
		w.record("event_msg", map[string]any{"type": "token_count", "padding": strings.Repeat("x", (1<<16)-512)})
	}
}

func rowName(event CodexConversationEvent) string {
	if event.StreamKey != "" {
		return "reply:" + event.StreamKey
	}
	return event.ID
}

// A finished reply keeps its own row when the read window moves past the
// earlier reply a provider gave the same id: its key is its turn and item,
// not whatever the window still holds (REVIEW-9553f5496 #2).
func TestParseCodexConversation_ReplyKeepsItsRowWhenTheWindowMoves(t *testing.T) {
	w := newCodexRolloutWriter()
	w.turn("a", "first")
	w.responseWithID("msg_reused", "answer 1")
	w.end("a")
	w.pad(1 << 16)
	w.turn("b", "second")
	w.responseWithID("msg_reused", "answer 2")
	w.end("b")
	dir := t.TempDir()
	before := codexReplies(w.parse(t, dir, len(w.lines)))
	if len(before) != 2 {
		t.Fatalf("replies = %+v", before)
	}
	w.pad(64 << 16)
	after := codexReplies(w.parse(t, dir, len(w.lines)))
	if len(after) != 1 || after[0].Body != "answer 2" || after[0].ID != before[1].ID {
		t.Fatalf("window did not move as set up: %+v", after)
	}
	if rowName(after[0]) != rowName(before[1]) || rowName(after[0]) == rowName(before[0]) {
		t.Fatalf("second reply's row %q, was %q; first reply's %q", rowName(after[0]), rowName(before[1]), rowName(before[0]))
	}
}

// A turn larger than the read window: its start falls out, and each reply is
// still keyed by its own turn, named by the item_completed record Codex
// writes before it. Every reply in two reads with different windows keeps
// its id and key.
func TestParseCodexConversation_RepliesOfALargeTurnKeepTheirKeys(t *testing.T) {
	w := newCodexRolloutWriter()
	w.turn("t1", "go")
	w.reply("t1", "msg_reused", "early words")
	w.end("t1")
	w.turn("t2", "big job")
	w.reply("t2", "msg_a", "progress one")
	w.pad(3 << 20)
	w.reply("t2", "msg_reused", "progress two, same id as turn one's")
	w.pad(2 << 20)
	w.reply("t2", "msg_b", "final answer")
	w.end("t2")
	dir := t.TempDir()
	first := codexReplies(w.parse(t, dir, len(w.lines)-len(w.lines)/3))
	last := codexReplies(w.parse(t, dir, len(w.lines)))
	seen := map[string]CodexConversationEvent{}
	for _, row := range first {
		seen[row.ID] = row
	}
	overlap := 0
	for _, row := range last {
		if row.StreamKey == "" {
			t.Fatalf("reply %q lost its key: %+v", row.Body, row)
		}
		if earlier, ok := seen[row.ID]; ok {
			overlap++
			if earlier.StreamKey != row.StreamKey {
				t.Fatalf("reply %q renamed %q -> %q", row.Body, earlier.StreamKey, row.StreamKey)
			}
		}
	}
	if overlap == 0 {
		t.Fatalf("no reply in both reads: %+v / %+v", first, last)
	}
	want := map[string]string{"progress two, same id as turn one's": CodexStreamKey("t2", "msg_reused"), "final answer": CodexStreamKey("t2", "msg_b")}
	for _, row := range last {
		if key, ok := want[row.Body]; ok && row.StreamKey != key {
			t.Fatalf("reply %q key %q, want %q", row.Body, row.StreamKey, key)
		}
	}
}

// A rollout that names no turn for a reply in the window (an older Codex
// without item_completed records, the turn's start out of the window): the
// reply has no key and carries its item id, so its live text is held back
// rather than matched by guess.
func TestParseCodexConversation_ReplyWithNoNamedTurnHasNoKey(t *testing.T) {
	w := newCodexRolloutWriter()
	w.turn("t1", "big job")
	w.pad(5 << 20)
	w.responseWithID("msg_late", "answer")
	w.end("t1")
	got := codexReplies(w.parse(t, t.TempDir(), len(w.lines)))
	if len(got) != 1 || got[0].StreamKey != "" || got[0].CodexItemID != "msg_late" {
		t.Fatalf("replies = %+v", got)
	}
}

// More agent messages in one turn than the reader keeps item_completed turns
// for, the turn's start outside the read: every reply still takes its turn
// from the record beside it.
func TestParseCodexConversation_ManyRepliesInATurnBeyondTheReadKeepTheirKeys(t *testing.T) {
	w := newCodexRolloutWriter()
	w.turn("t1", "long job")
	w.pad(5 << 20)
	const replies = codexItemTurnsLimit + 6
	for i := 0; i < replies; i++ {
		w.reply("t1", fmt.Sprintf("msg_%03d", i), fmt.Sprintf("progress %03d", i))
	}
	w.end("t1")
	rows := codexReplies(w.parse(t, t.TempDir(), len(w.lines)))
	if len(rows) != replies {
		t.Fatalf("%d replies, want %d", len(rows), replies)
	}
	for i, row := range rows {
		if want := CodexStreamKey("t1", fmt.Sprintf("msg_%03d", i)); row.StreamKey != want {
			t.Fatalf("reply %d key %q, want %q", i, row.StreamKey, want)
		}
	}
}
