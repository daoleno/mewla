package screen

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/screencast"
	"github.com/daoleno/mewla/daemon/vdisplay"
)

// AgentWindows are the Workers' browser windows on a Mac's agent display, as
// Screen lists them: the same contract as Linux's agent screen (vdisplay), one
// entry per Worker, so the app's list, its live view, Hold, Stop and the Work
// card's Screen button work the same on both. The window is the extension's,
// in the person's own Chrome; the bridge places it in a quarter of the agent
// display and says so (Opened), and the extension's closed report takes it off
// (Closed). The person's view is that quarter of the display, and what they do
// there reaches that window only, without the pointer or the app in front.
//
// A window lasts as long as its Worker's Session (SetAlive), not its turn: a
// page it left for the person (a sign-in) waits for them. It closes when the
// Worker closes, when the person closes it, or after IdleClose nobody used it.
type AgentWindows struct {
	viewer agentDisplayViewer

	mu      sync.Mutex
	windows map[string]*agentWindow // by the bridge's connection id
	owners  map[string]*windowOwner // by Worker, while it has a window
	// halted are the Workers the person stopped: a Stop outlives the window
	// (a new one does not lift it) and lasts until resumed or the Worker's
	// Session closes.
	halted map[string]bool
	seq    uint64
	alive  func(worker string) bool
	names  func(worker string) string
	closer func(key string)
	// page sends the person's input to a window's page through its browser
	// (the extension); without it, or for an older one, input goes in the
	// background through the window server, which Chrome may not take.
	page func(key string, in PageInput) error
	// reflow lays a window out for a phone through its browser: its page
	// takes content (global points), zoomed by zoom; zoom 0 puts it back.
	// It answers where the page is and its host.
	reflow func(key string, content image.Rectangle, zoom float64) (image.Rectangle, string, error)
	// pinAside sets a pinned page size aside (SetPinAside); resting says whose turn is over (SetResting).
	pinAside func(key string, on bool) error
	resting  func(worker string) bool
	// viewing keeps the display on for one view until ctx ends, except while
	// the computer is locked, and tells obs the lock (Service.holdWhileViewing).
	viewing func(ctx context.Context, obs *Observer)
	// keep keeps a window open after its agent's tools let go (a page left
	// for the person), by the bridge's key; personDone wakes a live Worker
	// whose left page the person is done with; front brings a window onto
	// the person's screen at content (agentwindows_handoff.go).
	keep       func(key string, on bool)
	personDone func(worker, what string)
	front      func(key string, content image.Rectangle) (image.Rectangle, string, error)

	idleAfter  time.Duration
	idleClosed func(worker, name, why string)
	stop       chan struct{}
	// closed are the Workers whose windows Mewla closed, for their next
	// browser call to hear.
	closed map[string]windowsClosed
	// shapeOwner is the Worker whose window the agent display took the shape
	// of a view for (agentDisplayShaper): one at a time, the newest.
	shapeOwner string
	// settleQuiet is how long the person leaves a left page alone before its agent is woken (vdisplay.PageSettleQuiet
	// when zero; shorter in tests).
	settleQuiet time.Duration
	// awayKeep is how long a view whose app went away keeps its layout (vdisplay.AwayKeep when zero; shorter in tests).
	awayKeep time.Duration

	now func() time.Time
}

// agentDisplayShaper is an agent display that can take the shape of a
// person's view (a Mac's: agentdisplay_darwin.go), as the Mac's own screen
// does for a phone.
type agentDisplayShaper interface {
	// ShapeAgentDisplay gives the display w x h points (zero: its own shape
	// again) and answers where it is now.
	ShapeAgentDisplay(w, h int) (image.Rectangle, error)
	// AgentDisplayBounds is where the display is now, and a number that
	// changes each time it takes another shape.
	AgentDisplayBounds() (image.Rectangle, uint64, bool)
}

// agentDisplayViewer is a backend that can show the person a part of its agent
// display and pass their input to the window there.
type agentDisplayViewer interface {
	// ViewAgentDisplay starts a capture of the whole agent display, holding the
	// display (under key) until release, and says where it is in global points.
	// The session's input methods (appClicker, appKeyer, ...) reach one app.
	ViewAgentDisplay(ctx context.Context, key string) (session Session, bounds image.Rectangle, release func(), err error)
	// AgentWindowAt is the front browser window on rect of the agent display,
	// with its app's pid, or false when none lies there.
	AgentWindowAt(rect image.Rectangle) (pid int, window AppWindow, ok bool)
	// FocusWindow makes window its app's key window without raising it or
	// touching the app the person is in, so keys sent to the app reach it.
	FocusWindow(pid int, window AppWindow) error
	// WindowPlace is where the browser window given rect really is: macOS
	// keeps a window below a display's menu bar, so one placed at the top of
	// the display sits lower than asked. False when none of rect's size lies
	// on it.
	WindowPlace(rect image.Rectangle) (image.Rectangle, bool)
}

// appScroller is a session that can scroll in one app's window behind others.
type appScroller interface {
	ScrollTo(pid int, window AppWindow, x, y, dx, dy int) error
}

// windowLeaver is an agent display that can say which windows lie over an
// agent's browser window without being part of it (leaveOut).
type windowLeaver interface {
	// LeaveOut is what a view of the browser window at place (global points,
	// where it really is) leaves out of its picture; others are where other
	// agents' windows were put.
	LeaveOut(place image.Rectangle, others []image.Rectangle) []uint32
}

// frontReacher is an agent display whose views can reach a window in front of
// the agent's page: a tap goes to what lies under it there, not to the page.
type frontReacher interface {
	// TapTarget is what a tap at p (global points) on a view of the window
	// at place reaches (tapTarget); leftOut are the windows its picture
	// leaves out.
	TapTarget(place image.Rectangle, others []image.Rectangle, leftOut []uint32, p image.Point) (windowInfo, tapRoute)
	// OnScreen says whether a window is still on the screen.
	OnScreen(id uint32) bool
	// PressInFront presses, by Accessibility, the control at p in window w when
	// it is a sheet's or a system prompt's (a background click reaches
	// neither): a button is pressed, a row chosen. False when nothing there
	// was pressed, for a background click to try.
	PressInFront(w windowInfo, p image.Point) (string, bool)
}

// pageFinder is an agent display that can say where a browser window's page
// lies in it, below the window's tabs, toolbar and infobars.
type pageFinder interface {
	// PageArea is the page's area (global points) of the browser window at
	// place; false when it cannot be told.
	PageArea(place image.Rectangle) (image.Rectangle, bool)
}

// windowArounder is an agent display that can find the browser window around
// a page laid out for the phone.
type windowArounder interface {
	// WindowAround is the browser window holding the page at content (global
	// points): as wide, its bottom the page's. False when none is there.
	WindowAround(content image.Rectangle) (image.Rectangle, bool)
}

// pictureExcluder is a capture that can leave windows out of its picture from
// now on: the windows behind them show instead.
type pictureExcluder interface {
	Exclude(windows []uint32) error
}

// leaveOut is what a view of the agent's browser window at place leaves out
// of its picture, from the windows on the screen (front to back): every window
// in front of it, over it, that is an app's (the person's Finder or Mewla, an
// app an agent parked on the display: app says which pids are apps), and
// another browser window of its size or at one of others (another agent's
// window, as its own or as laid out for the phone). The browser's
// own windows over it (a popup, a sign-in, its passkey dialog) and the
// system's sheets (an open or save panel, the system's passkey sheet) stay:
// they belong to the page. Nil when the window is not found.
func leaveOut(onScreen []windowInfo, place image.Rectangle, others []image.Rectangle, browser, app func(pid int) bool) []uint32 {
	own := -1
	for i, w := range onScreen {
		if w.Layer == 0 && w.OnScreen && w.Bounds == place && browser(w.PID) {
			own = i
			break
		}
	}
	if own < 0 {
		return nil
	}
	var out []uint32
	for _, w := range onScreen[:own] {
		if !w.OnScreen || w.ID == 0 || !w.Bounds.Overlaps(place) {
			continue
		}
		if browser(w.PID) {
			if w.Layer == 0 && (sameSize(w.Bounds, place) || slices.ContainsFunc(others, func(r image.Rectangle) bool { return near(w.Bounds, r) })) {
				out = append(out, w.ID)
			}
			continue
		}
		if app(w.PID) {
			out = append(out, w.ID)
		}
	}
	return out
}

// tapRoute is how a tap reaches what lies under it in a view of an agent's
// window.
type tapRoute int

const (
	// tapPage: the agent's page, through its browser.
	tapPage tapRoute = iota
	// tapFront: a window in front of the page (the browser's popup or
	// dialog, a sheet on the window, a system prompt): Accessibility presses
	// what lies there, or a background click reaches the window.
	tapFront
	// tapAtTheMac: a prompt only the Mac itself answers (Touch ID).
	tapAtTheMac
)

// touchIDNote is said on a view while a tap lands on Touch ID's prompt.
const touchIDNote = "This asks for Touch ID: answer it at the Mac"

