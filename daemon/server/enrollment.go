package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/daoleno/mewla/daemon/enrollment"
	"github.com/gorilla/websocket"
)

const enrollmentDecisionPurpose = "mewla-enrollment:decision:POST:/enrollment/decision"

// allowEnrollmentRequest limits each client to 5 requests a minute. Through
// Link every request comes from the relay, so the key is the client address
// the relay reported; one client cannot spend another's allowance.
func (s *Server) allowEnrollmentRequest(r *http.Request) bool {
	key := clientaddr.Key(clientaddr.IP(r))
	if key == "" {
		key = r.RemoteAddr
	}
	now := time.Now()
	s.enrollmentRateMu.Lock()
	defer s.enrollmentRateMu.Unlock()
	window := s.enrollmentRates[key][:0]
	for _, at := range s.enrollmentRates[key] {
		if now.Sub(at) < time.Minute {
			window = append(window, at)
		}
	}
	if len(window) >= 5 {
		s.enrollmentRates[key] = window
		return false
	}
	s.enrollmentRates[key] = append(window, now)
	return true
}

func (s *Server) handleEnrollmentRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || s.enrollments == nil {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowEnrollmentRequest(r) {
		http.Error(w, "try again later", http.StatusTooManyRequests)
		return
	}
	var raw struct {
		DeviceID        string `json:"device_id"`
		DeviceName      string `json:"device_name"`
		Platform        string `json:"platform"`
		Origin          string `json:"origin"`
		DevicePublicKey string `json:"device_public_key"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if json.NewDecoder(r.Body).Decode(&raw) != nil {
		http.Error(w, "invalid enrollment request", http.StatusBadRequest)
		return
	}
	request, secret, err := s.enrollments.Create(raw.DeviceID, raw.DeviceName, raw.Platform, raw.Origin, raw.DevicePublicKey)
	if err != nil {
		http.Error(w, err.Error(), enrollmentCreateStatus(err))
		return
	}
	s.broadcastEnrollmentRequest(request)
	if s.enrollmentObserver != nil {
		s.enrollmentObserver(request)
	}
	s.writeJSONWithAssertion(w, http.StatusCreated, "mewla-enrollment-request", map[string]any{"request_id": request.ID, "secret": secret, "verification_number": request.Number, "expires_at": request.ExpiresAt})
}

// enrollmentCreateStatus answers 429 when the pending-request limit is reached.
func enrollmentCreateStatus(err error) int {
	if errors.Is(err, enrollment.ErrTooManyPending) {
		return http.StatusTooManyRequests
	}
	return http.StatusBadRequest
}

func (s *Server) handleEnrollmentStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || s.enrollments == nil {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	request, ok := s.enrollments.Status(r.URL.Query().Get("id"), r.URL.Query().Get("secret"))
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	response := map[string]any{"status": request.Status, "expires_at": request.ExpiresAt}
	if request.Status == enrollment.Approved {
		response["device_id"] = request.DeviceID
		response["daemon_id"] = s.auth.DaemonID()
		response["daemon_public_key"] = s.auth.PublicKeyHex()
		// What the browser calls this computer: its own name, as every pairing link gives it, not the page's host.
		if s.computerName != "" {
			response["name"] = s.computerName
		}
	}
	s.writeJSONWithAssertion(w, http.StatusOK, "mewla-enrollment-status", response)
}

func (s *Server) handleEnrollmentPending(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || s.enrollments == nil {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, ok := s.authenticateRequest(w, r, enrollmentDecisionPurpose); !ok {
		return
	}
	requests, err := s.enrollments.Pending()
	if err != nil {
		http.Error(w, "enrollment unavailable", http.StatusInternalServerError)
		return
	}
	s.writeJSONWithAssertion(w, http.StatusOK, "mewla-enrollment-pending", map[string]any{"requests": requests})
}

func (s *Server) handleEnrollmentDecision(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || s.enrollments == nil {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	approver, ok := s.authenticateRequest(w, r, enrollmentDecisionPurpose)
	if !ok {
		return
	}
	var raw struct {
		RequestID string `json:"request_id"`
		Number    string `json:"verification_number"`
		Approve   *bool  `json:"approve"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if json.NewDecoder(r.Body).Decode(&raw) != nil || strings.TrimSpace(raw.RequestID) == "" || raw.Approve == nil {
		http.Error(w, "invalid decision", http.StatusBadRequest)
		return
	}
	request, err := s.enrollments.Decide(raw.RequestID, raw.Number, approver.ID, *raw.Approve)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if *raw.Approve {
		token, tokenErr := s.auth.IssuePairingToken(auth.DefaultPairingTTL)
		if tokenErr != nil {
			http.Error(w, "enrollment unavailable", http.StatusInternalServerError)
			return
		}
		if _, enrollErr := s.auth.EnrollDevice(token.Value, s.auth.DaemonID(), s.auth.PublicKeyHex(), request.DeviceID, request.DeviceName, request.DevicePublicKey); enrollErr != nil {
			http.Error(w, "enrollment unavailable", http.StatusInternalServerError)
			return
		}
		s.recordUsage("pair_ok", map[string]string{"transport": "other", "platform": usagePlatform(request.Platform)})
	} else if request.DeviceID != approver.ID {
		// A browser a pairing link paired withdraws its own request this way
		// (ui/enrollment/state.ts): that is no failed pairing.
		s.recordUsage("pair_failed", map[string]string{"reason": "denied"})
	}
	s.broadcastEnrollmentDecision(request)
	s.writeJSONWithAssertion(w, http.StatusOK, "mewla-enrollment-decision", map[string]any{"status": request.Status, "request_id": request.ID})
}

func (s *Server) broadcastEnrollmentRequest(request enrollment.Request) {
	s.mu.Lock()
	clients := make([]*websocket.Conn, 0, len(s.clients))
	for conn := range s.clients {
		clients = append(clients, conn)
	}
	s.mu.Unlock()
	payload := map[string]any{"type": "enrollment_request", "request_id": request.ID, "device_id": request.DeviceID, "device_name": request.DeviceName, "platform": request.Platform, "origin": request.Origin, "verification_number": request.Number, "expires_at": request.ExpiresAt}
	for _, conn := range clients {
		s.sendJSON(conn, payload)
	}
}

func (s *Server) broadcastEnrollmentDecision(request enrollment.Request) {
	s.mu.Lock()
	clients := make([]*websocket.Conn, 0, len(s.clients))
	for conn := range s.clients {
		clients = append(clients, conn)
	}
	s.mu.Unlock()
	payload := map[string]any{"type": "enrollment_decision", "request_id": request.ID, "device_id": request.DeviceID, "status": request.Status}
	for _, conn := range clients {
		s.sendJSON(conn, payload)
	}
}
