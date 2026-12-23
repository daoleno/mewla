package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/gorilla/websocket"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/genui"
)

// cardsSubprotocol is the WebSocket subprotocol a client offers, beside its
// auth subprotocol, to say it draws an agent's UI cards (daemon/genui: a
// ```mewla-ui block in a reply). A client that does not offer it (every app
// before cards) is sent each such block as its card's title, and a press on a
// card as its label (genui.Readable): it never shows a card's code.
const cardsSubprotocol = "mewla.ui.cards"

// asksSubprotocol says the same of what Brain asks (daemon/asks: a ```mewla-ask
// block in its reply). A client that does not offer it is sent the question and
// its answers as text (asks.Readable).
const asksSubprotocol = "mewla.asks"

var (
	cardMarker = []byte("```" + genui.Language)
	askMarker  = []byte("```" + asks.Language)
)

func clientOffers(r *http.Request, name string) bool {
	return slices.Contains(websocket.Subprotocols(r), name)
}

// withoutCardCode is a JSON text message with every string that holds a card's
// block made readable (genui.Readable), and the same for asks; any other
// message, or one that is not JSON, as it is.
func withoutCardCode(messageType int, data []byte, cards, questions bool) []byte {
	cards = cards && bytes.Contains(data, cardMarker)
	questions = questions && bytes.Contains(data, askMarker)
	if messageType != websocket.TextMessage || !cards && !questions {
		return data
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return data
	}
	out, err := json.Marshal(readableStrings(value, func(text string) string {
		if cards {
			text = genui.Readable(text)
		}
		if questions {
			text = asks.Readable(text)
		}
		return text
	}))
	if err != nil {
		return data
	}
	return out
}

func readableStrings(value any, readable func(string) string) any {
	switch v := value.(type) {
	case string:
		return readable(v)
	case []any:
		for i := range v {
			v[i] = readableStrings(v[i], readable)
		}
	case map[string]any:
		for key, item := range v {
			v[key] = readableStrings(item, readable)
		}
	}
	return value
}