// tapTarget is what a tap at p (global points) on a view of the agent's
// window at place reaches, from the windows on the screen (front to back):
// the front window at p that the picture shows, when it lies in front of the
// agent's own window, or the page. What the picture leaves out (leaveOut: an
// app's window, another agent's) is judged here again, not taken from the
// picture's last change, so the person's own app never gets a tap that came
// over the picture before the window left it. The agent's own window is the
// back-most browser window at place: a window its page opens is put at the
// same place, in front of it (12-01: the owner's GitHub passkey prompt took
// no tap, which went to the page under it).
func tapTarget(onScreen []windowInfo, place image.Rectangle, others []image.Rectangle, leftOut []uint32, p image.Point, browser, app func(pid int) bool) (windowInfo, tapRoute) {
	own := -1
	for i, w := range onScreen {
		if w.Layer == 0 && w.OnScreen && w.Bounds == place && browser(w.PID) {
			own = i
		}
	}
	if own < 0 {
		return windowInfo{}, tapPage
	}
	for _, w := range onScreen[:own] {
		if !w.OnScreen || w.ID == 0 || w.PID <= 0 || !p.In(w.Bounds) || slices.Contains(leftOut, w.ID) {
			continue
		}
		if w.Layer == 24 || w.Layer == 25 || w.Layer >= 1000 {
			continue // the menu bar and what sits on it, the cursor
		}
		if browser(w.PID) {
			if w.Layer == 0 && w.Bounds != place && (sameSize(w.Bounds, place) || slices.ContainsFunc(others, func(r image.Rectangle) bool { return near(w.Bounds, r) })) {
				continue // another agent's window
			}
		} else if app(w.PID) {
			continue // the person's app, or one parked on the display
		}
		if w.Name == "coreautha" {
			return w, tapAtTheMac
		}
		return w, tapFront
	}
	return onScreen[own], tapPage
}

// sameSize says whether two windows are of one size, within a few points.
func sameSize(a, b image.Rectangle) bool {
	return abs(a.Dx()-b.Dx()) <= 4 && abs(a.Dy()-b.Dy()) <= 4
}

// near says whether a window is at r, within a few points (macOS keeps a
// window below the menu bar, lower than it was put).
func near(w, r image.Rectangle) bool {
	return sameSize(w, r) && abs(w.Min.X-r.Min.X) <= 4 && w.Min.Y >= r.Min.Y-4 && w.Min.Y-r.Min.Y <= macMenuBar+4
}

// windowAround is the front browser window on the agent display holding the
// page at content: as wide (a Mac's Chrome draws nothing beside its page),
// its bottom the page's, its top above it.
func windowAround(onScreen []windowInfo, display, content image.Rectangle, browser func(pid int) bool) (image.Rectangle, bool) {
	for _, w := range onScreen {
		if w.Layer != 0 || !w.OnScreen || w.PID <= 0 || !w.Bounds.In(display) {
			continue
		}
		if abs(w.Bounds.Min.X-content.Min.X) > 4 || abs(w.Bounds.Max.X-content.Max.X) > 4 || abs(w.Bounds.Max.Y-content.Max.Y) > 4 || w.Bounds.Min.Y > content.Min.Y {
			continue
		}
		if browser(w.PID) {
			return w.Bounds, true
		}
	}
	return image.Rectangle{}, false
}

type agentWindow struct {
	key, worker string
	rect        image.Rectangle // global points
	seq         uint64          // the order windows opened in
}

// windowOwner is one Worker's say over its windows, as a vdisplay monitor's.
type windowOwner struct {
	used    time.Time // the agent's last browser call, or when a window opened
	last    time.Time // the person's last input
	seen    time.Time // when the person last closed a view
	viewers int
	acting  int  // browser calls that are running
	told    bool // the agent heard that the person sees its window
	during  bool // the person's input landed while a call ran
	input   vdisplay.Input
	gone    chan struct{} // closed when its last window goes
	// problem is why the person's input cannot reach the window's page now
	// ("" when it can); troubles are the views that hear it change.
	problem   string
	troubles  map[int]func(string)
	nextTrack int
	// fit is the window laid out for the person's view (zero when it is
	// not), by the view fitter; fits are the views that hear it change.
	// relaid: the agent has yet to hear that its window was laid out for the
	// person's view, or put back.
	fit    windowFit
	fitter int
	relaid bool
	fits   map[int]func(vdisplay.Reflow)
	// asked is each open view's last layout, for the next to take over when
	// the fitter goes; fitMu runs one layout at a time, whichever view asks.
	asked   map[int]viewShape
	nextFit int
	fitMu   sync.Mutex
	// left: the agent left its page for the person (Leave), as leftWhat;
	// handoff: its Worker ended since and the window is the person's, its
	// page's host page (agentwindows_handoff.go).
	left     bool
	leftWhat string
	handoff  bool
	page     string
	// front: the person brought the window onto their own screen (Front),
	// until they put it back (Back).
	front bool
	// settle wakes the agent that left the page once the person's use of it
	// settles (vdisplay.Settle).
	settle vdisplay.Settle
	// pin is the page size the agent pinned the page of its window pinKey to
	// (Pin), zero when it did not: a view lays the window out for that page.
	pin image.Point
	// aside: that size gave way to the person's view (pinHolds); asideRefused:
	// the extension is too old for that. parting: a view takes the page's last
	// picture (Viewer.Parting).
	aside        bool
	asideRefused bool
	parting      bool
	pinKey       string
}

// A window laid out for a person's view on a Mac's agent display: the display
// takes the view's shape (vdisplay.ViewShape) with room above the page for the
// menu bar and the window's own tabs and toolbar, and the window fills it,
// zoomed so that the page is as wide as the view (vdisplay.PageZoom).
const (
	macMenuBar = 30
	// macReflowChrome is room left above the page for the window's tabs,
	// toolbar and an infobar.
	macReflowChrome = 160
	// macMinReflowWidth is the narrowest window Chrome makes on a Mac.
	macMinReflowWidth = 500
	// macMaxShapePixels is the most pixels a page laid out for a view takes:
	// what a capture of the 1600x1000 agent display pays, and some.
	macMaxShapePixels = 2_400_000
	// macMaxShape is the most either side of the agent display grows to (agentDisplayMaxPixels on a Mac).
	macMaxShape = 3200
)

// macPinRefusal says why an agent cannot pin its page to width x height
// points on a Mac's agent display, or nil when it can.
func macPinRefusal(width, height int) error {
	maxH := macMaxShape - macMenuBar - macReflowChrome
	if width <= macMaxShape && height <= maxH && width*height <= macMaxShapePixels {
		return nil
	}
	return fmt.Errorf("a page of %dx%d does not fit this browser window: the person watches it in Mewla's Screen and sees the whole page, which here is at most %dx%d points and %d of them. Use a size within that (1280x800 or 1440x900 for a desktop, 390x844 for a phone), or test a larger page in a headless browser of your own (a Playwright script with its own viewport)", width, height, macMaxShape, maxH, macMaxShapePixels)
}

// macShape is the page's size in points, and the agent display's, for a
// person's view of width x height points. ok is false for a view too small to
// lay a page out for.
func macShape(width, height int) (page, display image.Point, ok bool) {
	w, h, ok := vdisplay.ViewShape(width, height, macMinReflowWidth, macMaxShape, macMaxShape-macMenuBar-macReflowChrome, macMaxShapePixels)
	if !ok {
		return image.Point{}, image.Point{}, false
	}
	return image.Pt(w, h), image.Pt(w, h+macMenuBar+macReflowChrome), true
}

// windowFit is a window laid out for a phone: its page's place (global
// points), the page's zoom and host, and which window it is.
type windowFit struct {
	key     string
	content image.Rectangle
	zoom    float64
	host    string
	// front: the window is on the person's own screen (Front), not laid out
	// for a view: the view shows its place on the agent display.
	front bool
	// page, for a window laid out for the page its agent pinned (Pin): that
	// page's area at the top left of content, which the view shows.
	page image.Rectangle
}

// shown is what a view shows of a window laid out for it: its page.
func (f windowFit) shown() image.Rectangle {
	if !f.page.Empty() {
		return f.page
	}
	return f.content
}

type windowsClosed struct {
	at  time.Time
	why string
}

var (
	errWindowHalted = errors.New("The person stopped you from using the browser. Do not ask for it again; tell them what is done and what is left.")
	errNoWindow     = errors.New("This agent has no browser window on the agent display")
	errWindowClosed = errors.New("The browser window closed")
)

// newAgentWindows makes the registry for a backend with an agent display.
func newAgentWindows(viewer agentDisplayViewer) *AgentWindows {
	return &AgentWindows{viewer: viewer, windows: map[string]*agentWindow{}, owners: map[string]*windowOwner{}, halted: map[string]bool{}, closed: map[string]windowsClosed{}, now: time.Now}
}

// AgentWindows is the registry of agents' browser windows on this computer's
// agent display, or nil when it has none (Linux has its agent screen instead).
// The Service keeps one; every call returns it.
func (s *Service) AgentWindows() *AgentWindows {
	viewer, ok := s.backend.(agentDisplayViewer)
	if !ok {
		return nil
	}
	if parker, isParker := s.backend.(appParker); isParker && !parker.AgentDisplayAvailable() {
		return nil
	}
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	if s.agentWindows == nil {
		s.agentWindows = newAgentWindows(viewer)
		// A person looking at a window an agent left (a sign-in, long after the
		// agent's turn) keeps the display on, as on the Mac's own screen: a
		// sleeping display or a lock leaves the page unpainted.
		s.agentWindows.viewing = s.holdWhileViewing
	}
	return s.agentWindows
}

// Capability says why agents have no browser window here, or nil.
func (a *AgentWindows) Capability() error { return nil }

// SetAlive tells which Workers are still open; a closed Worker's windows close.
func (a *AgentWindows) SetAlive(alive func(worker string) bool) {
	a.mu.Lock()
	a.alive = alive
	a.mu.Unlock()
}

