package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/vdisplay"
	"github.com/gorilla/websocket"
)

// A person holding an agent's display who leaves the app (to read a sign-in code elsewhere) keeps the hold: the
// agent stays held, and their next view from the same device takes it back as it was. A view closed while holding
// for any other reason (leaving Screen) lets the agent go on at once.
func TestAHeldDisplayOutlivesTheAppGoingAway(t *testing.T) {
	requireVideo(t)
	if err := vdisplay.Capability(); err != nil {
		t.Skip(err)
	}
	a, priv, device := sessionFileAuthFixture(t)
	service := vdisplay.NewService("")
	defer service.Close()
	s := New(a, nil, nil, nil, nil, nil, nil)
	s.SetDisplays(service)
	s.SetScreenLoopbackOnly(true)
	h := serveViewers(t, s.Handler())
	defer s.shutdownAuthenticatedClients()
	if _, err := service.Act(context.Background(), "w1", vdisplay.Action{Action: "open", Command: []string{"xmessage", "-center", "hello"}}); err != nil {
		t.Fatal(err)
	}
	control := func() string {
		for _, info := range service.List() {
			if info.ID == "w1" {
				return info.Control
			}
		}
		return ""
	}
	waitControl := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for control() != want {
			if time.Now().After(deadline) {
				t.Fatalf("control = %q, want %q", control(), want)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	url := "ws" + strings.TrimPrefix(h.URL, "http") + "/display/viewer?worker=w1"
	open := func() *videoViewer {
		v := dialVideoViewer(t, url, viewerIdentity(priv, a, device))
		v.next("ready")
		return v
	}

	v := open()
	v.sendJSON(map[string]any{"type": "hold", "on": true})
	waitControl("person")
	v.sendJSON(map[string]any{"type": "away"})
	time.Sleep(100 * time.Millisecond)
	v.close()
	time.Sleep(500 * time.Millisecond)
	if got := control(); got != "person" {
		t.Fatalf("the app went away and the agent took the display back: control = %q", got)
	}

	// Back: the next view is told it holds, and letting go lets the agent go on.
	v = dialVideoViewer(t, url, viewerIdentity(priv, a, device))
	v.next("held")
	v.next("ready")
	v.sendJSON(map[string]any{"type": "hold", "on": false})
	waitControl("agent")

	// Held and closed without going away (the person left Screen): no grace.
	v.sendJSON(map[string]any{"type": "hold", "on": true})
	waitControl("person")
	v.writeM.Lock()
	_ = v.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
	v.writeM.Unlock()
	v.close()
	waitControl("agent")
}
