package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/gorilla/websocket"
)

type resumeFixture struct {
	srv    *Server
	url    string
	header func() http.Header
	mu     sync.Mutex
	events []work.CodexConversationEvent
}

func newResumeFixture(t *testing.T) *resumeFixture {
	t.Helper()
	manager, key, deviceID := sessionFileAuthFixture(t)
	f := &resumeFixture{events: []work.CodexConversationEvent{{ID: "e1", Seq: 1, Timestamp: "2026-11-29T00:00:00Z", Kind: "assistant_message", Role: "assistant", Body: "one"}}}
	f.srv = New(manager, watcher.New(time.Second), nil, nil, nil, nil, nil)
	f.srv.providerConversationLoader = func(_ *work.ProviderConversationReader, workerID string) (work.CodexConversation, error) {
		if workerID != "agent" {
			return work.CodexConversation{}, fmt.Errorf("unexpected agent %q", workerID)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		return work.CodexConversation{Available: true, Source: "test", Path: "/t/session.jsonl", SessionID: "session", Events: append([]work.CodexConversationEvent(nil), f.events...)}, nil
	}
	h := httptest.NewServer(f.srv.Handler())
	t.Cleanup(h.Close)
	t.Cleanup(f.srv.shutdownAuthenticatedClients)
	f.url = "ws" + strings.TrimPrefix(h.URL, "http") + "/ws"
	f.header = func() http.Header {
		header := http.Header{}
		header.Set("Authorization", calendarAuthHeader(key, manager.DaemonID(), deviceID, "mewla-connect"))
		return header
	}
	return f
}

func (f *resumeFixture) add(event work.CodexConversationEvent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, event)
}

// resumeConn is a socket and the frames read from it.
type resumeConn struct {
	*websocket.Conn
	frames chan map[string]any
}

func (f *resumeFixture) dial(t *testing.T) *resumeConn {
	t.Helper()
	before := f.srv.clientCount()
	conn, _, err := websocket.DefaultDialer.Dial(f.url, f.header())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	deadline := time.Now().Add(10 * time.Second)
	for f.srv.clientCount() <= before {
		if time.Now().After(deadline) {
			t.Fatal("the server never registered the client")
		}
		time.Sleep(time.Millisecond)
	}
	c := &resumeConn{Conn: conn, frames: make(chan map[string]any, 256)}
	go func() {
		defer close(c.frames)
		for {
			var frame map[string]any
			if err := conn.ReadJSON(&frame); err != nil {
				return
			}
			c.frames <- frame
		}
	}()
	return c
}

func subscribeFrame(id, generation string, revision int64) clientMessage {
	return clientMessage{Type: "codex_conversation_subscribe", RequestID: id, TargetID: "agent", Cwd: "/t", Command: "codex", StartedAt: json.RawMessage(`"2026-11-29T00:00:00Z"`), ResumeGeneration: generation, ResumeRevision: revision}
}

// conversationFrame is the next frame about the subscription id, skipping the rest.
func conversationFrame(t *testing.T, conn *resumeConn, id string, within time.Duration) map[string]any {
	t.Helper()
	timeout := time.After(within)
	for {
		select {
		case frame, ok := <-conn.frames:
			if !ok {
				return nil
			}
			if frame["request_id"] == id {
				return frame
			}
		case <-timeout:
			return nil
		}
	}
}

