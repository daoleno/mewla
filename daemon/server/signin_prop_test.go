package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/remote"
	"pgregory.net/rapid"
)

// Bug 38f2f1ebe: one ask of the account service that got no answer (a
// dropped connection, a 502 while it restarted) ended the phone's sign-in and
// forgot it, so the person's approval after it was lost. Property: for any
// run of answers without a verdict (pending, 5xx, a dropped connection)
// before the approval, the phone polling on gets the sign-in done.
func TestPropSignInSurvivesAnswersWithoutAVerdict(t *testing.T) {
	var mu sync.Mutex
	var loginID string
	var script []string
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/v1/login/start":
			_ = json.NewEncoder(w).Encode(map[string]any{"login_id": loginID, "user_code": "ABCD-EFGH", "verification_uri": "https://example.test/device", "interval_seconds": 1})
		case "/v1/login/poll":
			answer := "complete"
			if len(script) > 0 {
				answer, script = script[0], script[1:]
			}
			switch answer {
			case "pending":
				w.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "pending"})
			case "502", "503", "504":
				code := map[string]int{"502": 502, "503": 503, "504": 504}[answer]
				http.Error(w, "unavailable", code)
			case "drop":
				conn, _, _ := w.(http.Hijacker).Hijack()
				_ = conn.Close()
			case "complete":
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "complete", "machine": remote.Machine{
					MachineID: "m1", AccountLogin: "owner", Hostname: "quiet-otter-1a2b.mewla.test", Label: "quiet-otter-1a2b", RouteID: strings.Repeat("ab", 16),
					Relays: []remote.Relay{{Name: "r1", ControlAddress: "127.0.0.1:1", ControlServerName: "relay.test", ClientDomain: "mewla.test", ClientPort: 443}}}})
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer service.Close()
	t.Setenv("MEWLA_REMOTE_SERVICE_URL", service.URL)
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := New(manager, nil, nil, nil, nil, nil, nil)
	ask := func(action friendsAction) (int, map[string]any) {
		recorder := httptest.NewRecorder()
		srv.friendsAction(recorder, httptest.NewRequest(http.MethodPost, "/friends", nil), action)
		body := map[string]any{}
		_ = json.Unmarshal(recorder.Body.Bytes(), &body)
		return recorder.Code, body
	}
	run := 0
	rapid.Check(t, func(t *rapid.T) {
		run++
		answers := rapid.SliceOfN(rapid.SampledFrom([]string{"pending", "502", "503", "504", "drop"}), 0, 5).Draw(t, "answers")
		mu.Lock()
		loginID, script = fmt.Sprintf("%032x", run), append([]string{}, answers...)
		mu.Unlock()
		if code, body := ask(friendsAction{Op: "login_start"}); code != http.StatusOK {
			t.Fatalf("start = %d %v", code, body)
		}
		var last string
		for range len(answers) + 1 {
			code, body := ask(friendsAction{Op: "login_poll", LoginID: fmt.Sprintf("%032x", run)})
			if body["status"] == "done" {
				return
			}
			last = fmt.Sprint(code, " ", body)
		}
		t.Fatalf("after answers %v the approval never signed in; last poll %s", answers, last)
	})
}
