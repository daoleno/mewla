package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/enrollment"
)

// A browser that joined saves the computer under the name the computer gives (owner 12-12: Mewla web showed
// "127.0.0.1", the page's host); a pending request says nothing of the computer.
func TestEnrollmentStatusNamesTheComputerOnceApproved(t *testing.T) {
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	requests, err := enrollment.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := New(manager, nil, nil, nil, nil, nil, nil)
	s.SetEnrollmentManager(requests)
	s.SetComputerName("Studio desktop")
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := requests.Open("phone-1"); err != nil {
		t.Fatal(err)
	}
	request, secret, code, err := requests.Create("browser-1", "Chrome", "web", "http://127.0.0.1:9876", hex.EncodeToString(public))
	if err != nil {
		t.Fatal(err)
	}
	status := func() map[string]any {
		t.Helper()
		query := url.Values{"id": {request.ID}, "secret": {secret}}
		response := httptest.NewRecorder()
		s.handleEnrollmentStatus(response, httptest.NewRequest(http.MethodGet, "/enrollment/status?"+query.Encode(), nil))
		if response.Code != http.StatusOK {
			t.Fatalf("status %d: %s", response.Code, response.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	if body := status(); body["name"] != nil {
		t.Fatalf("a pending request named the computer: %v", body)
	}
	if _, err := requests.Approve(code, "phone-1"); err != nil {
		t.Fatal(err)
	}
	if body := status(); body["status"] != "approved" || body["name"] != "Studio desktop" {
		t.Fatalf("approved status = %v, want the computer's name", body)
	}
}
