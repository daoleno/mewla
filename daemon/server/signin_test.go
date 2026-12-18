package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/daoleno/mewla/daemon/remote"
)

// signInStandIn is the account service for a sign-in: each ask of
// /v1/login/poll gets the next scripted answer ("pending", "502", "drop",
// "complete", "expired"); the last one repeats.
func signInStandIn(t *testing.T, loginID string, answers ...string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	asked := 0
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/login/start":
			_ = json.NewEncoder(w).Encode(map[string]any{"login_id": loginID, "user_code": "ABCD-EFGH", "verification_uri": "https://example.test/device", "interval_seconds": 1})
		case "/v1/login/poll":
			mu.Lock()
			answer := answers[min(asked, len(answers)-1)]
			asked++
			mu.Unlock()
			switch answer {
			case "pending":
				w.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "pending"})
			case "502":
				http.Error(w, "bad gateway", http.StatusBadGateway)
			case "drop":
				conn, _, _ := w.(http.Hijacker).Hijack()
				_ = conn.Close()
			case "expired":
				w.WriteHeader(http.StatusGone)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "expired"})
			case "complete":
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "complete", "machine": standInMachine})
			}
		case "/v1/machine":
			_ = json.NewEncoder(w).Encode(standInMachine)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(service.Close)
	t.Setenv("MEWLA_REMOTE_SERVICE_URL", service.URL)
	return service
}

var standInMachine = remote.Machine{
	MachineID: "m1", AccountLogin: "owner", Hostname: "quiet-otter-1a2b.mewla.test", Label: "quiet-otter-1a2b", RouteID: strings.Repeat("ab", 16),
	Relays: []remote.Relay{{Name: "r1", ControlAddress: "127.0.0.1:1", ControlServerName: "relay.test", ClientDomain: "mewla.test", ClientPort: 443}}}

type signInAnswer struct {
	code        int
	status      string
	unreachable bool
	error       string
}

func askSignIn(t *testing.T, srv *Server, stateDir, loginID string) signInAnswer {
	return askSignInFor(t, srv, stateDir, loginID, false)
}

// askSignInFor asks as the Mac's Pair a phone does when remoteOn.
func askSignInFor(t *testing.T, srv *Server, stateDir, loginID string, remoteOn bool) signInAnswer {
	t.Helper()
	recorder := httptest.NewRecorder()
	srv.signInPoll(recorder, context.Background(), stateDir, loginID, remoteOn)
	var body struct {
		Status      string `json:"status"`
		Unreachable bool   `json:"unreachable"`
		Error       string `json:"error"`
	}
	_ = json.Unmarshal(recorder.Body.Bytes(), &body)
	return signInAnswer{recorder.Code, body.Status, body.Unreachable, body.Error}
}

// The 0.4.39 gate: one ask of the account service that got no answer ended the
// sign-in ("could not reach Friends"), and the approval that came after it was
// lost. One dropped ask now leaves it waiting, and the approval signs in.
func TestOneLostAskDoesNotEndTheSignIn(t *testing.T) {
	loginID := strings.Repeat("c1", 16)
	signInStandIn(t, loginID, "pending", "502", "drop", "pending", "complete")
	manager, _, _ := sessionFileAuthFixture(t)
	srv := New(manager, nil, nil, nil, nil, nil, nil)
	start := httptest.NewRecorder()
	srv.signInStart(start, context.Background(), manager.StorageDir(), false, false)
	if start.Code != http.StatusOK {
		t.Fatalf("start = %d %s", start.Code, start.Body)
	}
	want := []signInAnswer{
		{http.StatusOK, "pending", false, ""},
		{http.StatusOK, "pending", true, ""},
		{http.StatusOK, "pending", true, ""},
		{http.StatusOK, "pending", false, ""},
		{http.StatusOK, "done", false, ""},
		// Asked again (the phone did not hear the first done): still done.
		{http.StatusOK, "done", false, ""},
	}
	for i, w := range want {
		if got := askSignIn(t, srv, manager.StorageDir(), loginID); got != w {
			t.Fatalf("ask %d = %+v, want %+v", i, got, w)
		}
	}
	if account, ok, err := remote.LoadAccount(manager.StorageDir()); err != nil || !ok || account.Machine.AccountLogin != "owner" {
		t.Fatalf("signed in = %+v %v %v", account, ok, err)
	}
}

// The service's own verdict ends a sign-in, in its own words, never as another feature's.
func TestASignInEndsOnTheServicesVerdict(t *testing.T) {
	loginID := strings.Repeat("c2", 16)
	signInStandIn(t, loginID, "pending", "expired")
	manager, _, _ := sessionFileAuthFixture(t)
	srv := New(manager, nil, nil, nil, nil, nil, nil)
	srv.signInStart(httptest.NewRecorder(), context.Background(), manager.StorageDir(), false, false)
	if got := askSignIn(t, srv, manager.StorageDir(), loginID); got.status != "pending" {
		t.Fatalf("first ask = %+v", got)
	}
	if got := askSignIn(t, srv, manager.StorageDir(), loginID); got.code != http.StatusGone || got.error != "signin_expired" {
		t.Fatalf("expired ask = %+v", got)
	}
}

