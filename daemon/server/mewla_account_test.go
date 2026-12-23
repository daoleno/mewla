package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/daoleno/mewla/daemon/remote"
)

// Deleting the Mewla account from the app takes what only this computer's
// sign-in can reach first (Friends, the agents' mail addresses), then the
// account, then the sign-in here. A step that fails leaves it signed in.
func TestDeletingTheMewlaAccountFromTheApp(t *testing.T) {
	for _, test := range []struct {
		name               string
		mailFails, refused bool
		code               int
		steps              []string
	}{
		{name: "deleted", code: http.StatusOK, steps: []string{"friends", "mail", "account"}},
		{name: "mail addresses not released", mailFails: true, code: http.StatusBadGateway, steps: []string{"friends", "mail"}},
		{name: "the service fails", refused: true, code: http.StatusBadGateway, steps: []string{"friends", "mail", "account"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var mu sync.Mutex
			var steps []string
			step := func(name string) {
				mu.Lock()
				defer mu.Unlock()
				steps = append(steps, name)
			}
			service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodDelete && r.URL.Path == "/v1/account":
					step("account")
					if test.refused {
						http.Error(w, "down", http.StatusBadGateway)
						return
					}
					w.WriteHeader(http.StatusNoContent)
				case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/me"):
					step("friends")
					w.WriteHeader(http.StatusNoContent)
				default:
					http.NotFound(w, r)
				}
			}))
			defer service.Close()
			manager, _, _ := sessionFileAuthFixture(t)
			if err := remote.SaveConfig(manager.StorageDir(), remote.Config{ServiceURL: service.URL, RemoteAccess: true, Machine: standInMachine}); err != nil {
				t.Fatal(err)
			}
			srv := New(manager, nil, nil, nil, nil, nil, nil)
			srv.SetReleaseMail(func(context.Context) error {
				step("mail")
				if test.mailFails {
					return errors.New("mail service unreachable")
				}
				return nil
			})

			response := httptest.NewRecorder()
			srv.friendsAction(response, httptest.NewRequest(http.MethodPost, "/friends", nil), friendsAction{Op: "mewla_account_delete"})
			if response.Code != test.code || !slices.Equal(steps, test.steps) {
				t.Fatalf("= %d %s, steps %v; want %d %v", response.Code, response.Body, steps, test.code, test.steps)
			}
			_, signedIn, err := remote.LoadAccount(manager.StorageDir())
			if err != nil || signedIn == (test.code == http.StatusOK) {
				t.Fatalf("signed in = %v (%v)", signedIn, err)
			}
			if test.code != http.StatusOK {
				return
			}
			var status friendsStatus
			if json.Unmarshal(response.Body.Bytes(), &status) != nil || status.SignedIn || status.Enabled || status.RemoteAccess {
				t.Fatalf("status = %s", response.Body)
			}
			again := httptest.NewRecorder()
			srv.friendsAction(again, httptest.NewRequest(http.MethodPost, "/friends", nil), friendsAction{Op: "mewla_account_delete"})
			if again.Code != http.StatusConflict || !strings.Contains(again.Body.String(), "signed_out") {
				t.Fatalf("again = %d %s", again.Code, again.Body)
			}
		})
	}
}
