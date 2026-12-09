package screen

import (
	"image"
	"maps"
	"slices"
	"testing"
	"time"
)

// The MacBook of 12-01: the agent display right of the built-in one, an agent's browser window in its first
// quarter, and on it the person's Finder (where the window server put it back, at its old place from the top left),
// Mewla's own window (a park never undone) and the system's Touch ID sheet over the agent's page.
var (
	guardBuiltIn = image.Rect(0, 0, 1512, 982)
	guardDisplay = image.Rect(1512, 0, 3112, 1000)
)

const (
	guardChrome = 92085
	guardFinder = 708
	guardMewla  = 35617
	guardAuth   = 900 // coreautha: not an app
	guardSelf   = 77
	guardParked = 4242
)

func guardKeep(agentWindows ...image.Rectangle) strayKeep {
	return strayKeep{
		parked:       map[int]bool{guardParked: true},
		app:          func(pid int) bool { return pid != guardAuth },
		browser:      func(pid int) bool { return pid == guardChrome },
		agentWindows: agentWindows,
		self:         guardSelf,
	}
}

func ids(list []windowInfo) []uint32 {
	var out []uint32
	for _, w := range list {
		out = append(out, w.ID)
	}
	return out
}

func TestStrayWindowsAreThePersonsOnTheAgentDisplay(t *testing.T) {
	agentCell := image.Rect(1512, 30, 2312, 530)
	onScreen := []windowInfo{
		{ID: 1, PID: guardAuth, Layer: 0, Bounds: image.Rect(1700, 200, 2100, 500)},                // Touch ID sheet over the page: stays
		{ID: 2, PID: guardFinder, Layer: 0, Bounds: image.Rect(1726, 33, 2619, 893)},               // the person's Finder: stray
		{ID: 3, PID: guardMewla, Layer: 0, Bounds: image.Rect(1552, 60, 2352, 660)},                // Mewla's window: stray
		{ID: 4, PID: guardChrome, Layer: 0, Bounds: image.Rect(1512, 37, 2312, 537)},               // the agent's window: stays
		{ID: 5, PID: guardChrome, Layer: 0, Bounds: image.Rect(1700, 100, 2180, 670)},              // a popup over it (Bitwarden): stays
		{ID: 6, PID: guardChrome, Layer: 0, Bounds: image.Rect(2400, 520, 3000, 900)},              // a Chrome window over no agent's: stray
		{ID: 7, PID: guardParked, Layer: 0, Bounds: image.Rect(2352, 60, 3000, 500)},               // an app an agent parked: stays
		{ID: 8, PID: guardFinder, Layer: 0, Bounds: image.Rect(100, 100, 800, 600)},                // the person's, on their screen
		{ID: 9, PID: guardFinder, Layer: 0, Bounds: image.Rect(1300, 100, 1700, 600)},              // mostly on their screen: theirs to drag
		{ID: 10, PID: guardMewla, Layer: 0, Bounds: image.Rect(1512, 0, 3112, 30)},                 // Mewla's menu bar strip there
		{ID: 11, PID: guardChrome, Layer: 0, Bounds: image.Rect(1600, 600, 1601, 601)},             // a one-point helper window
		{ID: 12, PID: guardFinder, Layer: 25, Bounds: image.Rect(1512, 0, 3112, 30)},               // the menu bar's layer
		{ID: 13, PID: guardSelf, Layer: 0, Bounds: image.Rect(2000, 300, 2400, 700)},               // this process's own
		{ID: 14, PID: guardFinder, Layer: 0, Bounds: image.Rect(1400, 100, 2200, 600)},             // more than half on it
		{ID: 15, PID: 0, Layer: 0, Bounds: image.Rect(1600, 100, 2000, 400)},                       // no owner
		{ID: 16, PID: guardFinder, Layer: 0, Bounds: image.Rect(3000, 900, 3500, 1300)},            // corner only: little on it
		{ID: 17, PID: guardMewla, Layer: 0, Bounds: image.Rect(guardDisplay.Min.X, 0, 3112, 1000)}, // full display (full screen)
	}
	got := ids(strayWindows(onScreen, guardDisplay, guardKeep(agentCell)))
	want := []uint32{2, 3, 6, 14, 17}
	if !slices.Equal(got, want) {
		t.Fatalf("strays %v, want %v", got, want)
	}
	// With no agent window listed, every browser window there is a stray too.
	got = ids(strayWindows(onScreen, guardDisplay, guardKeep()))
	want = []uint32{2, 3, 4, 5, 6, 14, 17}
	if !slices.Equal(got, want) {
		t.Fatalf("with no agent windows: strays %v, want %v", got, want)
	}
	// The last look before the display goes: nothing is a browser's to keep.
	last := guardKeep(agentCell)
	last.browser = nil
	got = ids(strayWindows(onScreen, guardDisplay, last))
	want = []uint32{2, 3, 4, 5, 6, 14, 17}
	if !slices.Equal(got, want) {
		t.Fatalf("the last look: strays %v, want %v", got, want)
	}
}

