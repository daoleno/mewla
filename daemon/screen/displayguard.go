package screen

import (
	"image"
	"time"
)

// The agent display is the agents' alone. A window of the person's that comes
// to lie on it is out of their sight for as long as the display is there: on
// a MacBook (12-01) a Finder window and Mewla's own sat on it for an hour. The
// window server puts windows there by itself (back onto a display of the
// identity it had when they were last on one, onto the display that has the
// focus when an app opens one), and a park that was never undone leaves an
// app there. Whatever the cause, while the display is there every window on it
// that is not an agent's is put back on the person's screen at once, and when
// the display goes nothing is left on it for the window server to move or
// shrink (see the darwin guard).

// displayInfo is one active display.
type displayInfo struct {
	ID     uint32
	Main   bool
	Bounds image.Rectangle
}

// The main display is the person's too. It holds the menu bar, the Dock, the desktop and the lock screen, so an agent
// display that is main leaves the person looking at a screen with nothing on it: a Mac mini (12-07) whose only monitor
// slept had the agent display made main, and kept it so when the monitor woke, and Screen Sharing showed black. Only
// with no display of the person's awake (truly headless) may the agent display be main, since macOS has no other; as
// soon as one is there again (a monitor waking, a Screen Sharing session's display) main goes back to it.

// mainBack is where each display goes to make a display of the person's main again, and which one that is: prefer
// (the person's last main) if it is there, else the largest. The person's displays keep their places among themselves
// and the agent displays go to their right, top aligned. ok is false when there is nothing to do: the main display is
// not an agent display, or no display of the person's is there to take its place. agent says whether a display is an
// agent display; person whether one may be the person's main (awake, not a mirror of another).
func mainBack(displays []displayInfo, prefer uint32, agent, person func(id uint32) bool) (origins map[uint32]image.Point, main uint32, ok bool) {
	agentMain := false
	var to displayInfo
	for _, d := range displays {
		if d.Main && agent(d.ID) {
			agentMain = true
		}
		if agent(d.ID) || !person(d.ID) {
			continue
		}
		area := func(r image.Rectangle) int { return r.Dx() * r.Dy() }
		if to.ID == 0 || d.ID == prefer || (to.ID != prefer && area(d.Bounds) > area(to.Bounds)) {
			to = d
		}
	}
	if !agentMain || to.ID == 0 {
		return nil, 0, false
	}
	origins = map[uint32]image.Point{}
	right := 0
	for _, d := range displays {
		if agent(d.ID) || !person(d.ID) {
			continue
		}
		at := d.Bounds.Min.Sub(to.Bounds.Min)
		origins[d.ID] = at
		right = max(right, at.X+d.Bounds.Dx())
	}
	for _, d := range displays {
		if agent(d.ID) {
			origins[d.ID] = image.Pt(right, 0)
			right += d.Bounds.Dx()
		}
	}
	return origins, to.ID, true
}

// strayKeep says which windows on the agent display stay there.
type strayKeep struct {
	// parked are the apps agents moved there (ParkApp): they go back when
	// their agent is done.
	parked map[int]bool
	// app says whether pid is an app the person uses (one with a Dock icon).
	// The system's own prompts and panels (a Touch ID or passkey sheet, an open
	// panel an agent's page asked for) are not, and stay with what asked.
	app func(pid int) bool
	// browser says whether pid is the browser the agents' windows are in.
	browser func(pid int) bool
	// agentWindows are where the agents' browser windows are (global points).
	// A browser window over one of them is that agent's or its page's (a popup,
	// a sign-in); another is the person's, or an agent's that outlived it.
	agentWindows []image.Rectangle
	self         int
}

// strayMinSide is the smallest window that is a window the person uses: an
// app's one-point helpers and its menu bar's strip on the display are not.
const strayMinSide = 50

// strayWindows are the windows on display (global points) that are not an
// agent's, from onScreen (the window server's list, front to back).
func strayWindows(onScreen []windowInfo, display image.Rectangle, keep strayKeep) []windowInfo {
	var out []windowInfo
	for _, w := range onScreen {
		if w.Layer != 0 || w.PID <= 0 || w.PID == keep.self || w.Bounds.Dx() < strayMinSide || w.Bounds.Dy() < strayMinSide {
			continue
		}
		// On the display: most of it lies there (a window the person dragged
		// part way over the edge is theirs to drag back).
		on := w.Bounds.Intersect(display)
		if on.Dx()*on.Dy()*2 <= w.Bounds.Dx()*w.Bounds.Dy() {
			continue
		}
		if keep.parked[w.PID] {
			continue
		}
		if keep.browser != nil && keep.browser(w.PID) {
			if overlapsAny(w.Bounds, keep.agentWindows) {
				continue
			}
		} else if keep.app != nil && !keep.app(w.PID) {
			continue
		}
		out = append(out, w)
	}
	return out
}

