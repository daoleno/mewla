package server

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/daoleno/mewla/daemon/agentupkeep"
)

// AgentKeeper keeps the agents of this computer up to date (agentupkeep.Keeper).
type AgentKeeper interface {
	// Agents are the installed agents, with their versions and what keeps
	// one that is behind from being updated.
	Agents(ctx context.Context) []agentupkeep.Status
	// Retry looks for updates again now.
	Retry()
}

// SetAgentKeeper installs what keeps this computer's agents up to date.
func (s *Server) SetAgentKeeper(keeper AgentKeeper) { s.agentKeeper = keeper }

// handleAgentUpdates is the agents' rows on this computer's page: GET lists them,
// POST is "Try again" on one that could not be updated.
func (s *Server) handleAgentUpdates(w http.ResponseWriter, r *http.Request) {
	if s.agentKeeper == nil {
		http.Error(w, "agent updates unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, ok := s.authenticateRequest(w, r, "mewla-agent-updates:"+r.Method+":/agent-updates"); !ok {
		return
	}
	if r.Method == http.MethodPost {
		s.agentKeeper.Retry()
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"agents": s.agentKeeper.Agents(r.Context())})
}