func TestStrayHomeKeepsThePlaceAndTheSize(t *testing.T) {
	for _, c := range []struct {
		name string
		w    image.Rectangle
		want image.Point
	}{
		// The Finder window of 12-01 goes back where it came from.
		{"same place", image.Rect(1726, 33, 2619, 893), image.Pt(214, 33)},
		{"right edge", image.Rect(2900, 100, 3100, 300), image.Pt(1312, 100)},
		{"bottom edge", image.Rect(1600, 900, 1900, 1000), image.Pt(88, 882)},
		{"under the menu bar", image.Rect(1600, 0, 1900, 300), image.Pt(88, strayMenuBar)},
		{"wider than the screen", image.Rect(1512, 100, 3112, 400), image.Pt(0, 100)},
		{"taller than the screen", image.Rect(1600, 0, 1900, 1000), image.Pt(88, strayMenuBar)},
	} {
		if got := strayHome(c.w, guardDisplay, guardBuiltIn); got != c.want {
			t.Errorf("%s: %v goes to %v, want %v", c.name, c.w, got, c.want)
		}
	}
	// On a home display that is not at the origin.
	left := image.Rect(-1920, 0, 0, 1080)
	if got := strayHome(image.Rect(1726, 33, 2619, 893), guardDisplay, left); got != image.Pt(-1706, 33) {
		t.Errorf("on a display left of the main one: %v", got)
	}
}

func TestStrayClockPutsAnAppBackAtOnceAndABrowserWindowAfterItsGrace(t *testing.T) {
	var c strayClock
	browser := func(pid int) bool { return pid == guardChrome }
	t0 := time.Unix(1000, 0)
	finder := windowInfo{ID: 2, PID: guardFinder}
	chrome := windowInfo{ID: 6, PID: guardChrome}
	if got := ids(c.due([]windowInfo{finder, chrome}, browser, t0)); !slices.Equal(got, []uint32{2}) {
		t.Fatalf("at first sight: %v, want the app's window only", got)
	}
	if got := ids(c.due([]windowInfo{finder, chrome}, browser, t0.Add(strayBrowserGrace-time.Millisecond))); !slices.Equal(got, []uint32{2}) {
		t.Fatalf("within the grace: %v", got)
	}
	if got := ids(c.due([]windowInfo{chrome}, browser, t0.Add(strayBrowserGrace))); !slices.Equal(got, []uint32{6}) {
		t.Fatalf("after the grace: %v, want the browser window", got)
	}
	// A browser window that went (an agent's place got listed) and came back starts its grace again.
	c.due(nil, browser, t0.Add(4*time.Second))
	if got := ids(c.due([]windowInfo{chrome}, browser, t0.Add(5*time.Second))); len(got) != 0 {
		t.Fatalf("seen again: %v, want a new grace", got)
	}
	// A window that won't move is tried strayTries times, and the last says so.
	for i := 1; i <= strayTries; i++ {
		if got := ids(c.due([]windowInfo{finder}, browser, t0)); !slices.Equal(got, []uint32{2}) {
			t.Fatalf("try %d: %v", i, got)
		}
		if last := c.tried(finder.ID); last != (i == strayTries) {
			t.Fatalf("try %d: last %t", i, last)
		}
	}
	if got := c.due([]windowInfo{finder}, browser, t0); len(got) != 0 {
		t.Fatalf("after its tries: %v, want it left", ids(got))
	}
	// Once it is off the display it is forgotten, and tried again should it come back.
	c.due(nil, browser, t0)
	if got := ids(c.due([]windowInfo{finder}, browser, t0)); !slices.Equal(got, []uint32{2}) {
		t.Fatalf("back again: %v", got)
	}
}

