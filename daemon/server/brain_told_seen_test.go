package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/work"
)

// What Brain told the person leaves New on every app once one app says they
// saw it, and saying it again tells nobody.
func TestBrainToldSeenOnEveryApp(t *testing.T) {
	f := newBrainWorkFixture(t)
	item, err := f.store.CreateWorkIn(brain.Work{Title: "kite", Objective: "fly it"}, brain.ThingRef{Name: "The kite"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(time.Second).Format(time.RFC3339Nano)
	if err := f.store.MaterializeProviderConversation("chat", work.CodexConversation{Available: true, SessionID: "p", Events: []work.CodexConversationEvent{
		{ID: "q", Timestamp: at, Kind: "user_message", Role: "user", Body: "How is it?"},
		{ID: "a", Timestamp: at, Kind: "assistant_message", Role: "assistant", Body: "[The kite](mewla://brain/work/" + item.ID + ")\nIt flies."},
	}}); err != nil {
		t.Fatal(err)
	}
	fresh := func(message map[string]any) int {
		payload, _ := message["brain"].(map[string]any)
		list, _ := payload["work_list"].(map[string]any)
		rows, _ := list["fresh"].([]any)
		return len(rows)
	}
	other := f.dial(t)
	f.request(t, map[string]any{"type": "brain_snapshot", "request_id": "warm"})
	if err := other.WriteJSON(map[string]any{"type": "brain_snapshot", "request_id": "other-warm"}); err != nil {
		t.Fatal(err)
	}
	if first := readWSUntil(t, other, func(m map[string]any) bool { return m["request_id"] == "other-warm" }); fresh(first) != 1 {
		t.Fatalf("before: %v", first["brain"])
	}
	if reply := f.request(t, map[string]any{"type": "brain_told_seen", "request_id": "seen", "work_ids": []string{item.ID}}); reply["type"] != "brain_told_seen" {
		t.Fatalf("reply = %v", reply)
	}
	if pushed := readWSUntil(t, other, func(m map[string]any) bool { return m["type"] == "brain_snapshot" && m["request_id"] == nil }); fresh(pushed) != 0 {
		t.Fatalf("the other app still has it under New: %v", pushed["brain"])
	}
	f.request(t, map[string]any{"type": "brain_told_seen", "request_id": "again", "work_ids": []string{item.ID}})
	_ = other.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	for {
		_, raw, err := other.ReadMessage()
		if err != nil {
			return
		}
		var payload map[string]any
		if json.Unmarshal(raw, &payload) == nil && payload["type"] == "brain_snapshot" {
			t.Fatal("a second look told the other app again")
		}
	}
}