func overlapsAny(r image.Rectangle, list []image.Rectangle) bool {
	for _, o := range list {
		if r.Overlaps(o) {
			return true
		}
	}
	return false
}

// strayMenuBar is room left at the top of the person's display for its menu
// bar; the window server keeps a window below it anyway.
const strayMenuBar = 25

// strayHome is where a window at w on the agent display (display) goes on the
// person's display (home): at the same place from the top left, moved in as
// little as it takes to lie on home whole, at its own size (a window larger
// than home keeps its top left corner on it).
func strayHome(w, display, home image.Rectangle) image.Point {
	at := home.Min.Add(w.Min.Sub(display.Min))
	top := home.Min.Y + strayMenuBar
	at.X = max(min(at.X, home.Max.X-w.Dx()), home.Min.X)
	at.Y = max(min(at.Y, home.Max.Y-w.Dy()), top)
	return at
}

// strayBrowserGrace is how long a browser window on the agent display may lie
// over no agent's window before it is put back: an agent's window is there
// before its place is listed (it opens, then its page connects).
const strayBrowserGrace = 3 * time.Second

// strayTries is how many times a window is moved before it is left (a full
// screen window, an app that refuses), and said once.
const strayTries = 3

// strayClock is what the guard knows of the strays it has seen.
type strayClock struct {
	seen  map[uint32]time.Time
	tries map[uint32]int
}

// due are the strays to put back now: an app's at once, a browser's once it
// has been a stray for the grace, none that was tried too often. A window no
// longer a stray is forgotten.
func (c *strayClock) due(strays []windowInfo, browser func(pid int) bool, now time.Time) []windowInfo {
	if c.seen == nil {
		c.seen, c.tries = map[uint32]time.Time{}, map[uint32]int{}
	}
	present := map[uint32]bool{}
	var out []windowInfo
	for _, w := range strays {
		present[w.ID] = true
		first, ok := c.seen[w.ID]
		if !ok {
			first = now
			c.seen[w.ID] = now
		}
		if c.tries[w.ID] >= strayTries {
			continue
		}
		if browser != nil && browser(w.PID) && now.Sub(first) < strayBrowserGrace {
			continue
		}
		out = append(out, w)
	}
	for id := range c.seen {
		if !present[id] {
			delete(c.seen, id)
			delete(c.tries, id)
		}
	}
	return out
}

// tried counts a move of the window and says whether it was its last try.
func (c *strayClock) tried(id uint32) (last bool) {
	if c.tries == nil {
		c.tries = map[uint32]int{}
	}
	c.tries[id]++
	return c.tries[id] == strayTries
}

// agentDisplayGuard is an agent display that puts back what is not an agent's;
// it is told where the agents' browser windows are, and tells when the display
// moved (moved: it was at was, and it and the windows on it moved by by).
type agentDisplayGuard interface {
	SetAgentWindowPlaces(places func() []image.Rectangle, moved func(was image.Rectangle, by image.Point))
}

// GuardAgentWindows tells the agent display's guard where the agents' browser
// windows are, so it leaves them (and their pages' popups) where they are.
func (s *Service) GuardAgentWindows(a *AgentWindows) {
	if guard, ok := s.backend.(agentDisplayGuard); ok && a != nil {
		guard.SetAgentWindowPlaces(a.places, a.displayMoved)
	}
}

// displayMoved moves the places of the windows that were on the agent display
// (at was) by as much as it moved: the window server moves a display's windows
// with it (giving main back to the person's display moves the agent display).
func (a *AgentWindows) displayMoved(was image.Rectangle, by image.Point) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, w := range a.windows {
		if w.rect.Overlaps(was) {
			w.rect = w.rect.Add(by)
		}
	}
	for _, owner := range a.owners {
		if owner.fit.content.Overlaps(was) {
			owner.fit.content = owner.fit.content.Add(by)
		}
	}
}

// places are where the listed agents' windows were placed (global points).
func (a *AgentWindows) places() []image.Rectangle {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]image.Rectangle, 0, len(a.windows))
	for _, w := range a.windows {
		out = append(out, w.rect)
	}
	// A window laid out for the phone is where its page is now.
	for _, owner := range a.owners {
		if !owner.fit.content.Empty() {
			out = append(out, owner.fit.content)
		}
	}
	return out
}
