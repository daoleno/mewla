//go:build darwin && !screenfake

package screen

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/ebitengine/purego/objc"
)

// ViewAgentDisplay holds the agent display under key and starts a capture of
// it; release lets the hold go. Its session's input reaches one app, in the
// background (ClickTo, KeyTo, ScrollTo), at the display's own pixels.
func (b *macBackend) ViewAgentDisplay(ctx context.Context, key string) (Session, image.Rectangle, func(), error) {
	bounds, err := b.HoldAgentDisplay(key)
	if err != nil {
		return nil, image.Rectangle{}, nil, err
	}
	d := &b.agentDisp
	d.mu.Lock()
	var id uint32
	if d.vd != nil {
		id = d.vd.ID
	}
	d.mu.Unlock()
	if id == 0 {
		b.ReleaseAgentDisplay(key)
		return nil, image.Rectangle{}, nil, errors.New("the agent display is gone")
	}
	reshaped, gen := b.agentDisplayReshaped()
	session, err := b.startOn(ctx, id)
	if err != nil {
		b.ReleaseAgentDisplay(key)
		return nil, image.Rectangle{}, nil, err
	}
	shaped := &agentDisplayCapture{start: func() (Session, error) { return b.startOn(ctx, id) }, reshaped: b.agentDisplayReshaped, inner: session, gen: gen, changed: reshaped}
	return shaped, bounds, func() { b.ReleaseAgentDisplay(key) }, nil
}

// agentDisplayCapture is a capture of the agent display that follows its shape:
// when the display takes another (ShapeAgentDisplay), the capture is started
// again at its new size, and its frames are numbered on from the last.
type agentDisplayCapture struct {
	start    func() (Session, error)
	reshaped func() (<-chan struct{}, uint64)

	mu      sync.Mutex
	inner   Session
	gen     uint64
	changed <-chan struct{}
	base    uint64 // the frames before the inner capture began
	last    uint64
	closed  bool
	// excluded is what the picture leaves out, given again to a new capture.
	excluded []uint32
}

func (c *agentDisplayCapture) current() (Session, uint64, <-chan struct{}, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, 0, nil, ErrCaptureStopped
	}
	select {
	case <-c.changed:
		// The display took another shape: a new capture, at its size.
		changed, gen := c.reshaped()
		if c.inner != nil {
			_ = c.inner.Close()
			c.inner = nil
		}
		inner, err := c.start()
		if err != nil {
			return nil, 0, nil, err
		}
		if ex, ok := inner.(pictureExcluder); ok && c.excluded != nil {
			_ = ex.Exclude(c.excluded)
		}
		c.inner, c.gen, c.changed, c.base = inner, gen, changed, c.last
	default:
	}
	return c.inner, c.base, c.changed, nil
}

func (c *agentDisplayCapture) Frame(ctx context.Context, after uint64) (Frame, error) {
	for {
		inner, base, changed, err := c.current()
		if err != nil {
			return Frame{}, err
		}
		var rel uint64
		if after > base {
			rel = after - base
		}
		fctx, cancel := context.WithCancel(ctx)
		go func() {
			select {
			case <-changed:
				cancel()
			case <-fctx.Done():
			}
		}()
		f, err := inner.Frame(fctx, rel)
		cancel()
		select {
		case <-changed:
			if ctx.Err() == nil {
				continue // a frame of the old shape, or a wait the new shape ended
			}
		default:
		}
		if err != nil {
			return Frame{}, err
		}
		f.Seq += base
		c.mu.Lock()
		if f.Seq > c.last {
			c.last = f.Seq
		}
		c.mu.Unlock()
		return f, nil
	}
}

func (c *agentDisplayCapture) session() Session {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.inner
}

func (c *agentDisplayCapture) Pointer(x, y int, buttons uint8) error {
	if s := c.session(); s != nil {
		return s.Pointer(x, y, buttons)
	}
	return ErrCaptureStopped
}

func (c *agentDisplayCapture) Key(keysym uint32, down bool) error {
	if s := c.session(); s != nil {
		return s.Key(keysym, down)
	}
	return ErrCaptureStopped
}

// What the agent display's own capture does with an app's window in the background goes to the capture now.

