package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/daoleno/mewla/daemon/livetext"
)

const (
	repliesThread = "thread-main"
	repliesWorker = "mh-codex"
)

func agentItem(method, thread, item, kind string) (string, json.RawMessage) {
	raw, _ := json.Marshal(map[string]any{"threadId": thread, "turnId": "turn-1", "item": map[string]any{"type": kind, "id": item, "text": ""}})
	return method, raw
}

func agentDelta(thread, item, delta string) (string, json.RawMessage) {
	raw, _ := json.Marshal(map[string]any{"threadId": thread, "turnId": "turn-1", "itemId": item, "delta": delta})
	return "item/agentMessage/delta", raw
}

func agentDeltaUnknown(item string) (string, json.RawMessage, string) {
	method, raw := agentDelta("", item, "before the thread")
	return method, raw, ""
}

func newRepliesRig(t *testing.T) (*livetext.Hub, *Replies) {
	t.Helper()
	hub := livetext.NewHub(t.TempDir())
	return hub, NewReplies(func() *livetext.Hub { return hub }, repliesWorker)
}

func repliesText(hub *livetext.Hub) map[string]string {
	out := map[string]string{}
	for _, reply := range hub.Replies(repliesWorker) {
		text := ""
		for _, block := range reply.Blocks {
			text += block.Text
		}
		out[reply.MessageID] = text
	}
	return out
}

// A message of the Worker's thread streams from its start, word by word, under
// the id its rollout row keeps; it is complete when Codex completes it.
func TestRepliesStreamAnAgentMessageFromItsStart(t *testing.T) {
	hub, r := newRepliesRig(t)
	feed := func(method string, params json.RawMessage) { r.Notification(method, params, repliesThread) }
	feed(agentItem("item/started", repliesThread, "msg_1", "agentMessage"))
	feed(agentDelta(repliesThread, "msg_1", "第一段，"))
	feed(agentDelta(repliesThread, "msg_1", "**粗体**"))
	replies := hub.Replies(repliesWorker)
	if len(replies) != 1 {
		t.Fatalf("replies = %+v", replies)
	}
	got := replies[0]
	if got.MessageID != "codex:msg_1" || got.Source != StreamSource || !got.Trusted || got.Ended || len(got.Blocks) != 1 || got.Blocks[0].Streamed != "第一段，**粗体**" {
		t.Fatalf("reply = %+v", got)
	}
	feed(agentItem("item/completed", repliesThread, "msg_1", "agentMessage"))
	if got := hub.Replies(repliesWorker)[0]; !got.Ended || !got.Complete {
		t.Fatalf("completed reply = %+v", got)
	}
}

// Nothing but the Worker's own agent messages is read: not reasoning, not a
// command's output, not another thread's (a subagent's) message, not a message
// whose start came before this connection (its text would miss its
// beginning), and nothing before the thread is known.
func TestRepliesReadOnlyTheThreadsOwnMessagesFromTheirStart(t *testing.T) {
	hub, r := newRepliesRig(t)
	feed := func(method string, params json.RawMessage) { r.Notification(method, params, repliesThread) }
	feed(agentItem("item/started", repliesThread, "rs_1", "reasoning"))
	raw, _ := json.Marshal(map[string]any{"threadId": repliesThread, "turnId": "turn-1", "itemId": "rs_1", "delta": "SECRET"})
	feed("item/reasoning/summaryTextDelta", raw)
	feed(agentItem("item/started", repliesThread, "call_1", "commandExecution"))
	raw, _ = json.Marshal(map[string]any{"threadId": repliesThread, "turnId": "turn-1", "itemId": "call_1", "delta": "secret output"})
	feed("item/commandExecution/outputDelta", raw)
	feed(agentItem("item/started", "thread-subagent", "msg_sub", "agentMessage"))
	feed(agentDelta("thread-subagent", "msg_sub", "subagent words"))
	feed(agentDelta(repliesThread, "msg_mid", "middle of a message"))
	// The thread not known yet: nothing.
	method, raw := agentItem("item/started", "", "msg_y", "agentMessage")
	r.Notification(method, raw, "")
	r.Notification(agentDeltaUnknown("msg_y"))
	if got := repliesText(hub); len(got) != 0 {
		t.Fatalf("read %v", got)
	}
}

// A message Codex abandons is never in its rollout: a Stop (the turn ends
// interrupted), an error (the request is retried as a new message, or the
// turn fails), a next message starting, the connection going. Its live text
// goes at once; a completed message stays until its row lands.
func TestRepliesDiscardAMessageCodexAbandons(t *testing.T) {
	for name, end := range map[string]func(r *Replies){
		"turn interrupted": func(r *Replies) {
			raw, _ := json.Marshal(map[string]any{"threadId": repliesThread, "turn": map[string]any{"id": "turn-1", "status": "interrupted"}})
			r.Notification("turn/completed", raw, repliesThread)
		},
		"error, will retry": func(r *Replies) {
			raw, _ := json.Marshal(map[string]any{"threadId": repliesThread, "turnId": "turn-1", "willRetry": true, "error": map[string]any{"message": "Reconnecting... 1/5"}})
			r.Notification("error", raw, repliesThread)
		},
		"next message": func(r *Replies) {
			method, raw := agentItem("item/started", repliesThread, "msg_2", "agentMessage")
			r.Notification(method, raw, repliesThread)
		},
		"connection gone": func(r *Replies) { r.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			hub, r := newRepliesRig(t)
			feed := func(method string, params json.RawMessage) { r.Notification(method, params, repliesThread) }
			feed(agentItem("item/started", repliesThread, "msg_0", "agentMessage"))
			feed(agentDelta(repliesThread, "msg_0", "kept"))
			feed(agentItem("item/completed", repliesThread, "msg_0", "agentMessage"))
			feed(agentItem("item/started", repliesThread, "msg_1", "agentMessage"))
			feed(agentDelta(repliesThread, "msg_1", "cut off"))
			end(r)
			got := repliesText(hub)
			if got["codex:msg_0"] != "kept" || got["codex:msg_1"] != "" {
				t.Fatalf("replies = %v", got)
			}
			// A late delta of the abandoned message adds nothing.
			feed(agentDelta(repliesThread, "msg_1", " more"))
			if _, ok := repliesText(hub)["codex:msg_1"]; ok {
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
	r := NewReplies(func() *livetext.Hub { return current }, repliesWorker)
	feed := func(method string, params json.RawMessage) { r.Notification(method, params, repliesThread) }
	feed(agentItem("item/started", repliesThread, "msg_1", "agentMessage"))
	feed(agentDelta(repliesThread, "msg_1", "nothing"))
	current = off
	feed(agentItem("item/started", repliesThread, "msg_2", "agentMessage"))
	feed(agentDelta(repliesThread, "msg_2", "nothing"))
	if got := off.Replies(repliesWorker); len(got) != 0 {
		t.Fatalf("off hub read %+v", got)
	}
	on := livetext.NewHub(t.TempDir())
	current = on
	feed(agentItem("item/started", repliesThread, "msg_3", "agentMessage"))
	feed(agentDelta(repliesThread, "msg_3", "now"))
	if got := on.Replies(repliesWorker); len(got) != 1 || got[0].Blocks[0].Text != "now" {
		t.Fatalf("on hub = %+v", got)
	}
}
