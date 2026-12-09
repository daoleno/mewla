package agentuse

import (
	"context"
	"encoding/json"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// agentExtension joins as the agent browser's extension and hands every connect it is asked to answer, which
// says whether to reply connected (false: say nothing). It records the connects.
func agentExtension(t *testing.T, dir string, answer func(m hostMessage) bool) (net.Conn, <-chan hostMessage) {
	t.Helper()
	conn, err := DialBridgeHost(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	enc := json.NewEncoder(conn)
	var mu sync.Mutex
	send := func(m hostMessage) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(m)
	}
	send(hostMessage{Type: "hello", Version: "9.9"})
	got := make(chan hostMessage, 8)
	go func() {
		dec := json.NewDecoder(conn)
		for {
			var m hostMessage
			if dec.Decode(&m) != nil {
				return
			}
			if m.Type != "connect" {
				continue
			}
			got <- m
			if answer(m) {
				send(hostMessage{Type: "connected", ID: m.ID, WindowID: 7})
			}
		}
	}()
	return conn, got
}

func agentBrowserOn(b *Bridge, monitor func()) {
	b.Agent = &AgentBrowser{
		On:     func() bool { return true },
		Ensure: func(context.Context) error { return nil },
		Monitor: func(context.Context, string) (WindowBounds, error) {
			if monitor != nil {
				monitor()
			}
			return WindowBounds{Left: 1280, Width: 1280, Height: 800}, nil
		},
	}
}

func waitAgentHost(t *testing.T, b *Bridge, not *bridgeHost) *bridgeHost {
	t.Helper()
	for i := 0; i < 300; i++ {
		b.mu.Lock()
		h := b.agentHost
		b.mu.Unlock()
		if h != nil && h != not {
			return h
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no agent host joined")
	return nil
}

func count(ch <-chan hostMessage) int {
	n := 0
	for {
		select {
		case <-ch:
			n++
		default:
			return n
		}
	}
}

// 12-09: the agent browser started with its extension already in the profile, Chrome ran it, it said hello, and the
// daemon's own load of the extension then reloaded it with the first connect on its way: "Chrome closed the Mewla
// extension", every first browser call after the agent browser had stopped. The reloaded extension is asked instead.
func TestAConnectIsAskedOfTheExtensionThatTookThePlaceOfOneReloadedUnderIt(t *testing.T) {
	b, dir := startBridge(t)
	agentBrowserOn(b, nil)
	var firstConn net.Conn
	gone := make(chan struct{})
	var reloaded sync.Once
	firstConn, first := agentExtension(t, dir, func(hostMessage) bool {
		// Chrome reloads the extension: this one goes without a word, and the new one says hello.
		reloaded.Do(func() {
			firstConn.Close()
			close(gone)
		})
		return false
	})
	old := waitAgentHost(t, b, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- b.connect(ctx, goodRelay, "claude", "mh-w1", nil) }()
	<-gone
	_, second := agentExtension(t, dir, func(hostMessage) bool { return true })
	waitAgentHost(t, b, old)
	if err := <-done; err != nil {
		t.Fatalf("connect: %v", err)
	}
	if n := count(first); n != 1 {
		t.Fatalf("the reloaded extension was asked %d times", n)
	}
	if n := count(second); n != 1 {
		t.Fatalf("the extension that took its place was asked %d times", n)
	}
	if got := b.WindowsOf("mh-w1"); len(got) != 1 {
		t.Fatalf("the Worker's window is %v", got)
	}
}

// The new extension can take the place of the old one before the connect is sent: the old one's connection is
// already closed ("couldn't reach the extension: … use of closed network connection") and the new one is asked.
func TestAConnectIsAskedOfTheExtensionThatTookThePlaceBeforeItWasSent(t *testing.T) {
	b, dir := startBridge(t)
	_, first := agentExtension(t, dir, func(hostMessage) bool { return true })
	old := waitAgentHost(t, b, nil)
	var second <-chan hostMessage
	var took sync.Once
	agentBrowserOn(b, func() {
		took.Do(func() {
			_, second = agentExtension(t, dir, func(hostMessage) bool { return true })
			waitAgentHost(t, b, old)
		})
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := b.connect(ctx, goodRelay, "claude", "mh-w1", nil); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if n := count(first); n != 0 {
		t.Fatalf("the replaced extension was asked %d times", n)
	}
	if n := count(second); n != 1 {
		t.Fatalf("the extension that took its place was asked %d times", n)
	}
}

// The person's Chrome going away (its extension reconnects on every daemon reload) is not the agent browser's: an
// agent window opening meanwhile is neither failed nor asked for twice.
func TestThePersonsChromeGoingAwayLeavesAnAgentsConnectAlone(t *testing.T) {
	b, dir := startBridge(t)
	personConn, err := DialBridgeHost(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewEncoder(personConn).Encode(hostMessage{Type: "hello", Version: "9.9"})
	waitHost(t, b)
	agentBrowserOn(b, nil)
	var asked atomic.Int32
	_, got := agentExtension(t, dir, func(hostMessage) bool {
		asked.Add(1)
		personConn.Close()
		for b.HasHost() {
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(200 * time.Millisecond) // the person's host is gone, and done with
		return true
	})
	waitAgentHost(t, b, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := b.connect(ctx, goodRelay, "claude", "mh-w1", nil); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if n := count(got); n != 1 || asked.Load() != 1 {
		t.Fatalf("the agent browser was asked %d times", n)
	}
}
