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
	want := []string{CodexStreamKey("msg_abc"), CodexStreamKey("msg_def"), ""}
	for i, reply := range replies {
		if reply.StreamKey != want[i] {
			t.Fatalf("reply %d %q key = %q, want %q", i, reply.Body, reply.StreamKey, want[i])
		}
	}
	if CodexStreamKey("msg_abc") != "codex:msg_abc:1" {
		t.Fatalf("key = %q", CodexStreamKey("msg_abc"))
	}
}

// Two finished turns whose replies a provider gave the same id are two
// replies: the first keeps its row and key, the second shows as a row of its
// own with no key, and a reread in a turn still shows once
// (REVIEW-c8bbeef0e #3).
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
	if previous[0].StreamKey != CodexStreamKey("msg_same") || previous[1].StreamKey != "" || previous[0].ID == previous[1].ID {
		t.Fatalf("keys = %q %q ids %q %q", previous[0].StreamKey, previous[1].StreamKey, previous[0].ID, previous[1].ID)
	}
}
