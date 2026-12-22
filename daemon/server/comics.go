package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/daoleno/mewla/daemon/comics"
)

// Comics is what the app may ask of the comics on this computer.
type Comics interface {
	Setting() comics.Setting
	// Set turns comics on or off, SetPet says which pet the person has now.
	Set(ctx context.Context, on bool, pet string) error
	SetPet(pet string) error
	// Check brings the comic tools of the person's Onlora account in line with
	// the switch and says what is left for them to do; Left is the part of it
	// that is known without asking. "" is nothing.
	Check(ctx context.Context) string
	Left() string
	Make(source comics.Source, pet string) (comics.View, error)
	Next(id string) (comics.View, error)
	Change(id string, take int, asked string) (comics.View, error)
	Undo(id string, take int) (comics.View, error)
	Again(id string, take int) (comics.View, error)
	// Delete forgets a comic, its moment, its pictures and its row.
	Delete(id string) error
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
	// comicsCheckTime bounds asking Onlora for its tools and changing them.
	comicsCheckTime = 50 * time.Second
)

// comicsAnswer is the switch as it stands, asked without anyone else being
// asked: the pet a comic from Brain stars, and what is still to be done.
func comicsAnswer(c Comics) map[string]any {
	if c == nil {
		return map[string]any{"enabled": false}
	}
	setting := c.Setting()
	return map[string]any{"enabled": setting.Enabled, "pet": setting.Pet, "say": c.Left()}
}

type comicsRequest struct {
	// Action is "set" (Enabled, Pet), "check" (what is left to do), "pet"
	// (Pet), "make" (Text, Picture, Pet), "next", "change" (Take, Text),
	// "undo", "again", "delete" or "friends" (Take, Mark: a draft on Friends).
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
		s.writeJSONWithAssertion(w, http.StatusOK, comicsGetPurpose, comicsAnswer(s.comics))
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
		// Taking the tools back goes on when the app is gone meanwhile.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), comicsCheckTime)
		defer cancel()
		say := s.comics.Check(ctx)
		answer(map[string]any{"ok": true, "enabled": s.comics.Setting().Enabled, "say": say})
		return
	case "pet":
		if err := s.comics.SetPet(request.Pet); err != nil {
			answer(map[string]any{"ok": false, "error": "The setting could not be saved."})
			return
		}
		answer(map[string]any{"ok": true})
		return
	case "delete":
		// With comics off too: what is kept is the person's to delete.
		if err := s.comics.Delete(request.ID); err != nil && !errors.Is(err, comics.ErrNotFound) {
			answer(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		answer(map[string]any{"ok": true, "id": request.ID})
		return
	}
	if !s.comics.Setting().Enabled {
		answer(map[string]any{"ok": false, "error": comics.ErrOff.Error()})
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
		answer(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	answer(map[string]any{"ok": true, "id": view.ID})
}
