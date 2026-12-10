package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/daoleno/mewla/daemon/watcher"
)

type restartCause struct{}

func (restartCause) Error() string   { return "restarting" }
func (restartCause) ServiceRestart() {}

// A restarting daemon tells each phone so (close 1012, Service Restart) before it
// drops it, so the app dials again at once instead of on its backoff; a plain stop
// drops it as before.
func TestARestartClosesPhonesWithServiceRestart(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		want  int
	}{
		{"restart", restartCause{}, websocket.CloseServiceRestart},
		{"wrapped restart", errors.Join(errors.New("stop"), restartCause{}), websocket.CloseServiceRestart},
		{"plain stop", errors.New("stopping"), websocket.CloseAbnormalClosure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, privateKey := enrolledTestDevice(t)
			srv := New(manager, watcher.New(time.Second), nil, nil, nil, nil, nil)
			host := httptest.NewServer(http.HandlerFunc(srv.handleWS))
			t.Cleanup(host.Close)
			header, _ := boundConnectHeader(privateKey, manager.DaemonID(), "device-direct", "host:127.0.0.1")
			conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(host.URL, "http"), http.Header{"Authorization": {header}})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			for deadline := time.Now().Add(2 * time.Second); srv.clientCount() == 0 && time.Now().Before(deadline); {
				time.Sleep(5 * time.Millisecond)
			}
			srv.shutdownAuthenticatedClientsFor(tc.cause)
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			for {
				_, _, err = conn.ReadMessage()
				if err != nil {
					break
				}
			}
			var closed *websocket.CloseError
			if !errors.As(err, &closed) || closed.Code != tc.want {
				t.Fatalf("socket ended with %v, want close %d", err, tc.want)
			}
		})
	}
}
