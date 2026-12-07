package agentuse

import (
	"encoding/json"
	"sync"
	"testing"
	"time"
)

// rejoinExtension joins as the host at version and answers like the extension: connect with connected, rejoin with
// rejoined (refused with why, when set). It records what it was asked.
func rejoinExtension(t *testing.T, dir, version string, why func() string) (<-chan hostMessage, *json.Encoder) {
	t.Helper()
	conn, err := DialBridgeHost(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	got := make(chan hostMessage, 16)
	enc := json.NewEncoder(conn)
	var mu sync.Mutex
	send := func(m hostMessage) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(m)
	}
	send(hostMessage{Type: "hello", Version: version})
	go func() {
		dec := json.NewDecoder(conn)
		for {
			var m hostMessage
			if dec.Decode(&m) != nil {
				return
			}
			switch m.Type {
			case "connect":
				got <- m
				send(hostMessage{Type: "connected", ID: m.ID})
			case "rejoin":
				got <- m
				send(hostMessage{Type: "rejoined", ID: m.ID, Message: why()})
			}
		}
	}()
	return got, enc
}

func waitHostVersion(t *testing.T, b *Bridge, version string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if b.HostVersion() == version {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the host never joined at %s", version)
}

// 12-07: a Worker's tools restarted (Claude reconnected its MCP servers) and its next tools opened a new, empty
// window while the old one, with the Worker's Apple account page, closed. The same Worker's next tools ask the
// extension to take back the window it kept, where it is: no new window, no new place on the agent display.
func TestAWorkersNextToolsTakeBackItsWindow(t *testing.T) {
	b, dir := startBridge(t)
	var mu sync.Mutex
	displays := 0
	b.Display = func(key, worker string) (WindowBounds, func(), error) {
		mu.Lock()
		displays++
		mu.Unlock()
		return WindowBounds{1512, 0, 1600, 1000}, func() {}, nil
	}
	refuse := ""
	got, enc := rejoinExtension(t, dir, rejoinVersion, func() string {
		mu.Lock()
		defer mu.Unlock()
		return refuse
	})
	waitHostVersion(t, b, rejoinVersion)

	if err := ConnectViaBridgeFor(dir, goodRelay, "claude", "mh-apple"); err != nil {
		t.Fatal(err)
	}
	first := <-got
	if first.Type != "connect" {
		t.Fatalf("the first tools asked %s", first.Type)
	}
	// The agent restarts its tools: the new ones take the window back.
	if err := ConnectViaBridgeFor(dir, goodRelay, "claude", "mh-apple"); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m.Type != "rejoin" || m.ID != first.ID || m.Worker != "mh-apple" || m.RelayURL != goodRelay {
		t.Fatalf("the next tools asked %+v, want a rejoin of %s", m, first.ID)
	}
	mu.Lock()
	if displays != 1 {
		t.Fatalf("the window was placed %d times; a rejoin keeps its place", displays)
	}
	mu.Unlock()
	if ids := b.WindowsOf("mh-apple"); len(ids) != 1 || ids[0] != first.ID {
		t.Fatalf("the Worker's window is %v, want %s", ids, first.ID)
	}

	// The extension can't (the window went meanwhile, or tools at work hold it): a new window, as for any tools.
	mu.Lock()
	refuse = "no such window"
	mu.Unlock()
	if err := ConnectViaBridgeFor(dir, goodRelay, "claude", "mh-apple"); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m.Type != "rejoin" {
		t.Fatalf("asked %s first, want a rejoin", m.Type)
	}
	second := <-got
	if second.Type != "connect" || second.ID == first.ID {
		t.Fatalf("after a refused rejoin: %+v, want a new window", second)
	}
	if ids := b.WindowsOf("mh-apple"); len(ids) != 1 || ids[0] != second.ID {
		t.Fatalf("the Worker's window is %v, want the new %s", ids, second.ID)
	}
	// Its window closes: nothing is left to take back.
	_ = enc.Encode(hostMessage{Type: "closed", ID: second.ID})
	for i := 0; i < 100 && len(b.WindowsOf("mh-apple")) > 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if ids := b.WindowsOf("mh-apple"); len(ids) != 0 {
		t.Fatalf("a closed window is still the Worker's: %v", ids)
	}
	// Tools that are no Worker's never take back a window.
	if err := ConnectViaBridge(dir, goodRelay, "claude"); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m.Type != "connect" {
		t.Fatalf("tools that are no Worker's asked %s", m.Type)
	}
}

// An extension older than rejoinVersion has no rejoin: it would never answer one, and the tools would wait out the
// connect timeout. Its Workers' next tools open a new window at once, as before.
func TestAnOlderExtensionIsNeverAskedToRejoin(t *testing.T) {
	b, dir := startBridge(t)
	got, _ := rejoinExtension(t, dir, "0.4.6", func() string { return "" })
	waitHostVersion(t, b, "0.4.6")
	for i := 0; i < 2; i++ {
		if err := ConnectViaBridgeFor(dir, goodRelay, "claude", "mh-old"); err != nil {
			t.Fatal(err)
		}
		if m := <-got; m.Type != "connect" {
			t.Fatalf("tools %d asked an older extension %s", i, m.Type)
		}
	}
}
