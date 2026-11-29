package server

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/screencast"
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
	v.sendJSON(map[string]any{"type": "hold", "on": true})
	waitControl("person")

	// The phone back on a new view before this computer noticed its last socket was gone: the new view takes the
	// hold over, and the old one ends.
	old := v
	v = dialVideoViewer(t, url, viewerIdentity(priv, a, device))
	v.next("held")
	v.next("ready")
	_ = old.closedWith()
	if got := control(); got != "person" {
		t.Fatalf("the hold was lost in the handover: control = %q", got)
	}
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

// Which ends leave a held view to its phone: a lost or silent socket, a failed video link (the network went away
// under it) or a newer view of the same phone; not the app closing it, a revoke or the encoder.
func TestViewLost(t *testing.T) {
	for name, c := range map[string]struct {
		cause, cast error
		want        bool
	}{
		"socket reset":    {&websocket.CloseError{Code: websocket.CloseAbnormalClosure}, nil, true},
		"ice failed":      {nil, screencast.ErrViewerLost, true},
		"superseded":      {errViewSuperseded, nil, true},
		"app closed it":   {&websocket.CloseError{Code: websocket.CloseNormalClosure}, nil, false},
		"encoder":         {nil, screencast.ErrEncoder, false},
		"device revoked":  {errors.New("device revoked"), nil, false},
		"handler returns": {nil, nil, false},
	} {
		if got := viewLost(c.cause, c.cast); got != c.want {
			t.Errorf("%s: viewLost = %v, want %v", name, got, c.want)
		}
	}
}
