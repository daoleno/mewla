package agentuse

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// Reflow asks the extension to lay one window out and waits for its answer;
// an older extension is said to be too old, and the extension's page-host
// news reaches PageHost.
func TestReflowAsksTheExtensionAndWaits(t *testing.T) {
	b, dir := startBridge(t)
	if _, err := b.Reflow("c1-1", WindowBounds{0, 0, 1082, 1995}, 2.625); !errors.Is(err, ErrNoExtensionHost) {
		t.Fatalf("with no extension: %v", err)
	}
	hosts := make(chan [2]string, 1)
	b.PageHost = func(id, host string) { hosts <- [2]string{id, host} }
	for _, version := range []string{"0.3.2", reflowVersion, zoomVersion} {
		conn, err := DialBridgeHost(dir, false)
		if err != nil {
			t.Fatal(err)
		}
		enc := json.NewEncoder(conn)
		_ = enc.Encode(hostMessage{Type: "hello", Version: version})
		go func() {
			dec := json.NewDecoder(conn)
			for {
				var m hostMessage
				if dec.Decode(&m) != nil {
					return
				}
				if m.Type != "reflow" {
					continue
				}
				switch {
				case m.ID == "gone":
					_ = enc.Encode(hostMessage{Type: "reflowed", ID: m.ID, Req: m.Req, Message: "the agent window is gone"})
				case m.Zoom == 0 && m.Bounds == nil:
					_ = enc.Encode(hostMessage{Type: "reflowed", ID: m.ID, Req: m.Req})
				case m.Bounds != nil && m.Zoom == 2.625:
					c := *m.Bounds
					c.Top += 80
					_ = enc.Encode(hostMessage{Type: "page", ID: m.ID, Host: "github.com"})
					_ = enc.Encode(hostMessage{Type: "reflowed", ID: m.ID, Req: m.Req, Bounds: &c, Host: "example.com"})
				}
			}
		}()
		for i := 0; i < 200 && b.HostVersion() != version; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		got, err := b.Reflow("c1-1", WindowBounds{0, 0, 1082, 1995}, 2.625)
		if version != zoomVersion {
			// One that lays pages out but would cut a zoomed page's screenshots is not asked to zoom.
			want := ErrNoReflow
			if version == reflowVersion {
				want = ErrNoZoom
			}
			if !errors.Is(err, want) {
				t.Fatalf("extension %s: %v", version, err)
			}
			conn.Close()
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if got.Host != "example.com" || got.Content != (WindowBounds{0, 80, 1082, 1995}) {
			t.Fatalf("reflowed %+v", got)
		}
		select {
		case h := <-hosts:
			if h != [2]string{"c1-1", "github.com"} {
				t.Fatalf("page host %v", h)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no page host")
		}
		if _, err := b.Reflow("c1-1", WindowBounds{}, 0); err != nil {
			t.Fatalf("restore: %v", err)
		}
		if _, err := b.Reflow("gone", WindowBounds{0, 0, 1082, 1995}, 2.625); err == nil || err.Error() != "the agent window is gone" {
			t.Fatalf("a window that is gone: %v", err)
		}
		conn.Close()
	}
}

// Front (12-07) asks the extension to bring the window onto the person's own
// screen: a reflow at the page's own zoom that says front, refused by an
// extension too old to keep the focus there.
func TestFrontAsksTheExtensionToBringTheWindowUp(t *testing.T) {
	b, dir := startBridge(t)
	for _, version := range []string{reflowVersion, frontVersion} {
		conn, err := DialBridgeHost(dir, false)
		if err != nil {
			t.Fatal(err)
		}
		enc := json.NewEncoder(conn)
		_ = enc.Encode(hostMessage{Type: "hello", Version: version})
		asked := make(chan hostMessage, 1)
		go func() {
			dec := json.NewDecoder(conn)
			for {
				var m hostMessage
				if dec.Decode(&m) != nil {
					return
				}
				if m.Type == "reflow" {
					asked <- m
					_ = enc.Encode(hostMessage{Type: "reflowed", ID: m.ID, Req: m.Req, Bounds: m.Bounds, Host: "groups.google.com"})
				}
			}
		}()
		for i := 0; i < 200 && b.HostVersion() != version; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		got, err := b.Front("c1-1", WindowBounds{116, 190, 1280, 752})
		if version != frontVersion {
			if !errors.Is(err, ErrNoFront) {
				t.Fatalf("extension %s: %v", version, err)
			}
			_ = conn.Close()
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		m := <-asked
		if !m.Front || m.Zoom != 1 || m.Bounds == nil || *m.Bounds != (WindowBounds{116, 190, 1280, 752}) {
			t.Fatalf("asked %+v", m)
		}
		if got.Host != "groups.google.com" || got.Content != (WindowBounds{116, 190, 1280, 752}) {
			t.Fatalf("got %+v", got)
		}
	}
}

// The agent's mouse on a page laid out for the person reaches Pointed with the window it is in.
func TestTheAgentsPointerReachesPointed(t *testing.T) {
	b, dir := startBridge(t)
	type point struct {
		id, act string
		x, y    float64
	}
	got := make(chan point, 1)
	b.Pointed = func(id, act string, x, y float64) { got <- point{id, act, x, y} }
	conn, err := DialBridgeHost(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte(`{"type":"hello","version":"9.0.0"}` + "\n" + `{"type":"pointer","id":"c1-1","act":"press","x":0.5,"y":0.25}` + "\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-got:
		if p != (point{"c1-1", "press", 0.5, 0.25}) {
			t.Fatalf("pointed = %+v", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the pointer was never told")
	}
}
