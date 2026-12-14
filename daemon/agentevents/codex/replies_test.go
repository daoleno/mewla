package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/livetext"
)

const (
	repliesThread = "thread-main"
	repliesWorker = "mh-codex"
	repliesTurn   = "turn-1"
)

func privatePrompt(prompt string) bool { return strings.Contains(prompt, "PRIVATE") }

func itemEvent(method, thread, turn string, item map[string]any) (string, json.RawMessage) {
	raw, _ := json.Marshal(map[string]any{"threadId": thread, "turnId": turn, "item": item})
	return method, raw
}

func agentItem(method, thread, id string) (string, json.RawMessage) {
	return itemEvent(method, thread, repliesTurn, map[string]any{"type": "agentMessage", "id": id, "text": ""})
}

func userItem(thread, turn, text string) (string, json.RawMessage) {
	return itemEvent("item/started", thread, turn, map[string]any{"type": "userMessage", "id": "u-" + turn,
		"content": []map[string]any{{"type": "text", "text": text}}})
}

func agentDelta(thread, item, delta string) (string, json.RawMessage) {
	return agentDeltaIn(thread, repliesTurn, item, delta)
}

func agentDeltaIn(thread, turn, item, delta string) (string, json.RawMessage) {
	raw, _ := json.Marshal(map[string]any{"threadId": thread, "turnId": turn, "itemId": item, "delta": delta})
	return "item/agentMessage/delta", raw
}

func agentItemIn(method, thread, turn, id string) (string, json.RawMessage) {
	return itemEvent(method, thread, turn, map[string]any{"type": "agentMessage", "id": id, "text": ""})
}

func turnCompleted(thread, turn, status string) (string, json.RawMessage) {
	raw, _ := json.Marshal(map[string]any{"threadId": thread, "turn": map[string]any{"id": turn, "status": status}})
	return "turn/completed", raw
}

func turnError(thread, turn string) (string, json.RawMessage) {
	raw, _ := json.Marshal(map[string]any{"threadId": thread, "turnId": turn, "willRetry": true, "error": map[string]any{"message": "Reconnecting... 1/5"}})
	return "error", raw
}

type repliesRig struct {
	hub *livetext.Hub
	r   *Replies
}

func newRepliesRig(t *testing.T) *repliesRig {
	t.Helper()
	hub := livetext.NewHub(t.TempDir())
	return &repliesRig{hub: hub, r: NewReplies(func() *livetext.Hub { return hub }, repliesWorker, privatePrompt)}
}

func (g *repliesRig) feed(method string, params json.RawMessage) {
	g.r.Notification(method, params, repliesThread)
}

// text is the hub's replies by "codex:<item id>" (the turn left out of the
// key, for short checks; a test that needs it reads the hub).
func (g *repliesRig) text() map[string]string {
	out := map[string]string{}
	for _, reply := range g.hub.Replies(repliesWorker) {
		text := ""
		for _, block := range reply.Blocks {
			text += block.Streamed
		}
		out["codex:"+MessageItem(reply.MessageID)] = text
	}
	return out
}

// A message of a public turn of the Worker's thread streams from its start,
// word by word, under the id its rollout row keeps; it is complete when Codex
// completes it.
func TestRepliesStreamAnAgentMessageFromItsStart(t *testing.T) {
	g := newRepliesRig(t)
	g.feed(userItem(repliesThread, repliesTurn, "请回答"))
	g.feed(agentItem("item/started", repliesThread, "msg_1"))
	g.feed(agentDelta(repliesThread, "msg_1", "第一段，"))
	g.feed(agentDelta(repliesThread, "msg_1", "**粗体**"))
	replies := g.hub.Replies(repliesWorker)
	if len(replies) != 1 {
		t.Fatalf("replies = %+v", replies)
	}
	got := replies[0]
	if got.MessageID != MessageKey(repliesTurn, "msg_1") || got.MessageID != "codex:turn-1/msg_1" || got.Source != StreamSource || !got.Trusted || got.Ended || len(got.Blocks) != 1 || got.Blocks[0].Streamed != "第一段，**粗体**" {
		t.Fatalf("reply = %+v", got)
	}
	g.feed(agentItem("item/completed", repliesThread, "msg_1"))
	if got := g.hub.Replies(repliesWorker)[0]; !got.Ended || !got.Complete {
		t.Fatalf("completed reply = %+v", got)
	}
}

