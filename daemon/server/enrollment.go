package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/daoleno/mewla/daemon/enrollment"
)

// enrollmentPurpose is what a paired device signs to open "Add a browser",
// read who waits, and approve by code. The 0.4.95 app's decision purpose is
// refused: it approved from an unsolicited list of numbers.
const enrollmentPurpose = "mewla-enrollment:v2"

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
	from := requestOrigin(r)
	// Refusals count too: a closed window answers no faster than an open one.
	if !s.allowEnrollmentRequest(r) {
		s.enrollments.Refused(enrollment.Ask{IP: from.IP, Via: from.Via, UserAgent: from.UserAgent, ClientKey: clientaddr.Key(clientaddr.IP(r))}, "limited")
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
	request, secret, code, err := s.enrollments.Create(enrollment.Ask{DeviceID: raw.DeviceID, DeviceName: raw.DeviceName, Platform: raw.Platform, Origin: raw.Origin, PublicKey: raw.DevicePublicKey, IP: from.IP, Via: from.Via, UserAgent: from.UserAgent, ClientKey: clientaddr.Key(clientaddr.IP(r))})
	if err != nil {
		http.Error(w, err.Error(), enrollmentCreateStatus(err))
		return
	}
	if s.enrollmentObserver != nil {
		s.enrollmentObserver(request)
	}
	s.writeJSONWithAssertion(w, http.StatusCreated, "mewla-enrollment-request", map[string]any{"request_id": request.ID, "secret": secret, "code": code, "expires_at": request.ExpiresAt})
}

// enrollmentCreateStatus: 403 while no "Add a browser" is open, 429 at the
// window's limit.
func enrollmentCreateStatus(err error) int {
	switch {
	case errors.Is(err, enrollment.ErrClosed):
		return http.StatusForbidden
	case errors.Is(err, enrollment.ErrTooManyPending):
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
	// Only the status, and once approved (told once, enrollment.Status) what
	// the browser needs to reach this computer: its identity and name.
	response := map[string]any{"status": request.Status}
	if request.Status == enrollment.Approved {
		response["daemon_id"] = s.auth.DaemonID()
		response["daemon_public_key"] = s.auth.PublicKeyHex()
		// What the browser calls this computer: its own name, as every pairing link gives it, not the page's host.
		if s.computerName != "" {
			response["name"] = s.computerName
		}
	}
	s.writeJSONWithAssertion(w, http.StatusOK, "mewla-enrollment-status", response)
}

// enrollmentWindowBody is what the "Add a browser" sheet reads: whether it is
// open, until when, and who waits (no codes).
func (s *Server) enrollmentWindowBody() map[string]any {
	window, open := s.enrollments.Current()
	body := map[string]any{"open": open, "requests": s.enrollments.Pending()}
	if open {
		body["expires_at"] = window.ExpiresAt
	}
	return body
}

// handleEnrollmentPending answers the open window and who waits in it.
func (s *Server) handleEnrollmentPending(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || s.enrollments == nil {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, ok := s.authenticateRequest(w, r, enrollmentPurpose); !ok {
		return
	}
	s.writeJSONWithAssertion(w, http.StatusOK, "mewla-enrollment-pending", s.enrollmentWindowBody())
}

// handleEnrollmentWindow opens "Add a browser" ({"open": true}) or closes it,
// refusing whoever waits ({"open": false}: the sheet's Deny, or closing it).
func (s *Server) handleEnrollmentWindow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || s.enrollments == nil {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	device, ok := s.authenticateRequest(w, r, enrollmentPurpose)
	if !ok {
		return
	}
	var raw struct {
		Open *bool `json:"open"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	if json.NewDecoder(r.Body).Decode(&raw) != nil || raw.Open == nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if *raw.Open {
		if _, err := s.enrollments.Open(device.ID); err != nil {
			http.Error(w, "enrollment unavailable", http.StatusInternalServerError)
			return
		}
	} else {
		s.enrollments.Close(device.ID)
	}
	s.writeJSONWithAssertion(w, http.StatusOK, "mewla-enrollment-window", s.enrollmentWindowBody())
}

// handleEnrollmentApprove lets in the browser whose code the person typed.
func (s *Server) handleEnrollmentApprove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || s.enrollments == nil {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	approver, ok := s.authenticateRequest(w, r, enrollmentPurpose)
	if !ok {
		return
	}
	var raw struct {
		Code string `json:"code"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	if json.NewDecoder(r.Body).Decode(&raw) != nil || strings.TrimSpace(raw.Code) == "" {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	request, err := s.enrollments.Approve(raw.Code, approver.ID)
	if err != nil {
		status := http.StatusConflict
		if errors.Is(err, enrollment.ErrClosed) || errors.Is(err, enrollment.ErrTooManyTries) {
			status = http.StatusGone
		}
		http.Error(w, err.Error(), status)
		return
	}
	token, err := s.auth.IssuePairingToken(auth.DefaultPairingTTL)
	if err != nil {
		http.Error(w, "enrollment unavailable", http.StatusInternalServerError)
		return
	}
	device, err := s.auth.EnrollDevice(token.Value, s.auth.DaemonID(), s.auth.PublicKeyHex(), request.DeviceID, request.DeviceName, request.DevicePublicKey)
	if err != nil {
		http.Error(w, "enrollment unavailable", http.StatusInternalServerError)
		return
	}
	from := auth.PairedFrom{IP: request.IP, Via: request.Via, UserAgent: request.UserAgent}
	if err := s.auth.SetPairedFrom(device.ID, from); err != nil {
		logger.Warn("could not keep where a device paired from", applog.Err(err), slog.String("device", device.ID))
	}
	s.DeviceAdded(device, from)
	s.recordUsage("pair_ok", map[string]string{"transport": "other", "platform": usagePlatform(request.Platform)})
	s.writeJSONWithAssertion(w, http.StatusOK, "mewla-enrollment-approve", map[string]any{"status": request.Status, "device_id": request.DeviceID, "device_name": request.DeviceName})
}