func (c *agentDisplayCapture) Exclude(windows []uint32) error {
	c.mu.Lock()
	c.excluded = append([]uint32(nil), windows...)
	inner := c.inner
	c.mu.Unlock()
	if ex, ok := inner.(pictureExcluder); ok {
		return ex.Exclude(windows)
	}
	return errors.New("this capture leaves nothing out")
}

func (c *agentDisplayCapture) BackgroundClicks() (bool, string) {
	if clicker, ok := c.session().(appClicker); ok {
		return clicker.BackgroundClicks()
	}
	return false, "the capture is starting again"
}

func (c *agentDisplayCapture) ClickTo(pid int, window AppWindow, x, y, button, clicks int) error {
	if clicker, ok := c.session().(appClicker); ok {
		return clicker.ClickTo(pid, window, x, y, button, clicks)
	}
	return ErrCaptureStopped
}

func (c *agentDisplayCapture) DragTo(pid int, window AppWindow, x, y, dx, dy int) error {
	if dragger, ok := c.session().(appDragger); ok {
		return dragger.DragTo(pid, window, x, y, dx, dy)
	}
	return ErrCaptureStopped
}

func (c *agentDisplayCapture) ScrollTo(pid int, window AppWindow, x, y, dx, dy int) error {
	if scroller, ok := c.session().(appScroller); ok {
		return scroller.ScrollTo(pid, window, x, y, dx, dy)
	}
	return ErrCaptureStopped
}

func (c *agentDisplayCapture) KeyTo(pid int, keysym uint32, down bool) error {
	if keyer, ok := c.session().(appKeyer); ok {
		return keyer.KeyTo(pid, keysym, down)
	}
	return ErrCaptureStopped
}

func (c *agentDisplayCapture) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.inner != nil {
		err := c.inner.Close()
		c.inner = nil
		return err
	}
	return nil
}

// PersonScreen is the person's own display (global points): the main one, or
// another that is not Mewla's agent display.
func (b *macBackend) PersonScreen() (image.Rectangle, bool) {
	displays, err := activeDisplays()
	if err != nil {
		return image.Rectangle{}, false
	}
	var other image.Rectangle
	found := false
	for _, display := range displays {
		if isAgentDisplay(display.ID) {
			continue
		}
		if display.Main {
			return display.Bounds, true
		}
		if !found {
			other, found = display.Bounds, true
		}
	}
	return other, found
}

// AgentWindowAt is the front browser window on rect of the agent display.
func (b *macBackend) AgentWindowAt(rect image.Rectangle) (int, AppWindow, bool) {
	d := &b.agentDisp
	d.mu.Lock()
	display := d.bounds
	present := d.vd != nil
	d.mu.Unlock()
	if !present {
		return 0, AppWindow{}, false
	}
	onScreen, err := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop)
	if err != nil {
		return 0, AppWindow{}, false
	}
	return agentWindowAt(onScreen, display, rect, func(pid int) bool { return appBundle(pid).chromium })
}

// WindowPlace is where the browser window placed at rect really is.
func (b *macBackend) WindowPlace(rect image.Rectangle) (image.Rectangle, bool) {
	d := &b.agentDisp
	d.mu.Lock()
	display := d.bounds
	present := d.vd != nil
	d.mu.Unlock()
	if !present {
		return image.Rectangle{}, false
	}
	onScreen, err := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop)
	if err != nil {
		return image.Rectangle{}, false
	}
	return windowPlace(onScreen, display, rect, func(pid int) bool { return appBundle(pid).chromium })
}

// WindowAround is the browser window holding a page laid out for the phone.
func (b *macBackend) WindowAround(content image.Rectangle) (image.Rectangle, bool) {
	d := &b.agentDisp
	d.mu.Lock()
	display := d.bounds
	present := d.vd != nil
	d.mu.Unlock()
	if !present {
		return image.Rectangle{}, false
	}
	onScreen, err := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop)
	if err != nil {
		return image.Rectangle{}, false
	}
	return windowAround(onScreen, display, content, func(pid int) bool { return appBundle(pid).chromium })
}

// TapTarget is what a tap at p on a view of the window at place reaches.
func (b *macBackend) TapTarget(place image.Rectangle, others []image.Rectangle, leftOut []uint32, p image.Point) (windowInfo, tapRoute) {
	onScreen, err := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop)
	if err != nil {
		return windowInfo{}, tapPage
	}
	self := os.Getpid()
	return tapTarget(onScreen, place, others, leftOut, p, func(pid int) bool { return appBundle(pid).chromium }, func(pid int) bool {
		return pid != self && isApp(pid)
	})
}