// Nothing but the Worker's own agent messages is read: not reasoning, not a
// command's output, not another thread's (a subagent's) message, not a message
// whose start came before this connection (its text would miss its
// beginning), and nothing before the thread is known.
func TestRepliesReadOnlyTheThreadsOwnMessagesFromTheirStart(t *testing.T) {
	g := newRepliesRig(t)
	g.feed(userItem(repliesThread, repliesTurn, "go"))
	g.feed(itemEvent("item/started", repliesThread, repliesTurn, map[string]any{"type": "reasoning", "id": "rs_1"}))
	raw, _ := json.Marshal(map[string]any{"threadId": repliesThread, "turnId": repliesTurn, "itemId": "rs_1", "delta": "SECRET"})
	g.feed("item/reasoning/summaryTextDelta", raw)
	g.feed(itemEvent("item/started", repliesThread, repliesTurn, map[string]any{"type": "commandExecution", "id": "call_1"}))
	raw, _ = json.Marshal(map[string]any{"threadId": repliesThread, "turnId": repliesTurn, "itemId": "call_1", "delta": "secret output"})
	g.feed("item/commandExecution/outputDelta", raw)
	g.feed(userItem("thread-subagent", repliesTurn, "sub"))
	g.feed(agentItem("item/started", "thread-subagent", "msg_sub"))
	g.feed(agentDelta("thread-subagent", "msg_sub", "subagent words"))
	g.feed(agentDelta(repliesThread, "msg_mid", "middle of a message"))
	method, params := agentItem("item/started", repliesThread, "msg_y")
	g.r.Notification(method, params, "")
	method, params = agentDelta(repliesThread, "msg_y", "before the thread was known")
	g.r.Notification(method, params, "")
	if got := g.text(); len(got) != 0 {
		t.Fatalf("read %v", got)
	}
}

// A turn opened by a private prompt (Brain's activation) shows none of its
// messages, ever; the next public turn does.
func TestRepliesShowNothingOfAPrivateTurn(t *testing.T) {
	g := newRepliesRig(t)
	g.feed(userItem(repliesThread, repliesTurn, "PRIVATE activation contract"))
	g.feed(agentItem("item/started", repliesThread, "msg_p"))
	g.feed(agentDelta(repliesThread, "msg_p", "private reply"))
	g.feed(agentItem("item/completed", repliesThread, "msg_p"))
	if got := g.text(); len(got) != 0 {
		t.Fatalf("private turn read: %v", got)
	}
	raw, _ := json.Marshal(map[string]any{"threadId": repliesThread, "turn": map[string]any{"id": repliesTurn, "status": "completed"}})
	g.feed("turn/completed", raw)
	g.feed(userItem(repliesThread, "turn-2", "public"))
	g.feed(itemEvent("item/started", repliesThread, "turn-2", map[string]any{"type": "agentMessage", "id": "msg_q"}))
	g.feed(agentDeltaIn(repliesThread, "turn-2", "msg_q", "public reply"))
	if got := g.text(); got["codex:msg_q"] != "public reply" || len(got) != 1 {
		t.Fatalf("replies = %v", got)
	}
}

// A turn that started before the attach is named by the thread the attach
// returned: its message's text, held until then, shows whole; a private one
// is dropped; one never named shows only as its final row.
func TestRepliesWaitForTheTurnsPrompt(t *testing.T) {
	resumed := func(text string) json.RawMessage {
		raw, _ := json.Marshal(map[string]any{"thread": map[string]any{"id": repliesThread, "turns": []map[string]any{{
			"id": repliesTurn, "status": "inProgress",
			"items": []map[string]any{{"type": "userMessage", "id": "u1", "content": []map[string]any{{"type": "text", "text": text}}}},
		}}}})
		return raw
	}
	g := newRepliesRig(t)
	g.feed(agentItem("item/started", repliesThread, "msg_1"))
	g.feed(agentDelta(repliesThread, "msg_1", "held "))
	if got := g.text(); len(got) != 0 {
		t.Fatalf("shown before its turn was named: %v", got)
	}
	g.r.Resumed(resumed("first task"), repliesThread)
	g.feed(agentDelta(repliesThread, "msg_1", "then live"))
	if got := g.text(); got["codex:msg_1"] != "held then live" {
		t.Fatalf("replies = %v", got)
	}

	private := newRepliesRig(t)
	private.feed(agentItem("item/started", repliesThread, "msg_1"))
	private.feed(agentDelta(repliesThread, "msg_1", "secret"))
	private.r.Resumed(resumed("PRIVATE bootstrap"), repliesThread)
	private.feed(agentDelta(repliesThread, "msg_1", " more"))
	if got := private.text(); len(got) != 0 {
		t.Fatalf("private turn read: %v", got)
	}

	unnamed := newRepliesRig(t)
	unnamed.feed(agentItem("item/started", repliesThread, "msg_1"))
	unnamed.feed(agentDelta(repliesThread, "msg_1", "never named"))
	unnamed.feed(agentItem("item/completed", repliesThread, "msg_1"))
	unnamed.r.Resumed(resumed("late"), repliesThread)
	if got := unnamed.text(); len(got) != 0 {
		t.Fatalf("unnamed turn read: %v", got)
	}
}

