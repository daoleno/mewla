package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/daoleno/mewla/daemon/work"
)

const nemoAsk = "The clip is ready.\n\n```mewla-ask\nPost the clip to X?\n+ Post it\n- Not yet\n```"

func TestBrainAskIsInTheSnapshotAndCanBeDismissed(t *testing.T) {
	f := newBrainWorkFixture(t)
	at := time.Now().UTC().Format(time.RFC3339Nano)
	if err := f.store.MaterializeProviderConversation("thread", work.CodexConversation{Available: true, SessionID: "p1", Events: []work.CodexConversationEvent{
		{ID: "u1", Timestamp: at, Kind: "user_message", Role: "user", Body: "And the clip?"},
		{ID: "m1", Timestamp: at, Kind: "assistant_message", Role: "assistant", Body: nemoAsk},
	}}); err != nil {
		t.Fatal(err)
	}
	snapshot := f.request(t, map[string]any{"type": "brain_snapshot", "request_id": "s"})
	raw, _ := json.Marshal(snapshot)
	if !strings.Contains(string(raw), `"question":"Post the clip to X?"`) || !strings.Contains(string(raw), `"recommended":"Post it"`) {
		t.Fatalf("snapshot = %s", raw)
	}
	reply := f.request(t, map[string]any{"type": "brain_ask_action", "request_id": "d", "id": "a1", "action": "dismiss"})
	if ask, _ := reply["ask"].(map[string]any); reply["type"] != "brain_ask_action" || ask["state"] != "dismissed" {
		t.Fatalf("reply = %v", reply)
	}
	for id, message := range map[string]string{"a1": "already settled", "a7": "no longer asks"} {
		late := f.request(t, map[string]any{"type": "brain_ask_action", "request_id": id, "id": id, "action": "answer", "text": "Post it"})
		if text, _ := late["message"].(string); late["type"] != "error" || !strings.Contains(text, message) {
			t.Fatalf("%s: %v", id, late)
		}
	}
}

func TestAnAppBeforeAsksReadsThemAsText(t *testing.T) {
	frame, _ := json.Marshal(map[string]any{"type": "x", "body": nemoAsk, "partial": "Ready.\n\n```mewla-ask\nPost the"})
	var got map[string]string
	if err := json.Unmarshal(withoutCardCode(websocket.TextMessage, frame, false, true), &got); err != nil {
		t.Fatal(err)
	}
	if got["body"] != "The clip is ready.\n\nPost the clip to X?\n- Post it\n- Not yet" || got["partial"] != "Ready.\n\nPost the" {
		t.Fatalf("%q", got)
	}
	if string(withoutCardCode(websocket.TextMessage, frame, true, false)) != string(frame) {
		t.Fatal("an app that draws asks got them as text")
	}
}
