package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/daoleno/mewla/daemon/genui"
)

const (
	genuiGetPurpose  = "mewla-genui:get:GET:/genui"
	genuiPostPurpose = "mewla-genui:post:POST:/genui"
)

type genuiRequest struct {
	// Action is "set" (Enabled: the Labs switch) or "build" (Source: a card's module).
	Action  string `json:"action"`
	Enabled *bool  `json:"enabled,omitempty"`
	Source  string `json:"source,omitempty"`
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
		card, err := genui.Build(request.Source)
		var problem *genui.Problem
		var compile *genui.CompileError
		switch {
		case err == nil:
			s.writeJSONWithAssertion(w, http.StatusOK, genuiPostPurpose, map[string]any{"ok": true, "bundle": card.Bundle, "digest": card.Digest, "title": card.Title})
		case errors.As(err, &problem):
			s.writeJSONWithAssertion(w, http.StatusOK, genuiPostPurpose, map[string]any{"ok": false, "kind": "refused", "error": problem.Message, "title": genui.Title(request.Source)})
		case errors.As(err, &compile):
			s.writeJSONWithAssertion(w, http.StatusOK, genuiPostPurpose, map[string]any{"ok": false, "kind": "compile", "error": compile.Message, "title": genui.Title(request.Source)})
		default:
			http.Error(w, "the card compiler is unavailable: "+err.Error(), http.StatusServiceUnavailable)
		}
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}