// SetNames tells the Workers' names, for Screen's list.
func (a *AgentWindows) SetNames(names func(worker string) string) {
	a.mu.Lock()
	a.names = names
	a.mu.Unlock()
}

// SetCloser is how a window is closed: the bridge asks the extension.
func (a *AgentWindows) SetCloser(closer func(key string)) {
	a.mu.Lock()
	a.closer = closer
	a.mu.Unlock()
}

// SetPageInput is how the person's input reaches a window's page: the bridge
// hands it to the extension.
func (a *AgentWindows) SetPageInput(send func(key string, in PageInput) error) {
	a.mu.Lock()
	a.page = send
	a.mu.Unlock()
}

// SetPinAside gives the way to the extension that sets the page size an agent
// pinned in a window aside, or puts it back.
func (a *AgentWindows) SetPinAside(aside func(key string, on bool) error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pinAside = aside
}

// SetResting tells whose turn is over: the page is the person's to read then,
// in their view's shape, whatever size its agent pinned it to.
func (a *AgentWindows) SetResting(resting func(worker string) bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.resting = resting
}

// Rested lays a Worker's window out again for the view that is open on it, once
// the Worker's turn ended: a size it pinned for its work gives way to the view.
func (a *AgentWindows) Rested(worker string) { a.repin(worker, false) }

// repin has the window follow who the pinned size is for now: works, the
// agent's again as it goes on, or the open view's once it is done.
func (a *AgentWindows) repin(worker string, works bool) {
	a.mu.Lock()
	owner := a.owners[worker]
	a.mu.Unlock()
	if owner == nil {
		return
	}
	due := func() (viewShape, bool) {
		a.mu.Lock()
		defer a.mu.Unlock()
		next, ok := viewShape{}, false
		for _, s := range owner.asked {
			if s.seq > next.seq {
				next, ok = s, true
			}
		}
		return next, ok && !owner.front && !owner.parting && owner.pin != (image.Point{}) && owner.aside == works
	}
	if _, ok := due(); !ok || a.pinHolds(worker, owner) != works {
		return
	}
	owner.fitMu.Lock()
	defer owner.fitMu.Unlock()
	if next, ok := due(); ok {
		a.fitWindow(worker, owner, image.Rectangle{}, next.width, next.height, next.dpr)
	}
}

// pinHolds says whether the size an agent pinned its page to is what the views
// show: while it works, and whenever nothing can set that size aside.
func (a *AgentWindows) pinHolds(worker string, owner *windowOwner) bool {
	a.mu.Lock()
	can, parting, resting := a.pinAside != nil && !owner.asideRefused, owner.parting, a.resting
	a.mu.Unlock()
	return !can || !(parting || (resting != nil && resting(worker)))
}

// putPinAside sets the size pinned in window key aside, or puts it back; false
// when the extension cannot, and the size stands.
func (a *AgentWindows) putPinAside(owner *windowOwner, key string, on bool) bool {
	a.mu.Lock()
	send := a.pinAside
	change := owner.aside != on
	owner.aside = on
	a.mu.Unlock()
	if !change || send == nil {
		return true
	}
	err := send(key, on)
	if err == nil {
		return true
	}
	logger.Warn("couldn't set an agent's page size aside", slog.Bool("aside", on), applog.Err(err))
	if on {
		a.mu.Lock()
		owner.aside, owner.asideRefused = false, true
		a.mu.Unlock()
	}
	return !on
}

// SetReflow is how a window is laid out for the person's phone while they
// hold it, and put back: the bridge asks the extension.
func (a *AgentWindows) SetReflow(reflow func(key string, content image.Rectangle, zoom float64) (image.Rectangle, string, error)) {
	a.mu.Lock()
	a.reflow = reflow
	a.mu.Unlock()
}

// PageHost hears that the page in the window with key, laid out for the
// phone, moved to another host: its views show it.
func (a *AgentWindows) PageHost(key, host string) {
	a.mu.Lock()
	w := a.windows[key]
	var owner *windowOwner
	if w != nil {
		owner = a.owners[w.worker]
	}
	if owner != nil && (owner.left || owner.handoff) {
		owner.page = host
	}
	if owner == nil || owner.fit.key != key || owner.fit.content.Empty() {
		a.mu.Unlock()
		return
	}
	owner.fit.host = host
	a.mu.Unlock()
	a.tellFit(owner)
}

// tellFit tells an owner's views how its window is shown now.
func (a *AgentWindows) tellFit(owner *windowOwner) {
	a.mu.Lock()
	state := owner.reflowState()
	var hear []func(vdisplay.Reflow)
	for _, f := range owner.fits {
		hear = append(hear, f)
	}
	a.mu.Unlock()
	for _, f := range hear {
		f(state)
	}
}

// fitOf is how the Worker's window is laid out for the phone now (zero when
// it is not, or the laid-out window is no longer the one shown).
func (a *AgentWindows) fitOf(worker string) windowFit {
	a.mu.Lock()
	defer a.mu.Unlock()
	owner := a.owners[worker]
	if owner == nil {
		return windowFit{}
	}
	if list := a.windowsOfLocked(worker); len(list) == 0 || list[0].key != owner.fit.key || owner.fit.front {
		return windowFit{}
	}
	return owner.fit
}

// othersOf are the places of every other Worker's windows: another agent's
// window over this one is never part of its picture.
func (a *AgentWindows) othersOf(worker string) []image.Rectangle {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []image.Rectangle
	for _, w := range a.windows {
		if w.worker != worker {
			out = append(out, w.rect)
		}
	}
	return out
}

// fitWindow lays the Worker's window out for a person's view of width x
// height points: where the agent display can take a shape (a Mac's), it takes
// the view's (macShape), and the window fills it at the page's own size, as
// the Mac's own screen is laid out for a phone. Another Worker's window laid
// out before is put back first: the display has one shape. It says how the
// window is shown now.
func (a *AgentWindows) fitWindow(worker string, owner *windowOwner, display image.Rectangle, width, height int, dpr float64) vdisplay.Reflow {
	a.mu.Lock()
	reflow := a.reflow
	var key string
	if list := a.windowsOfLocked(worker); len(list) > 0 {
		key = list[0].key
	}
	previous := a.shapeOwner
	pin := image.Point{}
	if owner.pinKey == key {
		pin = owner.pin
	}
	laid := owner.fit
	parting := owner.parting
	a.mu.Unlock()
	if parting && ((previous != "" && previous != worker) || len(a.othersOf(worker)) > 0) {
		return vdisplay.Reflow{} // the display has one shape: another agent's windows, and who looks at them, come first
	}
	if pin != (image.Point{}) && key != "" && a.putPinAside(owner, key, !a.pinHolds(worker, owner)) && !a.pinHolds(worker, owner) {
		pin = image.Point{}
	}
	page, size, ok := macShape(width, height)
	if pin != (image.Point{}) {
		// The agent pinned its page: the window is laid out for that page whatever the view's shape, which only
		// scales it. Laid out for it already, nothing changes.
		if laid.key == key && laid.page.Size() == pin && previous == worker {
			return owner.reflowStateLocked(&a.mu)
		}
		page = image.Pt(max(pin.X, macMinReflowWidth), pin.Y)
		size, ok = image.Pt(page.X, page.Y+macMenuBar+macReflowChrome), true
	}
	shaper, canShape := a.viewer.(agentDisplayShaper)
	if reflow == nil || key == "" || !ok || !canShape || !(dpr > 0) {
		return vdisplay.Reflow{}
	}
	if previous != "" && previous != worker {
		a.mu.Lock()
		other := a.owners[previous]
		a.mu.Unlock()
		if other != nil {
			a.unfitWindow(other)
		}
	}
	bounds, err := shaper.ShapeAgentDisplay(size.X, size.Y)
	if err != nil {
		logger.Warn("couldn't give the agent display the view's shape", slog.String("worker", worker), slog.Int("width", size.X), slog.Int("height", size.Y), applog.Err(err))
		a.unfit(owner)
		return vdisplay.Reflow{}
	}
	a.mu.Lock()
	a.shapeOwner = worker
	a.mu.Unlock()
	// A page its agent pinned is shown at its own size; any other lays itself out for the view's width.
	zoom := 1.0
	if pin == (image.Point{}) {
		zoom = vdisplay.PageZoom(page.X, width)
	}
	// The window at the display's top left (macOS keeps it below the menu bar), its page the view's shape.
	area := image.Rect(bounds.Min.X, bounds.Min.Y, bounds.Min.X+page.X, bounds.Min.Y+page.Y)
	content, host, err := reflow(key, area, zoom)
	if errors.Is(err, vdisplay.ErrNoPageZoom) {
		zoom = 1
		content, host, err = reflow(key, area, zoom)
	}
	if err != nil || content.Empty() {
		if err != nil {
			logger.Warn("couldn't lay a window out for the person's view", slog.String("worker", worker), applog.Err(err))
		}
		// Whatever the browser did of it is put back.
		a.mu.Lock()
		owner.fit = windowFit{key: key}
		a.mu.Unlock()
		a.unfit(owner)
		return vdisplay.Reflow{}
	}
	fit := windowFit{key: key, content: content, zoom: zoom, host: host}
	if pin != (image.Point{}) {
		// The page is drawn at the window's top left (Chrome's narrowest window may be wider). Its size is the
		// agent's own: the agent is not told the window was laid out.
		fit.page = image.Rectangle{Min: content.Min, Max: content.Min.Add(pin)}.Intersect(content)
	}
	logger.Debug("laid a window out for the person's view", slog.String("worker", worker), slog.Int("width", width), slog.Int("height", height), slog.String("display", bounds.String()), slog.String("page", content.String()), slog.String("pin", pin.String()))
	a.mu.Lock()
	owner.fit = fit
	owner.relaid = pin == (image.Point{})
	a.mu.Unlock()
	a.tellFit(owner)
	return vdisplay.Reflow{On: true, Host: host}
}