// OnScreen says whether the window is still on the screen.
func (b *macBackend) OnScreen(id uint32) bool {
	onScreen, err := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop)
	if err != nil {
		return true
	}
	for _, w := range onScreen {
		if w.ID == id {
			return true
		}
	}
	return false
}

// PressInFront presses, by Accessibility, the control at p in a window in
// front of the agent's page: a sheet's (a file field's open panel is a sheet
// on the agent's window, and no background click reaches it: 12-01, a macOS
// runner), a browser dialog's (its passkey dialog), a system prompt's. A
// page's own elements (a popup's) are never pressed this way: a background
// click takes them.
func (b *macBackend) PressInFront(w windowInfo, p image.Point) (string, bool) {
	if !loadApps() {
		return "", false
	}
	var what string
	pressed := false
	withPool(func() {
		system := axLib.createSystemWide()
		if system == 0 {
			return
		}
		defer axLib.release(system)
		var hit uintptr
		if appsLib.elementAt(system, float32(p.X), float32(p.Y), &hit) != 0 || hit == 0 {
			return
		}
		// The hit and its ancestors, up to the sheet or the window.
		chain := []uintptr{hit}
		defer func() {
			for _, e := range chain {
				axLib.release(e)
			}
		}()
		var owner int32
		if appsLib.getPid(hit, &owner) != 0 || int(owner) != w.PID {
			return // another app's window lies there now
		}
		for e := hit; len(chain) < 16; {
			role := axString(e, "AXRole")
			if role == "AXWebArea" {
				return
			}
			if role == "AXSheet" || role == "AXWindow" {
				break
			}
			parent, code := axCopy(e, "AXParent")
			if code != 0 || parent == 0 {
				break
			}
			chain = append(chain, parent)
			e = parent
		}
		for _, e := range chain[:min(len(chain), 4)] {
			role := axString(e, "AXRole")
			if slices.Contains(pressContainers, role) {
				break
			}
			title := axString(e, "AXTitle")
			if title == "" {
				title = axString(e, "AXDescription")
			}
			what = strings.TrimPrefix(role, "AX")
			if title != "" {
				what += fmt.Sprintf(" %q", oneLine(title))
			}
			if slices.Contains(axActionNames(e), "AXPress") {
				pressed = actOnElement(Element{Role: role, Title: title, ref: e}, "AXPress", "") == nil
				return
			}
		}
		// A row of a list (a file in the open panel) is chosen.
		for _, e := range chain {
			if axString(e, "AXRole") == "AXRow" {
				yes := objc.ID(objc.GetClass("NSNumber")).Send(objc.RegisterName("numberWithBool:"), true)
				selected := axLib.createString(0, "AXSelected", cfStringEncodingUTF8)
				defer axLib.release(selected)
				what, pressed = "Row", appsLib.setAttribute(e, selected, uintptr(yes)) == 0
				return
			}
		}
	})
	return what, pressed
}