func (f *resumeFixture) waitHeld(t *testing.T, generation string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.srv.conversationHolds.mu.Lock()
		_, ok := f.srv.conversationHolds.held[generation]
		f.srv.conversationHolds.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the closed socket's conversation was not kept")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A phone back on a new socket says which conversation it holds and at what revision; the daemon goes on from
// there with what changed, not the whole thread again.
func TestAConversationResumesOnTheNextSocket(t *testing.T) {
	f := newResumeFixture(t)
	first := f.dial(t)
	if err := first.WriteJSON(subscribeFrame("s1", "", 0)); err != nil {
		t.Fatal(err)
	}
	snapshot := conversationFrame(t, first, "s1", 5*time.Second)
	if snapshot == nil || snapshot["type"] != "codex_conversation_snapshot" {
		t.Fatalf("first frame = %v", snapshot)
	}
	generation, revision := snapshot["generation"].(string), int64(snapshot["revision"].(float64))
	first.Close()
	f.waitHeld(t, generation)
	f.add(work.CodexConversationEvent{ID: "e2", Seq: 2, Timestamp: "2026-11-29T00:01:00Z", Kind: "assistant_message", Role: "assistant", Body: "two"})

	second := f.dial(t)
	if err := second.WriteJSON(subscribeFrame("s2", generation, revision)); err != nil {
		t.Fatal(err)
	}
	resumed := conversationFrame(t, second, "s2", 5*time.Second)
	if resumed == nil || resumed["type"] != "codex_conversation_resumed" || int64(resumed["revision"].(float64)) != revision {
		t.Fatalf("resume answer = %v, want codex_conversation_resumed at %d", resumed, revision)
	}
	delta := conversationFrame(t, second, "s2", 5*time.Second)
	if delta == nil || delta["type"] != "codex_conversation_delta" || int64(delta["base_revision"].(float64)) != revision {
		t.Fatalf("after resuming = %v, want a delta from %d", delta, revision)
	}
	if upserts, _ := delta["upserts"].([]any); len(upserts) != 1 || upserts[0].(map[string]any)["id"] != "e2" {
		t.Fatalf("delta upserts = %v, want only e2", delta["upserts"])
	}
}

// The phone is often back before the daemon has seen its old socket go: the resume takes the conversation over from
// it, and nothing is sent when nothing changed.
func TestAResumeTakesOverFromTheStillOpenSocket(t *testing.T) {
	f := newResumeFixture(t)
	old := f.dial(t)
	if err := old.WriteJSON(subscribeFrame("s1", "", 0)); err != nil {
		t.Fatal(err)
	}
	snapshot := conversationFrame(t, old, "s1", 5*time.Second)
	generation, revision := snapshot["generation"].(string), int64(snapshot["revision"].(float64))

	next := f.dial(t)
	if err := next.WriteJSON(subscribeFrame("s2", generation, revision)); err != nil {
		t.Fatal(err)
	}
	resumed := conversationFrame(t, next, "s2", 5*time.Second)
	if resumed == nil || resumed["type"] != "codex_conversation_resumed" {
		t.Fatalf("resume answer = %v", resumed)
	}
	if more := conversationFrame(t, next, "s2", 4*codexConversationSubscriptionInterval); more != nil {
		t.Fatalf("an unchanged conversation sent %v after resuming", more)
	}
	f.add(work.CodexConversationEvent{ID: "e2", Seq: 2, Timestamp: "2026-11-29T00:01:00Z", Kind: "assistant_message", Role: "assistant", Body: "two"})
	if delta := conversationFrame(t, next, "s2", 5*time.Second); delta == nil || delta["type"] != "codex_conversation_delta" {
		t.Fatalf("after a change = %v, want a delta on the new socket", delta)
	}
	if stale := conversationFrame(t, old, "s1", 4*codexConversationSubscriptionInterval); stale != nil {
		t.Fatalf("the old socket still follows: %v", stale)
	}
}

// What cannot be resumed gets the snapshot: a revision the daemon did not last send, an unknown generation.
func TestAResumeThatDoesNotMatchGetsTheSnapshot(t *testing.T) {
	f := newResumeFixture(t)
	first := f.dial(t)
	if err := first.WriteJSON(subscribeFrame("s1", "", 0)); err != nil {
		t.Fatal(err)
	}
	snapshot := conversationFrame(t, first, "s1", 5*time.Second)
	generation, revision := snapshot["generation"].(string), int64(snapshot["revision"].(float64))
	first.Close()
	f.waitHeld(t, generation)

	for _, c := range []struct {
		name       string
		generation string
		revision   int64
	}{
		{"revision", generation, revision + 5},
		{"unknown", "no-such-generation", 3},
		{"taken already", generation, revision},
	} {
		conn := f.dial(t)
		if err := conn.WriteJSON(subscribeFrame("s-"+c.name, c.generation, c.revision)); err != nil {
			t.Fatal(err)
		}
		if got := conversationFrame(t, conn, "s-"+c.name, 5*time.Second); got == nil || got["type"] != "codex_conversation_snapshot" {
			t.Fatalf("%s: answer = %v, want the snapshot", c.name, got)
		}
	}
}

// An unsubscribe is the phone letting go: nothing is kept.
func TestAnUnsubscribedConversationIsNotKept(t *testing.T) {
	f := newResumeFixture(t)
	conn := f.dial(t)
	if err := conn.WriteJSON(subscribeFrame("s1", "", 0)); err != nil {
		t.Fatal(err)
	}
	snapshot := conversationFrame(t, conn, "s1", 5*time.Second)
	if err := conn.WriteJSON(clientMessage{Type: "codex_conversation_unsubscribe", RequestID: "s1"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * codexConversationSubscriptionInterval)
	conn.Close()
	time.Sleep(3 * codexConversationSubscriptionInterval)
	f.srv.conversationHolds.mu.Lock()
	defer f.srv.conversationHolds.mu.Unlock()
	if _, ok := f.srv.conversationHolds.held[snapshot["generation"].(string)]; ok {
		t.Fatal("an unsubscribed conversation was kept")
	}
}

func TestConversationHoldsAreBounded(t *testing.T) {
	var h conversationHolds
	now := time.Now()
	for i := 0; i < heldConversationsPerDevice+3; i++ {
		h.keep(fmt.Sprint("g", i), "phone", "k", &codexConversationSubscriptionSnapshot{revision: 1}, now.Add(time.Duration(i)*time.Second))
	}
	if len(h.held) != heldConversationsPerDevice {
		t.Fatalf("held %d for one device, want %d", len(h.held), heldConversationsPerDevice)
	}
	if _, ok := h.held["g0"]; ok {
		t.Fatal("the oldest was kept over newer ones")
	}
	if got, why := h.take("g5", "phone", "k", 1, now.Add(heldConversationTTL+time.Hour)); got != nil || why != "expired" {
		t.Fatalf("an expired hold = %v %q", got, why)
	}
	if got, why := h.take("g6", "tablet", "k", 1, now); got != nil || why != "other_conversation" {
		t.Fatalf("another device's hold = %v %q", got, why)
	}
	if got, _ := h.take("g6", "phone", "k", 1, now); got == nil {
		t.Fatal("the device's own hold was not handed over")
	}
}
