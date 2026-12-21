package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/daoleno/mewla/daemon/genui"
)

// cardImages is the finder of cards' pictures, through the plugins this computer has.
func (s *Server) cardImages() *imageFinder {
	s.genuiImagesOnce.Do(func() {
		var reader imageReader
		if s.connections != nil {
			reader = s.connections
		}
		s.genuiImages = newImageFinder(reader)
	})
	return s.genuiImages
}

const (
	genuiGetPurpose  = "mewla-genui:get:GET:/genui"
	genuiPostPurpose = "mewla-genui:post:POST:/genui"
)

type genuiRequest struct {
	// Action is "set" (Enabled: the Labs switch), "build" (Source: a card), "pieces" (Source: an answer, for a browser,
	// which runs no card engine) or "image" (Query: a card's picture).
	Action  string `json:"action"`
	Enabled *bool  `json:"enabled,omitempty"`
	Source  string `json:"source,omitempty"`
	// Partial: the card's block is still being written (genui.BuildPartial); a refusal then is not the agent's yet.
	Partial bool `json:"partial,omitempty"`
	// Head: the digest of the bundle head the app holds. An app that sends it gets `code` (and `head` only when its
	// own is not the computer's) instead of the whole `bundle`.
	Head  string `json:"head,omitempty"`
	Query string `json:"query,omitempty"`
}

// handleGenui is the app's view of agents' UI cards (daemon/genui): the computer's Labs switch, and a card's module
// built into the bundle the app runs in an engine of its own, or why it was refused, in words for the agent.
func (s *Server) handleGenui(w http.ResponseWriter, r *http.Request) {
	stateDir := s.auth.StorageDir()
	switch r.Method {
	case http.MethodGet:
		if _, ok := s.authenticateRequest(w, r, genuiGetPurpose); !ok {
			return
		}
		s.writeJSONWithAssertion(w, http.StatusOK, genuiGetPurpose, map[string]any{"enabled": genui.Enabled(stateDir)})
		return
	case http.MethodPost:
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, genui.MaxSource+(8<<10)))
	if err != nil {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	sum := sha256.Sum256(body)
	if _, ok := s.authenticateRequest(w, r, genuiPostPurpose+":sha256="+hex.EncodeToString(sum[:])); !ok {
		return
	}
	var request genuiRequest
	if err := json.Unmarshal(body, &request); err != nil {
		http.Error(w, "invalid json body", http.StatusBadRequest)
		return
	}
	switch request.Action {
	case "set":
		if request.Enabled == nil {
			http.Error(w, "enabled is required", http.StatusBadRequest)
			return
		}
		if err := genui.SetEnabled(stateDir, *request.Enabled); err != nil {
			http.Error(w, "could not save the setting", http.StatusInternalServerError)
			return
		}
		s.writeJSONWithAssertion(w, http.StatusOK, genuiGetPurpose, map[string]any{"enabled": genui.Enabled(stateDir)})
	case "build":
		build := genui.Build
		if request.Partial {
			build = genui.BuildPartial
		}
		card, err := build(request.Source)
		var problem *genui.Problem
		var compile *genui.CompileError
		switch {
		case err == nil:
			for _, q := range imageQueries(request.Source) {
				s.cardImages().start(q)
			}
			answer := map[string]any{"ok": true, "digest": card.Digest, "title": card.Title, "answer": card.Answer}
			if request.Head == "" {
				answer["bundle"] = card.Bundle
			} else {
				answer["code"] = card.Code
				answer["head_digest"] = card.HeadDigest
				if request.Head != card.HeadDigest {
					answer["head"] = card.Head
				}
			}
			s.writeJSONWithAssertion(w, http.StatusOK, genuiPostPurpose, answer)
		case errors.As(err, &problem):
			s.writeJSONWithAssertion(w, http.StatusOK, genuiPostPurpose, map[string]any{"ok": false, "kind": "refused", "error": problem.Message, "title": genui.Title(request.Source)})
		case errors.As(err, &compile):
			s.writeJSONWithAssertion(w, http.StatusOK, genuiPostPurpose, map[string]any{"ok": false, "kind": "compile", "error": compile.Message, "title": genui.Title(request.Source)})
		default:
			http.Error(w, "the card compiler is unavailable: "+err.Error(), http.StatusServiceUnavailable)
		}
	case "pieces":
		pieces, err := genui.Pieces(request.Source)
		if err != nil {
			s.writeJSONWithAssertion(w, http.StatusOK, genuiPostPurpose, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		s.writeJSONWithAssertion(w, http.StatusOK, genuiPostPurpose, map[string]any{"ok": true, "pieces": pieces})
	case "image":
		image, ok := s.cardImages().find(r.Context(), request.Query, 20*time.Second)
		if !ok {
			s.writeJSONWithAssertion(w, http.StatusOK, genuiPostPurpose, map[string]any{"ok": false})
			return
		}
		s.writeJSONWithAssertion(w, http.StatusOK, genuiPostPurpose, map[string]any{"ok": true, "src": image.Src, "credit": image.Credit})
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}
