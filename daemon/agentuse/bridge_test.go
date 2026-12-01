package agentuse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// serveBridge serves b and returns once it listens: its socket file is there
// from bind, before listen, and a client dialling in between is refused (seen
// under a full `go test ./...` on a Mac).
func serveBridge(t *testing.T, ctx context.Context, b *Bridge) <-chan error {
	t.Helper()
	listening := make(chan struct{})
	b.listening = func() { close(listening) }
	served := make(chan error, 1)
	go func() { served <- b.Serve(ctx) }()
	select {
	case <-listening:
	case err := <-served:
		t.Fatalf("Serve ended before it listened: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the bridge to listen")
	}
	return served
}

func startBridge(t *testing.T) (*Bridge, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "bridge")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	b := NewBridge(dir)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	serveBridge(t, ctx, b)
	return b, dir
}

// fakeExtension joins as the host and answers connect messages like the
// extension: it records them and says connected, or an error.
func fakeExtension(t *testing.T, dir string, answer func(m hostMessage) hostMessage) <-chan hostMessage {
	t.Helper()
	conn, err := DialBridgeHost(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	got := make(chan hostMessage, 8)
	enc := json.NewEncoder(conn)
	_ = enc.Encode(hostMessage{Type: "hello", Version: "9.9"})
	go func() {
		dec := json.NewDecoder(conn)
		for {
			var m hostMessage
			if dec.Decode(&m) != nil {
				return
			}
			got <- m
			if m.Type == "connect" {
				reply := answer(m)
				reply.ID = m.ID
				_ = enc.Encode(reply)
			}
		}
	}()
	return got
}

const goodRelay = "ws://127.0.0.1:41234/extension/abc-123"

func waitHost(t *testing.T, b *Bridge) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if b.HasHost() && b.HostVersion() == "9.9" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the host never joined")
}

