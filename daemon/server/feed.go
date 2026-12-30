package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"

	"github.com/daoleno/mewla/daemon/feed"
)

// Feed is what the app may ask of the person's feed on this computer.
type Feed interface {
	View() (feed.View, error)
	Set(on bool) error
	SetHour(hour string, on bool) error
	Again() error
	Seen(round string) error
	Read(cards []string) error
	Did(card, what string) error
	Say(text, instead string) error
	// Discuss frames a message about a card for Brain, with the card's headline.
	Discuss(card, message string) (framed, headline string, ok bool)
}

// SetFeed gives the server the feed of this computer.
func (s *Server) SetFeed(f Feed) { s.feed = f }

// FeedChanged tells the apps to read the feed again.
func (s *Server) FeedChanged() { s.broadcast([]byte(`{"type":"feed_changed"}`)) }

const (
	feedGetPurpose  = "mewla-feed:get:GET:/feed"
	feedPostPurpose = "mewla-feed:post:POST:/feed"
	maxFeedRequest  = 16 << 10
)

type feedRequest struct {
	// Action is "set" (Enabled), "hour" (Hour, Enabled), "again" (a round now), "seen" (Round), "read" (Cards), "card" (Card, Did), "say" (Text, instead of the line At when it has one) or "unsay" (At).
	Action  string   `json:"action"`
	Enabled *bool    `json:"enabled,omitempty"`
	Hour    string   `json:"hour,omitempty"`
	Round   string   `json:"round,omitempty"`
	Cards   []string `json:"cards,omitempty"`
	Card    string   `json:"card,omitempty"`
	Did     string   `json:"did,omitempty"`
	Text    string   `json:"text,omitempty"`
	At      string   `json:"at,omitempty"`
}

// handleFeed is the person's feed (daemon/feed): GET reads it, POST does one
// thing and answers with it as it then is, or only that a tap on a card or a round seen is kept. A daemon older than this endpoint
// answers 404, and the app shows nothing of a feed.
func (s *Server) handleFeed(w http.ResponseWriter, r *http.Request) {
	purpose := feedGetPurpose
	var request feedRequest
	switch r.Method {
	case http.MethodGet:
		if _, ok := s.authenticateRequest(w, r, purpose); !ok {
			return
		}
	case http.MethodPost:
		purpose = feedPostPurpose
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFeedRequest))
		if err != nil {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
		sum := sha256.Sum256(body)
		if _, ok := s.authenticateRequest(w, r, purpose+":sha256="+hex.EncodeToString(sum[:])); !ok {
			return
		}
		if err := json.Unmarshal(body, &request); err != nil {
			http.Error(w, "invalid json body", http.StatusBadRequest)
			return
		}
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.feed == nil {
		http.Error(w, "feed unavailable", http.StatusServiceUnavailable)
		return
	}
	// Each but these is something the person did: the app tells a round seen and cards read by itself.
	if request.Action != "" && request.Action != "seen" && request.Action != "read" && s.personHook != nil {
		s.personHook()
	}
	var err error
	switch request.Action {
	case "":
		if r.Method == http.MethodPost {
			http.Error(w, "unknown action", http.StatusBadRequest)
			return
		}
	case "set", "hour":
		if request.Enabled == nil {
			http.Error(w, "enabled is required", http.StatusBadRequest)
			return
		}
		if request.Action == "hour" {
			err = s.feed.SetHour(request.Hour, *request.Enabled)
		} else {
			err = s.feed.Set(*request.Enabled)
		}
	case "again":
		err = s.feed.Again()
	case "seen":
		err = s.feed.Seen(request.Round)
	case "read":
		err = s.feed.Read(request.Cards)
	case "card":
		err = s.feed.Did(request.Card, request.Did)
	case "say":
		err = s.feed.Say(request.Text, request.At)
	case "unsay":
		err = s.feed.Say("", request.At)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if err == nil && (request.Action == "seen" || request.Action == "read" || request.Action == "card") {
		// The app shows it already: the whole stream again would be hundreds of kilobytes for a tap.
		s.writeJSONWithAssertion(w, http.StatusOK, purpose, map[string]any{"ok": true})
		return
	}
	view, readErr := s.feed.View()
	if err == nil {
		err = readErr
	}
	answer := map[string]any{"ok": err == nil, "enabled": view.Enabled, "needs": view.Needs, "making": view.Making, "empty": view.Empty, "trouble": view.Trouble, "rounds": view.Rounds, "said": view.Said, "cost": view.Cost, "hours": view.Hours}
	if err != nil {
		answer["error"] = err.Error()
	}
	s.writeJSONWithAssertion(w, http.StatusOK, purpose, answer)
}
