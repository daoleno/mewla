package agentuse

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// The bridge joins three programs on this computer, all the same user's:
//
//   - the Mewla extension in Chrome, reached through Chrome's native
//     messaging by `mewla agent-use native-host` (the host role);
//   - the browser tools an agent runs, which ask Chrome to connect by starting
//     the "browser" Mewla puts in their place, `mewla agent-use open` (the
//     connect role);
//   - the daemon, which holds the socket and passes one to the other.
//
// There is no key: Chrome starts the native host only for the extension ID in
// the host manifest, and the socket is the user's alone.

// Messages between the daemon and the extension, as the extension sends them.
type hostMessage struct {
	Type     string        `json:"type"`
	ID       string        `json:"id,omitempty"`
	RelayURL string        `json:"relayUrl,omitempty"`
	Client   string        `json:"client,omitempty"`
	Bounds   *WindowBounds `json:"bounds,omitempty"`
	Message  string        `json:"message,omitempty"`
	Reason   string        `json:"reason,omitempty"`
	// Label names the agent's tab group.
	Label     string          `json:"label,omitempty"`
	Version   string          `json:"version,omitempty"`
	WindowID  int             `json:"windowId,omitempty"`
	Sessions  []string        `json:"sessions,omitempty"`
	Extension json.RawMessage `json:"-"`
	// gone, on an error a waiter gets, says the host it was asked of went away before it answered (never sent).
	gone bool
	// Worker is the Worker a connect is for; the extension keeps it with the
	// window and says it again when it reconnects.
	Worker string `json:"worker,omitempty"`
	// Windows, in a hello, are the agents' windows the extension has open: the
	// agent browser keeps them while Mewla restarts, and the new daemon lists
	// them again.
	Windows []openWindow `json:"windows,omitempty"`
	// Agent, in a role message, tells the extension it is the agent browser's,
	// whose windows outlive a daemon that goes away for a restart.
	Agent bool `json:"agent,omitempty"`
	// Input, in an input message, is the person's input to the window's page.
	Input *PageInput `json:"input,omitempty"`
	// Req pairs a reflow with its reflowed answer.
	Req string `json:"req,omitempty"`
	// Zoom, in a reflow, is the tab's zoom; 0 restores the window.
	Zoom float64 `json:"zoom,omitempty"`
	// Front: a reflow that brings the window onto the person's own screen, in front (Bridge.Front).
	Front bool `json:"front,omitempty"`
	// Host, in a reflowed or page message, is the active tab's host name.
	Host string `json:"host,omitempty"`
	// Pins, in a connect or rejoin, says the daemon lays the window out for a
	// page size its agent pins (a pin message), so the extension asks first.
	Pins bool `json:"pins,omitempty"`
	// Keep, in a keep message, keeps the window open when its agent's
	// browser tools let go of it (a page left for the person), or not.
	Keep bool `json:"keep,omitempty"`
}

