package server

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/enrollment"
	"github.com/daoleno/mewla/daemon/usage"
)

func usageOnByDefault(t *testing.T) {
	t.Helper()
	for _, key := range []string{usage.OffEnv, "DO_NOT_TRACK", "CI", usage.EndpointEnv} {
		t.Setenv(key, "")
	}
	usage.Release = true
	t.Cleanup(func() { usage.Release = false })
}

func TestUsageSwitchAndAppDailyAreSignedOverTheirBody(t *testing.T) {
	usageOnByDefault(t)
	a, priv, device := sessionFileAuthFixture(t)
	s := New(a, nil, nil, nil, nil, nil, nil)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	request := func(method, purpose, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+"/usage", strings.NewReader(body))
		req.Header.Set("Authorization", calendarAuthHeader(priv, a.DaemonID(), device, purpose))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var view map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&view)
		return resp.StatusCode, view
	}
	post := func(body string) (int, map[string]any) {
		sum := sha256.Sum256([]byte(body))
		return request(http.MethodPost, usagePostPurpose+":sha256="+hex.EncodeToString(sum[:]), body)
	}
	if code, view := request(http.MethodGet, usageGetPurpose, ""); code != http.StatusOK || view["enabled"] != true {
		t.Fatalf("GET: %d %v", code, view)
	}
	sum := sha256.Sum256([]byte(`{"action":"set","enabled":true}`))
	if code, _ := request(http.MethodPost, usagePostPurpose+":sha256="+hex.EncodeToString(sum[:]), `{"action":"set","enabled":false}`); code != http.StatusUnauthorized {
		t.Fatalf("a body other than the signed one: %d", code)
	}
	if code, view := post(`{"action":"set","enabled":false}`); code != http.StatusOK || view["enabled"] != false || view["locked"] != "" {
		t.Fatalf("off: %d %v", code, view)
	}
	if settings := usage.ReadSettings(a.StorageDir()); settings.Enabled == nil || *settings.Enabled {
		t.Fatalf("settings = %+v", settings)
	}
	if code, view := post(`{"action":"set","enabled":true}`); code != http.StatusOK || view["enabled"] != true {
		t.Fatalf("on: %d %v", code, view)
	}
	app := strings.Repeat("ab", 16)
	if code, _ := post(`{"action":"app_daily","app":"` + app + `","platform":"ios","os_major":"18","version":"0.5.0"}`); code != http.StatusOK {
		t.Fatalf("app_daily: %d", code)
	}
	if code, _ := post(`{"action":"app_daily","app":"` + app + `","platform":"ios","os_major":"18","version":"/Users/alice"}`); code != http.StatusBadRequest {
		t.Fatalf("app_daily with a path: %d", code)
	}
	spool, _ := os.ReadFile(filepath.Join(a.StorageDir(), usage.SpoolFile))
	if strings.Count(string(spool), "app_daily") != 1 || strings.Contains(string(spool), "alice") {
		t.Fatalf("spool = %s", spool)
	}
	// An environment switch locks counts off whatever the app says.
	t.Setenv(usage.OffEnv, "0")
	if code, view := request(http.MethodGet, usageGetPurpose, ""); code != http.StatusOK || view["enabled"] != false || view["locked"] != usage.OffByEnv {
		t.Fatalf("locked: %d %v", code, view)
	}
}

func TestPairFailureClasses(t *testing.T) {
	for err, want := range map[error]string{
		auth.ErrExpiredPairingToken: "expired",
		auth.ErrInvalidPairingToken: "admission",
		auth.ErrWrongDaemon:         "pin",
		auth.ErrDeviceKeyMismatch:   "pin",
		errors.New("disk full"):     "other",
	} {
		if got := pairFailureClass(err); got != want {
			t.Errorf("%v = %s, want %s", err, got, want)
		}
	}
	for in, want := range map[string]string{"desktop": "mac", "android": "android", "ios": "ios", "toaster": "other"} {
		if usagePlatform(in) != want {
			t.Errorf("platform %s = %s", in, usagePlatform(in))
		}
	}
}

// pair_ok says which app paired: the Mac app pairs itself over loopback at
// its first start, and before 12-12 that read as a phone pairing (13 of 14
// pair_ok installs were Mac apps on loopback). An app that names no platform
// (older ones) counts as "other".
func TestPairOkCountsTheAppsPlatform(t *testing.T) {
	usageOnByDefault(t)
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := New(manager, nil, nil, nil, nil, nil, nil)
	host := httptest.NewServer(http.HandlerFunc(srv.handlePair))
	t.Cleanup(host.Close)
	for _, platform := range []string{"desktop", "android", ""} {
		token, err := manager.IssuePairingToken(time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		public, _, _ := ed25519.GenerateKey(rand.Reader)
		body, _ := json.Marshal(map[string]any{
			"enrollment_token": token.Value, "expected_daemon_id": manager.DaemonID(), "expected_daemon_public_key": manager.PublicKeyHex(),
			"device_id": "d-" + platform, "device_name": "d", "device_public_key": hex.EncodeToString(public), "platform": platform,
		})
		response, err := http.Post(host.URL, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("pair %q: %d", platform, response.StatusCode)
		}
	}
	var platforms []string
	for _, batch := range usage.Queued(manager.StorageDir()) {
		for _, event := range batch.Events {
			if event.Name == "pair_ok" {
				platforms = append(platforms, event.Props["platform"]+"/"+event.Props["transport"])
			}
		}
	}
	if strings.Join(platforms, " ") != "mac/loopback android/loopback other/loopback" {
		t.Fatalf("pair_ok = %v", platforms)
	}
}

// A browser that a pairing link paired withdraws its own pending enrollment
// request by denying it (ui/enrollment/state.ts): that is no failed pairing.
// Before 12-12 every such web pairing also counted pair_failed "denied".
func TestWithdrawingYourOwnEnrollmentIsNoFailedPairing(t *testing.T) {
	usageOnByDefault(t)
	a, priv, device := sessionFileAuthFixture(t)
	s := New(a, nil, nil, nil, nil, nil, nil)
	manager, err := enrollment.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.SetEnrollmentManager(manager)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	public, _, _ := ed25519.GenerateKey(rand.Reader)
	key := hex.EncodeToString(public)
	decide := func(request enrollment.Request) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"request_id": request.ID, "verification_number": request.Number, "approve": false})
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/enrollment/decision", bytes.NewReader(body))
		req.Header.Set("Authorization", calendarAuthHeader(priv, a.DaemonID(), device, enrollmentDecisionPurpose))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("decision: %d", resp.StatusCode)
		}
	}
	own, _, err := manager.Create(device, "This browser", "web", "http://127.0.0.1", key)
	if err != nil {
		t.Fatal(err)
	}
	decide(own)
	other, _, err := manager.Create("someone-else", "A phone", "android", "", key)
	if err != nil {
		t.Fatal(err)
	}
	decide(other)
	denied := 0
	for _, batch := range usage.Queued(a.StorageDir()) {
		for _, event := range batch.Events {
			if event.Name == "pair_failed" {
				denied++
			}
		}
	}
	if denied != 1 {
		t.Fatalf("pair_failed = %d, want 1 (only the other device's request)", denied)
	}
}
