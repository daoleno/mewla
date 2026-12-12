package agentuse

import (
	"context"
	"encoding/json"
	"net"
	"sync"
	"testing"
	"time"
)

// macDisplay is a Mac's agent display as the bridge holds it in these tests: it records the holds, releases and
// windows listed in Screen.
type macDisplay struct {
	mu       sync.Mutex
	holds    map[string]int
	releases map[string]int
	placed   map[string]WindowBounds
	survives bool
}

var macBounds = WindowBounds{Left: 3024, Top: 0, Width: 1600, Height: 1000}

func wireMacDisplay(b *Bridge, survives bool) *macDisplay {
	d := &macDisplay{holds: map[string]int{}, releases: map[string]int{}, placed: map[string]WindowBounds{}, survives: survives}
	b.Display = func(key, worker string) (WindowBounds, func(), error) {
		d.mu.Lock()
		d.holds[key]++
		d.mu.Unlock()
		return macBounds, func() {
			d.mu.Lock()
			d.releases[key]++
			d.mu.Unlock()
		}, nil
	}
	b.Placed = func(key, worker string, cell WindowBounds) {
		d.mu.Lock()
		d.placed[key] = cell
		d.mu.Unlock()
	}
	b.DisplaySurvives = func() bool { return d.survives }
	b.Wired()
	return d
}

func (d *macDisplay) counts(key string) (holds, releases int, placed WindowBounds) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.holds[key], d.releases[key], d.placed[key]
}

// personChrome is the person's Chrome's extension at version: it says hello listing windows, answers connect and
// rejoin, and records what the daemon asked.
func personChrome(t *testing.T, dir, version string, windows []openWindow) (net.Conn, <-chan hostMessage) {
	t.Helper()
	conn, err := DialBridgeHost(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	var mu sync.Mutex
	enc := json.NewEncoder(conn)
	send := func(m hostMessage) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(m)
	}
	send(hostMessage{Type: "hello", Version: version, Windows: windows})
	got := make(chan hostMessage, 32)
	go func() {
		dec := json.NewDecoder(conn)
		for {
			var m hostMessage
			if dec.Decode(&m) != nil {
				return
			}
			got <- m
			switch m.Type {
			case "connect":
				send(hostMessage{Type: "connected", ID: m.ID})
			case "rejoin":
				send(hostMessage{Type: "rejoined", ID: m.ID})
			}
		}
	}()
	return conn, got
}

func next(t *testing.T, got <-chan hostMessage, kind string) hostMessage {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case m := <-got:
			if m.Type == kind {
				return m
			}
		case <-timeout:
			t.Fatalf("the extension was never sent a %s", kind)
		}
	}
}