// viewShape is the shape one open view last asked for, and when.
type viewShape struct {
	width, height int
	dpr           float64
	seq           int
}

// takeLayoutBack, when the view that had the layout goes, gives it to the open
// view that asked for one last, or puts the window back when none did. It says
// how the window is shown now.
func (a *AgentWindows) takeLayoutBack(worker string, owner *windowOwner, display image.Rectangle) vdisplay.Reflow {
	a.mu.Lock()
	next, nextID := viewShape{}, 0
	for id, s := range owner.asked {
		if s.seq > next.seq {
			next, nextID = s, id
		}
	}
	if nextID != 0 {
		owner.fitter = nextID
	}
	a.mu.Unlock()
	if nextID == 0 {
		a.unfit(owner)
		return vdisplay.Reflow{}
	}
	return a.fitWindow(worker, owner, display, next.width, next.height, next.dpr)
}

// keepLayout keeps the layout of view track, gone while its app was away, for
// vdisplay.AwayKeep: a view that fits meanwhile takes it over as usual (the
// one that came back, in the same shape, finds the display already in it);
// otherwise it is taken back then, as if the view had just ended.
func (a *AgentWindows) keepLayout(worker string, owner *windowOwner, display image.Rectangle, track int) {
	a.mu.Lock()
	keep := a.awayKeep
	a.mu.Unlock()
	if keep <= 0 {
		keep = vdisplay.AwayKeep
	}
	time.AfterFunc(keep, func() {
		owner.fitMu.Lock()
		defer owner.fitMu.Unlock()
		a.mu.Lock()
		still := owner.fitter == track && !owner.front && a.owners[worker] == owner
		a.mu.Unlock()
		if still {
			a.takeLayoutBack(worker, owner, display)
		}
	})
}

// unfit puts a window laid out for a view back as the agent left it, and the
// agent display in its own shape when it had taken the view's for this window.
func (a *AgentWindows) unfit(owner *windowOwner) {
	a.unfitWindow(owner)
}

func (a *AgentWindows) unfitWindow(owner *windowOwner) {
	a.mu.Lock()
	fit := owner.fit
	owner.fit = windowFit{}
	owner.fitter = 0
	aside := owner.aside
	// A pinned page keeps its size wherever its window is: nothing for the agent to hear.
	if fit.key != "" && !fit.front && fit.page.Empty() {
		owner.relaid = true
	}
	reflow := a.reflow
	_, open := a.windows[fit.key]
	shaped := false
	for worker, o := range a.owners {
		if o == owner && a.shapeOwner == worker {
			shaped = true
			a.shapeOwner = ""
		}
	}
	a.mu.Unlock()
	if shaped {
		// The display first, so the window's own place is on it again.
		if shaper, ok := a.viewer.(agentDisplayShaper); ok {
			if _, err := shaper.ShapeAgentDisplay(0, 0); err != nil {
				logger.Warn("couldn't give the agent display its own shape back", applog.Err(err))
			}
		}
	}
	if fit.key == "" {
		return
	}
	if aside && open {
		a.putPinAside(owner, fit.key, false)
	}
	if reflow != nil && open {
		if _, _, err := reflow(fit.key, image.Rectangle{}, 0); err != nil {
			logger.Warn("couldn't put a window back after the person's view", applog.Err(err))
		}
	}
	a.tellFit(owner)
}

// Pin keeps the page of the window with key at width x height points: its
// agent pinned the page's size (a Playwright viewport, which Chrome draws at
// the window's top left whatever the window's size). While a person views the
// window, the agent display and the window take that page's size, so the view
// shows the page the agent tests, whole, scaled to the view's shape (which no
// longer lays the window out). A page larger than the agent display can be is
// refused with what to do instead. 0 x 0 lets go: an open view lays the window
// out in its own shape again. A window that is not on the agent display has
// nothing to lay out.
func (a *AgentWindows) Pin(key string, width, height int) error {
	a.mu.Lock()
	w := a.windows[key]
	var owner *windowOwner
	if w != nil {
		owner = a.owners[w.worker]
	}
	a.mu.Unlock()
	if owner == nil {
		return nil
	}
	size := image.Pt(width, height)
	if width <= 0 || height <= 0 {
		size = image.Point{}
	} else if err := macPinRefusal(width, height); err != nil {
		return err
	}
	owner.fitMu.Lock()
	defer owner.fitMu.Unlock()
	a.mu.Lock()
	changed := owner.pin != size || (size != (image.Point{}) && owner.pinKey != key)
	owner.pin, owner.pinKey = size, key
	owner.aside = false
	if size == (image.Point{}) {
		owner.pinKey = ""
	}
	next, nextID := viewShape{}, 0
	for id, s := range owner.asked {
		if s.seq > next.seq {
			next, nextID = s, id
		}
	}
	front := owner.front
	if nextID != 0 && !front {
		owner.fitter = nextID
	}
	a.mu.Unlock()
	// Nobody views it (it is laid out when someone does), or the person has it on their own screen.
	if !changed || nextID == 0 || front {
		return nil
	}
	a.fitWindow(w.worker, owner, image.Rectangle{}, next.width, next.height, next.dpr)
	return nil
}

// keyOf is the Worker's newest window, which its view shows.
func (a *AgentWindows) keyOf(worker string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if list := a.windowsOfLocked(worker); len(list) > 0 {
		return list[0].key
	}
	return ""
}

// Opened lists a Worker's window, open at rect (global points) on the agent
// display. A window that is no Worker's is not listed.
func (a *AgentWindows) Opened(key, worker string, rect image.Rectangle) {
	if key == "" || worker == "" || rect.Empty() {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.seq++
	a.windows[key] = &agentWindow{key: key, worker: worker, rect: rect, seq: a.seq}
	owner := a.owners[worker]
	if owner == nil {
		owner = &windowOwner{gone: make(chan struct{})}
		a.owners[worker] = owner
	}
	owner.used = a.now()
}

// Closed takes a window off the list: the extension said it closed (the
// person closed it, the agent finished, Mewla asked).
func (a *AgentWindows) Closed(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.windows[key]
	if w == nil {
		return
	}
	delete(a.windows, key)
	if owner := a.owners[w.worker]; owner != nil && owner.pinKey == key {
		owner.pin, owner.pinKey = image.Point{}, ""
	}
	if len(a.windowsOfLocked(w.worker)) == 0 {
		a.dropOwnerLocked(w.worker)
	}
}

func (a *AgentWindows) dropOwnerLocked(worker string) {
	if owner := a.owners[worker]; owner != nil {
		close(owner.gone)
		owner.settle.Stop()
		delete(a.owners, worker)
	}
	if a.shapeOwner == worker {
		// The window the agent display took a view's shape for is gone: it takes its own shape back.
		a.shapeOwner = ""
		if shaper, ok := a.viewer.(agentDisplayShaper); ok {
			go func() {
				if _, err := shaper.ShapeAgentDisplay(0, 0); err != nil {
					logger.Warn("couldn't give the agent display its own shape back", applog.Err(err))
				}
			}()
		}
	}
}

// windowsOfLocked are a Worker's windows, the newest first.
func (a *AgentWindows) windowsOfLocked(worker string) []*agentWindow {
	var out []*agentWindow
	for _, w := range a.windows {
		if w.worker == worker {
			out = append(out, w)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].seq > out[j].seq })
	return out
}

// rectOf is where the person's view of a Worker shows: its newest window.
func (a *AgentWindows) rectOf(worker string) (image.Rectangle, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if list := a.windowsOfLocked(worker); len(list) > 0 {
		return list[0].rect, true
	}
	return image.Rectangle{}, false
}

// InputProblem is why the person's input from Screen cannot reach the page of
// the window with key (its browser said so), or "" once it reaches it again.
// The views of its Worker hear it.
func (a *AgentWindows) InputProblem(key, problem string) {
	a.mu.Lock()
	w := a.windows[key]
	a.mu.Unlock()
	if w != nil {
		a.setProblem(w.worker, problem)
	}
}

func (a *AgentWindows) setProblem(worker, problem string) {
	a.mu.Lock()
	owner := a.owners[worker]
	if owner == nil || owner.problem == problem {
		a.mu.Unlock()
		return
	}
	owner.problem = problem
	var hear []func(string)
	for _, f := range owner.troubles {
		hear = append(hear, f)
	}
	a.mu.Unlock()
	if problem != "" {
		logger.Warn("the person's input does not reach the page", slog.String("worker", worker), slog.String("problem", problem))
	}
	for _, f := range hear {
		f(problem)
	}
}

// Forget closes a Worker's windows and takes them off the list.
func (a *AgentWindows) Forget(worker string) {
	a.mu.Lock()
	var keys []string
	for _, w := range a.windowsOfLocked(worker) {
		keys = append(keys, w.key)
		delete(a.windows, w.key)
	}
	a.dropOwnerLocked(worker)
	closer := a.closer
	a.mu.Unlock()
	if closer != nil {
		for _, key := range keys {
			closer(key)
		}
	}
}

