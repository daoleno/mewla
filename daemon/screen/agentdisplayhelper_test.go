package screen

import (
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// fakeMadeDisplay records what the helper asks of the display it keeps.
type fakeMadeDisplay struct {
	mu     sync.Mutex
	modes  [][2]int
	closed bool
}

func (f *fakeMadeDisplay) DisplayID() uint32 { return 42 }
func (f *fakeMadeDisplay) SetMode(w, h int, _ float64, _ bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.modes = append(f.modes, [2]int{w, h})
	return nil
}
func (f *fakeMadeDisplay) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
}
func (f *fakeMadeDisplay) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

func startFakeHelper(t *testing.T, linger time.Duration) (string, *fakeMadeDisplay, <-chan struct{}) {
	t.Helper()
	dir, err := os.MkdirTemp("", "adh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	display := &fakeMadeDisplay{}
	done := make(chan struct{})
	go func() {
		serveAgentDisplay(ln, display, linger)
		close(done)
	}()
	return socket, display, done
}

// 12-13: a Mac's agent display went with every restart of Mewla, and the window server put the agents' windows on
// the person's screen. The helper keeps it while no daemon is attached: a daemon that goes (it detaches, or just
// dies) leaves the display, and the next one attaches to the same display; only one that asks closes it.
func TestTheAgentDisplayHelperKeepsTheDisplayForTheNextDaemon(t *testing.T) {
	socket, display, done := startFakeHelper(t, time.Minute)
	first, err := attachAgentDisplay(socket)
	if err != nil {
		t.Fatal(err)
	}
	if first.DisplayID() != 42 {
		t.Fatalf("attached to display %d", first.DisplayID())
	}
	if err := first.SetMode(390, 844, 60, false); err != nil {
		t.Fatal(err)
	}
	first.Detach() // the daemon goes for a restart
	time.Sleep(50 * time.Millisecond)
	if display.isClosed() {
		t.Fatal("the display closed with the daemon")
	}
	second, err := attachAgentDisplay(socket)
	if err != nil {
		t.Fatalf("the next daemon couldn't attach: %v", err)
	}
	if second.DisplayID() != 42 {
		t.Fatalf("the next daemon got display %d, want the same 42", second.DisplayID())
	}
	// Nothing is on it any more: the daemon closes it, and the helper ends.
	second.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the helper didn't end once told to close the display")
	}
	if !display.isClosed() {
		t.Fatal("the display stayed after the daemon closed it")
	}
	display.mu.Lock()
	defer display.mu.Unlock()
	if len(display.modes) != 1 || display.modes[0] != [2]int{390, 844} {
		t.Fatalf("modes %v", display.modes)
	}
}

// A helper nobody attaches to for its linger (Mewla never came back) closes the display and ends; one attached to in
// time does not.
func TestTheAgentDisplayHelperClosesTheDisplayNobodyCameBackFor(t *testing.T) {
	socket, display, done := startFakeHelper(t, 300*time.Millisecond)
	time.Sleep(150 * time.Millisecond)
	h, err := attachAgentDisplay(socket)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	if display.isClosed() {
		t.Fatal("the display closed while a daemon was attached")
	}
	h.Detach()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the helper outlived its linger with nobody attached")
	}
	if !display.isClosed() {
		t.Fatal("the helper ended and left the display")
	}
}

// A newer daemon takes the place of one the helper still sees attached (the old one's end not yet seen).
func TestANewerDaemonTakesTheAgentDisplayHelperOver(t *testing.T) {
	socket, display, _ := startFakeHelper(t, time.Minute)
	old, err := attachAgentDisplay(socket)
	if err != nil {
		t.Fatal(err)
	}
	newer, err := attachAgentDisplay(socket)
	if err != nil {
		t.Fatal(err)
	}
	if err := newer.SetMode(1600, 1000, 60, false); err != nil {
		t.Fatalf("the newer daemon: %v", err)
	}
	if err := old.SetMode(10, 10, 60, false); err == nil {
		t.Fatal("the daemon taken over from still had the display")
	}
	if display.isClosed() {
		t.Fatal("a takeover closed the display")
	}
}

// The socket's path fits a Mac's 104 bytes whatever the state directory, and is the same for every daemon of it.
func TestTheAgentDisplaySocketIsShortAndStable(t *testing.T) {
	long := "/Users/someone/" + string(make([]byte, 200))
	if p := agentDisplaySocket(long); len(p) > 100 || p != agentDisplaySocket(long) || p == agentDisplaySocket("/Users/someone/.mewla") {
		t.Fatalf("socket %q", p)
	}
}