func TestAgentWindowPlacesAreTheListedWindows(t *testing.T) {
	a := newAgentWindows(nil)
	a.Opened("c1", "mh-a", image.Rect(1512, 0, 2312, 500))
	a.Opened("c2", "mh-b", image.Rect(2312, 0, 3112, 500))
	got := a.places()
	if len(got) != 2 {
		t.Fatalf("places %v", got)
	}
	a.Closed("c1")
	if got := a.places(); !slices.Equal(got, []image.Rectangle{image.Rect(2312, 0, 3112, 500)}) {
		t.Fatalf("after one closed: %v", got)
	}
}

// The Mac mini of 12-07: its one monitor (1920x1080 points) slept, the agent display was made main, and the monitor
// woke to the left of it, not main. Screen Sharing showed black: the menu bar, the desktop and the lock screen were on
// the agent display.
const (
	mainMonitor = 1
	mainAgent   = 2
	mainSharing = 3 // a Screen Sharing session's display
	mainSide    = 4 // a second monitor of the person's
)

func mainAgentOnly(id uint32) bool { return id == mainAgent }

func awakeExcept(asleep ...uint32) func(uint32) bool {
	return func(id uint32) bool { return !slices.Contains(asleep, id) }
}

func TestMainGoesBackToThePersonsDisplay(t *testing.T) {
	woke := []displayInfo{
		{ID: mainAgent, Main: true, Bounds: image.Rect(0, 0, 1600, 1000)},
		{ID: mainMonitor, Bounds: image.Rect(-1920, 0, 0, 1080)},
	}
	origins, main, ok := mainBack(woke, mainMonitor, mainAgentOnly, awakeExcept())
	if !ok || main != mainMonitor {
		t.Fatalf("the monitor woke beside an agent display that is main: ok %t, main %d", ok, main)
	}
	want := map[uint32]image.Point{mainMonitor: {0, 0}, mainAgent: {1920, 0}}
	if !maps.Equal(origins, want) {
		t.Fatalf("origins %v, want the monitor at the top left and the agent display to its right: %v", origins, want)
	}
	// The person's main is theirs: nothing to do, whatever else is there.
	theirs := []displayInfo{
		{ID: mainMonitor, Main: true, Bounds: image.Rect(0, 0, 1920, 1080)},
		{ID: mainAgent, Bounds: image.Rect(1920, 0, 3520, 1000)},
	}
	if _, _, ok := mainBack(theirs, mainMonitor, mainAgentOnly, awakeExcept()); ok {
		t.Fatal("the person's display is main; nothing is to move")
	}
}