// sweepGone closes the windows of Workers that are no longer open.
func (a *AgentWindows) sweepGone() {
	a.mu.Lock()
	alive := a.alive
	workers := make([]string, 0, len(a.owners))
	for worker := range a.owners {
		workers = append(workers, worker)
	}
	var stopped []string
	for worker := range a.halted {
		if a.owners[worker] == nil {
			stopped = append(stopped, worker)
		}
	}
	a.mu.Unlock()
	if alive == nil {
		return
	}
	for _, worker := range workers {
		if !alive(worker) {
			// A page it left for the person, or one they hold, is theirs now.
			if a.HandOff(worker) {
				continue
			}
			a.Forget(worker)
			a.mu.Lock()
			delete(a.halted, worker)
			a.mu.Unlock()
		}
	}
	for _, worker := range stopped {
		if !alive(worker) {
			a.mu.Lock()
			delete(a.halted, worker)
			a.mu.Unlock()
		}
	}
}

// List is every Worker with a window, in a stable order.
func (a *AgentWindows) List() []vdisplay.Info {
	a.sweepGone()
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	out := []vdisplay.Info{}
	for worker, owner := range a.owners {
		list := a.windowsOfLocked(worker)
		if len(list) == 0 {
			continue
		}
		rect := list[0].rect
		info := vdisplay.Info{ID: worker, Stopped: a.halted[worker], Width: rect.Dx(), Height: rect.Dy(), Browser: len(list),
			Left: owner.left, Handoff: owner.handoff, Page: owner.page, Front: owner.front,
			Viewers: owner.viewers, Laid: owner.reflowState().On}
		if owner.handoff {
			info.Name, info.Stopped = vdisplay.HandoffName(owner.leftWhat, owner.page), false
		} else if a.names != nil {
			info.Name = a.names(worker)
		}
		if owner.acting == 0 {
			info.IdleS = int(now.Sub(owner.used).Seconds())
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// InUse says whether the Worker has a browser window open on the agent display.
func (a *AgentWindows) InUse(worker string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.owners[worker] != nil
}

// Begin starts one browser call of the Worker: refused once the person has
// stopped it, never because they use or look at its window. A Worker with no
// window here goes on as ever.
func (a *AgentWindows) Begin(worker string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.halted[worker] {
		return errWindowHalted
	}
	owner := a.owners[worker]
	if owner == nil {
		return nil
	}
	if owner.aside {
		// It goes on with its work: the size it pinned is its page's again.
		defer func() { go a.repin(worker, true) }()
	}
	owner.acting++
	owner.used = a.now()
	return nil
}

// End closes a Begin and returns what the agent should hear: that Mewla closed
// its window, what the person did in it, and once, that the person sees it.
func (a *AgentWindows) End(worker string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	if closed, ok := a.closed[worker]; ok {
		delete(a.closed, worker)
		out = append(out, fmt.Sprintf("Mewla closed your browser window at %s: %s. Open the page again if it is still needed.", closed.at.Format("15:04"), closed.why))
	}
	owner := a.owners[worker]
	if owner == nil {
		return out
	}
	now := a.now()
	if owner.acting > 0 {
		owner.acting--
	}
	owner.used = now
	if owner.relaid {
		owner.relaid = false
		if owner.fit.content.Empty() {
			out = append(out, "Your browser window was put back as it was after the person looked at it in Screen.")
		} else {
			out = append(out, fmt.Sprintf("The person is looking at your browser window in Screen, so it was laid out for their view: the page is now %dx%d. Read the page again before you act on anything by its position.", owner.fit.content.Dx(), owner.fit.content.Dy()))
		}
	}
	if !owner.input.Empty() {
		out = append(out, personInputNote(owner.input, now.Sub(owner.last), owner.during))
		owner.input, owner.during = vdisplay.Input{}, false
	}
	if !owner.told {
		owner.told = true
		out = append(out, vdisplay.WindowNote)
	}
	return out
}

func personInputNote(in vdisplay.Input, ago time.Duration, during bool) string {
	var did []string
	add := func(n int, one, many string) {
		if n == 1 {
			did = append(did, "1 "+one)
		} else if n > 1 {
			did = append(did, fmt.Sprintf("%d %s", n, many))
		}
	}
	add(in.Clicks, "click", "clicks")
	add(in.Scrolls, "scroll", "scrolls")
	add(in.Typed, "character typed (not shown to you)", "characters typed (not shown to you)")
	add(in.Keys-in.Typed, "other key", "other keys")
	add(in.Pastes, "paste (not shown to you)", "pastes (not shown to you)")
	text := fmt.Sprintf("The person used your browser window in Screen: %s, the last %s ago.", strings.Join(did, ", "), roundAbout(ago))
	if during {
		text += " Some of it landed while your browser call was running, so it may not have done what you meant."
	}
	return text + " A field may hold something you did not put there; read the page again and judge whether it matters before you go on."
}

func roundAbout(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d seconds", max(1, int(d.Round(time.Second).Seconds())))
	case d < 2*time.Minute:
		return "a minute"
	}
	return fmt.Sprintf("%d minutes", int(d.Round(time.Minute).Minutes()))
}

// Halt is Stop: the Worker's browser calls are refused until the person resumes it.
func (a *AgentWindows) Halt(worker string) error { return a.setHalted(worker, true) }

// Resume lifts a Stop.
func (a *AgentWindows) Resume(worker string) error { return a.setHalted(worker, false) }

func (a *AgentWindows) setHalted(worker string, on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !on {
		delete(a.halted, worker)
		return nil
	}
	if a.owners[worker] == nil {
		return errNoWindow
	}
	a.halted[worker] = true
	return nil
}

// SetIdleClose closes, from now on, the windows of every Worker nobody has used
// for after: no browser call, no input from the person, no view of it open.
// closed is told first (to tell the person); the Worker hears it with its next
// browser call. The same sweep closes the windows of Workers that closed.
func (a *AgentWindows) SetIdleClose(after time.Duration, closed func(worker, name, why string)) {
	a.mu.Lock()
	a.idleAfter, a.idleClosed = after, closed
	start := a.stop == nil
	if start {
		a.stop = make(chan struct{})
	}
	stop := a.stop
	a.mu.Unlock()
	if !start {
		return
	}
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-t.C:
				a.sweepGone()
				a.SweepIdle(now)
			}
		}
	}()
}

// SweepIdle closes the windows of every Worker nobody used for the idle time.
func (a *AgentWindows) SweepIdle(now time.Time) {
	a.mu.Lock()
	after, closed, names := a.idleAfter, a.idleClosed, a.names
	var idle []string
	for worker, owner := range a.owners {
		since := owner.used
		for _, t := range []time.Time{owner.last, owner.seen} {
			if t.After(since) {
				since = t
			}
		}
		if after > 0 && owner.acting == 0 && owner.viewers == 0 && now.Sub(since) >= after {
			idle = append(idle, worker)
		}
	}
	a.mu.Unlock()
	for _, worker := range idle {
		name := ""
		if names != nil {
			name = names(worker)
		}
		if closed != nil {
			closed(worker, name, vdisplay.WhyIdle)
		}
		a.Forget(worker)
		a.mu.Lock()
		a.closed[worker] = windowsClosed{at: now, why: vdisplay.WhyIdle}
		a.mu.Unlock()
	}
}

// Close stops the sweep. The windows stay: they are the extension's.
func (a *AgentWindows) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stop != nil {
		close(a.stop)
		a.stop = nil
	}
}

// View is the person's live view of the Worker's newest window: that part of
// the agent display, as pictures (Next). What they do reaches the window at
// once and is told to the agent with its next browser call, which is never
// held off for it: the person and the agent share the window. Fit lays the
// display out for the view (the newest view that fits has it); on a page the
// agent left for the person, their use of it wakes the agent once it settles.
func (a *AgentWindows) View(worker string) (*vdisplay.Viewer, error) {
	return a.view(worker, false)
}

// Glance is the pictures of the Worker's window alone (Next and Close): what
// the small picture in a chat is made from. It is no view of the person's: it
// neither keeps the display on nor makes the window less idle.
func (a *AgentWindows) Glance(worker string) (*vdisplay.Viewer, error) {
	v, err := a.view(worker, true)
	if err != nil {
		return nil, err
	}
	return &vdisplay.Viewer{Next: v.Next, Close: v.Close}, nil
}

