package server

import (
	"context"
	"github.com/daoleno/mewla/daemon/vdisplay"
	"strings"
	"testing"
	"time"
)

func TestStandbyTrustAndStop(t *testing.T) {
	requireVideo(t)
	if err := vdisplay.Capability(); err != nil {
		t.Skip(err)
	}
	for _, exit := range []string{"stopped", "revoked", "active", "missing frames"} {
		t.Run(exit, func(t *testing.T) {
			a, priv, device := sessionFileAuthFixture(t)
			service := vdisplay.NewService("")
			defer service.Close()
			s := New(a, nil, nil, nil, nil, nil, nil)
			s.SetDisplays(service)
			s.SetScreenLoopbackOnly(true)
			h := serveViewers(t, s.Handler())
			defer s.shutdownAuthenticatedClients()
			if _, err := service.Act(context.Background(), "w", vdisplay.Action{Action: "open", Command: []string{"xmessage", "-center", "synthetic"}}); err != nil {
				t.Fatal(err)
			}
			v := dialVideoViewer(t, "ws"+strings.TrimPrefix(h.URL, "http")+"/display/standby?worker=w", viewerIdentity(priv, a, device))
			v.send([]byte{5, 1, 0, 40, 0, 40})
			v.sendJSON(map[string]any{"type": "fit", "width": 480, "height": 816, "dpr": 1})
			v.sendJSON(map[string]any{"type": "ping", "t": 10})
			v.next("pong")
			if s.viewers.Load() != 0 || service.List()[0].Viewers != 0 {
				t.Fatal("idle peer became a viewer")
			}
			select {
			case <-v.frames:
				t.Fatal("video on an idle connection")
			case <-time.After(100 * time.Millisecond):
			}
			if r, err := service.Act(context.Background(), "w", vdisplay.Action{Action: "screenshot"}); err != nil || strings.Contains(r.Text, "1 click") {
				t.Fatal("idle input was not rejected", err)
			}
			if exit == "active" || exit == "missing frames" {
				v.sendJSON(map[string]any{"type": "reveal"})
				v.next("ready")
				v.picture()
				if s.viewers.Load() != 1 || service.List()[0].Viewers != 1 {
					t.Fatal("active viewer missing")
				}
				v.send([]byte{5, 1, 0, 20, 0, 20})
				v.send([]byte{5, 0, 0, 20, 0, 20})
				deadline := time.Now().Add(4 * time.Second)
				for {
					r, err := service.Act(context.Background(), "w", vdisplay.Action{Action: "screenshot"})
					if err == nil && strings.Contains(r.Text, "1 click") {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("no active input")
					}
					time.Sleep(50 * time.Millisecond)
				}
			}
			switch exit {
			case "stopped":
				if err := service.Halt("w"); err != nil {
					t.Fatal(err)
				}
			case "missing frames":
				v.sendJSON(map[string]any{"type": "park", "presented": 0})
			default:
				if _, err := a.RevokeDevice(device); err != nil {
					t.Fatal(err)
				}
			}
			_ = v.closedWith()
			// Socket invalidation races the handler draining its cancelled
			// capture and input goroutines. Wait for the handler to return.
			deadline := time.Now().Add(time.Second)
			for {
				if _, busy := s.standbyDevices.Load(device); !busy {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("active grant failed to drain")
				}
				time.Sleep(time.Millisecond)
			}
			if s.viewers.Load() != 0 || service.List()[0].Viewers != 0 {
				t.Fatal("monitor remained attached")
			}
		})
	}
}
