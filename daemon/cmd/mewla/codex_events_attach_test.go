package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/livetext"
	"github.com/gorilla/websocket"
)

// heldAttachServer is a Codex app-server whose thread/resume answer for one
// thread waits until released (a slow attach), with a success or a failure;
// every other thread's resume answers at once. It records the resumes asked.
type heldAttachServer struct {
	socket  string
	held    string
	fail    bool
	release chan struct{}
	asked   chan string
	// threads overrides the thread a resume answers with, by id.
	threads map[string]map[string]any
	write   sync.Mutex
	mu      sync.Mutex
	conns   []*websocket.Conn
}

func startHeldAttachServer(t *testing.T, held string, fail bool) *heldAttachServer {
	t.Helper()
	dir, err := os.MkdirTemp(os.TempDir(), "cxa-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	f := &heldAttachServer{socket: filepath.Join(dir, "ctl.sock"), held: held, fail: fail, release: make(chan struct{}), asked: make(chan string, 64), threads: map[string]map[string]any{}}
	ln, err := net.Listen("unix", f.socket)
	if err != nil {
		t.Fatal(err)
	}
	upgrader := websocket.Upgrader{}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		f.mu.Lock()
		f.conns = append(f.conns, ws)
		f.mu.Unlock()
		f.serve(ws)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { _ = srv.Close() })
	return f
}

func (f *heldAttachServer) send(message map[string]any) {
	raw, _ := json.Marshal(message)
	f.mu.Lock()
	conns := append([]*websocket.Conn(nil), f.conns...)
	f.mu.Unlock()
	f.write.Lock()
	defer f.write.Unlock()
	for _, ws := range conns {
		_ = ws.WriteMessage(websocket.TextMessage, raw)
	}
}

func (f *heldAttachServer) notify(method string, params map[string]any) {
	f.send(map[string]any{"method": method, "params": params})
}

func attachedThread(id, turn string) map[string]any {
	return map[string]any{"id": id, "status": map[string]any{"type": "active"}, "turns": []map[string]any{{
		"id": turn, "status": "inProgress",
		"items": []map[string]any{{"type": "userMessage", "id": "u-" + turn, "content": []map[string]any{{"type": "text", "text": "public"}}}},
	}}}
}