func (a *AgentWindows) view(worker string, glance bool) (*vdisplay.Viewer, error) {
	a.mu.Lock()
	owner := a.owners[worker]
	if owner != nil && !glance {
		owner.viewers++
	}
	a.mu.Unlock()
	if owner == nil {
		return nil, errNoWindow
	}
	let := func() {
		if glance {
			return
		}
		a.mu.Lock()
		owner.viewers--
		owner.seen = a.now() // watching counts as using it: the idle time starts when the view closes
		a.mu.Unlock()
	}
	ctx, cancel := context.WithCancel(context.Background())
	// The person's input reaches the window without the pointer, so the Mac's
	// cursor is never where they tap: the picture leaves it out (one that
	// strayed onto the agent display would be a second, wrong arrow) and the
	// viewer draws its own pointer where the tap lands (12-01: the owner saw
	// only the pointer's round handle and asked where the arrow was).
	session, bounds, release, err := a.viewer.ViewAgentDisplay(withoutCursor(ctx), "view:"+worker)
	if err != nil {
		cancel()
		let()
		return nil, err
	}
	// The lock, as the display is kept on for this view: heard at once, and
	// on every change, by whoever listens (Locked).
	var lockMu sync.Mutex
	var locked, lockKnown bool
	var hearLock func(bool)
	if a.viewing != nil && !glance {
		a.viewing(ctx, &Observer{Locked: func(now bool) {
			lockMu.Lock()
			locked, lockKnown = now, true
			hear := hearLock
			lockMu.Unlock()
			if hear != nil {
				hear(now)
			}
		}})
	}
	lockListen := func(hear func(bool)) {
		lockMu.Lock()
		hearLock = hear
		now, known := locked, lockKnown
		lockMu.Unlock()
		if known {
			hear(now)
		}
	}
	view := &windowView{
		inner:  session,
		bounds: bounds,
		rect:   func() (image.Rectangle, bool) { return a.rectOf(worker) },
		gone:   owner.gone,
		viewer: a.viewer,
		fit:    func() windowFit { return a.fitOf(worker) },
		others: func() []image.Rectangle { return a.othersOf(worker) },
	}
	// What lies over the window is looked at again every second, not only
	// with a new frame: a still page gets no frames while a window comes over it.
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if rect, ok := view.rect(); ok {
					view.part(rect)
				}
			}
		}
	}()
	a.mu.Lock()
	send := a.page
	a.mu.Unlock()
	if send != nil {
		view.page = func(in PageInput) error {
			key := a.keyOf(worker)
			if key == "" {
				return errWindowClosed
			}
			return send(key, in)
		}
	}
	// Input that cannot reach the page (the window server's events are not
	// taken by a window behind others) is said, not dropped in silence.
	view.trouble = func(problem string) { a.setProblem(worker, problem) }
	a.mu.Lock()
	owner.nextTrack++
	track := owner.nextTrack
	a.mu.Unlock()
	trouble := func(hear func(string)) {
		a.mu.Lock()
		if owner.troubles == nil {
			owner.troubles = map[int]func(string){}
		}
		owner.troubles[track] = hear
		now := owner.problem
		a.mu.Unlock()
		if now != "" {
			hear(now)
		}
	}
	var once sync.Once
	away := false // guarded by a.mu
	var parted func()
	closeView := func() {
		once.Do(func() {
			cancel()
			// The agent display is one for every Worker: its shape is kept for a view that went away only while no
			// other Worker has a window on it, whose windows the shape would keep displaced with nobody watching.
			alone := len(a.othersOf(worker)) == 0
			a.mu.Lock()
			delete(owner.asked, track)
			mine := owner.fitter == track && !owner.front
			keep := away && alone
			a.mu.Unlock()
			if mine && keep {
				// The person's app went away: the display keeps the view's shape for the view that comes back.
				a.keepLayout(worker, owner, bounds, track)
			} else if mine {
				// The view that laid the window out for itself hands the layout to the open view that asked
				// last (the floating window, when the full view closes), or puts it back as it goes.
				owner.fitMu.Lock()
				a.takeLayoutBack(worker, owner, bounds)
				owner.fitMu.Unlock()
			}
			_ = session.Close()
			release()
			a.mu.Lock()
			delete(owner.troubles, track)
			delete(owner.fits, track)
			a.mu.Unlock()
			let()
			if parted != nil {
				parted()
			}
		})
	}
	observe := func(in vdisplay.Input) {
		a.mu.Lock()
		owner.input = owner.input.Add(in)
		owner.last = a.now()
		if owner.acting > 0 {
			owner.during = true
		}
		wake := in.Acted() && owner.left && !owner.handoff
		quiet := a.settleQuiet
		a.mu.Unlock()
		if wake {
			owner.settle.Used(quiet, func() { a.settled(worker, owner) })
		}
	}
	var clip screencast.Clipboard
	if c := systemClipboard(); c != nil {
		clip = vdisplay.ToldClipboard(c, observe)
	}
	return &vdisplay.Viewer{
		Clipboard: clip,
		Next: func(ctx context.Context, after uint64) (vdisplay.Picture, error) {
			f, err := view.Frame(ctx, after)
			if err != nil {
				return vdisplay.Picture{}, err
			}
			img := f.Image
			return vdisplay.Picture{Pix: img.Pix, Width: img.Rect.Dx(), Height: img.Rect.Dy(), Stride: img.Stride, RGB: true, Seq: f.Seq}, nil
		},
		Input: func(src io.Reader) error {
			return vdisplay.Relay(sessionInput{view}, src, observe)
		},
		Close: closeView,
		Away: func() {
			a.mu.Lock()
			away = true
			a.mu.Unlock()
		},
		// The agent display takes the view's shape and the window fills it, as
		// the Mac's own screen is laid out for a phone; the view is its page alone.
		Fit: func(width, height int, dpr float64) vdisplay.Reflow {
			owner.fitMu.Lock()
			defer owner.fitMu.Unlock()
			a.mu.Lock()
			front, mine := owner.front, owner.fitter == track
			if width <= 0 {
				delete(owner.asked, track)
			}
			now := owner.reflowState()
			a.mu.Unlock()
			if front {
				// One the person brought onto their own screen stays as it is there.
				return now
			}
			if width <= 0 {
				if !mine {
					return now
				}
				return a.takeLayoutBack(worker, owner, bounds)
			}
			a.mu.Lock()
			owner.fitter = track
			owner.nextFit++
			if owner.asked == nil {
				owner.asked = map[int]viewShape{}
			}
			owner.asked[track] = viewShape{width: width, height: height, dpr: dpr, seq: owner.nextFit}
			a.mu.Unlock()
			return a.fitWindow(worker, owner, bounds, width, height, dpr)
		},
		Parting: func() {
			a.mu.Lock()
			owner.parting = true
			relaid, seen := owner.relaid, owner.seen
			a.mu.Unlock()
			parted = func() {
				a.mu.Lock()
				owner.parting, owner.relaid, owner.seen = false, relaid, seen
				a.mu.Unlock()
			}
		},
		Notify: func(hear func(vdisplay.Reflow)) {
			a.mu.Lock()
			if owner.fits == nil {
				owner.fits = map[int]func(vdisplay.Reflow){}
			}
			owner.fits[track] = hear
			a.mu.Unlock()
		},
		Trouble: trouble,
		Locked:  lockListen,
	}, nil
}

// windowView is a Session over one part of the agent display: its frames are
// that part, and the person's pointer and keys reach the window lying there,
// in the background (no pointer, no app brought forward). Only a window on the
// agent display is ever given input: the person's own windows are not there.
type windowView struct {
	inner  Session
	bounds image.Rectangle // the agent display, global points
	rect   func() (image.Rectangle, bool)
	gone   <-chan struct{}
	viewer agentDisplayViewer
	// page sends input to the window's page through its browser, when it can.
	page func(PageInput) error
	// trouble says why the person's input cannot reach the page.
	trouble func(problem string)
	// fit is the window's layout for the person's phone now (zero when it
	// is not laid out); others are the places of other Workers' windows.
	fit    func() windowFit
	others func() []image.Rectangle
	// refused: the last send to the page failed here (not in the browser).
	refused bool

	mu      sync.Mutex
	place   image.Rectangle // where the window really is, looked up now and then
	placeOf image.Rectangle // the place it was looked up for
	placeAt time.Time
	img     *image.RGBA
	crop    image.Rectangle // the last frame's part, in display pixels
	scale   float64         // display pixels per point
	// shown is the layout for the phone the last frame showed (its page
	// alone), shownPlace the window around that page and shownArea what the
	// frame showed of it (the page alone when it can be told).
	shown      windowFit
	shownPlace image.Rectangle
	shownArea  image.Rectangle
	// pageRect is the window's page area, looked up for pageOf at most
	// every two seconds (an infobar comes and goes).
	pageRect image.Rectangle
	pageOf   image.Rectangle
	pageAt   time.Time
	buttons  uint8
	down     image.Point // where the button went down, in view pixels
	lastAt   time.Time   // the last click
	lastPt   image.Point
	clicks   int
	mods     int             // the DevTools modifiers the person holds
	noted    map[string]bool // what this view has logged once
	// leftOut are the windows the picture leaves out now (leaveOut);
	// leaving is true while a change of them is on its way to the capture.
	leftOut []uint32
	leaving bool
	// front is the window in front of the page the last tap went to: the
	// person's keys go there until a tap goes to the page again.
	front *windowInfo
	// atMac: the last tap landed on a prompt only the Mac answers, and the
	// view says so.
	atMac bool
}

// displayBounds is where the agent display is now (global points): it takes
// the shape of a person's view and back (agentDisplayShaper).
func (v *windowView) displayBounds() image.Rectangle {
	if shaper, ok := v.viewer.(agentDisplayShaper); ok {
		if bounds, _, ok := shaper.AgentDisplayBounds(); ok && !bounds.Empty() {
			return bounds
		}
	}
	return v.bounds
}

// note logs a delivery problem once per view.
func (v *windowView) note(msg string, attrs ...any) {
	v.noteAt(slog.LevelWarn, msg, attrs...)
}

// noteAt is note at a level of its own.
func (v *windowView) noteAt(level slog.Level, msg string, attrs ...any) {
	v.mu.Lock()
	if v.noted == nil {
		v.noted = map[string]bool{}
	}
	seen := v.noted[msg]
	v.noted[msg] = true
	v.mu.Unlock()
	if !seen {
		logger.Log(context.Background(), level, msg, attrs...)
	}
}

const (
	doubleClickWithin = 400 * time.Millisecond
	clickSlop         = 6 // view pixels a press may move and stay a click
)

