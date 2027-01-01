package server

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/deviceaudit"
	"github.com/daoleno/mewla/daemon/enrollment"
	"github.com/daoleno/mewla/daemon/push"
	"github.com/daoleno/mewla/daemon/usage"
)

// Security report 12-20: opening the computer's public address raised an
// approval prompt on every paired device, and the right number could be told
// from the decoys. Now a browser may ask only while a paired device holds
// "Add a browser" open, nothing is sent to any device, and only the code the
// browser shows, typed on the paired device, lets it in.
func TestAddABrowserWindowAndTypedCode(t *testing.T) {
	usageOnByDefault(t)
	a, priv, phone := sessionFileAuthFixture(t)
	s := New(a, nil, nil, nil, nil, nil, nil)
	manager, err := enrollment.New(a.StorageDir())
	if err != nil {
		t.Fatal(err)
	}
	s.SetEnrollmentManager(manager)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	signed := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", calendarAuthHeader(priv, a.DaemonID(), phone, enrollmentPurpose))
		return do(t, req)
	}
	browserKey, _, _ := ed25519.GenerateKey(rand.Reader)
	ask := func(device string) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"device_id": device, "device_name": "Mewla Web", "platform": "web", "origin": srv.URL, "device_public_key": hex.EncodeToString(browserKey)})
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/enrollment/request", bytes.NewReader(raw))
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		return do(t, req)
	}

	// Closed: a page load anywhere asks in vain, and no device hears of it.
	if code, _ := ask("scanner"); code != http.StatusForbidden {
		t.Fatalf("ask while closed: %d, want 403", code)
	}
	if code, body := signed(http.MethodGet, "/enrollment/pending", nil); code != http.StatusOK || body["open"] != false || len(body["requests"].([]any)) != 0 {
		t.Fatalf("pending while closed: %d %v", code, body)
	}
	// The 0.4.95 decision route is gone.
	if code, _ := signed(http.MethodPost, "/enrollment/decision", map[string]any{"request_id": "x", "verification_number": "042", "approve": true}); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
		t.Fatalf("old decision route answered %d", code)
	}
	// Opening needs a paired device's signature.
	unsigned, _ := http.NewRequest(http.MethodPost, srv.URL+"/enrollment/window", strings.NewReader(`{"open":true}`))
	if code, _ := do(t, unsigned); code != http.StatusUnauthorized {
		t.Fatalf("unsigned open: %d, want 401", code)
	}
	if code, body := signed(http.MethodPost, "/enrollment/window", map[string]any{"open": true}); code != http.StatusOK || body["open"] != true {
		t.Fatalf("open: %d %v", code, body)
	}

	status, body := ask("browser-1")
	if status != http.StatusCreated {
		t.Fatalf("ask while open: %d %v", status, body)
	}
	code, _ := body["code"].(string)
	if len(code) != enrollment.CodeDigits {
		t.Fatalf("code %q", code)
	}
	if _, ok := body["verification_number"]; ok {
		t.Fatal("the old number is still sent")
	}
	// Who waits is listed, without the code.
	_, pending := signed(http.MethodGet, "/enrollment/pending", nil)
	if listed, _ := json.Marshal(pending); len(pending["requests"].([]any)) != 1 || strings.Contains(string(listed), code) {
		t.Fatalf("pending = %s", listed)
	}
	wrong := "000000"
	if wrong == code {
		wrong = "000001"
	}
	if status, _ := signed(http.MethodPost, "/enrollment/approve", map[string]any{"code": wrong}); status != http.StatusConflict {
		t.Fatalf("wrong code: %d", status)
	}
	if status, body := signed(http.MethodPost, "/enrollment/approve", map[string]any{"code": code}); status != http.StatusOK || body["device_id"] != "browser-1" {
		t.Fatalf("approve: %d %v", status, body)
	}
	device, ok := a.Device("browser-1")
	if !ok {
		t.Fatal("the approved browser is not a paired device")
	}
	// Named by its browser, with where it asked from.
	if device.Name != "Chrome on macOS" || device.PairedFrom == nil || device.PairedFrom.IP != "127.0.0.1" || device.PairedFrom.Via != "this computer" || device.PairedFrom.UserAgent == "" {
		t.Fatalf("paired device %q from %+v", device.Name, device.PairedFrom)
	}
	// Revoked, its record stays in the audit, with the refused scanner.
	if _, err := a.RevokeDevice("browser-1"); err != nil {
		t.Fatal(err)
	}
	entries, err := deviceaudit.Read(a.StorageDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for _, entry := range entries {
		if entry.DeviceID == "browser-1" || entry.DeviceID == "scanner" {
			events = append(events, entry.Event)
		}
	}
	if got := strings.Join(events, " "); got != "pair_refused pair_asked pair_approved paired revoked" {
		t.Fatalf("audit of the browser and the scanner: %s", got)
	}
	// One browser a window: it is closed again.
	if status, _ := ask("browser-2"); status != http.StatusForbidden {
		t.Fatalf("ask after the approval: %d, want 403", status)
	}
	pairOK := 0
	for _, batch := range usage.Queued(a.StorageDir()) {
		for _, event := range batch.Events {
			if event.Name == "pair_ok" {
				pairOK++
			}
		}
	}
	if pairOK != 1 {
		t.Fatalf("pair_ok counted %d times", pairOK)
	}
}

func do(t *testing.T, req *http.Request) (int, map[string]any) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	return resp.StatusCode, body
}

type deviceAddedPusher struct {
	mu    sync.Mutex
	added []string
}

func (p *deviceAddedPusher) SetRegistration(string, string, string)           {}
func (p *deviceAddedPusher) ForgetDevice(string)                              {}
func (p *deviceAddedPusher) NotifyWorker(string, push.WorkerNotice) error     { return nil }
func (p *deviceAddedPusher) NotifyScheduledResult(_, _, _, _, _ string) error { return nil }
func (p *deviceAddedPusher) NotifyDeviceAdded(id, _, _ string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.added = append(p.added, id)
	return nil
}

// Review 12-20: every Mac app start pairs it with its own computer again, and
// mewla web pairs a browser it paired before. "X was paired" goes out only for
// a device that was not paired; otherwise the warning would train people to
// ignore it.
func TestOnlyANewDeviceIsAnnounced(t *testing.T) {
	a, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := New(a, nil, nil, nil, nil, nil, nil)
	pusher := &deviceAddedPusher{}
	s.pusher = pusher
	srv := httptest.NewServer(http.HandlerFunc(s.handlePair))
	defer srv.Close()
	public, _, _ := ed25519.GenerateKey(rand.Reader)
	pair := func(id, platform string) {
		t.Helper()
		token, err := a.IssuePairingToken(time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(map[string]any{"enrollment_token": token.Value, "expected_daemon_id": a.DaemonID(), "expected_daemon_public_key": a.PublicKeyHex(),
			"device_id": id, "device_name": "d", "device_public_key": hex.EncodeToString(public), "platform": platform})
		response, err := http.Post(srv.URL, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("pair %s: %d", id, response.StatusCode)
		}
	}
	pair("web-1", "web")
	pair("web-1", "web")
	pair("mac-app", "desktop")
	pair("mac-app", "desktop")
	pair("phone-1", "android")
	pusher.mu.Lock()
	defer pusher.mu.Unlock()
	if got := strings.Join(pusher.added, " "); got != "web-1 phone-1" {
		t.Fatalf("announced %q, want the browser and the phone once each", got)
	}
}