// A message Codex abandons is never in its rollout: a Stop (the turn ends
// interrupted), an error (the request is retried as a new message, or the
// turn fails), a next message starting, the connection going. Its live text
// goes at once; a completed message stays until its row lands.
func TestRepliesDiscardAMessageCodexAbandons(t *testing.T) {
	for name, end := range map[string]func(g *repliesRig){
		"turn interrupted": func(g *repliesRig) {
			raw, _ := json.Marshal(map[string]any{"threadId": repliesThread, "turn": map[string]any{"id": repliesTurn, "status": "interrupted"}})
			g.feed("turn/completed", raw)
		},
		"error, will retry": func(g *repliesRig) {
			raw, _ := json.Marshal(map[string]any{"threadId": repliesThread, "turnId": repliesTurn, "willRetry": true, "error": map[string]any{"message": "Reconnecting... 1/5"}})
			g.feed("error", raw)
		},
		"next message":    func(g *repliesRig) { g.feed(agentItem("item/started", repliesThread, "msg_2")) },
		"connection gone": func(g *repliesRig) { g.r.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			g := newRepliesRig(t)
			g.feed(userItem(repliesThread, repliesTurn, "go"))
			g.feed(agentItem("item/started", repliesThread, "msg_0"))
			g.feed(agentDelta(repliesThread, "msg_0", "kept"))
			g.feed(agentItem("item/completed", repliesThread, "msg_0"))
			g.feed(agentItem("item/started", repliesThread, "msg_1"))
			g.feed(agentDelta(repliesThread, "msg_1", "cut off"))
			end(g)
			got := g.text()
			if got["codex:msg_0"] != "kept" || got["codex:msg_1"] != "" {
				t.Fatalf("replies = %v", got)
			}
			g.feed(agentDelta(repliesThread, "msg_1", " more"))
			if _, ok := g.text()["codex:msg_1"]; ok {
				t.Fatal("abandoned message came back")
			}
		})
	}
}

// Live text off (the flag file) or no hub yet: nothing is read, and a hub
// given later is used from the next message on.
func TestRepliesReadNothingWhileLiveTextIsOff(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, livetext.FlagFile), []byte("off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	off := livetext.NewHub(dir)
	var current *livetext.Hub
	r := NewReplies(func() *livetext.Hub { return current }, repliesWorker, nil)
	feed := func(method string, params json.RawMessage) { r.Notification(method, params, repliesThread) }
	feed(userItem(repliesThread, repliesTurn, "go"))
	feed(agentItem("item/started", repliesThread, "msg_1"))
	feed(agentDelta(repliesThread, "msg_1", "nothing"))
	current = off
	feed(agentItem("item/started", repliesThread, "msg_2"))
	feed(agentDelta(repliesThread, "msg_2", "nothing"))
	if got := off.Replies(repliesWorker); len(got) != 0 {
		t.Fatalf("off hub read %+v", got)
	}
	on := livetext.NewHub(t.TempDir())
	current = on
	feed(agentItem("item/started", repliesThread, "msg_3"))
	feed(agentDelta(repliesThread, "msg_3", "now"))
	if got := on.Replies(repliesWorker); len(got) != 1 || got[0].Blocks[0].Streamed != "now" {
		t.Fatalf("on hub = %+v", got)
	}
}