func (v *windowView) Frame(ctx context.Context, after uint64) (Frame, error) {
	select {
	case <-v.gone:
		return Frame{}, errWindowClosed
	default:
	}
	rect, ok := v.rect()
	if !ok {
		return Frame{}, errWindowClosed
	}
	// The window's closing ends a wait for the next frame too.
	fctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-v.gone:
			cancel()
		case <-fctx.Done():
		}
	}()
	f, err := v.inner.Frame(fctx, after)
	if err != nil {
		select {
		case <-v.gone:
			return Frame{}, errWindowClosed
		default:
		}
		return Frame{}, err
	}
	scale := 1.0
	bounds := v.displayBounds()
	if bounds.Dx() > 0 {
		scale = float64(f.Image.Rect.Dx()) / float64(bounds.Dx())
	}
	fit, place, shown := v.part(rect)
	part := shown.Sub(bounds.Min)
	crop := image.Rect(int(float64(part.Min.X)*scale), int(float64(part.Min.Y)*scale), int(float64(part.Max.X)*scale), int(float64(part.Max.Y)*scale)).Intersect(f.Image.Rect)
	if crop.Empty() {
		return Frame{}, errors.New("the window isn't on the agent display")
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.img == nil || v.img.Rect.Dx() != crop.Dx() || v.img.Rect.Dy() != crop.Dy() {
		v.img = image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
	}
	for y := 0; y < crop.Dy(); y++ {
		at := f.Image.PixOffset(crop.Min.X, crop.Min.Y+y)
		copy(v.img.Pix[y*v.img.Stride:y*v.img.Stride+crop.Dx()*4], f.Image.Pix[at:at+crop.Dx()*4])
	}
	v.crop, v.scale, v.shown, v.shownPlace, v.shownArea = crop, scale, fit, place, shown
	return Frame{Seq: f.Seq, Image: v.img, At: f.At}, nil
}

// toPage sends events to the window's page through its browser; false when
// there is no such way or it failed, for the caller to go the other way.
func (v *windowView) toPage(events ...PageInput) bool {
	if v.page == nil {
		return false
	}
	for _, in := range events {
		if err := v.page(in); err != nil {
			v.note("input to the page went the other way", applog.Err(err))
			v.mu.Lock()
			v.refused = true
			v.mu.Unlock()
			if v.trouble != nil {
				v.trouble(err.Error())
			}
			return false
		}
	}
	// The browser takes it again: what it cannot do with it, it says itself.
	v.mu.Lock()
	cleared := v.refused
	v.refused = false
	v.mu.Unlock()
	if cleared && v.trouble != nil {
		v.trouble("")
	}
	return true
}

// points is a view pixel as the window's page takes it through its browser:
// points from the window's top left, which the extension makes the page's
// own by taking off what lies above and beside the page, as the page
// measures it (outerHeight less innerHeight). A view of a window laid out for
// the phone shows its page alone, zoomed: the point in the page is in the
// page's own pixels, and the window's height is in points where the page's
// is in its own pixels, so what the extension takes off is made up here.
func (v *windowView) points(p image.Point) (float64, float64) {
	v.mu.Lock()
	scale, fit, place, area := v.scale, v.shown, v.shownPlace, v.shownArea
	v.mu.Unlock()
	if scale <= 0 {
		scale = 1
	}
	x, y := float64(p.X)/scale, float64(p.Y)/scale
	if fit.content.Empty() || !(fit.zoom > 0) {
		// The view shows the page alone where it can: the window's bars are above it.
		if !place.Empty() && !area.Empty() {
			x, y = x+float64(area.Min.X-place.Min.X), y+float64(area.Min.Y-place.Min.Y)
		}
		return x, y
	}
	if place.Empty() {
		// The window was not found: it is where it was put, below the menu bar.
		place = image.Rect(fit.content.Min.X, min(v.displayBounds().Min.Y+macMenuBar, fit.content.Min.Y), fit.content.Max.X, fit.content.Max.Y)
	}
	z := fit.zoom
	return x/z + float64(place.Dx()) - float64(fit.content.Dx())/z, y/z + float64(place.Dy()) - float64(fit.content.Dy())/z
}

// part is what the view shows of the display (global points): the window's
// page alone, as a Linux agent's laid-out view shows it, and the window around
// it. A tap on the picture then always reaches something: the browser's own
// bars, which no tap from the view reaches (the extension takes a point above
// the page for the window's own controls and drops it), are not in it. A window
// laid out for the phone has its page where the extension said; another's page
// is where Accessibility says, or the view is of the whole window when it
// cannot be told. Also the layout for the phone, if there is one.
func (v *windowView) part(rect image.Rectangle) (fit windowFit, place, shown image.Rectangle) {
	if v.fit != nil {
		fit = v.fit()
	}
	if fit.content.Empty() {
		place = v.windowPart(rect)
		if page := v.pageArea(place); !page.Empty() {
			return windowFit{}, place, page
		}
		return windowFit{}, place, place
	}
	return fit, v.fittedPart(fit.content), fit.shown()
}

// pageArea is the page's area of the window at place, looked up at most
// every two seconds; empty when it cannot be told.
func (v *windowView) pageArea(place image.Rectangle) image.Rectangle {
	finder, ok := v.viewer.(pageFinder)
	if !ok || place.Empty() {
		return image.Rectangle{}
	}
	v.mu.Lock()
	if v.pageOf == place && time.Since(v.pageAt) < 2*time.Second {
		defer v.mu.Unlock()
		return v.pageRect
	}
	v.mu.Unlock()
	page, found := finder.PageArea(place)
	if !found || !page.In(place) || page.Dx() < place.Dx()/2 || page.Dy() < 40 {
		page = image.Rectangle{}
	}
	v.mu.Lock()
	v.pageRect, v.pageOf, v.pageAt = page, place, time.Now()
	v.mu.Unlock()
	return page
}

// fittedPart is the window around a page laid out for the phone, looked up at
// most once a second; empty when it is not found.
func (v *windowView) fittedPart(content image.Rectangle) image.Rectangle {
	v.mu.Lock()
	if v.placeOf == content && time.Since(v.placeAt) < time.Second {
		defer v.mu.Unlock()
		return v.place
	}
	v.mu.Unlock()
	var place image.Rectangle
	if around, ok := v.viewer.(windowArounder); ok {
		place, _ = around.WindowAround(content)
	}
	v.mu.Lock()
	v.place, v.placeOf, v.placeAt = place, content, time.Now()
	v.mu.Unlock()
	if !place.Empty() {
		v.leaveOutOver(place)
	}
	return place
}

// windowPart is what the view shows of the display: the window itself, where
// it really is, or its place when it cannot be found there. It is looked up
// at most once a second.
func (v *windowView) windowPart(rect image.Rectangle) image.Rectangle {
	v.mu.Lock()
	if v.placeOf == rect && time.Since(v.placeAt) < time.Second {
		defer v.mu.Unlock()
		return v.place
	}
	v.mu.Unlock()
	place := rect
	found, ok := v.viewer.WindowPlace(rect)
	if ok {
		place = found
	}
	v.mu.Lock()
	v.place, v.placeOf, v.placeAt = place, rect, time.Now()
	v.mu.Unlock()
	if ok {
		v.leaveOutOver(place)
	}
	return place
}

// leaveOutOver keeps what lies over the window at place out of the picture:
// the view is of that window only, never of the person's windows or another
// agent's over it (12-01: a Finder window on the agent display covered two
// thirds of the page the person was to press a button on). A change goes to
// the capture off the frame's way.
func (v *windowView) leaveOutOver(place image.Rectangle) {
	leaver, ok := v.viewer.(windowLeaver)
	if !ok {
		return
	}
	excluder, ok := v.inner.(pictureExcluder)
	if !ok {
		return
	}
	var others []image.Rectangle
	if v.others != nil {
		others = v.others()
	}
	ids := leaver.LeaveOut(place, others)
	slices.Sort(ids)
	v.mu.Lock()
	if v.leaving || slices.Equal(ids, v.leftOut) {
		v.mu.Unlock()
		return
	}
	v.leaving = true
	v.mu.Unlock()
	go func() {
		err := excluder.Exclude(ids)
		v.mu.Lock()
		v.leaving = false
		if err == nil {
			v.leftOut = ids
		}
		v.mu.Unlock()
		if err != nil {
			v.note("windows over the agent's window could not be left out of the picture", applog.Err(err))
		}
	}()
}

// target is the window under the view and its app, and where the view's
// pixels lie on the display's frame.
func (v *windowView) target() (pid int, window AppWindow, origin image.Point, err error) {
	rect, ok := v.rect()
	if !ok {
		return 0, AppWindow{}, image.Point{}, errWindowClosed
	}
	v.mu.Lock()
	if !v.shown.content.Empty() && !v.shownPlace.Empty() {
		rect = v.shownPlace // laid out for the phone: the window is there now
	}
	v.mu.Unlock()
	pid, window, ok = v.viewer.AgentWindowAt(rect)
	if !ok {
		v.note("no browser window lies at the person's input on the agent display, it is dropped", slog.String("rect", rect.String()))
		return 0, AppWindow{}, image.Point{}, errors.New("no browser window lies there")
	}
	v.mu.Lock()
	origin = v.crop.Min
	v.mu.Unlock()
	return pid, window, origin, nil
}