// PageInput is one input event from the person, in Screen, to an agent
// window's page: a Chrome DevTools Input command (Input.dispatchMouseEvent,
// Input.dispatchKeyEvent). The extension sends it through the debugger the
// window's tab is attached with, so it reaches that tab only, wherever the
// window is and whichever app is in front. A mouse event's x and y are points
// from the window's top left; the extension makes them the page's.
type PageInput struct {
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

// pageInputVersion is the first extension version that takes PageInput.
const pageInputVersion = "0.3.2"

// ErrNoPageInput means the extension in Chrome predates PageInput.
var ErrNoPageInput = errors.New("the Mewla extension in Chrome is too old to take input from Screen")

// PageInput sends the person's input to the page of the agent window with
// connection id, in the person's Chrome.
func (b *Bridge) PageInput(id string, in PageInput) error {
	switch in.Method {
	case "Input.dispatchMouseEvent", "Input.dispatchKeyEvent":
	default:
		return fmt.Errorf("%s is not input", in.Method)
	}
	b.mu.Lock()
	host := b.host
	b.mu.Unlock()
	if host == nil {
		return ErrNoExtensionHost
	}
	b.mu.Lock()
	version := host.version
	b.mu.Unlock()
	if versionOlder(version, pageInputVersion) {
		return ErrNoPageInput
	}
	return host.send(hostMessage{Type: "input", ID: id, Input: &in})
}

// SetInputProblem installs what hears why the person's input from Screen
// cannot reach a window's page (its connection id, the reason, which the
// extension says), and "" once it reaches it again.
func (b *Bridge) SetInputProblem(hear func(id, problem string)) {
	b.mu.Lock()
	b.inputProblem = hear
	b.mu.Unlock()
}

// maxNotes bounds what a Worker that makes no browser call piles up.
const maxNotes = 5

func (b *Bridge) addNote(worker, text string) {
	if worker == "" || strings.TrimSpace(text) == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.notes == nil {
		b.notes = map[string][]string{}
	}
	list := append(b.notes[worker], text)
	if len(list) > maxNotes {
		list = list[len(list)-maxNotes:]
	}
	b.notes[worker] = list
}

// TakeNotes returns, once, what the extension said a Worker should hear about
// its pages since its last browser call: that Chrome took a page from the
// browser tools and did not give it back, and why.
func (b *Bridge) TakeNotes(worker string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	list := b.notes[worker]
	delete(b.notes, worker)
	return list
}

// openWindow is an agent's window the extension has open.
type openWindow struct {
	ID       string `json:"id"`
	Worker   string `json:"worker,omitempty"`
	WindowID int    `json:"windowId,omitempty"`
	// Pin is the page size its agent pinned (a pin message's width and
	// height), laid out again by the daemon that takes the window back.
	Pin *WindowBounds `json:"pin,omitempty"`
}

// WindowBounds is where the agent's window goes, in the global points of the
// computer's display space.
type WindowBounds struct {
	Left   int `json:"left"`
	Top    int `json:"top"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// hello is the first line of every connection to the bridge.
type hello struct {
	Role string `json:"role"` // "host" or "connect"
	// Agent is set by the host of the agent browser (the virtual screen's
	// Chrome), which the person's Chrome never is.
	Agent    bool          `json:"agent,omitempty"`
	RelayURL string        `json:"relayUrl,omitempty"`
	Client   string        `json:"client,omitempty"`
	Bounds   *WindowBounds `json:"bounds,omitempty"`
	// Worker is the Mewla Worker the browser tools run for (MEWLA_WORKER_ID):
	// its name is the label of the tab group its tabs are in.
	Worker string `json:"worker,omitempty"`
}

type connectReply struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

var (
	// ErrNoExtensionHost means Chrome isn't running the Mewla extension now.
	ErrNoExtensionHost = errors.New("the Mewla extension isn't connected: Chrome isn't running with it")
	connectTimeout     = 60 * time.Second
)

// maxSocketPath keeps the socket's path inside what a unix socket can name:
// 104 bytes on a Mac, 108 on Linux, the terminator included.
const maxSocketPath = 100

// bridgeSocket is where the daemon listens and the host and the shim dial. A
// state directory deep enough to overflow a unix socket's path (a temporary
// directory under a long name) gets a short private directory of its own under
// /tmp (not $TMPDIR, which may be the long one), the
// same one on both sides because it derives from the state directory.
func bridgeSocket(dir string) string {
	path := filepath.Join(dir, "bridge.sock")
	if len(path) <= maxSocketPath {
		return path
	}
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join("/tmp", fmt.Sprintf("mewla-%d", os.Getuid()), hex.EncodeToString(sum[:8])+".sock")
}

// privateDir makes the directory for a socket outside the state directory and
// makes sure it is the caller's own, not somebody else's or a link to one.
func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	return os.Chmod(dir, 0o700)
}

// Bridge is the daemon's side.
type Bridge struct {
	dir string
	// Display, when set, makes the agent display (the display Mewla keeps for
	// agents, off the person's screen) and says where it is, for the agent's
	// window to open on; release lets it go when the window closes. worker is
	// the Worker whose window it is, "" for a connection that is no Worker's.
	Display func(key, worker string) (bounds WindowBounds, release func(), err error)
	// Placed, when set, hears that a Worker's window is open on the agent
	// display and where (cell, in global points), once the extension says so.
	// The window's release (Display's) takes it off again.
	Placed func(key, worker string, cell WindowBounds)
	// WorkerName gives a Worker's name for its tab group, when it has one.
	WorkerName func(worker string) string
	// Agent, when set and on, puts agents' windows in the agent browser on the
	// virtual screen instead of the person's Chrome.
	Agent *AgentBrowser
	// PageHost, when set, hears that a reflowed window's page moved to another
	// host (its connection id, the new host name).
	PageHost func(id, host string)
	// Pin, when set, keeps the page of an agent window (its connection id) at
	// the size its agent pinned it to, width x height pixels (0 x 0 lets go):
	// the window is laid out for that page and the person's views show it
	// whole. An error says why it cannot be, for the agent; the page then
	// keeps its size. Unset, a pin changes nothing here and the page is
	// pinned as asked.
	Pin func(id string, width, height int) error

	mu        sync.Mutex
	host      *bridgeHost
	agentHost *bridgeHost
	waiting   map[string]chan hostMessage
	// waitingOn is the host each waiter asked: only that host's going away fails it.
	waitingOn map[string]*bridgeHost
	// inputProblem hears why the person's input from Screen cannot reach a
	// window's page (SetInputProblem).
	inputProblem func(id, problem string)
	// notes are what the extension said each Worker should hear about its
	// pages, until its next browser call takes them (TakeNotes).
	notes map[string][]string
	// replies wait for the extension's answers to reflows, by request.
	replies map[string]chan hostMessage
	// open are the agent browser's windows, by connection id, with the Worker.
	open map[string]string
	// windows is each Worker's window (its connection id): the one its next tools take back after a restart.
	windows map[string]string
	nextID  int
	// run makes this daemon's connection ids its own: an agent browser a
	// daemon before it left running still has windows under that one's ids.
	run string
	// relisted are open windows a reconnected agent host listed again.
	relisted map[string]bool
	// hostGrace is agentHostGrace; tests shorten it.
	hostGrace time.Duration
	// releases let go of each open agent window's hold on the display.
	releases map[string]func()
	// slots are the places on the agent display the open windows have, so
	// Workers' windows sit side by side, not over one another (a covered
	// window is one Chrome may stop drawing).
	slots map[string]int
	// reloadAsked are the running extension versions this daemon has already asked to reload,
	// so an extension that stays at its version (the store has not updated it yet, or the files
	// on disk are the same) is asked once, not on every connect.
	reloadAsked map[string]bool
	// bundled is the version of the extension this daemon carries; tests set it.
	bundled string
	// listening, when set (tests), is told once the socket accepts connections:
	// its file exists from bind, before listen, and a client dialling then is refused.
	listening func()
}

// AgentBrowser is the agent browser on the virtual screen, as the bridge
// reaches it. The daemon's browser manager is on the other side of these.
type AgentBrowser struct {
	// On says whether agents' windows go there now.
	On func() bool
	// Ensure starts the agent browser and waits until it is up.
	Ensure func(ctx context.Context) error
	// Monitor is where the window of a Worker (or, with no Worker, of the
	// connection named "window:" and its id) goes on the agent screen: the
	// Worker's monitor, given to it if it has none.
	Monitor func(ctx context.Context, name string) (WindowBounds, error)
	// Opened lists a window the extension opened for a Worker (key is the
	// connection id); Closed takes it off the list.
	Opened func(worker, key string) error
	Closed func(key string)
}

type bridgeHost struct {
	conn    net.Conn
	enc     *json.Encoder
	mu      sync.Mutex
	version string
	// helloed closes once the host's hello is taken in: its version known and, for the agent browser, the windows it
	// kept listed again (takeBack). A connect waits for it, or it would open a new window for a Worker whose window
	// the hello is about to give back (12-13).
	helloed   chan struct{}
	helloOnce sync.Once
}

// hostHelloWait bounds how long a connect waits for a joined host's hello (it is the host's first line).
var hostHelloWait = 3 * time.Second

// waitHello waits for the host's hello, a while at most.
func (h *bridgeHost) waitHello(ctx context.Context) {
	if h.helloed == nil {
		return
	}
	t := time.NewTimer(hostHelloWait)
	defer t.Stop()
	select {
	case <-h.helloed:
	case <-t.C:
	case <-ctx.Done():
	}
}

func (h *bridgeHost) send(m hostMessage) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.enc.Encode(m)
}

func NewBridge(dir string) *Bridge {
	var run [4]byte
	_, _ = rand.Read(run[:])
	return &Bridge{dir: dir, run: hex.EncodeToString(run[:]), hostGrace: agentHostGrace, waiting: map[string]chan hostMessage{}, waitingOn: map[string]*bridgeHost{}, releases: map[string]func(){}, open: map[string]string{}}
}

// CloseWindow asks the extension to close an agent window by its connection id.
func (b *Bridge) CloseWindow(id string) {
	b.mu.Lock()
	host := b.agentHost
	if host == nil {
		host = b.host
	}
	b.mu.Unlock()
	if host != nil {
		_ = host.send(hostMessage{Type: "disconnect", ID: id})
	}
}

// KeepWindow asks the extension to keep an agent window open when its agent's
// browser tools let go of it (on: a page left for the person), or to close it
// with them again (off). A disconnect still closes it.
func (b *Bridge) KeepWindow(id string, on bool) {
	b.mu.Lock()
	host := b.agentHost
	if host == nil {
		host = b.host
	}
	b.mu.Unlock()
	if host != nil {
		_ = host.send(hostMessage{Type: "keep", ID: id, Keep: on})
	}
}

// HasAgentHost says whether the agent browser's extension is connected.
func (b *Bridge) HasAgentHost() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.agentHost != nil
}

// HasHost says whether the extension is connected.
func (b *Bridge) HasHost() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.host != nil
}

// HostVersion is the connected extension's version, or "".
func (b *Bridge) HostVersion() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.host == nil {
		return ""
	}
	return b.host.version
}

// Serve listens until ctx ends.
func (b *Bridge) Serve(ctx context.Context) error {
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return err
	}
	path := bridgeSocket(b.dir)
	if filepath.Dir(path) != b.dir {
		if err := privateDir(filepath.Dir(path)); err != nil {
			return err
		}
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return err
	}
	go func() {
		<-ctx.Done()
		ln.Close()
		_ = os.Remove(path)
	}()
	if b.listening != nil {
		b.listening()
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go b.serve(conn)
	}
}

func (b *Bridge) serve(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := r.ReadBytes('\n')
	if err != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	var h hello
	if json.Unmarshal(line, &h) != nil {
		return
	}
	switch h.Role {
	case "host":
		b.serveHost(conn, r, h.Agent)
	case "connect":
		reply := connectReply{OK: true}
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		defer cancel()
		if err := b.connect(ctx, h.RelayURL, h.Client, h.Worker, h.Bounds); err != nil {
			reply = connectReply{Error: err.Error()}
		}
		_ = json.NewEncoder(conn).Encode(reply)
	}
}

func (b *Bridge) serveHost(conn net.Conn, r *bufio.Reader, agent bool) {
	host := &bridgeHost{conn: conn, enc: json.NewEncoder(conn), helloed: make(chan struct{})}
	b.mu.Lock()
	slot := &b.host
	if agent {
		slot = &b.agentHost
	}
	old := *slot
	*slot = host
	// The agent browser keeps its windows while its extension reconnects (its
	// host restarted, or Mewla did): they stay listed for a moment, and go if
	// it does not list them again. A host that takes over from one not yet
	// seen gone starts that moment as well.
	var gone []string
	if agent && old != nil {
		gone = b.orphanOpenLocked()
	}
	grace := b.hostGrace
	b.mu.Unlock()
	if old != nil {
		old.conn.Close() // a newer Chrome profile or window took over
	}
	if !agent {
		// The person's Chrome has the extension: kept for when its folder
		// can't be read and Chrome is closed (mewlaExtensionConnectedLocked).
		if err := os.WriteFile(filepath.Join(b.dir, connectedMarker), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600); err != nil {
			logger.Warn("couldn't note the connected extension", applog.Err(err))
		}
	}
	b.dropUnlistedLater(gone, grace)
	defer func() {
		b.mu.Lock()
		current := *slot == host
		if current {
			*slot = nil
		}
		var gone []string
		if agent && current {
			gone = b.orphanOpenLocked()
		}
		grace := b.hostGrace
		b.mu.Unlock()
		b.dropUnlistedLater(gone, grace)
		b.failAll(host, "Chrome closed the Mewla extension")
	}()
	dec := json.NewDecoder(r)
	for {
		var m hostMessage
		if err := dec.Decode(&m); err != nil {
			return
		}
		switch m.Type {
		case "hello", "pong":
			b.mu.Lock()
			host.version = m.Version
			b.mu.Unlock()
			if m.Type == "hello" {
				if agent {
					_ = host.send(hostMessage{Type: "role", Agent: true})
					b.takeBack(host, m.Windows)
				}
				host.helloOnce.Do(func() { close(host.helloed) })
				b.askToReload(host, m.Version)
			}
		case "reflowed":
			b.reflowReply(m)
		case "page":
			b.pageHost(m)
		case "pin":
			go b.pin(host, m)
		case "input":
			b.mu.Lock()
			hear := b.inputProblem
			b.mu.Unlock()
			if hear != nil {
				hear(m.ID, m.Message)
			}
		case "note":
			b.addNote(m.Worker, m.Message)
		case "rejoined":
			b.mu.Lock()
			ch := b.waiting[m.ID]
			b.mu.Unlock()
			if ch != nil {
				select {
				case ch <- m:
				default:
				}
			}
		case "connected", "error", "closed":
			if m.Type != "connected" {
				b.release(m.ID)
				b.forgetWindow(m.ID)
			}
			if agent && m.Type != "connected" {
				b.mu.Lock()
				_, was := b.open[m.ID]
				delete(b.open, m.ID)
				b.mu.Unlock()
				if was && b.Agent != nil && b.Agent.Closed != nil {
					b.Agent.Closed(m.ID)
				}
			}
			b.mu.Lock()
			ch := b.waiting[m.ID]
			b.mu.Unlock()
			if ch != nil {
				if m.Type == "closed" && m.Message == "" {
					m.Message = m.Reason // a window that closed while opening says why here
				}
				select {
				case ch <- m:
				default:
				}
			}
		}
	}
}

// agentHostGrace is how long the agent browser's windows stay listed after its
// extension went away, for it to come back and list them again.
const agentHostGrace = 20 * time.Second

// dropUnlisted takes off the list the windows of a gone agent host that no
// host listed again since.
func (b *Bridge) dropUnlisted(ids []string) {
	b.mu.Lock()
	var gone []string
	for _, id := range ids {
		if _, open := b.open[id]; open && !b.relisted[id] {
			delete(b.open, id)
			gone = append(gone, id)
		}
		delete(b.relisted, id)
	}
	b.mu.Unlock()
	if b.Agent != nil && b.Agent.Closed != nil {
		for _, id := range gone {
			b.Agent.Closed(id)
		}
	}
}

// orphanOpenLocked is every open agent window, none of them listed again yet.
func (b *Bridge) orphanOpenLocked() []string {
	var ids []string
	for id := range b.open {
		ids = append(ids, id)
		delete(b.relisted, id)
	}
	return ids
}

// dropUnlistedLater takes ids off the list after the grace unless a host
// listed them again by then.
func (b *Bridge) dropUnlistedLater(ids []string, grace time.Duration) {
	if len(ids) > 0 {
		time.AfterFunc(grace, func() { b.dropUnlisted(ids) })
	}
}

// takeBack lists again the windows the agent browser kept open while Mewla
// restarted, so they are in Screen under their Workers as before, and each is
// its Worker's again: the Worker's next tools take it back (rejoin), and its
// tools going keep it for them (WindowsOf). 12-13: only the list came back, so
// after every restart a Worker's next tools opened a new, empty window over its
// page, and Screen showed that one.
func (b *Bridge) takeBack(host *bridgeHost, windows []openWindow) {
	// listed: windows this hello lists; a Worker with more than one gets the last it lists, its newest.
	listed := map[string]bool{}
	for _, w := range windows {
		listed[w.ID] = true
	}
	for _, w := range windows {
		if w.ID == "" {
			continue
		}
		b.mu.Lock()
		_, known := b.open[w.ID]
		if !known {
			b.open[w.ID] = w.Worker
		}
		if b.relisted == nil {
			b.relisted = map[string]bool{}
		}
		b.relisted[w.ID] = true
		b.mu.Unlock()
		if !known && b.Agent != nil && b.Agent.Opened != nil {
			if err := b.Agent.Opened(w.Worker, w.ID); err != nil {
				b.mu.Lock()
				delete(b.open, w.ID)
				b.mu.Unlock()
				_ = host.send(hostMessage{Type: "disconnect", ID: w.ID})
				continue
			}
		}
		if w.Worker != "" {
			b.mu.Lock()
			if b.windows == nil {
				b.windows = map[string]string{}
			}
			// A window this daemon opened for the Worker since stays its own.
			if had := b.windows[w.Worker]; had == "" || listed[had] {
				b.windows[w.Worker] = w.ID
			}
			b.mu.Unlock()
		}
		// The page its agent pinned stays pinned: this daemon lays the window out for it again.
		if w.Pin != nil && b.Pin != nil {
			go func(id string, size WindowBounds) {
				if err := b.Pin(id, size.Width, size.Height); err != nil {
					logger.Warn("couldn't lay a window out for its agent's page again", slog.String("window", id), applog.Err(err))
				}
			}(w.ID, *w.Pin)
		}
	}
}

// pin answers an extension's pin: its agent pinned a window's page to a size
// (Bridge.Pin), with why it cannot be when it cannot.
func (b *Bridge) pin(host *bridgeHost, m hostMessage) {
	reply := hostMessage{Type: "pinned", ID: m.ID, Req: m.Req}
	if b.Pin != nil && m.Bounds != nil {
		if err := b.Pin(m.ID, m.Bounds.Width, m.Bounds.Height); err != nil {
			reply.Message = err.Error()
		}
	}
	_ = host.send(reply)
}

// askToReload tells an extension that runs an older version than the one this daemon carries to
// reload itself. With the unpacked install the files on disk are already the new ones, so the reload
// is the update; with the store install the store updates the extension and a reload changes
// nothing, which is why each running version is asked once per daemon, and the extension reloads
// only for a version newer than its own. An extension that sent no version is older than any.
func (b *Bridge) askToReload(host *bridgeHost, running string) {
	b.mu.Lock()
	bundled := b.bundled
	if bundled == "" {
		bundled = BundledExtensionVersion()
	}
	if !versionOlder(running, bundled) || b.reloadAsked[running] {
		b.mu.Unlock()
		return
	}
	if b.reloadAsked == nil {
		b.reloadAsked = map[string]bool{}
	}
	b.reloadAsked[running] = true
	b.mu.Unlock()
	_ = host.send(hostMessage{Type: "reload", Version: bundled})
}

// BundledExtensionVersion is the version of the extension files this daemon carries.
func BundledExtensionVersion() string {
	raw, err := extensionFiles.ReadFile("extension/manifest.json")
	if err != nil {
		return ""
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(raw, &manifest) != nil {
		return ""
	}
	return manifest.Version
}

// versionOlder says whether running is an older dotted version than bundled. An empty running
// version (an extension too old to say) is older than any; one that does not parse is left alone.
func versionOlder(running, bundled string) bool {
	want, ok := parseVersion(bundled)
	if !ok {
		return false
	}
	if running == "" {
		return true
	}
	have, ok := parseVersion(running)
	if !ok {
		return false
	}
	for i := 0; i < len(want) || i < len(have); i++ {
		var a, c int
		if i < len(have) {
			a = have[i]
		}
		if i < len(want) {
			c = want[i]
		}
		if a != c {
			return a < c
		}
	}
	return false
}

func parseVersion(v string) ([]int, bool) {
	parts := strings.Split(v, ".")
	out := make([]int, 0, len(parts))
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, len(out) > 0
}

// release lets go of a window's hold on the agent display.
func (b *Bridge) release(id string) {
	b.mu.Lock()
	release := b.releases[id]
	delete(b.releases, id)
	delete(b.slots, id)
	b.mu.Unlock()
	if release != nil {
		release()
	}
}

func (b *Bridge) failAll(host *bridgeHost, why string) {
	b.mu.Lock()
	ids := make([]string, 0, len(b.releases))
	for id := range b.releases {
		ids = append(ids, id)
	}
	b.mu.Unlock()
	for _, id := range ids {
		b.release(id)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, ch := range b.waiting {
		if b.waitingOn[id] != host {
			continue // another host's (the person's Chrome and the agent browser come and go apart)
		}
		select {
		case ch <- hostMessage{Type: "error", ID: id, Message: why, gone: true}:
		default:
		}
	}
}

// validRelayURL accepts only the browser tools' own relay on this computer.
func validRelayURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "ws" {
		return errors.New("not a local relay address")
	}
	host := u.Hostname()
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return errors.New("the relay must be on this computer")
	}
	if _, err := strconv.Atoi(u.Port()); err != nil || !strings.HasPrefix(u.Path, "/extension/") {
		return errors.New("not the browser tools' relay address")
	}
	return nil
}

// Connect asks the extension to open an agent window and connect it to the
// browser tools' relay, and returns when it has, or says why it couldn't.
func (b *Bridge) Connect(ctx context.Context, relayURL, client string, bounds *WindowBounds) error {
	return b.connect(ctx, relayURL, client, "", bounds)
}

func (b *Bridge) connect(ctx context.Context, relayURL, client, worker string, bounds *WindowBounds) error {
	if err := validRelayURL(relayURL); err != nil {
		return err
	}
	agent := b.Agent != nil && b.Agent.On != nil && b.Agent.On()
	if agent {
		// The agent browser starts when the first agent asks for it.
		if b.Agent.Ensure != nil {
			if err := b.Agent.Ensure(ctx); err != nil {
				return fmt.Errorf("the agent browser could not start: %w", err)
			}
		}
		for !b.HasAgentHost() {
			select {
			case <-ctx.Done():
				return errors.New("the agent browser started but its Mewla extension did not connect")
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	// The host asked can go away before it answers and another take its place: the agent browser's extension, which
	// Chrome starts from its profile, is reloaded as the daemon loads it (12-09: the first browser call after the agent
	// browser started failed with "Chrome closed the Mewla extension"), or reloads itself for a newer version. The
	// connect is then asked of the one that took its place. Only a host that went away is asked again of another, so
	// no window is opened twice.
	var gone *bridgeHost
	for tries := 0; ; tries++ {
		host := b.hostOtherThan(ctx, agent, gone)
		if host == nil {
			if gone != nil {
				return errors.New("the extension couldn't open the agent's window: Chrome closed the Mewla extension")
			}
			return ErrNoExtensionHost
		}
		wentAway, err := b.connectTo(ctx, host, agent, relayURL, client, worker, bounds)
		if !wentAway || tries >= maxHostSwaps {
			return err
		}
		logger.Info("the Mewla extension went away before it answered a connect, asking the one that takes its place", "worker", worker, "agent", agent, applog.Err(err))
		gone = host
	}
}

// maxHostSwaps is how many times one connect is asked again of a host that took the place of one that went away.
const maxHostSwaps = 2

// hostSwapWait is how long a connect waits for a host to take the place of one that went away under it (a reloaded
// extension is back in well under a second).
var hostSwapWait = 5 * time.Second

// hostOtherThan is the connected host (the agent browser's, or the person's Chrome's), when it is not gone; with gone
// set, it waits up to hostSwapWait for another.
func (b *Bridge) hostOtherThan(ctx context.Context, agent bool, gone *bridgeHost) *bridgeHost {
	deadline := time.Now().Add(hostSwapWait)
	for {
		b.mu.Lock()
		host := b.host
		if agent {
			host = b.agentHost
		}
		b.mu.Unlock()
		if host != nil && host != gone {
			return host
		}
		if gone == nil || time.Now().After(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// connectTo asks host for the window; wentAway says host went away before it answered.
func (b *Bridge) connectTo(ctx context.Context, host *bridgeHost, agent bool, relayURL, client, worker string, bounds *WindowBounds) (wentAway bool, err error) {
	// Which window is the Worker's, and whether the extension can give it back, is known once its hello is in.
	host.waitHello(ctx)
	b.mu.Lock()
	old := b.windows[worker]
	b.mu.Unlock()
	// A Worker's new tools (its agent restarted them) take back the window its old ones kept, tabs and all, where
	// it is; an extension that can't, or has no such window, opens a new one as for any tools.
	if worker != "" && old != "" && b.rejoin(ctx, host, old, relayURL, client, worker) {
		return false, nil
	}
	b.mu.Lock()
	b.nextID++
	id := fmt.Sprintf("c%s-%d", b.run, b.nextID)
	ch := make(chan hostMessage, 1)
	b.waiting[id] = ch
	b.waitingOn[id] = host
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.waiting, id)
		delete(b.waitingOn, id)
		b.mu.Unlock()
	}()
	// placed: a Worker's window that has its place on the agent display.
	placed := false
	if agent {
		// The window fills the Worker's monitor on the agent screen.
		name := worker
		if name == "" {
			name = "window:" + id
		}
		if b.Agent.Monitor == nil {
			return false, errors.New("the agent screen has no monitor for this window")
		}
		cell, err := b.Agent.Monitor(ctx, name)
		if err != nil {
			return false, fmt.Errorf("the agent screen has no monitor for this window: %w", err)
		}
		bounds = &cell
	} else if bounds == nil && b.Display != nil {
		if got, release, err := b.Display(id, worker); err == nil {
			b.mu.Lock()
			b.releases[id] = release
			cell := cellOf(got, b.takeSlotLocked(id))
			b.mu.Unlock()
			bounds = &cell
			placed = worker != ""
		}
	}
	label := ""
	if worker != "" {
		label = worker
		if b.WorkerName != nil {
			if name := strings.TrimSpace(b.WorkerName(worker)); name != "" {
				label = name
			}
		}
	}
	if err := host.send(hostMessage{Type: "connect", ID: id, RelayURL: relayURL, Client: client, Label: label, Bounds: bounds, Worker: worker, Pins: b.Pin != nil && bounds != nil}); err != nil {
		b.release(id)
		return true, fmt.Errorf("couldn't reach the extension: %w", err)
	}
	select {
	case m := <-ch:
		if m.Type != "connected" {
			b.release(id)
			return m.gone, fmt.Errorf("the extension couldn't open the agent's window: %s", m.Message)
		}
		if placed && b.Placed != nil {
			b.Placed(id, worker, *bounds)
		}
		if worker != "" {
			b.mu.Lock()
			if b.windows == nil {
				b.windows = map[string]string{}
			}
			b.windows[worker] = id
			b.mu.Unlock()
		}
		if agent {
			b.mu.Lock()
			b.open[id] = worker
			b.mu.Unlock()
			if b.Agent.Opened != nil {
				if err := b.Agent.Opened(worker, id); err != nil {
					b.mu.Lock()
					delete(b.open, id)
					b.mu.Unlock()
					_ = host.send(hostMessage{Type: "disconnect", ID: id})
					return false, fmt.Errorf("the agent's window could not be shown in Screen: %w", err)
				}
			}
		}
		return false, nil
	case <-ctx.Done():
		_ = host.send(hostMessage{Type: "disconnect", ID: id})
		b.release(id)
		return false, errors.New("the extension didn't answer in time")
	}
}

// rejoinVersion is the first extension version whose windows a Worker's new tools can take back.
const rejoinVersion = "0.4.7"

// rejoinWait bounds a rejoin: the extension opens one relay connection for it.
var rejoinWait = 15 * time.Second

// rejoin asks the extension to connect the Worker's kept window (id) to new tools' relay, and says whether it did.
// Nothing about the window changes in the daemon: it is the same window, under the same id, in the same place.
func (b *Bridge) rejoin(ctx context.Context, host *bridgeHost, id, relayURL, client, worker string) bool {
	b.mu.Lock()
	if versionOlder(host.version, rejoinVersion) || b.waiting[id] != nil {
		b.mu.Unlock()
		return false
	}
	ch := make(chan hostMessage, 1)
	b.waiting[id] = ch
	b.waitingOn[id] = host
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.waiting, id)
		delete(b.waitingOn, id)
		b.mu.Unlock()
	}()
	if err := host.send(hostMessage{Type: "rejoin", ID: id, RelayURL: relayURL, Client: client, Worker: worker, Pins: b.Pin != nil}); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, rejoinWait)
	defer cancel()
	select {
	case m := <-ch:
		if m.Type == "rejoined" && m.Message == "" {
			logger.Info("a Worker's new browser tools took back its window", "worker", worker, "window", id)
			return true
		}
		logger.Info("a Worker's new browser tools open a new window", "worker", worker, "why", m.Message+m.Reason)
		return false
	case <-ctx.Done():
		return false
	}
}

// WindowsOf is the Worker's window, by its connection id (none, or the one).
func (b *Bridge) WindowsOf(worker string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if id := b.windows[worker]; id != "" {
		return []string{id}
	}
	return nil
}

// forgetWindow drops a closed window as its Worker's.
func (b *Bridge) forgetWindow(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for worker, w := range b.windows {
		if w == id {
			delete(b.windows, worker)
		}
	}
}

// ConnectViaBridge is the connect role's side: ask the daemon.
func ConnectViaBridge(dir, relayURL, client string) error {
	return ConnectViaBridgeFor(dir, relayURL, client, "")
}

// ConnectViaBridgeFor is ConnectViaBridge for a Worker, whose name labels the
// tab group its tabs are in.
func ConnectViaBridgeFor(dir, relayURL, client, worker string) error {
	conn, err := net.DialTimeout("unix", bridgeSocket(dir), 3*time.Second)
	if err != nil {
		return errors.New("Mewla isn't running on this computer")
	}
	defer conn.Close()
	if err := json.NewEncoder(conn).Encode(hello{Role: "connect", RelayURL: relayURL, Client: client, Worker: worker}); err != nil {
		return err
	}
	_ = conn.SetReadDeadline(time.Now().Add(connectTimeout + 5*time.Second))
	var reply connectReply
	if err := json.NewDecoder(conn).Decode(&reply); err != nil {
		return fmt.Errorf("Mewla didn't answer: %w", err)
	}
	if !reply.OK {
		return errors.New(reply.Error)
	}
	return nil
}

// DialBridgeHost is the host role's side: a connection to the daemon, already
// introduced as the extension's host.
func DialBridgeHost(dir string, agent bool) (net.Conn, error) {
	conn, err := net.DialTimeout("unix", bridgeSocket(dir), 3*time.Second)
	if err != nil {
		return nil, errors.New("Mewla isn't running on this computer")
	}
	if err := json.NewEncoder(conn).Encode(hello{Role: "host", Agent: agent}); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// takeSlotLocked is the lowest place on the display no open window has.
func (b *Bridge) takeSlotLocked(id string) int {
	if b.slots == nil {
		b.slots = map[string]int{}
	}
	taken := map[int]bool{}
	for _, slot := range b.slots {
		taken[slot] = true
	}
	slot := 0
	for taken[slot] {
		slot++
	}
	b.slots[id] = slot
	return slot
}

// cellOf is one quarter of the agent display: where the slot's window goes.
func cellOf(display WindowBounds, slot int) WindowBounds {
	w, h := display.Width/2, display.Height/2
	i := slot % 4
	return WindowBounds{Left: display.Left + (i%2)*w, Top: display.Top + (i/2)*h, Width: w, Height: h}
}