// Every event belongs to its thread, turn and item: an earlier turn's late
// delta, item/completed, error or turn/completed never touches the running
// turn's message.
func TestRepliesIgnoreAnEarlierTurnsLateEvents(t *testing.T) {
	for name, late := range map[string]func(g *repliesRig){
		"delta":          func(g *repliesRig) { g.feed(agentDeltaIn(repliesThread, "turn-0", "msg_1", " STALE")) },
		"item completed": func(g *repliesRig) { g.feed(agentItemIn("item/completed", repliesThread, "turn-0", "msg_1")) },
		"error":          func(g *repliesRig) { g.feed(turnError(repliesThread, "turn-0")) },
		"turn completed": func(g *repliesRig) { g.feed(turnCompleted(repliesThread, "turn-0", "interrupted")) },
	} {
		t.Run(name, func(t *testing.T) {
			g := newRepliesRig(t)
			g.feed(userItem(repliesThread, repliesTurn, "go"))
			g.feed(agentItem("item/started", repliesThread, "msg_1"))
			g.feed(agentDelta(repliesThread, "msg_1", "current"))
			late(g)
			g.feed(agentDelta(repliesThread, "msg_1", " words"))
			replies := g.hub.Replies(repliesWorker)
			if len(replies) != 1 || replies[0].Ended || replies[0].Blocks[0].Streamed != "current words" {
				t.Fatalf("replies = %+v", replies)
			}
		})
	}
}

// The same item id in two turns is two messages: the earlier one's late text
// never joins the later one.
func TestRepliesSameItemIDInAnotherTurnIsAnotherMessage(t *testing.T) {
	g := newRepliesRig(t)
	g.feed(userItem(repliesThread, "turn-1", "one"))
	g.feed(agentItemIn("item/started", repliesThread, "turn-1", "msg_same"))
	g.feed(agentDeltaIn(repliesThread, "turn-1", "msg_same", "first"))
	g.feed(turnCompleted(repliesThread, "turn-1", "interrupted"))
	g.feed(userItem(repliesThread, "turn-2", "two"))
	g.feed(agentItemIn("item/started", repliesThread, "turn-2", "msg_same"))
	g.feed(agentDeltaIn(repliesThread, "turn-1", "msg_same", " LATE"))
	g.feed(agentDeltaIn(repliesThread, "turn-2", "msg_same", "second"))
	g.feed(agentItemIn("item/completed", repliesThread, "turn-1", "msg_same"))
	replies := g.hub.Replies(repliesWorker)
	if len(replies) != 1 || replies[0].Ended || replies[0].Blocks[0].Streamed != "second" {
		t.Fatalf("replies = %+v", replies)
	}
}

// After the Worker's thread changes, nothing of the old thread stays in the
// hub, a finished message included: an id the new thread reuses never shows
// the old thread's words.
func TestRepliesThreadSwitchDropsTheOldThreadsMessages(t *testing.T) {
	g := newRepliesRig(t)
	old := func(method string, params json.RawMessage) { g.r.Notification(method, params, "thread-old") }
	old(userItem("thread-old", repliesTurn, "old"))
	old(agentItemIn("item/started", "thread-old", repliesTurn, "msg_x"))
	old(agentDeltaIn("thread-old", repliesTurn, "msg_x", "OLD THREAD WORDS"))
	old(agentItemIn("item/completed", "thread-old", repliesTurn, "msg_x"))
	if got := g.text(); got["codex:msg_x"] != "OLD THREAD WORDS" {
		t.Fatalf("old thread reply = %v", got)
	}
	raw, _ := json.Marshal(map[string]any{"thread": map[string]any{"id": "thread-new"}})
	g.r.Notification("thread/started", raw, "thread-new")
	if got := g.text(); len(got) != 0 {
		t.Fatalf("old thread's words kept after the switch: %v", got)
	}
}