// Pointer turns the person's pointer into background clicks, drags and
// scrolls on the window: a press and release in one place is a click (two in
// quick succession a double click), one that moved is a drag. Moves alone are
// not sent: the window is not under any pointer.
func (v *windowView) Pointer(x, y int, buttons uint8) error {
	v.mu.Lock()
	pressed := buttons &^ v.buttons
	released := v.buttons &^ buttons
	v.buttons = buttons
	at := image.Pt(x, y)
	if pressed&7 != 0 {
		v.down = at
	}
	down := v.down
	v.mu.Unlock()
	if pressed&(8|16|32|64) != 0 {
		dx, dy := 0, 0
		switch {
		case pressed&8 != 0:
			dy = -1
		case pressed&16 != 0:
			dy = 1
		case pressed&32 != 0:
			dx = -1
		case pressed&64 != 0:
			dx = 1
		}
		if x, y := v.points(at); v.toPage(pageWheel(x, y, dx, dy)) {
			return nil
		}
		scroller, ok := v.inner.(appScroller)
		if !ok {
			return nil
		}
		pid, window, origin, err := v.target()
		if err != nil {
			return nil
		}
		return scroller.ScrollTo(pid, window, origin.X+x, origin.Y+y, dx, dy)
	}
	if released&7 == 0 {
		return nil
	}
	if abs(at.X-down.X) <= clickSlop && abs(at.Y-down.Y) <= clickSlop && v.tapInFront(down, released) {
		return nil
	}
	button := 0
	switch {
	case released&4 != 0:
		button = 2
	case released&2 != 0:
		button = 1
	}
	dragged := abs(at.X-down.X) > clickSlop || abs(at.Y-down.Y) > clickSlop
	v.mu.Lock()
	now := time.Now()
	if !dragged && now.Sub(v.lastAt) <= doubleClickWithin && abs(down.X-v.lastPt.X) <= clickSlop && abs(down.Y-v.lastPt.Y) <= clickSlop {
		v.clicks = min(v.clicks+1, 3)
	} else {
		v.clicks = 1
	}
	v.lastAt, v.lastPt = now, down
	count := v.clicks
	v.mu.Unlock()
	dx, dy := v.points(down)
	if dragged && button == 0 {
		ux, uy := v.points(at)
		if v.toPage(pageDrag(dx, dy, ux-dx, uy-dy)...) {
			return nil
		}
	} else if v.toPage(pageClick(dx, dy, button, count)...) {
		return nil
	}
	pid, window, origin, err := v.target()
	if err != nil {
		return nil
	}
	if dragged {
		if dragger, ok := v.inner.(appDragger); ok && button == 0 {
			return dragger.DragTo(pid, window, origin.X+down.X, origin.Y+down.Y, at.X-down.X, at.Y-down.Y)
		}
	}
	clicker, ok := v.inner.(appClicker)
	if !ok {
		return nil
	}
	if err := clicker.ClickTo(pid, window, origin.X+down.X, origin.Y+down.Y, button, count); err != nil {
		v.note("a click did not reach the window", applog.Err(err))
	}
	return nil
}

// tapInFront sends a tap to the window in front of the page where it lies
// (tapTarget), and says whether it went there: the page gets it otherwise.
func (v *windowView) tapInFront(down image.Point, released uint8) bool {
	reach, ok := v.viewer.(frontReacher)
	if !ok {
		return false
	}
	v.mu.Lock()
	place, leftOut, crop, scale := v.shownPlace, slices.Clone(v.leftOut), v.crop, v.scale
	v.mu.Unlock()
	if place.Empty() || scale <= 0 {
		return false
	}
	pixel := crop.Min.Add(down)
	p := v.displayBounds().Min.Add(image.Pt(int(float64(pixel.X)/scale), int(float64(pixel.Y)/scale)))
	var others []image.Rectangle
	if v.others != nil {
		others = v.others()
	}
	w, route := reach.TapTarget(place, others, leftOut, p)
	v.mu.Lock()
	wasAtMac := v.atMac
	v.atMac = route == tapAtTheMac
	if route == tapPage {
		v.front = nil
	}
	v.mu.Unlock()
	if wasAtMac && route != tapAtTheMac && v.trouble != nil {
		v.trouble("")
	}
	switch route {
	case tapPage:
		return false
	case tapAtTheMac:
		v.noteAt(slog.LevelInfo, "a tap landed on Touch ID's prompt, which only the Mac answers", slog.String("window", w.Name))
		if v.trouble != nil {
			v.trouble(touchIDNote)
		}
		return true
	}
	v.mu.Lock()
	v.front = &w
	v.mu.Unlock()
	if what, pressed := reach.PressInFront(w, p); pressed {
		logger.Debug("a tap pressed a control in a window in front of the page", slog.String("control", what), slog.String("window", w.Name))
		return true
	}
	button := 0
	switch {
	case released&4 != 0:
		button = 2
	case released&2 != 0:
		button = 1
	}
	clicker, ok := v.inner.(appClicker)
	if !ok {
		return true
	}
	v.noteAt(slog.LevelDebug, "a tap went to a window in front of the page", slog.String("at", p.String()), slog.String("window", w.Name), slog.Int("window_id", int(w.ID)), slog.String("bounds", w.Bounds.String()), slog.Int("layer", int(w.Layer)), slog.String("page_at", fmt.Sprint(place)))
	if err := clicker.ClickTo(w.PID, AppWindow{ID: w.ID, Bounds: w.Bounds}, pixel.X, pixel.Y, button, 1); err != nil {
		v.note("a click did not reach the window in front of the page", applog.Err(err))
	}
	return true
}

// keyInFront sends a key to the window in front of the page the last tap
// went to (a popup's field), while it is there; once it is gone (a dialog
// answered), keys go to the page again.
func (v *windowView) keyInFront(keysym uint32, down bool) bool {
	v.mu.Lock()
	front := v.front
	v.mu.Unlock()
	if front == nil {
		return false
	}
	reach, ok := v.viewer.(frontReacher)
	keyer, canKey := v.inner.(appKeyer)
	window := AppWindow{ID: front.ID, Bounds: front.Bounds}
	gone := !ok || !canKey || down && !reach.OnScreen(front.ID)
	if !gone && down {
		if err := v.viewer.FocusWindow(front.PID, window); err != nil {
			v.note("the window in front could not be made its app's key window", applog.Err(err))
			gone = true
		}
	}
	if !gone {
		if err := keyer.KeyTo(front.PID, keysym, down); err != nil {
			v.note("a key did not reach the window in front", applog.Err(err))
			gone = true
		}
	}
	if gone {
		v.mu.Lock()
		if v.front == front {
			v.front = nil
		}
		v.mu.Unlock()
		return false
	}
	return true
}

// Key sends the person's key to the window: it is made its app's key window
// before each press, so a key never lands in another of the app's windows.
func (v *windowView) Key(keysym uint32, down bool) error {
	if v.keyInFront(keysym, down) {
		return nil
	}
	if v.page != nil {
		v.mu.Lock()
		in, known := pageKey(keysym, down, &v.mods)
		v.mu.Unlock()
		if !known || v.toPage(in) {
			return nil
		}
	}
	keyer, ok := v.inner.(appKeyer)
	if !ok {
		return nil
	}
	pid, window, _, err := v.target()
	if err != nil {
		return nil
	}
	// Every press is aimed again: another of the app's windows (the person's)
	// may have become its key window since the last one. A release follows its
	// press; a key that cannot be aimed at the window is not sent.
	if down {
		if err := v.viewer.FocusWindow(pid, window); err != nil {
			v.note("a key was not sent, the window could not be made its app's key window", applog.Err(err))
			return nil
		}
	}
	if err := keyer.KeyTo(pid, keysym, down); err != nil {
		v.note("a key did not reach the window", applog.Err(err))
	}
	return nil
}

func (v *windowView) Close() error { return nil }

// windowPlace is where the browser window placed at rect really is: a
// Chromium window wholly on the agent display, of rect's size (within a few
// points), overlapping it the most. A smaller window over it (a popup) is not
// it.
func windowPlace(onScreen []windowInfo, display, rect image.Rectangle, chromium func(pid int) bool) (image.Rectangle, bool) {
	var best image.Rectangle
	most := 0
	for _, w := range onScreen {
		if w.Layer != 0 || !w.OnScreen || w.PID <= 0 || !w.Bounds.In(display) {
			continue
		}
		if abs(w.Bounds.Dx()-rect.Dx()) > 4 || abs(w.Bounds.Dy()-rect.Dy()) > 4 {
			continue
		}
		overlap := w.Bounds.Intersect(rect)
		if area := overlap.Dx() * overlap.Dy(); area > most && chromium(w.PID) {
			best, most = w.Bounds, area
		}
	}
	return best, most > 0
}

// agentWindowAt picks, from the windows on the screen (front to back), the
// front app window lying on rect that is wholly on the agent display and
// belongs to a Chromium browser: the agent's window, or a page it opened over
// it (a sign-in popup goes where its opener is). Nothing off the agent display
// is ever picked, so the person's own windows never get the person's input
// from a view.
func agentWindowAt(onScreen []windowInfo, display, rect image.Rectangle, chromium func(pid int) bool) (int, AppWindow, bool) {
	for _, w := range onScreen {
		if w.Layer != 0 || !w.OnScreen || w.PID <= 0 || w.ID == 0 || w.Bounds.Empty() {
			continue
		}
		center := image.Pt((w.Bounds.Min.X+w.Bounds.Max.X)/2, (w.Bounds.Min.Y+w.Bounds.Max.Y)/2)
		if !w.Bounds.In(display) || !center.In(rect) || !chromium(w.PID) {
			continue
		}
		return w.PID, AppWindow{ID: w.ID, Bounds: w.Bounds}, true
	}
	return 0, AppWindow{}, false
}
