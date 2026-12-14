package server

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentuse"
	"github.com/daoleno/mewla/daemon/auth"
)

func TestAgentUseSwitchIsSignedOverItsBody(t *testing.T) {
	manager, privateKey, deviceID := sessionFileAuthFixture(t)
	service, err := agentuse.New(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(manager, nil, nil, nil, nil, nil, nil)
	srv.SetAgentUse(service)
	header := func(purpose string) string {
		nonce := make([]byte, 16)
		_, _ = rand.Read(nonce)
		timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
		signature := ed25519.Sign(privateKey, auth.BuildSignaturePayload(purpose, manager.DaemonID(), deviceID, timestamp, hex.EncodeToString(nonce)))
		return auth.AuthorizationHeaderPrefix + "v1:" + deviceID + ":" + manager.DaemonID() + ":" + timestamp + ":" + hex.EncodeToString(nonce) + ":" + hex.EncodeToString(signature)
	}
	do := func(method, purpose string, body []byte) (int, agentuse.Status) {
		request := httptest.NewRequest(method, "/agent-use", bytes.NewReader(body))
		request.Header.Set("Authorization", header(purpose))
		response := httptest.NewRecorder()
		srv.Handler().ServeHTTP(response, request)
		var status agentuse.Status
		_ = json.Unmarshal(response.Body.Bytes(), &status)
		return response.Code, status
	}
	postPurpose := func(body []byte) string {
		sum := sha256.Sum256(body)
		return "mewla-agent-use:POST:/agent-use:sha256=" + hex.EncodeToString(sum[:])
	}

	if code, status := do(http.MethodGet, "mewla-agent-use:GET:/agent-use", nil); code != http.StatusOK || !status.Enabled {
		t.Fatalf("on by default: %d %+v", code, status)
	}
	if code, _ := do(http.MethodGet, "mewla-screen", nil); code != http.StatusUnauthorized {
		t.Fatalf("another purpose read the status: %d", code)
	}
	off := []byte(`{"enabled":false}`)
	// A signature over one body cannot carry another.
	if code, _ := do(http.MethodPost, postPurpose([]byte(`{"enabled":true}`)), off); code != http.StatusUnauthorized {
		t.Fatalf("body swapped under a signature: %d", code)
	}
	if code, status := do(http.MethodPost, postPurpose(off), off); code != http.StatusOK || status.Enabled || status.Browser.State != agentuse.BrowserOff {
		t.Fatalf("turn off: %d %+v", code, status)
	}
	if code, status := do(http.MethodGet, "mewla-agent-use:GET:/agent-use", nil); code != http.StatusOK || status.Enabled {
		t.Fatalf("stays off: %d %+v", code, status)
	}
	// The older Playwright extension's pasted key is gone from the app (and the CLI).
	gone := []byte(`{"key":"abc"}`)
	if code, _ := do(http.MethodPost, postPurpose(gone), gone); code != http.StatusBadRequest {
		t.Fatalf("a key accepted: %d", code)
	}
	two := []byte(`{"enabled":true,"fix":"retry"}`)
	if code, _ := do(http.MethodPost, postPurpose(two), two); code != http.StatusBadRequest {
		t.Fatalf("two changes at once accepted: %d", code)
	}

	// The Mac app's permission rows: each grant's state in the status, "the person is giving this now" and
	// Restart Mewla, none of them behind a Screen approval of the app.
	var followed, opened []string
	restarts := 0
	accessibility := "missing"
	service.SetComputer(agentuse.ComputerHooks{
		Status: func() agentuse.ComputerStatus {
			return agentuse.ComputerStatus{State: agentuse.ComputerPermission, Permissions: []agentuse.ComputerGrant{
				{ID: "screen_recording", Name: "Screen Recording", State: "granted"},
				{ID: "accessibility", Name: "Accessibility", State: accessibility},
			}}
		},
		Stop:         func() {},
		Follow:       func(permission string) error { followed = append(followed, permission); return nil },
		Restart:      func() error { restarts++; return nil },
		OpenSettings: func(permission string) error { opened = append(opened, permission); return nil },
	})
	if code, status := do(http.MethodGet, "mewla-agent-use:GET:/agent-use", nil); code != http.StatusOK || status.Computer == nil ||
		len(status.Computer.Permissions) != 2 || status.Computer.Permissions[1].State != "missing" {
		t.Fatalf("permissions: %d %+v", code, status.Computer)
	}
	follow := []byte(`{"follow":"accessibility"}`)
	if code, _ := do(http.MethodPost, postPurpose(follow), follow); code != http.StatusOK || len(followed) != 1 || followed[0] != "accessibility" {
		t.Fatalf("follow: %d %v", code, followed)
	}
	// Nothing waits for a restart: refused, so no paired device restarts Mewla at will.
	restart := []byte(`{"restart":true}`)
	if code, _ := do(http.MethodPost, postPurpose(restart), restart); code != http.StatusConflict || restarts != 0 {
		t.Fatalf("restart with nothing waiting: %d %d", code, restarts)
	}
	accessibility = "restart"
	if code, _ := do(http.MethodPost, postPurpose(restart), restart); code != http.StatusOK || restarts != 1 {
		t.Fatalf("restart: %d %d", code, restarts)
	}
	// A restart that left a grant waiting: the next step opens System Settings on that grant's list, the one named
	// (not the status's first), and only with open_settings.
	open := []byte(`{"fix":"open_settings","permission":"accessibility"}`)
	if code, _ := do(http.MethodPost, postPurpose(open), open); code != http.StatusOK || len(opened) != 1 || opened[0] != "accessibility" {
		t.Fatalf("open settings for a permission: %d %v", code, opened)
	}
	for _, refused := range []string{`{"fix":"retry","permission":"accessibility"}`, `{"permission":"accessibility"}`} {
		body := []byte(refused)
		if code, _ := do(http.MethodPost, postPurpose(body), body); code != http.StatusBadRequest || len(opened) != 1 {
			t.Fatalf("%s accepted: %d %v", refused, code, opened)
		}
	}
	both := []byte(`{"follow":"accessibility","restart":true}`)
	if code, _ := do(http.MethodPost, postPurpose(both), both); code != http.StatusBadRequest || restarts != 1 {
		t.Fatalf("follow and restart at once: %d", code)
	}
}