func TestConnectAsksTheExtensionToOpenAnAgentWindow(t *testing.T) {
	b, dir := startBridge(t)
	var held, released atomic.Int32
	b.Display = func(string, string) (WindowBounds, func(), error) {
		held.Add(1)
		return WindowBounds{1512, 0, 1600, 1000}, func() { released.Add(1) }, nil
	}
	conn, err := DialBridgeHost(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	enc := json.NewEncoder(conn)
	_ = enc.Encode(hostMessage{Type: "hello", Version: "9.9"})
	got := make(chan hostMessage, 4)
	go func() {
		dec := json.NewDecoder(conn)
		for {
			var m hostMessage
			if dec.Decode(&m) != nil {
				return
			}
			got <- m
			if m.Type == "connect" {
				_ = enc.Encode(hostMessage{Type: "connected", ID: m.ID})
			}
		}
	}()
	waitHost(t, b)
	if err := ConnectViaBridge(dir, goodRelay, "claude"); err != nil {
		t.Fatal(err)
	}
	m := <-got
	if m.Type != "connect" || m.RelayURL != goodRelay || m.Client != "claude" {
		t.Fatalf("the extension was asked %+v", m)
	}
	if m.Bounds == nil || *m.Bounds != (WindowBounds{1512, 0, 800, 500}) {
		t.Fatalf("the window goes %+v, want the first quarter of the agent display", m.Bounds)
	}
	// The display is held while the agent's window is open, and let go when
	// the extension says it closed.
	if held.Load() != 1 || released.Load() != 0 {
		t.Fatalf("held %d released %d", held.Load(), released.Load())
	}
	_ = enc.Encode(hostMessage{Type: "closed", ID: m.ID, Reason: "The agent finished"})
	for i := 0; i < 100 && released.Load() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if released.Load() != 1 {
		t.Fatalf("the display wasn't let go: released %d", released.Load())
	}
}

func TestTheDisplayIsLetGoWhenChromeEndsTheHostWithAWindowOpen(t *testing.T) {
	b, dir := startBridge(t)
	var released atomic.Int32
	b.Display = func(string, string) (WindowBounds, func(), error) {
		return WindowBounds{}, func() { released.Add(1) }, nil
	}
	conn, err := DialBridgeHost(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(conn)
	_ = enc.Encode(hostMessage{Type: "hello", Version: "9.9"})
	go func() {
		dec := json.NewDecoder(conn)
		for {
			var m hostMessage
			if dec.Decode(&m) != nil {
				return
			}
			if m.Type == "connect" {
				_ = enc.Encode(hostMessage{Type: "connected", ID: m.ID})
			}
		}
	}()
	waitHost(t, b)
	if err := ConnectViaBridge(dir, goodRelay, "claude"); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	for i := 0; i < 100 && released.Load() == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if released.Load() != 1 {
		t.Fatalf("released %d", released.Load())
	}
}

func TestConnectWithoutTheExtensionSaysSo(t *testing.T) {
	_, dir := startBridge(t)
	err := ConnectViaBridge(dir, goodRelay, "claude")
	if err == nil || !strings.Contains(err.Error(), "isn't connected") {
		t.Fatalf("got %v", err)
	}
}

func TestConnectReportsWhyTheExtensionFailed(t *testing.T) {
	b, dir := startBridge(t)
	fakeExtension(t, dir, func(hostMessage) hostMessage { return hostMessage{Type: "error", Message: "no window"} })
	waitHost(t, b)
	err := ConnectViaBridge(dir, goodRelay, "claude")
	if err == nil || !strings.Contains(err.Error(), "no window") {
		t.Fatalf("got %v", err)
	}
}

// A window that closes while it is opening says why in "reason", not "message".
func TestConnectReportsWhyAWindowClosedWhileOpening(t *testing.T) {
	b, dir := startBridge(t)
	fakeExtension(t, dir, func(hostMessage) hostMessage {
		return hostMessage{Type: "closed", Reason: "No answer from the relay at 127.0.0.1:1 after 10000 ms"}
	})
	waitHost(t, b)
	err := ConnectViaBridge(dir, goodRelay, "claude")
	if err == nil || !strings.Contains(err.Error(), "No answer from the relay") {
		t.Fatalf("got %v", err)
	}
}

func TestOnlyTheBrowserToolsOwnRelayIsAccepted(t *testing.T) {
	b, dir := startBridge(t)
	got := fakeExtension(t, dir, func(hostMessage) hostMessage { return hostMessage{Type: "connected"} })
	waitHost(t, b)
	for _, bad := range []string{
		"wss://127.0.0.1:41234/extension/x", "ws://evil.example:41234/extension/x",
		"ws://127.0.0.1/extension/x", "ws://127.0.0.1:41234/cdp/x", "http://127.0.0.1:41234/extension/x", "",
	} {
		if err := ConnectViaBridge(dir, bad, "c"); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	select {
	case m := <-got:
		t.Fatalf("the extension was asked %+v", m)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestAConnectIsFailedWhenChromeEndsTheHost(t *testing.T) {
	b, dir := startBridge(t)
	conn, err := DialBridgeHost(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewEncoder(conn).Encode(hostMessage{Type: "hello", Version: "9.9"})
	waitHost(t, b)
	done := make(chan error, 1)
	go func() { done <- ConnectViaBridge(dir, goodRelay, "c") }()
	time.Sleep(100 * time.Millisecond)
	conn.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a connect to a gone extension succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the connect hung after Chrome ended the host")
	}
}

func TestNativeFraming(t *testing.T) {
	var buf bytes.Buffer
	for _, s := range []string{`{"type":"a"}`, `{"type":"b","x":[1,2]}`} {
		if err := writeNative(&buf, []byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if buf.Bytes()[0] != 12 || buf.Bytes()[1] != 0 {
		t.Fatalf("length bytes % x", buf.Bytes()[:4])
	}
	for _, want := range []string{`{"type":"a"}`, `{"type":"b","x":[1,2]}`} {
		raw, err := readNative(&buf)
		if err != nil || string(raw) != want {
			t.Fatalf("%q %v", raw, err)
		}
	}
	if _, err := readNative(&buf); err != io.EOF {
		t.Fatalf("at the end: %v", err)
	}
	if err := writeNative(io.Discard, make([]byte, maxNativeMessage+1)); err == nil {
		t.Fatal("an oversized message was written")
	}
}

// The native host joins Chrome's framed stdio to the bridge, both ways.
func TestNativeHostJoinsChromeToTheBridge(t *testing.T) {
	b, dir := startBridge(t)
	toHostR, toHostW := io.Pipe()
	var fromHost bytes.Buffer
	out := &lockedWriter{w: &fromHost, mu: make(chan struct{}, 1)}
	done := make(chan error, 1)
	go func() {
		conn, err := DialBridgeHost(dir, false)
		if err != nil {
			done <- err
			return
		}
		done <- joinNative(conn, toHostR, out)
	}()
	// The extension says hello through Chrome's stdio.
	if err := writeNative(toHostW, []byte(`{"type":"hello","version":"9.9"}`)); err != nil {
		t.Fatal(err)
	}
	waitHost(t, b)
	// A connect request travels to Chrome, and the extension's answer back.
	answered := make(chan error, 1)
	go func() { answered <- ConnectViaBridge(dir, goodRelay, "claude") }()
	var request hostMessage
	for i := 0; i < 200; i++ {
		raw := out.bytes()
		if len(raw) > 4 {
			if err := json.Unmarshal(raw[4:], &request); err == nil {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if request.Type != "connect" || request.RelayURL != goodRelay {
		t.Fatalf("Chrome was sent %+v", request)
	}
	reply, _ := json.Marshal(hostMessage{Type: "connected", ID: request.ID})
	if err := writeNative(toHostW, reply); err != nil {
		t.Fatal(err)
	}
	if err := <-answered; err != nil {
		t.Fatal(err)
	}
	toHostW.Close() // Chrome closes the port
	if err := <-done; err != nil {
		t.Fatalf("host ended with %v", err)
	}
	waitNoHost(t, b)
}

func waitNoHost(t *testing.T, b *Bridge) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if !b.HasHost() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the bridge still has a host")
}

type lockedWriter struct {
	mu chan struct{}
	w  *bytes.Buffer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu <- struct{}{}
	defer func() { <-l.mu }()
	return l.w.Write(p)
}

func (l *lockedWriter) bytes() []byte {
	l.mu <- struct{}{}
	defer func() { <-l.mu }()
	return append([]byte(nil), l.w.Bytes()...)
}

// A unix socket's path holds 104 bytes on a Mac. A state directory under a long
// temporary path (the Mac acceptance's) must still get a bridge, the same one
// for the daemon and for the programs that dial it.
func TestTheBridgeListensWhereTheStateDirectoryIsDeep(t *testing.T) {
	base, err := os.MkdirTemp("", "deep")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	dir := filepath.Join(base, strings.Repeat("long-directory-name/", 6), "state", "agent-use")
	if len(filepath.Join(dir, "bridge.sock")) <= maxSocketPath {
		t.Fatalf("the directory isn't deep enough: %d", len(dir))
	}
	b := NewBridge(dir)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	served := serveBridge(t, ctx, b)
	if got := bridgeSocket(dir); len(got) > maxSocketPath {
		t.Fatalf("socket path %d bytes: %s", len(got), got)
	}
	select {
	case err := <-served:
		t.Fatalf("Serve: %v", err)
	default:
	}
	fakeExtension(t, dir, func(hostMessage) hostMessage { return hostMessage{Type: "connected"} })
	for i := 0; i < 100 && !b.HasHost(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !b.HasHost() {
		t.Fatal("the host never joined through the short path")
	}
	if info, err := os.Stat(filepath.Dir(bridgeSocket(dir))); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the short socket's directory isn't private: %v %v", info, err)
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Several Workers connect at once: each gets a window of its own, in its own
// quarter of the agent display, and its tab group carries its Worker's name.
func TestWorkersConnectAtOnceEachWithItsOwnWindowAndLabel(t *testing.T) {
	b, dir := startBridge(t)
	b.Display = func(key, _ string) (WindowBounds, func(), error) {
		return WindowBounds{1512, 0, 1600, 1000}, func() {}, nil
	}
	b.WorkerName = func(worker string) string {
		return map[string]string{"%1": "Researcher", "%2": "Writer"}[worker]
	}
	got := fakeExtension(t, dir, func(hostMessage) hostMessage { return hostMessage{Type: "connected"} })
	waitHost(t, b)
	var wg sync.WaitGroup
	for _, worker := range []string{"%1", "%2", "%3"} {
		worker := worker
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := ConnectViaBridgeFor(dir, goodRelay, "claude", worker); err != nil {
				t.Errorf("%s: %v", worker, err)
			}
		}()
	}
	wg.Wait()
	cells := map[WindowBounds]bool{}
	labels := map[string]bool{}
	for i := 0; i < 3; i++ {
		m := <-got
		cells[*m.Bounds] = true
		labels[m.Label] = true
	}
	if len(cells) != 3 {
		t.Fatalf("the windows share a place on the display: %v", cells)
	}
	for _, want := range []string{"Researcher", "Writer", "%3"} {
		if !labels[want] {
			t.Fatalf("labels %v, missing %q", labels, want)
		}
	}
}

// A Worker's window on the agent display is placed for that Worker: Display
// hears whose window it makes room for, and Placed hears it once the extension
// opened the window, with the quarter it went to, so Screen can list it under
// the Worker and show just that part of the display. A connection that is no
// Worker's still gets its place, and nothing is listed for it.
func TestAWorkersWindowIsPlacedForItsWorker(t *testing.T) {
	b, dir := startBridge(t)
	var mu sync.Mutex
	held := map[string]string{} // connection id -> worker Display was asked for
	type placedWindow struct {
		key, worker string
		cell        WindowBounds
	}
	var placed []placedWindow
	released := map[string]bool{}
	b.Display = func(key, worker string) (WindowBounds, func(), error) {
		mu.Lock()
		held[key] = worker
		mu.Unlock()
		return WindowBounds{1512, 0, 1600, 1000}, func() {
			mu.Lock()
			released[key] = true
			mu.Unlock()
		}, nil
	}
	b.Placed = func(key, worker string, cell WindowBounds) {
		mu.Lock()
		placed = append(placed, placedWindow{key, worker, cell})
		mu.Unlock()
	}
	conn, err := DialBridgeHost(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	enc := json.NewEncoder(conn)
	_ = enc.Encode(hostMessage{Type: "hello", Version: "9.9"})
	asked := make(chan hostMessage, 4)
	answer := make(chan struct{}, 4)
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
			asked <- m
			<-answer
			_ = enc.Encode(hostMessage{Type: "connected", ID: m.ID})
		}
	}()
	waitHost(t, b)

	done := make(chan error, 1)
	go func() { done <- ConnectViaBridgeFor(dir, goodRelay, "claude", "mh-signin") }()
	m := <-asked
	if m.Worker != "mh-signin" {
		t.Fatalf("the extension was asked for worker %q", m.Worker)
	}
	mu.Lock()
	if held[m.ID] != "mh-signin" {
		t.Fatalf("Display made room for %q, not the Worker", held[m.ID])
	}
	if len(placed) != 0 {
		t.Fatalf("placed before the extension opened the window: %+v", placed)
	}
	mu.Unlock()
	answer <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(placed) != 1 || placed[0].key != m.ID || placed[0].worker != "mh-signin" || placed[0].cell != *m.Bounds || placed[0].cell != (WindowBounds{1512, 0, 800, 500}) {
		t.Fatalf("placed %+v, want %s for mh-signin at %+v", placed, m.ID, *m.Bounds)
	}
	mu.Unlock()

	// No Worker: the window still goes on the agent display, unlisted.
	go func() { done <- ConnectViaBridge(dir, goodRelay, "claude") }()
	plain := <-asked
	answer <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if w, ok := held[plain.ID]; !ok || w != "" || plain.Bounds == nil || *plain.Bounds != (WindowBounds{2312, 0, 800, 500}) {
		t.Fatalf("a connection with no Worker: held %v (%q), bounds %+v", ok, w, plain.Bounds)
	}
	if len(placed) != 1 {
		t.Fatalf("a connection with no Worker was placed for one: %+v", placed)
	}
	mu.Unlock()

	// The Worker's window closing lets its place go.
	_ = enc.Encode(hostMessage{Type: "closed", ID: m.ID, Reason: "The agent window was closed"})
	for i := 0; i < 100; i++ {
		mu.Lock()
		gone := released[m.ID]
		mu.Unlock()
		if gone {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the Worker's window closed but its place was kept")
}

func TestAnOlderExtensionIsAskedToReloadOncePerRunningVersion(t *testing.T) {
	b, dir := startBridge(t)
	b.bundled = "0.3.0"
	hello := func(version string) chan hostMessage {
		conn, err := DialBridgeHost(dir, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		got := make(chan hostMessage, 4)
		go func() {
			dec := json.NewDecoder(conn)
			for {
				var m hostMessage
				if dec.Decode(&m) != nil {
					return
				}
				got <- m
			}
		}()
		_ = json.NewEncoder(conn).Encode(hostMessage{Type: "hello", Version: version})
		return got
	}
	expectReload := func(got chan hostMessage, want bool, why string) {
		t.Helper()
		select {
		case m := <-got:
			if !want || m.Type != "reload" || m.Version != "0.3.0" {
				t.Fatalf("%s: got %+v", why, m)
			}
		case <-time.After(300 * time.Millisecond):
			if want {
				t.Fatalf("%s: no reload asked", why)
			}
		}
	}
	expectReload(hello("0.1.0"), true, "older version")
	// The same version again (the store has not updated it, or the files did not change): not again.
	expectReload(hello("0.1.0"), false, "same running version after a reload")
	expectReload(hello("0.2.9"), true, "a different older version is asked once too")
	expectReload(hello("0.3.0"), false, "current version")
	expectReload(hello("0.3.1"), false, "newer version")
	expectReload(hello(""), true, "no version sent is older than any")
}

func TestVersionOlder(t *testing.T) {
	for _, c := range []struct {
		running, bundled string
		older            bool
	}{
		{"0.1.0", "0.3.0", true}, {"0.3.0", "0.3.0", false}, {"0.10.0", "0.3.0", false}, {"0.3", "0.3.0", false},
		{"0.2.9", "0.3", true}, {"", "0.3.0", true}, {"dev", "0.3.0", false}, {"0.1.0", "", false},
	} {
		if got := versionOlder(c.running, c.bundled); got != c.older {
			t.Errorf("versionOlder(%q, %q) = %v, want %v", c.running, c.bundled, got, c.older)
		}
	}
}

func TestTheBundledExtensionVersionIsTheManifests(t *testing.T) {
	if v := BundledExtensionVersion(); v == "" || !versionOlder("0.0.1", v) {
		t.Fatalf("bundled version %q", v)
	}
}

// The daemon's agent display hooks: the display is held under the window's
// own key, the Worker's open window is heard with its raw connection id (the
// one CloseWindow takes), and its closing is heard before the hold goes.
func TestAgentDisplayHooksKeyTheHoldAndTellTheWindow(t *testing.T) {
	svc, err := New(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	svc.SetAgentDisplay(AgentDisplayHooks{
		Hold: func(key string) (WindowBounds, error) {
			calls = append(calls, "hold "+key)
			return WindowBounds{1512, 0, 1600, 1000}, nil
		},
		Release: func(key string) { calls = append(calls, "release "+key) },
		Opened: func(key, worker string, cell WindowBounds) {
			calls = append(calls, fmt.Sprintf("opened %s %s %v", key, worker, cell))
		},
		Closed: func(key string) { calls = append(calls, "closed "+key) },
	})
	b := svc.Bridge()
	bounds, release, err := b.Display("c1-1", "mh-signin")
	if err != nil || bounds != (WindowBounds{1512, 0, 1600, 1000}) {
		t.Fatalf("display %v %v", bounds, err)
	}
	b.Placed("c1-1", "mh-signin", WindowBounds{2312, 0, 800, 500})
	release()
	want := []string{"hold browser:c1-1", "opened c1-1 mh-signin {2312 0 800 500}", "closed c1-1", "release browser:c1-1"}
	if strings.Join(calls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls %q, want %q", calls, want)
	}
}

// The person's input from Screen reaches the agent window's page through the
// extension: an input message for that window, only DevTools Input commands,
// and only to an extension that knows them (an older one is said to be).
func TestPageInputGoesToTheExtensionForThatWindow(t *testing.T) {
	b, dir := startBridge(t)
	in := PageInput{Method: "Input.dispatchKeyEvent", Params: map[string]any{"type": "keyDown", "key": "h", "text": "h"}}
	if err := b.PageInput("c1-1", in); !errors.Is(err, ErrNoExtensionHost) {
		t.Fatalf("with no extension: %v", err)
	}
	for _, c := range []struct {
		version string
		ok      bool
	}{{"0.3.1", false}, {pageInputVersion, true}} {
		conn, err := DialBridgeHost(dir, false)
		if err != nil {
			t.Fatal(err)
		}
		enc := json.NewEncoder(conn)
		_ = enc.Encode(hostMessage{Type: "hello", Version: c.version})
		got := make(chan hostMessage, 8)
		go func() {
			dec := json.NewDecoder(conn)
			for {
				var m hostMessage
				if dec.Decode(&m) != nil {
					return
				}
				if m.Type == "input" {
					got <- m
				}
			}
		}()
		for i := 0; i < 200 && b.HostVersion() != c.version; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		err = b.PageInput("c1-1", in)
		if !c.ok {
			if !errors.Is(err, ErrNoPageInput) {
				t.Fatalf("extension %s: %v", c.version, err)
			}
			conn.Close()
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		select {
		case m := <-got:
			if m.ID != "c1-1" || m.Input == nil || m.Input.Method != in.Method || m.Input.Params["text"] != "h" {
				t.Fatalf("the extension got %+v", m)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no input message")
		}
		if err := b.PageInput("c1-1", PageInput{Method: "Runtime.evaluate"}); err == nil {
			t.Fatal("a command that is not input was sent")
		}
		conn.Close()
	}
}

// What the extension says a Worker should hear about its pages (a page Chrome
// took from the browser tools and did not give back) reaches that Worker once,
// with its next browser call, and only that Worker.
func TestTheExtensionsNotesReachTheirWorkerOnce(t *testing.T) {
	b, dir := startBridge(t)
	conn, err := DialBridgeHost(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	enc := json.NewEncoder(conn)
	_ = enc.Encode(hostMessage{Type: "hello", Version: "9.9"})
	for i := 0; i < maxNotes+2; i++ {
		_ = enc.Encode(hostMessage{Type: "note", ID: "c1-1", Worker: "mh-a", Message: fmt.Sprintf("Chrome took the page %d", i)})
	}
	_ = enc.Encode(hostMessage{Type: "note", ID: "c1-2", Message: "a connection that is no Worker's"})
	_ = enc.Encode(hostMessage{Type: "hello", Version: "9.9"})
	last := fmt.Sprintf("Chrome took the page %d", maxNotes+1)
	noted := func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		list := b.notes["mh-a"]
		return len(list) > 0 && list[len(list)-1] == last
	}
	for i := 0; i < 200 && !noted(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	got := b.TakeNotes("mh-a")
	if len(got) != maxNotes || got[0] != "Chrome took the page 2" || got[maxNotes-1] != last {
		t.Fatalf("notes %q", got)
	}
	if again := b.TakeNotes("mh-a"); len(again) != 0 {
		t.Fatalf("notes heard twice: %q", again)
	}
	if other := b.TakeNotes("mh-b"); len(other) != 0 {
		t.Fatalf("another Worker heard %q", other)
	}
}
