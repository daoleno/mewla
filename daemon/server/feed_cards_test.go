package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestCardsSubprotocolOffered(t *testing.T) {
	r, _ := http.NewRequest(http.MethodGet, "/ws", nil)
	r.Header.Set("Sec-WebSocket-Protocol", "mewla.auth.x, mewla.sessions.tailless, mewla.ui.cards")
	if !clientOffers(r, cardsSubprotocol) {
		t.Fatal("offered cards not seen")
	}
	r.Header.Set("Sec-WebSocket-Protocol", "mewla.auth.x, mewla.sessions.tailless")
	if clientOffers(r, cardsSubprotocol) {
		t.Fatal("an app before cards seen as drawing them")
	}
}

func TestWithoutCardCodeForAppsBeforeCards(t *testing.T) {
	reply := "Here:\n\n```mewla-ui\n// Split the bill\nexport default function Card() { return null }\n```\nTap."
	press := "Split 3 ways\n\n```mewla-ui-action\n{\"card\":\"ab\",\"label\":\"Split 3 ways\",\"context\":{}}\n```"
	frame, _ := json.Marshal(map[string]any{
		"type":     "codex_conversation_snapshot",
		"revision": 12345678901234,
		"events":   []any{map[string]any{"id": "a1", "body": reply}, map[string]any{"id": "u1", "body": press}},
	})
	out := withoutCardCode(websocket.TextMessage, frame, true, false)
	var got struct {
		Type     string           `json:"type"`
		Revision json.Number      `json:"revision"`
		Events   []map[string]any `json:"events"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.Type != "codex_conversation_snapshot" || got.Revision.String() != "12345678901234" {
		t.Fatalf("frame changed beyond its cards: %s", out)
	}
	if body := got.Events[0]["body"]; body != "Here:\n\n[Card: Split the bill]\nTap." {
		t.Fatalf("reply: %q", body)
	}
	if body := got.Events[1]["body"]; body != "Split 3 ways" {
		t.Fatalf("press: %q", body)
	}
	if strings.Contains(string(out), "export default") {
		t.Fatal("card code reached an app before cards")
	}
	plain := []byte(`{"type":"x","body":"no cards"}`)
	if string(withoutCardCode(websocket.TextMessage, plain, true, true)) != string(plain) {
		t.Fatal("a message without cards was rewritten")
	}
	if string(withoutCardCode(websocket.BinaryMessage, frame, true, true)) != string(frame) {
		t.Fatal("a binary message was rewritten")
	}
}