// 12-13 (a Mac): every restart or update of Mewla closed the agents' windows in the person's Chrome, pages and all,
// and the next browser call opened a new, empty one. The agent display now outlives the daemon (a helper keeps it),
// the extension keeps the windows on it and lists them in its hello, and the new daemon makes each its own again
// where it is: its hold on the display, its place (no other window is put over it), its Worker's entry in Screen and
// its window, which the Worker's next tools take back. The extension is told the display survives (role).
func TestANewDaemonTakesBackTheWindowsThePersonsChromeKeptOnTheAgentDisplay(t *testing.T) {
	b, dir := startBridge(t)
	d := wireMacDisplay(b, true)
	kept := cellOf(macBounds, 1) // the earlier daemon's second place
	_, got := personChrome(t, dir, keepVersion, []openWindow{{ID: "c8658e6b7-10", Worker: "mh-mac", WindowID: 9, Bounds: &kept}})
	if m := next(t, got, "role"); !m.KeepsDisplay || m.Agent {
		t.Fatalf("role %+v, want keepsDisplay for the person's Chrome", m)
	}
	if holds, _, placed := d.counts("c8658e6b7-10"); holds != 1 || placed != kept {
		t.Fatalf("the kept window: %d holds, listed at %+v; want one hold, listed where it is %+v", holds, placed, kept)
	}
	if ids := b.WindowsOf("mh-mac"); len(ids) != 1 || ids[0] != "c8658e6b7-10" {
		t.Fatalf("the Worker's window is %v", ids)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The Worker's next tools take it back: no new window, no new hold.
	if err := b.connect(ctx, goodRelay, "claude", "mh-mac", nil); err != nil {
		t.Fatal(err)
	}
	if m := next(t, got, "rejoin"); m.ID != "c8658e6b7-10" {
		t.Fatalf("rejoined %s", m.ID)
	}
	if holds, _, _ := d.counts("c8658e6b7-10"); holds != 1 {
		t.Fatalf("the window was held %d times", holds)
	}
	// Another Worker's new window gets a place of its own, not the kept window's.
	if err := b.connect(ctx, goodRelay, "claude", "mh-other", nil); err != nil {
		t.Fatal(err)
	}
	m := next(t, got, "connect")
	if m.Bounds == nil || *m.Bounds == kept {
		t.Fatalf("a new window was put at %+v, over the kept one", m.Bounds)
	}
}

// The person's Chrome's native host goes and comes back while the daemon stays (its host process ended): the
// windows' holds on the agent display stay meanwhile, so the display is not closed under them; the next hello says
// which are still there, and one it no longer lists lets go.
func TestThePersonsChromeReconnectingKeepsItsWindowsOnTheAgentDisplay(t *testing.T) {
	b, dir := startBridge(t)
	d := wireMacDisplay(b, true)
	conn, got := personChrome(t, dir, keepVersion, nil)
	next(t, got, "role")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.connect(ctx, goodRelay, "claude", "mh-a", nil); err != nil {
		t.Fatal(err)
	}
	a := next(t, got, "connect")
	if err := b.connect(ctx, goodRelay, "claude", "mh-b", nil); err != nil {
		t.Fatal(err)
	}
	bWin := next(t, got, "connect")
	conn.Close()
	time.Sleep(100 * time.Millisecond)
	if _, releases, _ := d.counts(a.ID); releases != 0 {
		t.Fatal("the window's hold on the agent display went with the native host")
	}
	// Back, listing only mh-a's window (mh-b's closed meanwhile).
	_, got = personChrome(t, dir, keepVersion, []openWindow{{ID: a.ID, Worker: "mh-a", Bounds: a.Bounds}})
	next(t, got, "role")
	if holds, releases, _ := d.counts(a.ID); holds != 1 || releases != 0 {
		t.Fatalf("the relisted window: %d holds, %d releases; want it held once, still", holds, releases)
	}
	if _, releases, _ := d.counts(bWin.ID); releases != 1 {
		t.Fatalf("the window no longer listed was released %d times", releases)
	}
	if ids := b.WindowsOf("mh-b"); len(ids) != 0 {
		t.Fatalf("a gone window is still mh-b's: %v", ids)
	}
}

// Where the agent display goes with the daemon (no helper, or an extension too old to keep windows), nothing is
// kept: the extension is not told to keep, and a window it lists anyway is closed, never placed.
func TestNoAgentDisplayThatSurvivesNoWindowsKept(t *testing.T) {
	b, dir := startBridge(t)
	d := wireMacDisplay(b, false)
	cell := cellOf(macBounds, 0)
	_, got := personChrome(t, dir, keepVersion, []openWindow{{ID: "c1-1", Worker: "mh-x", Bounds: &cell}})
	if m := next(t, got, "disconnect"); m.ID != "c1-1" {
		t.Fatalf("disconnected %s", m.ID)
	}
	if holds, _, _ := d.counts("c1-1"); holds != 0 {
		t.Fatal("a window was held on a display that does not survive")
	}

	b2, dir2 := startBridge(t)
	d2 := wireMacDisplay(b2, true)
	_, got2 := personChrome(t, dir2, "0.4.9", []openWindow{{ID: "c2-1", Worker: "mh-y", Bounds: &cell}})
	next(t, got2, "disconnect")
	select {
	case m := <-got2:
		if m.Type == "role" {
			t.Fatal("an extension too old to keep windows was told to")
		}
	case <-time.After(100 * time.Millisecond):
	}
	if holds, _, _ := d2.counts("c2-1"); holds != 0 {
		t.Fatal("an old extension's window was held")
	}
}

// The bridge serves before the daemon sets its hooks: a hello that lists kept windows then waits for them, and the
// windows are taken back, not closed for want of an agent display.
func TestKeptWindowsWaitForTheDaemonToSetTheBridgeUp(t *testing.T) {
	b, dir := startBridge(t)
	cell := cellOf(macBounds, 0)
	_, got := personChrome(t, dir, keepVersion, []openWindow{{ID: "c3-1", Worker: "mh-z", Bounds: &cell}})
	time.Sleep(200 * time.Millisecond)
	d := wireMacDisplay(b, true)
	next(t, got, "role")
	if holds, _, placed := d.counts("c3-1"); holds != 1 || placed != cell {
		t.Fatalf("the kept window: %d holds at %+v", holds, placed)
	}
}