// A daemon that restarted while the person was approving still finishes the
// sign-in it no longer remembers: the service answers the computer that started it.
func TestASignInSurvivesADaemonRestart(t *testing.T) {
	loginID := strings.Repeat("c3", 16)
	signInStandIn(t, loginID, "complete")
	manager, _, _ := sessionFileAuthFixture(t)
	restarted := New(manager, nil, nil, nil, nil, nil, nil)
	if got := askSignIn(t, restarted, manager.StorageDir(), loginID); got.status != "done" {
		t.Fatalf("after restart = %+v", got)
	}
}

func TestASignInStartWithNoAnswerSaysSo(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	service.Close()
	t.Setenv("MEWLA_REMOTE_SERVICE_URL", service.URL)
	manager, _, _ := sessionFileAuthFixture(t)
	srv := New(manager, nil, nil, nil, nil, nil, nil)
	recorder := httptest.NewRecorder()
	srv.signInStart(recorder, context.Background(), manager.StorageDir(), false, false)
	if recorder.Code != http.StatusBadGateway || !strings.Contains(recorder.Body.String(), `"signin_unreachable"`) {
		t.Fatalf("start with the service gone = %d %s", recorder.Code, recorder.Body)
	}
}

// A start the service answered with a failure (its sign-in provider down) is
// not a lost answer: the app does not start again and again by itself, which
// would spend the service's sign-ins per hour.
func TestASignInStartTheServiceRefusedIsNotRetried(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "identity provider unavailable"})
	}))
	defer service.Close()
	t.Setenv("MEWLA_REMOTE_SERVICE_URL", service.URL)
	manager, _, _ := sessionFileAuthFixture(t)
	srv := New(manager, nil, nil, nil, nil, nil, nil)
	recorder := httptest.NewRecorder()
	srv.signInStart(recorder, context.Background(), manager.StorageDir(), false, false)
	if recorder.Code != http.StatusBadGateway || !strings.Contains(recorder.Body.String(), `"signin_unavailable"`) {
		t.Fatalf("start the service refused = %d %s", recorder.Code, recorder.Body)
	}
}

// remoteAccessOn reads whether the computer is reachable through the relay.
func remoteAccessOn(t *testing.T, stateDir string) bool {
	t.Helper()
	_, on, err := remote.LoadRemote(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	return on
}

// The Mac app's Pair a phone signs the Mac in to be reached from anywhere: the
// approval turns remote access on with the account. Friends' sign-in (no
// remote asked) stays the account alone.
func TestASignInForAnywhereTurnsRemoteAccessOn(t *testing.T) {
	for _, reach := range []bool{true, false} {
		loginID := strings.Repeat("c5", 16)
		signInStandIn(t, loginID, "pending", "complete")
		manager, _, _ := sessionFileAuthFixture(t)
		srv := New(manager, nil, nil, nil, nil, nil, nil)
		start := httptest.NewRecorder()
		srv.signInStart(start, context.Background(), manager.StorageDir(), reach, false)
		if start.Code != http.StatusOK {
			t.Fatalf("start = %d %s", start.Code, start.Body)
		}
		for range 2 {
			askSignInFor(t, srv, manager.StorageDir(), loginID, reach)
		}
		if _, signedIn, _ := remote.LoadAccount(manager.StorageDir()); !signedIn {
			t.Fatalf("remote %v: not signed in", reach)
		}
		if got := remoteAccessOn(t, manager.StorageDir()); got != reach {
			t.Fatalf("remote asked %v: remote access on = %v", reach, got)
		}
	}
}

// A daemon that restarted while the person approved still turns remote access
// on: the Mac asks for it on every poll, not only at the start.
func TestAnAnywhereSignInSurvivesADaemonRestart(t *testing.T) {
	loginID := strings.Repeat("c6", 16)
	signInStandIn(t, loginID, "complete")
	manager, _, _ := sessionFileAuthFixture(t)
	restarted := New(manager, nil, nil, nil, nil, nil, nil)
	if got := askSignInFor(t, restarted, manager.StorageDir(), loginID, true); got.status != "done" {
		t.Fatalf("after restart = %+v", got)
	}
	if !remoteAccessOn(t, manager.StorageDir()) {
		t.Fatal("remote access stayed off")
	}
}

// A computer signed in for Friends alone is one ask from being reached
// anywhere, with no new sign-in; one that is not signed in is told to sign in.
func TestRemoteOnNeedsOnlyTheSignInThatStands(t *testing.T) {
	signInStandIn(t, strings.Repeat("c7", 16), "complete")
	manager, _, _ := sessionFileAuthFixture(t)
	srv := New(manager, nil, nil, nil, nil, nil, nil)
	if status, code, err := srv.remoteOn(context.Background(), manager.StorageDir()); err == nil || status != http.StatusConflict || code != "signed_out" {
		t.Fatalf("signed out: %d %q %v", status, code, err)
	}
	if err := remote.SaveConfig(manager.StorageDir(), remote.Config{ServiceURL: remote.ServiceURL(), Machine: standInMachine}); err != nil {
		t.Fatal(err)
	}
	if remoteAccessOn(t, manager.StorageDir()) {
		t.Fatal("an account-only sign-in reads remote on")
	}
	if status, code, err := srv.remoteOn(context.Background(), manager.StorageDir()); err != nil || status != http.StatusOK {
		t.Fatalf("signed in: %d %q %v", status, code, err)
	}
	if !remoteAccessOn(t, manager.StorageDir()) {
		t.Fatal("remote access stayed off")
	}
}
