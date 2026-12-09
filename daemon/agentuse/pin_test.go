package agentuse

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

// An agent pins its page's size: the extension asks first, and the bridge
// answers once Pin laid the window out, or with why it cannot be. The agent
// browser's windows keep their pinned pages over a restart: the new daemon
// lays them out again from the extension's hello.
func TestAPinIsLaidOutBeforeThePageTakesIt(t *testing.T) {
	b, dir := startBridge(t)
	var mu sync.Mutex
	var pins []string
	b.Agent = &AgentBrowser{On: func() bool { return true }, Opened: func(string, string) error { return nil }}
	b.Pin = func(id string, width, height int) error {
		mu.Lock()
		defer mu.Unlock()
		pins = append(pins, sprint("%s %dx%d", id, width, height))
		if width > 1280 {
			return errors.New("too wide for the window")
		}
		return nil
	}
	conn, err := DialBridgeHost(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	enc := json.NewEncoder(conn)
	got := make(chan hostMessage, 8)
	go func() {
		dec := json.NewDecoder(conn)
		for {
			var m hostMessage
			if dec.Decode(&m) != nil {
				return
			}
			if m.Type == "pinned" {
				got <- m
			}
		}
	}()
	// The daemon restarted: the window's page is pinned again from the hello.
	_ = enc.Encode(hostMessage{Type: "hello", Version: "9.9", Windows: []openWindow{
		{ID: "kept-1", Worker: "mh-a", Pin: &WindowBounds{Width: 390, Height: 844}},
		{ID: "kept-2", Worker: "mh-b"},
	}})
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := len(pins)
		mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	ask := func(req string, w, h int) hostMessage {
		t.Helper()
		_ = enc.Encode(hostMessage{Type: "pin", ID: "kept-1", Req: req, Bounds: &WindowBounds{Width: w, Height: h}})
		select {
		case m := <-got:
			if m.Req != req || m.ID != "kept-1" {
				t.Fatalf("answered %+v for %s", m, req)
			}
			return m
		case <-time.After(3 * time.Second):
			t.Fatalf("no answer to pin %s", req)
		}
		return hostMessage{}
	}
	if m := ask("a1", 1280, 720); m.Message != "" {
		t.Fatalf("a pin that fits was refused: %q", m.Message)
	}
	if m := ask("a2", 1440, 900); m.Message != "too wide for the window" {
		t.Fatalf("a pin too wide: %+v", m)
	}
	ask("a3", 0, 0)
	mu.Lock()
	defer mu.Unlock()
	want := []string{"kept-1 390x844", "kept-1 1280x720", "kept-1 1440x900", "kept-1 0x0"}
	if sprint("%q", pins) != sprint("%q", want) {
		t.Fatalf("pins %q, want %q", pins, want)
	}
}