// A notification without its thread, turn or item says nothing it can be
// placed by: only the final row shows.
func TestRepliesNeedEveryIdentifier(t *testing.T) {
	g := newRepliesRig(t)
	g.feed(userItem(repliesThread, "", "no turn"))
	g.feed(agentItemIn("item/started", repliesThread, "", "msg_1"))
	g.feed(agentDeltaIn(repliesThread, "", "msg_1", "no turn"))
	g.feed(userItem(repliesThread, repliesTurn, "go"))
	g.feed(agentItemIn("item/started", repliesThread, repliesTurn, ""))
	g.feed(agentDeltaIn(repliesThread, repliesTurn, "", "no item"))
	g.feed(agentItem("item/started", repliesThread, "msg_2"))
	g.feed(agentDeltaIn(repliesThread, "", "msg_2", "delta without its turn"))
	g.feed(agentDeltaIn("", repliesTurn, "msg_2", "delta without its thread"))
	got := g.text()
	if _, ok := got["codex:msg_1"]; ok || got["codex:msg_2"] != "" {
		t.Fatalf("replies = %v", got)
	}
}

func turnStarted(thread, turn string) (string, json.RawMessage) {
	raw, _ := json.Marshal(map[string]any{"threadId": thread, "turn": map[string]any{"id": turn, "status": "inProgress"}})
	return "turn/started", raw
}

func resumedThread(thread string, turns ...map[string]any) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"thread": map[string]any{"id": thread, "turns": turns}})
	return raw
}

func resumedTurn(id, status, prompt string) map[string]any {
	turn := map[string]any{"id": id, "items": []map[string]any{{"type": "userMessage", "id": "u-" + id,
		"content": []map[string]any{{"type": "text", "text": prompt}}}}}
	if status != "" {
		turn["status"] = status
	}
	return turn
}

// A new thread's turn is named by its own prompt, whatever the old thread
// said of a turn with the same id: its text waits, and a private prompt drops
// it (REVIEW-c8bbeef0e #1).
func TestRepliesNewThreadWaitsForItsOwnPrompt(t *testing.T) {
	g := newRepliesRig(t)
	g.feed(userItem(repliesThread, repliesTurn, "public"))
	next := func(method string, params json.RawMessage) { g.r.Notification(method, params, "thread-new") }
	next("thread/started", json.RawMessage(`{"thread":{"id":"thread-new"}}`))
	next(agentItemIn("item/started", "thread-new", repliesTurn, "msg_n"))
	next(agentDeltaIn("thread-new", repliesTurn, "msg_n", "held until named"))
	if got := g.text(); len(got) != 0 {
		t.Fatalf("shown before the new thread's prompt: %v", got)
	}
	next(userItem("thread-new", repliesTurn, "PRIVATE handoff"))
	next(agentDeltaIn("thread-new", repliesTurn, "msg_n", " more"))
	if got := g.text(); len(got) != 0 {
		t.Fatalf("private turn of the new thread read: %v", got)
	}
}

// A turn id the old thread ended is a new turn in the new thread
// (REVIEW-c8bbeef0e #1).
func TestRepliesNewThreadTurnIsNotTheOldThreadsEnd(t *testing.T) {
	g := newRepliesRig(t)
	g.feed(userItem(repliesThread, repliesTurn, "public"))
	g.feed(turnCompleted(repliesThread, repliesTurn, "completed"))
	next := func(method string, params json.RawMessage) { g.r.Notification(method, params, "thread-new") }
	next("thread/started", json.RawMessage(`{"thread":{"id":"thread-new"}}`))
	next(userItem("thread-new", repliesTurn, "public"))
	next(agentItemIn("item/started", "thread-new", repliesTurn, "msg_n"))
	next(agentDeltaIn("thread-new", repliesTurn, "msg_n", "new words"))
	if got := g.text(); got["codex:msg_n"] != "new words" {
		t.Fatalf("new thread's reply = %v", got)
	}
}

// A subagent's or a title's thread starting leaves the Worker's thread as it
// was (the Worker's thread is the mapper's, which those do not change): its
// running message goes on.
func TestRepliesAnotherThreadStartingKeepsTheCurrentOne(t *testing.T) {
	g := newRepliesRig(t)
	g.feed(turnStarted(repliesThread, repliesTurn))
	g.feed(userItem(repliesThread, repliesTurn, "go"))
	g.feed(agentItem("item/started", repliesThread, "msg_1"))
	g.feed(agentDelta(repliesThread, "msg_1", "current "))
	g.feed("thread/started", json.RawMessage(`{"thread":{"id":"thread-sub","ephemeral":true,"parentThreadId":"thread-main"}}`))
	g.feed(turnStarted("thread-sub", "turn-sub"))
	g.feed(agentItemIn("item/started", "thread-sub", "turn-sub", "msg_sub"))
	g.feed(agentDeltaIn("thread-sub", "turn-sub", "msg_sub", "SUBAGENT"))
	g.feed(turnCompleted("thread-sub", "turn-sub", "completed"))
	g.feed(agentDelta(repliesThread, "msg_1", "words"))
	replies := g.hub.Replies(repliesWorker)
	if len(replies) != 1 || replies[0].Ended || replies[0].Blocks[0].Streamed != "current words" {
		t.Fatalf("replies = %+v", replies)
	}
}