func (f *heldAttachServer) serve(ws *websocket.Conn) {
	for {
		_, raw, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var call struct {
			ID     uint64         `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(raw, &call) != nil || call.Method == "" || call.ID == 0 {
			continue
		}
		reply := map[string]any{"id": call.ID, "result": map[string]any{}}
		switch call.Method {
		case "thread/loaded/list":
			reply["result"] = map[string]any{"data": []string{}}
		case "thread/resume":
			thread, _ := call.Params["threadId"].(string)
			f.asked <- thread
			if thread == f.held {
				go func(id uint64) {
					<-f.release
					answer := map[string]any{"id": id, "result": map[string]any{"thread": attachedThread(thread, "turn-"+thread)}}
					if f.fail {
						answer = map[string]any{"id": id, "error": map[string]any{"code": -32600, "message": "no rollout yet"}}
					}
					f.send(answer)
				}(call.ID)
				continue
			}
			answer := attachedThread(thread, "turn-"+thread)
			f.mu.Lock()
			if override, ok := f.threads[thread]; ok {
				answer = override
			}
			f.mu.Unlock()
			reply["result"] = map[string]any{"thread": answer}
		}
		f.send(reply)
	}
}

func (f *heldAttachServer) waitAsked(t *testing.T, thread string, within time.Duration) bool {
	t.Helper()
	deadline := time.After(within)
	for {
		select {
		case got := <-f.asked:
			if got == thread {
				return true
			}
		case <-deadline:
			return false
		}
	}
}

// A slow attach of the thread the Worker left answers after the Worker moved
// to a new thread: it never binds the old thread again, clears nothing of the
// new one or names its turns, and the new thread's attach, held behind it,
// goes once it answers, whether it succeeded or failed
// (REVIEW-9553f5496 #1). Codex's real owner, codexSession, on a fake
// app-server.
func TestCodexLateAttachOfALeftThreadChangesNothing(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "old attach succeeds"
		if fail {
			name = "old attach fails"
		}
		t.Run(name, func(t *testing.T) {
			f := startHeldAttachServer(t, "old", fail)
			hub := agentevents.NewHub()
			live := livetext.NewHub(t.TempDir())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			events := newCodexEvents(ctx, hub)
			events.SetLiveText(live)
			const worker = "mh-codex-late"
			events.start(worker, f.socket, "/work")
			deadline := time.Now().Add(5 * time.Second)
			for {
				f.mu.Lock()
				n := len(f.conns)
				f.mu.Unlock()
				if n > 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the session never connected")
				}
				time.Sleep(10 * time.Millisecond)
			}
			time.Sleep(100 * time.Millisecond) // past thread/loaded/list
			f.notify("thread/started", map[string]any{"thread": map[string]any{"id": "old", "ephemeral": false}})
			f.notify("thread/status/changed", map[string]any{"threadId": "old", "status": map[string]any{"type": "active"}})
			if !f.waitAsked(t, "old", 3*time.Second) {
				t.Fatal("the old thread was never attached")
			}
			f.notify("thread/started", map[string]any{"thread": map[string]any{"id": "new", "ephemeral": false}})
			f.notify("thread/status/changed", map[string]any{"threadId": "new", "status": map[string]any{"type": "active"}})
			time.Sleep(200 * time.Millisecond)
			close(f.release)
			if !f.waitAsked(t, "new", 2*time.Second) {
				t.Error("the new thread's attach never went after the old one answered")
			}
			time.Sleep(200 * time.Millisecond)
			f.notify("item/started", map[string]any{"threadId": "new", "turnId": "turn-new", "item": map[string]any{"type": "agentMessage", "id": "msg_new"}})
			f.notify("item/agentMessage/delta", map[string]any{"threadId": "new", "turnId": "turn-new", "itemId": "msg_new", "delta": "new text"})
			f.notify("item/started", map[string]any{"threadId": "old", "turnId": "turn-old", "item": map[string]any{"type": "agentMessage", "id": "msg_old"}})
			f.notify("item/agentMessage/delta", map[string]any{"threadId": "old", "turnId": "turn-old", "itemId": "msg_old", "delta": "OLD TEXT"})
			read := func() map[string]string {
				shown := map[string]string{}
				for _, reply := range live.Replies(worker) {
					text := ""
					for _, block := range reply.Blocks {
						text += block.Streamed
					}
					shown[reply.MessageID] = text
				}
				return shown
			}
			// The reply row exists once its item started; its text once the delta landed (a loaded runner holds the second back).
			// A moment more shows the old thread's text too, were it to leak.
			shown := read()
			for wait := time.Now().Add(3 * time.Second); time.Now().Before(wait); time.Sleep(20 * time.Millisecond) {
				shown = read()
				written := false
				for _, text := range shown {
					written = written || text != ""
				}
				if written {
					time.Sleep(150 * time.Millisecond)
					shown = read()
					break
				}
			}
			state, _ := hub.State(worker)
			if !state.Bound || state.Binding.ConversationID != "new" {
				t.Errorf("bound to %+v, want the new thread", state.Binding)
			}
			if len(shown) != 1 {
				t.Fatalf("live text = %v, want the new thread's reply only", shown)
			}
			for key, text := range shown {
				if text != "new text" || key == "" {
					t.Fatalf("live text = %v, want the new thread's reply only", shown)
				}
			}
			if fail {
				return
			}
			// The person goes back to the old thread: it is bound and attached
			// again (the late answer did not count it attached), and its next
			// reply shows.
			f.notify("thread/started", map[string]any{"thread": map[string]any{"id": "old", "ephemeral": false}})
			f.notify("thread/status/changed", map[string]any{"threadId": "old", "status": map[string]any{"type": "active"}})
			if !f.waitAsked(t, "old", 2*time.Second) {
				t.Fatal("going back to the old thread did not attach it again")
			}
			time.Sleep(200 * time.Millisecond)
			f.notify("item/started", map[string]any{"threadId": "old", "turnId": "turn-old", "item": map[string]any{"type": "agentMessage", "id": "msg_back"}})
			f.notify("item/agentMessage/delta", map[string]any{"threadId": "old", "turnId": "turn-old", "itemId": "msg_back", "delta": "back again"})
			back := ""
			for wait := time.Now().Add(3 * time.Second); time.Now().Before(wait) && back == ""; time.Sleep(20 * time.Millisecond) {
				for _, reply := range live.Replies(worker) {
					for _, block := range reply.Blocks {
						if block.Streamed == "back again" {
							back = block.Streamed
						}
					}
				}
			}
			state, _ = hub.State(worker)
			if back == "" || state.Binding.ConversationID != "old" {
				t.Fatalf("back on the old thread: bound %+v, its reply shown %q", state.Binding, back)
			}
		})
	}
}

// liveTexts are the Worker's live replies' streamed text, by message key.
func liveTexts(live *livetext.Hub, worker string) map[string]string {
	shown := map[string]string{}
	for _, reply := range live.Replies(worker) {
		text := ""
		for _, block := range reply.Blocks {
			text += block.Streamed
		}
		shown[reply.MessageID] = text
	}
	return shown
}

// The new thread's reply is already streaming while the left thread's attach
// is still out; then the old attach answers (success or failure), and the new
// thread's own attach, asked while the old one was out, goes then (the
// running turn with the reply in it). Seen from its turn/started, the reply
// shows from the first words; with its start missed, its words wait for its
// prompt, which that attach brings. Either way the reply grows in its one
// row: nothing clears,
// resets or doubles it, and the old thread's text never shows
// (REVIEW-9553f5496 #1).
func TestCodexLateAttachKeepsTheNewThreadsVisibleReply(t *testing.T) {
	for _, c := range []struct {
		name       string
		fail, seen bool
	}{{"turn seen, old attach succeeds", false, true}, {"turn seen, old attach fails", true, true}, {"turn start missed, old attach succeeds", false, false}, {"turn start missed, old attach fails", true, false}} {
		fail, seen := c.fail, c.seen
		t.Run(c.name, func(t *testing.T) {
			f := startHeldAttachServer(t, "old", fail)
			f.threads["new"] = map[string]any{"id": "new", "status": map[string]any{"type": "active"}, "turns": []map[string]any{{
				"id": "turn-new", "status": "inProgress",
				"items": []map[string]any{
					{"type": "userMessage", "id": "u-turn-new", "content": []map[string]any{{"type": "text", "text": "public"}}},
					{"type": "agentMessage", "id": "msg_new", "text": "new "},
				},
			}}}
			hub := agentevents.NewHub()
			live := livetext.NewHub(t.TempDir())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			events := newCodexEvents(ctx, hub)
			events.SetLiveText(live)
			const worker = "mh-codex-late-visible"
			events.start(worker, f.socket, "/work")
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				f.mu.Lock()
				n := len(f.conns)
				f.mu.Unlock()
				if n > 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the session never connected")
				}
			}
			time.Sleep(100 * time.Millisecond)
			f.notify("thread/started", map[string]any{"thread": map[string]any{"id": "old", "ephemeral": false}})
			f.notify("thread/status/changed", map[string]any{"threadId": "old", "status": map[string]any{"type": "active"}})
			if !f.waitAsked(t, "old", 3*time.Second) {
				t.Fatal("the old thread was never attached")
			}
			f.notify("thread/started", map[string]any{"thread": map[string]any{"id": "new", "ephemeral": false}})
			f.notify("thread/status/changed", map[string]any{"threadId": "new", "status": map[string]any{"type": "active"}})
			if seen {
				f.notify("turn/started", map[string]any{"threadId": "new", "turn": map[string]any{"id": "turn-new", "status": "inProgress"}})
				f.notify("item/started", map[string]any{"threadId": "new", "turnId": "turn-new", "item": map[string]any{"type": "userMessage", "id": "u-turn-new", "content": []map[string]any{{"type": "text", "text": "public"}}}})
			}
			f.notify("item/started", map[string]any{"threadId": "new", "turnId": "turn-new", "item": map[string]any{"type": "agentMessage", "id": "msg_new", "text": ""}})
			f.notify("item/agentMessage/delta", map[string]any{"threadId": "new", "turnId": "turn-new", "itemId": "msg_new", "delta": "new "})
			var shown map[string]string
			if seen {
				for wait := time.Now().Add(3 * time.Second); time.Now().Before(wait); time.Sleep(20 * time.Millisecond) {
					// The row appears at item/started with no text; the delta fills it.
					if shown = liveTexts(live, worker); shown["codex:turn-new/msg_new"] != "" {
						break
					}
				}
				if len(shown) != 1 || shown["codex:turn-new/msg_new"] != "new " {
					t.Fatalf("before the old attach answers: live text = %v, want the new reply's first words", shown)
				}
			} else {
				time.Sleep(300 * time.Millisecond)
				if shown = liveTexts(live, worker); len(shown) != 0 {
					t.Fatalf("before the new thread's prompt is known: live text = %v, want none", shown)
				}
			}
			close(f.release)
			if !f.waitAsked(t, "new", 2*time.Second) {
				t.Fatal("the new thread's attach never went after the old one answered")
			}
			time.Sleep(300 * time.Millisecond)
			if now := liveTexts(live, worker); len(now) != 1 || now["codex:turn-new/msg_new"] != "new " {
				t.Fatalf("after the attaches answered: live text = %v, want the new reply's first words once", now)
			}
			f.notify("item/agentMessage/delta", map[string]any{"threadId": "new", "turnId": "turn-new", "itemId": "msg_new", "delta": "text"})
			f.notify("item/started", map[string]any{"threadId": "old", "turnId": "turn-old", "item": map[string]any{"type": "agentMessage", "id": "msg_old"}})
			f.notify("item/agentMessage/delta", map[string]any{"threadId": "old", "turnId": "turn-old", "itemId": "msg_old", "delta": "OLD TEXT"})
			for wait := time.Now().Add(3 * time.Second); time.Now().Before(wait); time.Sleep(20 * time.Millisecond) {
				if shown = liveTexts(live, worker); shown["codex:turn-new/msg_new"] == "new text" {
					break
				}
			}
			time.Sleep(200 * time.Millisecond)
			shown = liveTexts(live, worker)
			if len(shown) != 1 || shown["codex:turn-new/msg_new"] != "new text" {
				t.Fatalf("live text = %v, want the new reply grown in its one row, nothing of the old thread", shown)
			}
			if state, _ := hub.State(worker); !state.Bound || state.Binding.ConversationID != "new" {
				t.Errorf("bound to %+v, want the new thread", state.Binding)
			}
		})
	}
}
