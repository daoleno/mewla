package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/gorilla/websocket"
)

// unreadResultWork is a Work whose result card the person has not read yet.
func unreadResultWork(t *testing.T, store *brain.Store) brain.Work {
	t.Helper()
	item, err := store.CreateWork(brain.Work{Title: "fix the login", Objective: "fix it", Status: brain.WorkWaiting, CompletionPolicy: brain.CompletionBounded})
	if err != nil {
		t.Fatal(err)
	}
	event, _, err := store.AppendWorkEvent(brain.WorkEvent{WorkID: item.ID, Kind: "session.needs_input", DedupeKey: "session:need:turn:one:session.needs_input", Actionable: true, Summary: "Fixed; please look"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.SyncWorkCard(item.ID, &event); err != nil {
		t.Fatal(err)
	}
	// Its question keeps it current, so every snapshot lists it.
	question := "Ship it?"
	item, err = store.UpdateWork(item.ID, brain.WorkUpdate{Question: &question})
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// unreadIn reads unread_result of one Work from a brain_snapshot message.
func unreadIn(t *testing.T, message map[string]any, workID string) (unread, found bool) {
	t.Helper()
	brainPayload, _ := message["brain"].(map[string]any)
	current, _ := brainPayload["current_work"].([]any)
	for _, raw := range current {
		work, _ := raw.(map[string]any)
		if work["work_id"] == workID {
			value, _ := work["unread_result"].(bool)
			return value, true
		}
	}
	return false, false
}

// Read on one app is read on every app (owner 12-06: the phone read it, the
// computer's web app kept its dot): the daemon tells every connected app at
// once, and a read that changes nothing tells nobody.
func TestBrainWorkReadClearsUnreadOnEveryApp(t *testing.T) {
	f := newBrainWorkFixture(t)
	item := unreadResultWork(t, f.store)
	other := f.dial(t)
	// The other app is connected and listening before the read.
	f.request(t, map[string]any{"type": "brain_snapshot", "request_id": "warm"})
	if err := other.WriteJSON(map[string]any{"type": "brain_snapshot", "request_id": "other-warm"}); err != nil {
		t.Fatal(err)
	}
	first := readWSUntil(t, other, func(m map[string]any) bool { return m["request_id"] == "other-warm" })
	if unread, found := unreadIn(t, first, item.ID); !found || !unread {
		t.Fatalf("before the read the other app sees unread=%v found=%v", unread, found)
	}

	reply := f.request(t, map[string]any{"type": "brain_work_read", "request_id": "read", "id": item.ID})
	if reply["type"] != "brain_work_read" {
		t.Fatalf("read reply = %v", reply)
	}
	pushed := readWSUntil(t, other, func(m map[string]any) bool { return m["type"] == "brain_snapshot" && m["request_id"] == nil })
	if unread, found := unreadIn(t, pushed, item.ID); !found || unread {
		t.Fatalf("the other app's pushed snapshot says unread=%v found=%v", unread, found)
	}

	// Read again: nothing changed, so no app hears of it.
	f.request(t, map[string]any{"type": "brain_work_read", "request_id": "read-again", "id": item.ID})
	_ = other.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	for {
		_, raw, err := other.ReadMessage()
		if err != nil {
			break
		}
		var payload map[string]any
		if json.Unmarshal(raw, &payload) == nil && payload["type"] == "brain_snapshot" {
			t.Fatalf("a read that changed nothing pushed a snapshot")
		}
	}
}

func readWSUntil(t *testing.T, conn *websocket.Conn, match func(map[string]any) bool) map[string]any {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("no matching message: %v", err)
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		if match(payload) {
			return payload
		}
	}
}