// Truly headless: with no display of the person's there or awake, macOS has no display but the agent display to make
// main, and it stays main. The moment one is there again, main goes to it.
func TestMainStaysOnTheAgentDisplayOnlyWhileTheMacIsHeadless(t *testing.T) {
	alone := []displayInfo{{ID: mainAgent, Main: true, Bounds: image.Rect(0, 0, 1600, 1000)}}
	if _, _, ok := mainBack(alone, mainMonitor, mainAgentOnly, awakeExcept()); ok {
		t.Fatal("the agent display is the only display; it has to be main")
	}
	asleep := append(alone, displayInfo{ID: mainMonitor, Bounds: image.Rect(1600, 0, 3520, 1080)})
	if _, _, ok := mainBack(asleep, mainMonitor, mainAgentOnly, awakeExcept(mainMonitor)); ok {
		t.Fatal("a monitor that sleeps can't take main")
	}
	if _, main, ok := mainBack(asleep, mainMonitor, mainAgentOnly, awakeExcept()); !ok || main != mainMonitor {
		t.Fatalf("the monitor woke: ok %t, main %d, want main back on it", ok, main)
	}
	// The monitor still asleep, a Screen Sharing session brings a display of its own: that is the person's now.
	sharing := append(asleep, displayInfo{ID: mainSharing, Bounds: image.Rect(-1440, 0, 0, 900)})
	origins, main, ok := mainBack(sharing, mainMonitor, mainAgentOnly, awakeExcept(mainMonitor))
	if !ok || main != mainSharing {
		t.Fatalf("Screen Sharing's display came: ok %t, main %d, want it main", ok, main)
	}
	if origins[mainSharing] != (image.Point{}) || origins[mainAgent] != image.Pt(1440, 0) {
		t.Fatalf("origins %v", origins)
	}
	if _, asleepMoved := origins[mainMonitor]; asleepMoved {
		t.Fatalf("the sleeping monitor is left as the window server has it: %v", origins)
	}
}

// Main goes to the person's last main if it is there, else to their largest display; their displays keep their
// places among themselves, and a mirror (which follows its master) is neither chosen nor moved.
func TestMainGoesToThePersonsLastMainAndKeepsTheirArrangement(t *testing.T) {
	displays := []displayInfo{
		{ID: mainAgent, Main: true, Bounds: image.Rect(0, 0, 1600, 1000)},
		{ID: mainSide, Bounds: image.Rect(1600, 0, 4160, 1440)},      // larger
		{ID: mainMonitor, Bounds: image.Rect(4160, 200, 6080, 1280)}, // the person's last main, right of it
		{ID: mainSharing, Bounds: image.Rect(1600, 0, 4160, 1440)},   // mirrors mainSide
	}
	mirror := func(id uint32) bool { return id != mainSharing }
	origins, main, ok := mainBack(displays, mainMonitor, mainAgentOnly, mirror)
	if !ok || main != mainMonitor {
		t.Fatalf("ok %t, main %d, want the person's last main", ok, main)
	}
	want := map[uint32]image.Point{mainMonitor: {0, 0}, mainSide: {-2560, -200}, mainAgent: {1920, 0}}
	if !maps.Equal(origins, want) {
		t.Fatalf("origins %v, want %v", origins, want)
	}
	if _, main, _ := mainBack(displays, 0, mainAgentOnly, mirror); main != mainSide {
		t.Fatalf("no last main known: %d, want the largest", main)
	}
}

// The window server moves the agents' windows with their display; their listed places follow, so the guard doesn't
// take an agent's window for the person's. A window that was not on it (laid out on the person's screen) stays.
func TestAgentWindowPlacesFollowTheDisplay(t *testing.T) {
	a := newAgentWindows(nil)
	was := image.Rect(0, 0, 1600, 1000)
	a.Opened("c1", "mh-a", image.Rect(40, 60, 840, 560))
	a.Opened("c2", "mh-b", image.Rect(-1880, 60, -1080, 560)) // on the person's display
	a.displayMoved(was, image.Pt(1920, 0))
	got := a.places()
	slices.SortFunc(got, func(x, y image.Rectangle) int { return x.Min.X - y.Min.X })
	want := []image.Rectangle{image.Rect(-1880, 60, -1080, 560), image.Rect(1960, 60, 2760, 560)}
	if !slices.Equal(got, want) {
		t.Fatalf("places %v, want %v", got, want)
	}
}
