package agentuse

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

// restartedAgentBrowser is the agent browser as a new daemon meets it after a restart: its extension joins as the
// agent host and, after helloAfter, says hello listing the windows it kept (an earlier daemon's ids). It answers a
// connect with connected and a rejoin with rejoined, and records what it was asked; monitors counts the places the
// bridge asked of the agent screen.
func restartedAgentBrowser(t *testing.T, b *Bridge, dir string, helloAfter time.Duration, kept []openWindow) (asked <-chan hostMessage, monitors func() int) {
	t.Helper()
	var mu sync.Mutex
	placed := 0
	b.Agent = &AgentBrowser{
		On:     func() bool { return true },
		Ensure: func(context.Context) error { return nil },
		Monitor: func(context.Context, string) (WindowBounds, error) {
			mu.Lock()
			placed++
			mu.Unlock()
			return WindowBounds{Left: 1280, Width: 1280, Height: 800}, nil
		},
		Opened: func(worker, key string) error { return nil },
		Closed: func(key string) {},
	}
	conn, err := DialBridgeHost(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	var sendMu sync.Mutex
	enc := json.NewEncoder(conn)
	send := func(m hostMessage) {
		sendMu.Lock()
		defer sendMu.Unlock()
		_ = enc.Encode(m)
	}
	got := make(chan hostMessage, 16)
	go func() {
		time.Sleep(helloAfter)
		send(hostMessage{Type: "hello", Version: rejoinVersion, Windows: kept})
	}()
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
				send(hostMessage{Type: "rejoined", ID: m.ID})
			}
		}
	}()
	return got, func() int {
		mu.Lock()
		defer mu.Unlock()
		return placed
	}
}

// 12-13: after every daemon restart, a Worker's next browser tools opened a new, empty window on its monitor
// (c8658e6b7-10 → cd10185ee-1 → …), and its evaluate and Screen showed that one, while its page stayed open behind
// it. The agent browser's hello listed the window under its Worker, but the new daemon only put it back on Screen's
// list: which window was the Worker's was lost. The Worker's next tools take its own window back, under the id the
// earlier daemon gave it, in its place; a Worker with no window gets a new one.
func TestAWorkersToolsTakeBackItsWindowAfterTheDaemonRestarts(t *testing.T) {
	b, dir := startBridge(t)
	asked, monitors := restartedAgentBrowser(t, b, dir, 0, []openWindow{
		{ID: "c8658e6b7-9", Worker: "mh-old", WindowID: 3},
		{ID: "c8658e6b7-10", Worker: "mh-screen", WindowID: 5},
	})
	for i := 0; i < 200 && len(b.WindowsOf("mh-screen")) == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if ids := b.WindowsOf("mh-screen"); len(ids) != 1 || ids[0] != "c8658e6b7-10" {
		t.Fatalf("after the restart the Worker's window is %v, want the one the agent browser kept", ids)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.connect(ctx, goodRelay, "claude", "mh-screen", nil); err != nil {
		t.Fatal(err)
	}
	if m := <-asked; m.Type != "rejoin" || m.ID != "c8658e6b7-10" || m.Worker != "mh-screen" || m.RelayURL != goodRelay {
		t.Fatalf("the Worker's tools asked %+v, want a rejoin of c8658e6b7-10", m)
	}
	if n := monitors(); n != 0 {
		t.Fatalf("the agent screen was asked for %d places: the window keeps its own", n)
	}
	if ids := b.WindowsOf("mh-screen"); len(ids) != 1 || ids[0] != "c8658e6b7-10" {
		t.Fatalf("after the rejoin the Worker's window is %v", ids)
	}

	// A Worker the agent browser kept no window for gets a new one.
	if err := b.connect(ctx, goodRelay, "claude", "mh-new", nil); err != nil {
		t.Fatal(err)
	}
	if m := <-asked; m.Type != "connect" {
		t.Fatalf("a Worker with no window asked %s, want a connect", m.Type)
	}
}

// The agent browser's extension joins the new daemon before its hello is in: a Worker's tools asking right then
// wait for it and take back the window it lists, rather than open another (its version unknown, no rejoin).
func TestAWorkersToolsWaitForTheHelloThatGivesItsWindowBack(t *testing.T) {
	b, dir := startBridge(t)
	asked, monitors := restartedAgentBrowser(t, b, dir, 300*time.Millisecond, []openWindow{
		{ID: "cd10185ee-1", Worker: "mh-screen", WindowID: 5},
	})
	for i := 0; i < 200 && !b.HasAgentHost(); i++ {
		time.Sleep(5 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.connect(ctx, goodRelay, "claude", "mh-screen", nil); err != nil {
		t.Fatal(err)
	}
	if m := <-asked; m.Type != "rejoin" || m.ID != "cd10185ee-1" {
		t.Fatalf("tools that asked before the hello asked %+v, want a rejoin of cd10185ee-1", m)
	}
	if n := monitors(); n != 0 {
		t.Fatalf("the agent screen was asked for %d places", n)
	}
}
