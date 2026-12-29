package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/computers"
)

// SetComputers installs the channel other Mewla computers use to reach this
// one's Brain.
// SetDeviceHook hears the phone's timezone and language whenever it registers for push, so
// time-of-day and language features follow the person and not the computer.
func (s *Server) SetDeviceHook(hook func(timeZone, locale string)) { s.deviceHook = hook }

// SetPersonHook hears each time the person touches an app or opens it on a phone.
func (s *Server) SetPersonHook(hook func()) { s.personHook = hook }

func (s *Server) SetComputers(manager *computers.Manager) {
	s.computers = manager
	s.shareSessions(manager)
}

// SetComputerName is what people call this computer; a paired device reads
// it from /auth-check and shows it instead of an address.
func (s *Server) SetComputerName(name string) { s.computerName = name }

// handleComputer is the only route a computer-kind device may use. The auth
// manager refuses its key on every other purpose.
func (s *Server) handleComputer(w http.ResponseWriter, r *http.Request) {
	if s.computers == nil {
		http.Error(w, "computers unavailable", http.StatusServiceUnavailable)
		return
	}
	device, ok := s.authenticateRequest(w, r, auth.ComputerPurpose)
	if !ok {
		return
	}
	s.computers.ServeInbound(w, r, device)
}

// handleComputerDirect answers a paired computer on the same local network. It
// carries no device signature: both ends prove themselves inside, and only TLS
// is answered (computers/direct.go).
func (s *Server) handleComputerDirect(w http.ResponseWriter, r *http.Request) {
	if s.computers == nil {
		http.NotFound(w, r)
		return
	}
	s.computers.ServeDirect(w, r)
}

// handleComputersInvite lets a paired phone ask this computer for a one-time
// invite, to hand to another computer it also trusts.
func (s *Server) handleComputersInvite(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.computers == nil {
		http.Error(w, "computers unavailable", http.StatusServiceUnavailable)
		return
	}
	if _, ok := s.authenticateRequest(w, r, "mewla-computer-admin:invite:POST:/computers/invite"); !ok {
		return
	}
	result, err := s.computers.Handle(r.Context(), computers.Request{Action: "invite"})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	expires := ""
	if result.ExpiresAt != nil {
		expires = result.ExpiresAt.Format(time.RFC3339)
	}
	s.writeJSONWithAssertion(w, http.StatusOK, "mewla-computer-invite", map[string]any{
		"invite":     result.Invite,
		"daemon_id":  s.auth.DaemonID(),
		"expires_at": expires,
	})
}

// handleComputers lists, adds and removes the computers this one works with.
// Add and remove bind their signature to the request body.
func (s *Server) handleComputers(w http.ResponseWriter, r *http.Request) {
	if s.computers == nil {
		http.Error(w, "computers unavailable", http.StatusServiceUnavailable)
		return
	}
	var req computers.Request
	switch r.Method {
	case http.MethodGet:
		if _, ok := s.authenticateRequest(w, r, "mewla-computer-admin:list:GET:/computers"); !ok {
			return
		}
		req.Action = "list"
	case http.MethodPost, http.MethodDelete:
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if err != nil {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
		sum := sha256.Sum256(body)
		action := "add"
		if r.Method == http.MethodDelete {
			action = "remove"
		}
		purpose := "mewla-computer-admin:" + action + ":" + r.Method + ":/computers:sha256=" + hex.EncodeToString(sum[:])
		device, ok := s.authenticateRequest(w, r, purpose)
		if !ok {
			return
		}
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, "invalid json body", http.StatusBadRequest)
			return
		}
		req.Action = action
		req.Asker = "the app"
		if device != nil {
			req.Asker = fmt.Sprintf("%s (%s)", device.Name, device.ID)
		}
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	result, err := s.computers.Handle(r.Context(), req)
	if err != nil {
		status := http.StatusBadRequest
		var unreachable *computers.UnreachableError
		if errors.As(err, &unreachable) {
			status = http.StatusBadGateway
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

// handleComputerRules shows (GET) or replaces (PUT {"rules": "…"}) this
// computer's own rules from the app. Every Worker started here gets them.
func (s *Server) handleComputerRules(w http.ResponseWriter, r *http.Request) {
	if s.computers == nil {
		http.Error(w, "computers unavailable", http.StatusServiceUnavailable)
		return
	}
	req := computers.Request{Action: "rules"}
	switch r.Method {
	case http.MethodGet:
		if _, ok := s.authenticateRequest(w, r, "mewla-computer-admin:rules:GET:/computers/rules"); !ok {
			return
		}
	case http.MethodPut:
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if err != nil {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
		sum := sha256.Sum256(body)
		deviceFromAuth, ok := s.authenticateRequest(w, r, "mewla-computer-admin:rules:PUT:/computers/rules:sha256="+hex.EncodeToString(sum[:]))
		if !ok {
			return
		}
		var in struct {
			Rules *string `json:"rules"`
		}
		if err := json.Unmarshal(body, &in); err != nil || in.Rules == nil {
			http.Error(w, "send {\"rules\": \"…\"}", http.StatusBadRequest)
			return
		}
		req.Rules = in.Rules
		req.Asker = "in the app"
		if device := deviceFromAuth; device != nil {
			req.Asker = "in the app (" + device.Name + ")"
		}
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	result, err := s.computers.Handle(r.Context(), req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	rules := ""
	if result.Rules != nil {
		rules = *result.Rules
	}
	w.Header().Set("Content-Type", "application/json")
	answer := map[string]any{"rules": rules}
	if !result.RulesSession.IsZero() {
		// Only a Session's writing is told; the person's is what the page is.
		answer["rules_session"] = result.RulesSession
		if record, ok := s.computers.RulesWrittenAt(); ok {
			answer["rules_at"] = record
		}
	}
	_ = json.NewEncoder(w).Encode(answer)
}

// handleComputerAllow is the person's yes (POST {"expected_daemon_id": …}) to
// this computer working with another one, or its withdrawal ("deny": true),
// asked once per pair on the phone. Only a phone or browser the person paired
// can say it: a computer's key opens /computer alone.
func (s *Server) handleComputerAllow(w http.ResponseWriter, r *http.Request) {
	if s.computers == nil {
		http.Error(w, "computers unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	if err != nil {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	sum := sha256.Sum256(body)
	device, ok := s.authenticateRequest(w, r, "mewla-computer-admin:allow:POST:/computers/allow:sha256="+hex.EncodeToString(sum[:]))
	if !ok {
		return
	}
	var in struct {
		DaemonID string `json:"expected_daemon_id"`
		Deny     bool   `json:"deny"`
	}
	if err := json.Unmarshal(body, &in); err != nil || strings.TrimSpace(in.DaemonID) == "" {
		http.Error(w, "send {\"expected_daemon_id\": \"…\"}", http.StatusBadRequest)
		return
	}
	req := computers.Request{Action: "allow", ExpectedDaemonID: in.DaemonID, Deny: in.Deny, Asker: "the app"}
	if device != nil {
		req.Asker = fmt.Sprintf("%s (%s)", device.Name, device.ID)
	}
	result, err := s.computers.Handle(r.Context(), req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}