// The attach names the turns that are over (completed, interrupted, failed,
// or with no status): a late start of one is not read. The turn in progress
// still shows from its next message (REVIEW-c8bbeef0e #2).
func TestRepliesResumedTurnsThatEndedStayEnded(t *testing.T) {
	for _, status := range []string{"completed", "interrupted", "failed", ""} {
		t.Run("status "+status, func(t *testing.T) {
			g := newRepliesRig(t)
			g.r.Resumed(resumedThread(repliesThread, resumedTurn("turn-0", status, "public")), repliesThread)
			g.feed(agentItemIn("item/started", repliesThread, "turn-0", "msg_stale"))
			g.feed(agentDeltaIn(repliesThread, "turn-0", "msg_stale", "stale"))
			if got := g.text(); len(got) != 0 {
				t.Fatalf("ended turn read again: %v", got)
			}
		})
	}
	g := newRepliesRig(t)
	g.r.Resumed(resumedThread(repliesThread, resumedTurn("turn-0", "completed", "public"), resumedTurn(repliesTurn, "inProgress", "public")), repliesThread)
	g.feed(agentItem("item/started", repliesThread, "msg_1"))
	g.feed(agentDelta(repliesThread, "msg_1", "running turn"))
	if got := g.text(); got["codex:msg_1"] != "running turn" || len(got) != 1 {
		t.Fatalf("running turn after the attach = %v", got)
	}
}

// Once a newer turn started, a replayed start of an older one is not read,
// even after more turns ended than are remembered.
func TestRepliesOlderTurnStartAfterANewerTurnIsNotRead(t *testing.T) {
	g := newRepliesRig(t)
	for n := 0; n < turnLimit+4; n++ {
		turn := "turn-old-" + string(rune('a'+n))
		g.feed(turnStarted(repliesThread, turn))
		g.feed(userItem(repliesThread, turn, "public"))
		g.feed(turnCompleted(repliesThread, turn, "completed"))
	}
	g.feed(turnStarted(repliesThread, "turn-now"))
	g.feed(userItem(repliesThread, "turn-old-a", "public"))
	g.feed(agentItemIn("item/started", repliesThread, "turn-old-a", "msg_replay"))
	g.feed(agentDeltaIn(repliesThread, "turn-old-a", "msg_replay", "REPLAYED"))
	g.feed(userItem(repliesThread, "turn-now", "public"))
	g.feed(agentItemIn("item/started", repliesThread, "turn-now", "msg_now"))
	g.feed(agentDeltaIn(repliesThread, "turn-now", "msg_now", "now"))
	if got := g.text(); len(got) != 1 || got["codex:msg_now"] != "now" {
		t.Fatalf("replies = %v", got)
	}
}

// The attach can answer after this connection saw a newer turn start: that
// turn stays the running one, and the attach's older view ends nothing of it.
func TestRepliesLateAttachKeepsTheNewerRunningTurn(t *testing.T) {
	g := newRepliesRig(t)
	g.feed(turnStarted(repliesThread, "turn-2"))
	g.feed(userItem(repliesThread, "turn-2", "public"))
	g.feed(agentItemIn("item/started", repliesThread, "turn-2", "msg_2"))
	g.feed(agentDeltaIn(repliesThread, "turn-2", "msg_2", "newer "))
	g.r.Resumed(resumedThread(repliesThread, resumedTurn(repliesTurn, "inProgress", "public")), repliesThread)
	g.feed(agentDeltaIn(repliesThread, "turn-2", "msg_2", "turn"))
	g.feed(agentItemIn("item/started", repliesThread, repliesTurn, "msg_1"))
	g.feed(agentDeltaIn(repliesThread, repliesTurn, "msg_1", "OLDER"))
	if got := g.text(); len(got) != 1 || got["codex:msg_2"] != "newer turn" {
		t.Fatalf("replies = %v", got)
	}
}