// PageArea is where the page of the browser window at place lies: Chrome
// tells Accessibility its page's scroll area (below the tabs, the toolbar and
// any infobar), even with no assistive app on (12-01, a macOS runner: the
// scroll area at the page's own rectangle). What lies at the bottom middle of
// the window is asked, and its ancestors up to the window, which must be the
// one at place (a popup over it is not).
func (b *macBackend) PageArea(place image.Rectangle) (image.Rectangle, bool) {
	if !loadApps() {
		return image.Rectangle{}, false
	}
	onScreen, err := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop)
	if err != nil {
		return image.Rectangle{}, false
	}
	pid := 0
	for _, w := range onScreen {
		if w.Layer == 0 && w.Bounds == place && appBundle(w.PID).chromium {
			pid = w.PID
		}
	}
	if pid == 0 {
		return image.Rectangle{}, false
	}
	var page image.Rectangle
	withPool(func() {
		app := appsLib.createApplication(int32(pid))
		if app == 0 {
			return
		}
		defer axLib.release(app)
		var el uintptr
		at := image.Pt((place.Min.X+place.Max.X)/2, place.Max.Y-12)
		if appsLib.elementAt(app, float32(at.X), float32(at.Y), &el) != 0 || el == 0 {
			return
		}
		var found image.Rectangle
		for depth := 0; depth < 16 && el != 0; depth++ {
			role := axString(el, "AXRole")
			pos, size, ok := windowFrame(el)
			frame := image.Rect(int(pos.X), int(pos.Y), int(pos.X+size.W), int(pos.Y+size.H))
			switch {
			case role == "AXWindow":
				if ok && abs(frame.Min.X-place.Min.X) <= 2 && abs(frame.Min.Y-place.Min.Y) <= 2 && sameSize(frame, place) {
					page = found
				}
				axLib.release(el)
				return
			case found.Empty() && ok && (role == "AXScrollArea" || role == "AXWebArea") &&
				abs(frame.Dx()-place.Dx()) <= 4 && abs(frame.Max.Y-place.Max.Y) <= 4 && frame.Min.Y > place.Min.Y:
				found = frame
			}
			parent, code := axCopy(el, "AXParent")
			axLib.release(el)
			el = 0
			if code == 0 {
				el = parent
			}
		}
		if el != 0 {
			axLib.release(el)
		}
	})
	return page, !page.Empty()
}

// LeaveOut is what a view of the browser window at place leaves out of its
// picture (leaveOut): apps' windows over it, by their activation policy. A
// regular app (one in the Dock) is the person's or a parked one; the system's
// prompts come from processes that are not (on a MacBook, 12-01: the open and
// save panel's service and AuthenticationServicesAgent are prohibited,
// coreautha, which asks for Touch ID, is an accessory), and they stay.
func (b *macBackend) LeaveOut(place image.Rectangle, others []image.Rectangle) []uint32 {
	onScreen, err := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop)
	if err != nil {
		return nil
	}
	self := os.Getpid()
	return leaveOut(onScreen, place, others, func(pid int) bool { return appBundle(pid).chromium }, func(pid int) bool {
		return pid != self && isApp(pid)
	})
}

// isApp says whether pid is an app with a Dock icon
// (NSApplicationActivationPolicyRegular).
func isApp(pid int) bool {
	app := false
	withPool(func() {
		running := objc.ID(objc.GetClass("NSRunningApplication")).Send(objc.RegisterName("runningApplicationWithProcessIdentifier:"), int32(pid))
		if running == 0 {
			return
		}
		app = objc.Send[int64](running, objc.RegisterName("activationPolicy")) == 0
	})
	return app
}

// FocusWindow makes window its app's key window without raising it.
func (b *macBackend) FocusWindow(pid int, window AppWindow) error {
	k := loadSkyLight()
	if k.why != "" {
		return errors.New(k.why)
	}
	return k.focusWithoutRaise(pid, window.ID)
}

// ScrollTo scrolls one notch in a window of the app with pid, at framebuffer
// pixel (x, y), without the pointer: the event carries the window's routing
// fields, as a background click's do.
func (s *macSession) ScrollTo(pid int, window AppWindow, x, y, dx, dy int) error {
	k := loadSkyLight()
	if k.why != "" {
		return errors.New(k.why)
	}
	px, py := s.input.point(image.Pt(x, y))
	event := mac.CGEventCreateScrollWheelEvent2(s.source0, cgScrollUnitLine, 2, int32(-dy*3), int32(-dx*3), 0)
	if event == 0 {
		return errors.New("couldn't make the scroll event")
	}
	defer mac.CFRelease(event)
	mac.CGEventSetLocation(event, cgPoint{px, py})
	k.setField(event, fieldTargetPID, int64(pid))
	k.setField(event, fieldWindowNumber, int64(window.ID))
	k.setField(event, fieldWindowUnder, int64(window.ID))
	k.setField(event, fieldWindowUnderCan, int64(window.ID))
	k.post(int32(pid), event)
	return nil
}

var (
	_ agentDisplayViewer = (*macBackend)(nil)
	_ windowLeaver       = (*macBackend)(nil)
	_ windowArounder     = (*macBackend)(nil)
	_ frontReacher       = (*macBackend)(nil)
	_ pageFinder         = (*macBackend)(nil)
	_ appScroller        = (*macSession)(nil)
	_ pictureExcluder    = (*macSession)(nil)
)
