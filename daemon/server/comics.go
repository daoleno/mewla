package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/daoleno/mewla/daemon/comics"
)

// Comics is what the app may ask of the comics on this computer.
type Comics interface {
	Setting() comics.Setting
	// Set turns comics on or off; on also lets the person's Onlora account be
	// asked for them. Ready says whether one can draw.
	Set(ctx context.Context, on bool, pet string) error
	Ready(ctx context.Context) bool
	Make(source comics.Source, pet string) (comics.View, error)
	Next(id string) (comics.View, error)
	Change(id string, take int, asked string) (comics.View, error)
	Undo(id string, take int) (comics.View, error)
	Again(id string, take int) (comics.View, error)
	// Draft keeps an ending as a Friends draft for the person to read, edit
	// and post, or not; Mark keeps the cat under it.
	Draft(ctx context.Context, id string, take int, mark bool) error
}

// SetComics gives the server the comics of this computer.
func (s *Server) SetComics(c Comics) { s.comics = c }

const (
	comicsGetPurpose  = "mewla-comics:get:GET:/comics"
	comicsPostPurpose = "mewla-comics:post:POST:/comics"
	maxComicsRequest  = 64 << 10
)

type comicsRequest struct {
	// Action is "set" (Enabled, Pet), "check" (can a comic be drawn), "make"
	// (Text, Picture, Pet), "next", "change" (Take, Text), "undo", "again" or
	// "friends" (Take, Mark: a draft on Friends).
	Action  string `json:"action"`
	Enabled *bool  `json:"enabled,omitempty"`
	Pet     string `json:"pet,omitempty"`
	Text    string `json:"text,omitempty"`
	Picture string `json:"picture,omitempty"`
	ID      string `json:"id,omitempty"`
	Take    int    `json:"take,omitempty"`
	Mark    bool   `json:"mark,omitempty"`
}

// handleComics is the app's view of comics (daemon/comics): the Labs switch,
// and what a comic in Chat can be asked for. The comic itself is a row of the
// thread, so an answer here only confirms that it was taken.
func (s *Server) handleComics(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if _, ok := s.authenticateRequest(w, r, comicsGetPurpose); !ok {
			return
		}
		s.writeJSONWithAssertion(w, http.StatusOK, comicsGetPurpose, map[string]any{"enabled": s.comics != nil && s.comics.Setting().Enabled})
		return
	case http.MethodPost:
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxComicsRequest))
	if err != nil {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	sum := sha256.Sum256(body)
	if _, ok := s.authenticateRequest(w, r, comicsPostPurpose+":sha256="+hex.EncodeToString(sum[:])); !ok {
		return
	}
	var request comicsRequest
	if err := json.Unmarshal(body, &request); err != nil {
		http.Error(w, "invalid json body", http.StatusBadRequest)
		return
	}
	answer := func(value map[string]any) { s.writeJSONWithAssertion(w, http.StatusOK, comicsPostPurpose, value) }
	if s.comics == nil {
		answer(map[string]any{"ok": false, "error": "Comics are not running on this computer."})
		return
	}
	switch request.Action {
	case "set", "check":
		if request.Action == "set" {
			if request.Enabled == nil {
				http.Error(w, "enabled is required", http.StatusBadRequest)
				return
			}
			if err := s.comics.Set(r.Context(), *request.Enabled, request.Pet); err != nil {
				answer(map[string]any{"ok": false, "error": err.Error()})
				return
			}
		}
		on := s.comics.Setting().Enabled
		answer(map[string]any{"ok": true, "enabled": on, "ready": on && s.comics.Ready(r.Context())})
		return
	}
	if !s.comics.Setting().Enabled {
		answer(map[string]any{"ok": false, "error": "Comics are off (Settings, Labs)."})
		return
	}
	if request.Action == "friends" {
		if err := s.comics.Draft(r.Context(), request.ID, request.Take, request.Mark); err != nil {
			answer(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		answer(map[string]any{"ok": true, "id": request.ID})
		return
	}
	var view comics.View
	switch request.Action {
	case "make":
		view, err = s.comics.Make(comics.Source{Text: request.Text, Picture: request.Picture}, request.Pet)
	case "next":
		view, err = s.comics.Next(request.ID)
	case "change":
		view, err = s.comics.Change(request.ID, request.Take, request.Text)
	case "undo":
		view, err = s.comics.Undo(request.ID, request.Take)
	case "again":
		view, err = s.comics.Again(request.ID, request.Take)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if err != nil {
		if errors.Is(err, comics.ErrNotFound) {
			err = errors.New("This comic is no longer on this computer.")
		}
		answer(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	answer(map[string]any{"ok": true, "id": view.ID})
}
