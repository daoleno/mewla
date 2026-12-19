package server

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/gorilla/websocket"

	"github.com/daoleno/mewla/daemon/genui"
)

// cardsSubprotocol is the WebSocket subprotocol a client offers, beside its
// auth subprotocol, to say it draws an agent's UI cards (daemon/genui: a
// ```mewla-ui block in a reply). A client that does not offer it (every app
// before cards) is sent each such block as its card's title, and a press on a
// card as its label (genui.Readable): it never shows a card's code.
const cardsSubprotocol = "mewla.ui.cards"

var cardMarker = []byte("```" + genui.Language)

func clientOffersCards(r *http.Request) bool {
	for _, protocol := range websocket.Subprotocols(r) {
		if protocol == cardsSubprotocol {
			return true
		}
	}
	return false
}

// withoutCardCode is a JSON text message with every string that holds a card's
// block made readable (genui.Readable); any other message, or one that is not
// JSON, as it is.
func withoutCardCode(messageType int, data []byte) []byte {
	if messageType != websocket.TextMessage || !bytes.Contains(data, cardMarker) {
		return data
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return data
	}
	out, err := json.Marshal(readableStrings(value))
	if err != nil {
		return data
	}
	return out
}

func readableStrings(value any) any {
	switch v := value.(type) {
	case string:
		return genui.Readable(v)
	case []any:
		for i := range v {
			v[i] = readableStrings(v[i])
		}
	case map[string]any:
		for key, item := range v {
			v[key] = readableStrings(item)
		}
	}
	return value
}
