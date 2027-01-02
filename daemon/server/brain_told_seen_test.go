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
		rows, _ := list["waiting"].([]any)
		if len(rows) != 1 {
			t.Fatalf("read receipts moved the Work: %v", list)
		}
		told, _ := list["told"].(map[string]any)
		return len(told)
	}
	other := f.dial(t)
	f.request(t, map[string]any{"type": "brain_snapshot", "request_id": "warm"})
	if err := other.WriteJSON(map[string]any{"type": "brain_snapshot", "request_id": "other-warm"}); err != nil {
		t.Fatal(err)
	}
	if first := readWSUntil(t, other, func(m map[string]any) bool { return m["request_id"] == "other-warm" }); fresh(first) != 1 {
		t.Fatalf("before: %v", first["brain"])
	}
	news, err := f.store.Told()
	if err != nil || len(news[item.ID]) != 1 {
		t.Fatalf("news = %v (%v)", news, err)
	}
	seen := map[string][]string{item.ID: {news[item.ID][0].MessageID}}
	// This app read the Work's result: it says itself what it saw of Brain's replies.
	f.request(t, map[string]any{"type": "brain_work_read", "request_id": "read", "id": item.ID, "says_news": true})
	if news, _ := f.store.Told(); len(news) != 1 {
		t.Fatal("a result read settled a reply nobody saw")
	}
	if reply := f.request(t, map[string]any{"type": "brain_told_seen", "request_id": "seen", "told": seen}); reply["type"] != "brain_told_seen" {
		t.Fatalf("reply = %v", reply)
	}
	if pushed := readWSUntil(t, other, func(m map[string]any) bool { return m["type"] == "brain_snapshot" && m["request_id"] == nil }); fresh(pushed) != 0 {
		t.Fatalf("the other app still sees the unread reply: %v", pushed["brain"])
	}
	f.request(t, map[string]any{"type": "brain_told_seen", "request_id": "again", "told": seen})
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

// An app from before New can only say it read a Work's result: that settles
// what Brain told of that Work, and of no other.
func TestAnOlderAppsReadSettlesTheWorksNews(t *testing.T) {
	f := newBrainWorkFixture(t)
	kite, err := f.store.CreateWorkIn(brain.Work{Title: "kite", Objective: "fly it"}, brain.ThingRef{Name: "The kite"})
	if err != nil {
		t.Fatal(err)
	}
	lamp, err := f.store.CreateWorkIn(brain.Work{Title: "lamp", Objective: "light it"}, brain.ThingRef{Name: "The lamp"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(time.Second).Format(time.RFC3339Nano)
	if err := f.store.MaterializeProviderConversation("chat", work.CodexConversation{Available: true, SessionID: "p", Events: []work.CodexConversationEvent{
		{ID: "q", Timestamp: at, Kind: "user_message", Role: "user", Body: "How are they?"},
		{ID: "a", Timestamp: at, Kind: "assistant_message", Role: "assistant", Body: "[The kite](mewla://brain/work/" + kite.ID + ")\nIt flies.\n\n[The lamp](mewla://brain/work/" + lamp.ID + ")\nIt shines."},
	}}); err != nil {
		t.Fatal(err)
	}
	if news, _ := f.store.Told(); len(news) != 2 {
		t.Fatalf("news = %v", news)
	}
	f.request(t, map[string]any{"type": "brain_work_read", "request_id": "read", "id": kite.ID})
	news, _ := f.store.Told()
	if len(news) != 1 || len(news[lamp.ID]) != 1 {
		t.Fatalf("after reading the kite: %v", news)
	}
}
