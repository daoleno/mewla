//go:build windows && !screenfake

package screen

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/winvdd"
	"golang.org/x/sys/windows"
)

// What AgentWindows asks of a backend with an agents' display, checked here so a changed interface fails the
// Windows build rather than leaving the display unused.
var (
	_ appParker          = (*windowsBackend)(nil)
	_ agentDisplayReady  = (*windowsBackend)(nil)
	_ agentDisplayHolder = (*windowsBackend)(nil)
	_ agentDisplayShaper = (*windowsBackend)(nil)
	_ agentDisplayViewer = (*windowsBackend)(nil)
	_ agentDisplayGuard  = (*windowsBackend)(nil)
	_ pageFinder         = (*windowsBackend)(nil)
	_ windowArounder     = (*windowsBackend)(nil)
	_ personScreener     = (*windowsBackend)(nil)
)

// On Windows the agents' display is a monitor of the Virtual Display Driver
// (winvdd), as the Mac's is a virtual display: attached to the desktop off the
// person's screen (touching it at one corner, so their pointer does not wander
// there) when an agent's browser window or app first needs it, and detached
// when nothing is on it. The agents' Chrome windows open there (agentuse's
// bridge places them in its quarters), the apps agents act on are moved
// there, and a guard puts back on the person's screen any window of theirs
// that lands on it. While the person looks at an agent's window it takes the
// shape of their view, a mode change of the same monitor, so the windows on it
// stay on it.
//
// The driver is the person's choice (Settings › Agents › Virtual screen):
// turning it on installs it once, with Windows's administrator consent at the
// computer; from then on Mewla drives it as the signed-in user.

var (
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procEnumChildWindows = user32.NewProc("EnumChildWindows")
	procGetClassNameW    = user32.NewProc("GetClassNameW")
	procIsWindow         = user32.NewProc("IsWindow")
	procShowWindowAsync  = user32.NewProc("ShowWindowAsync")
)

type winAgentDisplay struct {
	mu       sync.Mutex
	attached bool
	bounds   image.Rectangle
	holds    map[string]bool
	// saved are the windows of the apps moved onto the display, where they
	// were (pixels), to put back; slots their places on it.
	saved map[int][]winPlace
	slots map[int]int
	// places are where the agents' browser windows are, for the guard, which
	// runs until guardStop closes.
	places    func() []image.Rectangle
	guardStop chan struct{}
	// While a person views a window on it, the display takes the shape of
	// their view (ShapeAgentDisplay): shaped then, with the windows on it
	// saved to put back when it takes its own shape again. shapeGen counts
	// the shapes it took, and reshaped is closed (and made anew) at each.
	shaped     bool
	shapeSaved []winPlace
	shapeGen   uint64
	reshaped   chan struct{}

	// The switch: on, whether an install runs, and its last failure.
	on         bool
	installing bool
	dir        string
}

type winPlace struct {
	hwnd windows.HWND
	rect image.Rectangle
}

var (
	errAgentDisplayOff        = errors.New("the agents' display is off (Settings › Agents › Virtual screen)")
	errAgentDisplayInstalling = errors.New("the agents' display is being added: Windows is asking for administrator consent at the computer")
	errAgentDisplayMissing    = errors.New("the agents' display driver isn't running")
)

// agentDisplayTaskbar is room the taskbar may take at the display's bottom
// (Windows shows it on every display unless the person said otherwise).
const agentDisplayTaskbar = 48

// AgentDisplayAvailable: any Windows in the person's session can have one;
// whether it is on and installed is said when it is asked for.
func (b *windowsBackend) AgentDisplayAvailable() bool { return inInteractiveSession() }

// SetAgentDisplayOn turns the agents' display on or off. On, with the driver
// not installed, it fetches the pinned driver and has Mewla install it
// elevated, which asks at the computer; done hears the end.
func (b *windowsBackend) SetAgentDisplayOn(on bool, dir string, done func(error)) {
	d := &b.agentDisp
	d.mu.Lock()
	d.on, d.dir = on, dir
	if !on {
		// New agents' windows open on the person's screen from now on; those on the display stay there, listed
		// and viewed, until they close, and the display goes with the last.
		d.releaseIfIdleLocked()
		d.mu.Unlock()
		return
	}
	if winvdd.Installed() || d.installing || !inInteractiveSession() {
		// A monitor left attached by a Mewla before this one, with nothing of an agent's on it.
		if !d.attached && len(d.holds) == 0 && len(d.saved) == 0 {
			if _, attached := winvdd.Bounds(); attached {
				_ = winvdd.Detach()
			}
		}
		d.mu.Unlock()
		return
	}
	d.installing = true
	d.mu.Unlock()
	go func() {
		err := installAgentDisplay(dir)
		d.mu.Lock()
		d.installing = false
		if err != nil {
			d.on = false
		}
		d.mu.Unlock()
		if err == nil {
			logger.Info("added the agents' display driver", slog.String("version", winvdd.DriverVersion))
		}
		if done != nil {
			done(err)
		}
	}()
}

// AgentDisplayReady: the switch is on and the driver runs.
func (b *windowsBackend) AgentDisplayReady() bool {
	d := &b.agentDisp
	d.mu.Lock()
	on, installing := d.on, d.installing
	d.mu.Unlock()
	return on && !installing && winvdd.Installed()
}

// AgentDisplayOn says whether the switch is on and an install runs.
func (b *windowsBackend) AgentDisplayOn() (on, installing bool) {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.on, d.installing
}

// installAgentDisplay fetches the pinned driver and runs Mewla's installer
// elevated, then takes the monitor the driver brings off the desktop.
func installAgentDisplay(dir string) error {
	zip, err := winvdd.Fetch(context.Background(), filepath.Join(dir, "display-driver"))
	if err != nil {
		return err
	}
	_, sid, err := platform.CurrentUser()
	if err != nil {
		return err
	}
	log := filepath.Join(dir, "display-driver", "install.log")
	_ = os.Remove(log)
	if err := winvdd.Elevate([]string{"display-driver", "install", "-package", zip, "-user", sid, "-log", log}); err != nil {
		if raw, rerr := os.ReadFile(log); rerr == nil && len(raw) > 0 {
			return fmt.Errorf("%w: %s", err, raw)
		}
		return err
	}
	// The driver's monitor comes onto the desktop as it starts: it is the agents', not the person's.
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if winvdd.Installed() {
			if _, attached := winvdd.Bounds(); attached {
				return winvdd.Detach()
			}
		}
	}
	if !winvdd.Installed() {
		return errAgentDisplayMissing
	}
	return nil
}

// ensureLocked attaches the display at its own shape, or finds it again.
func (d *winAgentDisplay) ensureLocked() error {
	if !d.on {
		return errAgentDisplayOff
	}
	if d.installing {
		return errAgentDisplayInstalling
	}
	if !winvdd.Installed() {
		return errAgentDisplayMissing
	}
	if d.attached {
		if bounds, ok := winvdd.Bounds(); ok {
			d.bounds = bounds
			return nil
		}
		// Windows took it off (a display change of the person's): attach it again.
		d.attached = false
	}
	// The grid of shapes is the driver's from its start; one it doesn't have yet is given it before the monitor
	// comes, while nothing is on it.
	if changed, err := winvdd.WriteModes(1, winvdd.Grid()); err != nil {
		logger.Warn("couldn't write the agents' display modes", applog.Err(err))
	} else if changed {
		if err := winvdd.Reload(); err != nil {
			logger.Warn("couldn't restart the agents' display driver", applog.Err(err))
		}
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && len(winvdd.Modes()) < len(winvdd.Grid()); time.Sleep(200 * time.Millisecond) {
		}
	}
	bounds, err := winvdd.Attach(winvdd.Own)
	if err != nil {
		return err
	}
	d.attached, d.bounds, d.shaped = true, bounds, false
	d.startGuardLocked()
	logger.Debug("attached the agents' display", slog.String("bounds", bounds.String()))
	return nil
}

// closeLocked takes the display off the desktop, after putting what is on it
// on the person's screen.
func (d *winAgentDisplay) closeLocked() {
	if !d.attached {
		return
	}
	if d.shaped {
		d.shaped, d.shapeSaved = false, nil
	}
	d.stopGuardLocked()
	if err := winvdd.Detach(); err != nil {
		logger.Warn("couldn't take the agents' display off the desktop", applog.Err(err))
	}
	d.attached = false
	d.bump()
}

func (d *winAgentDisplay) releaseIfIdleLocked() {
	if len(d.saved) == 0 && len(d.holds) == 0 {
		d.closeLocked()
	}
}

// bump says the display changed: a capture of it starts at its new size.
func (d *winAgentDisplay) bump() {
	d.shapeGen++
	if d.reshaped != nil {
		close(d.reshaped)
	}
	d.reshaped = make(chan struct{})
}

// HoldAgentDisplay attaches the display for something other than an app moved
// onto it (a browser window) and answers where it is.
func (b *windowsBackend) HoldAgentDisplay(key string) (image.Rectangle, error) {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	// A view of a window still on the display after the switch went off holds it as it is.
	if !(d.attached && !d.on && strings.HasPrefix(key, "view:")) {
		if err := d.ensureLocked(); err != nil {
			return image.Rectangle{}, err
		}
	}
	if d.holds == nil {
		d.holds = map[string]bool{}
	}
	d.holds[key] = true
	return d.bounds, nil
}

// ReleaseAgentDisplay lets go of a hold; the display goes when nothing is on it.
func (b *windowsBackend) ReleaseAgentDisplay(key string) {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.holds, key)
	d.releaseIfIdleLocked()
}

func windowRect(hwnd windows.HWND) image.Rectangle {
	var r rect
	_, _, _ = procGetWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&r)))
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
}

// moveWindow puts a window's top left at p, its size kept, without raising or
// focusing it.
func moveWindow(hwnd windows.HWND, p image.Point) error {
	const noSize, noZOrder, noActivate = 0x1, 0x4, 0x10
	if r, _, err := procSetWindowPos.Call(uintptr(hwnd), 0, uintptr(int32(p.X)), uintptr(int32(p.Y)), 0, 0, noSize|noZOrder|noActivate); r == 0 {
		return err
	}
	return nil
}

func placeWindow(hwnd windows.HWND, r image.Rectangle) error {
	const noZOrder, noActivate = 0x4, 0x10
	if ok, _, err := procSetWindowPos.Call(uintptr(hwnd), 0, uintptr(int32(r.Min.X)), uintptr(int32(r.Min.Y)), uintptr(r.Dx()), uintptr(r.Dy()), noZOrder|noActivate); ok == 0 {
		return err
	}
	return nil
}

// ParkApp moves an app's windows onto the agents' display, keeping where they
// were.
func (b *windowsBackend) ParkApp(ctx context.Context, pid int) error {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.ensureLocked(); err != nil {
		return err
	}
	hwnds := windowsOf(pid)
	if len(hwnds) == 0 {
		return errors.New("the app has no window to move")
	}
	if _, kept := d.saved[pid]; !kept {
		var home []winPlace
		for _, h := range hwnds {
			r := windowRect(h)
			if r.Overlaps(d.bounds) {
				r = r.Sub(r.Min).Add(image.Pt(60, 60)) // already there: its home is the person's screen
			}
			home = append(home, winPlace{h, r})
		}
		if d.saved == nil {
			d.saved = map[int][]winPlace{}
		}
		d.saved[pid] = home
	}
	moved := 0
	for i, h := range hwnds {
		if windowRect(h).In(d.bounds) {
			moved++
			continue
		}
		slot := d.slotLocked(pid)
		target := d.bounds.Min.Add(image.Pt(40+(slot%2)*(d.bounds.Dx()/2)+30*i, 40+(slot/2%2)*(d.bounds.Dy()/2)+30*i))
		if err := moveWindow(h, target); err != nil {
			logger.Warn("couldn't move a window onto the agents' display", applog.Err(err))
			continue
		}
		moved++
	}
	if moved == 0 {
		delete(d.saved, pid)
		delete(d.slots, pid)
		d.releaseIfIdleLocked()
		return errors.New("the app wouldn't let its windows be moved")
	}
	logger.Debug("parked an app's windows on the agents' display", slog.Int("pid", pid), slog.Int("moved", moved))
	return nil
}

// RestoreApp puts an app's windows back where they were.
func (b *windowsBackend) RestoreApp(pid int) error {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	home, kept := d.saved[pid]
	if !kept {
		return nil
	}
	delete(d.saved, pid)
	delete(d.slots, pid)
	defer d.releaseIfIdleLocked()
	var failed error
	for _, p := range home {
		if ok, _, _ := procIsWindow.Call(uintptr(p.hwnd)); ok == 0 || !windowRect(p.hwnd).Overlaps(d.bounds) {
			continue
		}
		if err := moveWindow(p.hwnd, onPersonScreen(p.rect)); err != nil {
			failed = err
		}
	}
	return failed
}

// onPersonScreen is r's top left, or the person's screen's when r lies on
// none of their displays any more.
func onPersonScreen(r image.Rectangle) image.Point {
	for _, o := range winvdd.Others() {
		if r.Min.In(o) {
			return r.Min
		}
	}
	return image.Pt(60, 60)
}

// ParkedOnDisplay says whether the app has a window on the display now.
func (b *windowsBackend) ParkedOnDisplay(pid int) bool {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.attached {
		return false
	}
	for _, h := range windowsOf(pid) {
		if windowRect(h).Overlaps(d.bounds) {
			return true
		}
	}
	return false
}

// ParkedImage is the display's picture of rect (pixels).
func (b *windowsBackend) ParkedImage(_ context.Context, r image.Rectangle) (*image.RGBA, error) {
	d := &b.agentDisp
	d.mu.Lock()
	bounds, attached := d.bounds, d.attached
	d.mu.Unlock()
	if !attached {
		return nil, errors.New("the agents' display isn't there")
	}
	part := r.Intersect(bounds)
	if part.Empty() {
		return nil, errors.New("the window isn't on the agents' display")
	}
	return captureRect(part)
}

func (d *winAgentDisplay) slotLocked(pid int) int {
	if slot, ok := d.slots[pid]; ok {
		return slot
	}
	if d.slots == nil {
		d.slots = map[int]int{}
	}
	taken := map[int]bool{}
	for _, slot := range d.slots {
		taken[slot] = true
	}
	slot := 0
	for taken[slot] {
		slot++
	}
	d.slots[pid] = slot
	return slot
}

// ShapeAgentDisplay gives the display a mode that holds w x h (pixels) and
// the taskbar, for a person's view of a window on it, as a Mac's agent display
// takes the view's shape; zero gives it its own shape back, and the windows
// that were on it go back where they were. It answers where it is now.
func (b *windowsBackend) ShapeAgentDisplay(w, h int) (image.Rectangle, error) {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.attached {
		return image.Rectangle{}, errors.New("the agents' display is gone")
	}
	mode := winvdd.Own
	if w > 0 && h > 0 {
		mode = winvdd.Fit(winvdd.Grid(), w, h+agentDisplayTaskbar)
	} else if !d.shaped {
		return d.bounds, nil
	}
	own := mode == winvdd.Own
	if !d.shaped && !own {
		d.shapeSaved = nil
		onScreen, _ := topWindows()
		for _, win := range onScreen {
			if win.Bounds.Overlaps(d.bounds) {
				d.shapeSaved = append(d.shapeSaved, winPlace{windows.HWND(uintptr(win.ID)), win.Bounds})
			}
		}
	}
	bounds, err := winvdd.Attach(mode)
	if !bounds.Empty() {
		d.bounds = bounds
	}
	if err != nil {
		return d.bounds, err
	}
	d.bump()
	if own && d.shaped {
		// Windows fitted them into the shape; each goes back where it was, at its size.
		for _, p := range d.shapeSaved {
			if ok, _, _ := procIsWindow.Call(uintptr(p.hwnd)); ok != 0 && windowRect(p.hwnd) != p.rect && p.rect.Overlaps(d.bounds) {
				_ = placeWindow(p.hwnd, p.rect)
			}
		}
		d.shapeSaved = nil
	}
	d.shaped = !own
	logger.Debug("the agents' display took a shape", slog.String("mode", mode.String()), slog.String("bounds", d.bounds.String()))
	return d.bounds, nil
}

// AgentDisplayBounds is where the display is now, and a number that changes
// each time it takes another shape.
func (b *windowsBackend) AgentDisplayBounds() (image.Rectangle, uint64, bool) {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.bounds, d.shapeGen, d.attached
}

// PersonScreen is the person's own display: the primary one.
func (b *windowsBackend) PersonScreen() (image.Rectangle, bool) {
	w, h := screenSize()
	return image.Rect(0, 0, w, h), w > 0 && h > 0
}

// ViewAgentDisplay starts a capture of the whole agents' display, holding it
// under key until release.
func (b *windowsBackend) ViewAgentDisplay(ctx context.Context, key string) (Session, image.Rectangle, func(), error) {
	bounds, err := b.HoldAgentDisplay(key)
	if err != nil {
		return nil, image.Rectangle{}, nil, err
	}
	b.startHooks()
	return &agentDisplaySession{b: b}, bounds, func() { b.ReleaseAgentDisplay(key) }, nil
}

// agentDisplaySession is a capture of the agents' display, at whatever shape
// it has now, and input to it.
type agentDisplaySession struct {
	b *windowsBackend

	mu      sync.Mutex
	seq     uint64
	sum     uint64
	have    bool
	size    image.Point
	buttons uint8
}

func (s *agentDisplaySession) Frame(ctx context.Context, after uint64) (Frame, error) {
	for {
		bounds, _, attached := s.b.AgentDisplayBounds()
		if !attached {
			return Frame{}, ErrCaptureStopped
		}
		img, err := captureRect(bounds)
		if err == nil {
			sum := pixSum(img.Pix)
			s.mu.Lock()
			if !s.have || sum != s.sum || s.size != bounds.Size() {
				s.seq++
				s.sum, s.have, s.size = sum, true, bounds.Size()
			}
			seq := s.seq
			s.mu.Unlock()
			if seq > after {
				return Frame{Seq: seq, Image: img, At: time.Now()}, nil
			}
		} else if !locked() {
			return Frame{}, err
		}
		select {
		case <-ctx.Done():
			return Frame{}, ctx.Err()
		case <-time.After(66 * time.Millisecond):
		}
	}
}

// pixSum is a fast fingerprint of a picture (FNV-1a over words).
func pixSum(pix []byte) uint64 {
	h := uint64(14695981039346656037)
	n := len(pix) / 8
	words := unsafe.Slice((*uint64)(unsafe.Pointer(unsafe.SliceData(pix))), n)
	for _, w := range words {
		h = (h ^ w) * 1099511628211
	}
	return h
}

// Pointer moves the pointer to (x, y) of the display (the person's pointer
// with it) and presses or lets go of buttons as the RFB mask says. An agent's
// page takes the person's input through the browser instead; this is the
// way for what lies over it.
func (s *agentDisplaySession) Pointer(x, y int, buttons uint8) error {
	bounds, _, attached := s.b.AgentDisplayBounds()
	if !attached {
		return ErrCaptureStopped
	}
	vx, vy, vw, vh := virtualScreen()
	if vw <= 1 || vh <= 1 {
		return errors.New("this computer has no display")
	}
	gx := bounds.Min.X + max(0, min(x, bounds.Dx()-1))
	gy := bounds.Min.Y + max(0, min(y, bounds.Dy()-1))
	const move, absolute, virtualDesk = 0x0001, 0x8000, 0x4000
	nx := int32(((gx-vx)*65535 + (vw-1)/2) / (vw - 1))
	ny := int32(((gy-vy)*65535 + (vh-1)/2) / (vh - 1))
	events := []input{mouseInput(nx, ny, 0, move|absolute|virtualDesk)}
	s.mu.Lock()
	prev := s.buttons
	s.buttons = buttons & 0x7
	s.mu.Unlock()
	for i, flags := range [3][2]uint32{{0x0002, 0x0004}, {0x0020, 0x0040}, {0x0008, 0x0010}} {
		bit := uint8(1) << i
		switch {
		case buttons&bit != 0 && prev&bit == 0:
			events = append(events, mouseInput(nx, ny, 0, flags[0]|absolute|virtualDesk))
		case buttons&bit == 0 && prev&bit != 0:
			events = append(events, mouseInput(nx, ny, 0, flags[1]|absolute|virtualDesk))
		}
	}
	if buttons&8 != 0 {
		events = append(events, mouseInput(0, 0, 120, 0x0800))
	}
	if buttons&16 != 0 {
		events = append(events, mouseInput(0, 0, -120, 0x0800))
	}
	return sendInput(events...)
}

// Key goes to the app in front, as the person's own keys do.
func (s *agentDisplaySession) Key(keysym uint32, down bool) error {
	return (&windowsSession{backend: s.b}).Key(keysym, down)
}

func (s *agentDisplaySession) Close() error { return nil }

func virtualScreen() (x, y, w, h int) {
	vx, _, _ := procGetSystemMetrics.Call(76) // SM_XVIRTUALSCREEN
	vy, _, _ := procGetSystemMetrics.Call(77)
	vw, _, _ := procGetSystemMetrics.Call(78)
	vh, _, _ := procGetSystemMetrics.Call(79)
	return int(int32(vx)), int(int32(vy)), int(vw), int(vh)
}

// chromeWindows are the browser's top-level windows on r, front to back.
func chromeWindows(r image.Rectangle) []windowInfo {
	onScreen, _ := topWindows()
	var out []windowInfo
	for _, w := range onScreen {
		if w.Bounds.Overlaps(r) && isChromium(w.Name) {
			out = append(out, w)
		}
	}
	return out
}

func isChromium(name string) bool {
	switch name {
	case "chrome", "msedge", "brave", "chromium":
		return true
	}
	return false
}

// AgentWindowAt is the front browser window on rect of the display.
func (b *windowsBackend) AgentWindowAt(r image.Rectangle) (int, AppWindow, bool) {
	for _, w := range chromeWindows(r) {
		if on := w.Bounds.Intersect(r); on.Dx()*on.Dy()*2 > r.Dx()*r.Dy() || on.Dx()*on.Dy()*2 > w.Bounds.Dx()*w.Bounds.Dy() {
			return w.PID, AppWindow{ID: w.ID, Bounds: w.Bounds}, true
		}
	}
	return 0, AppWindow{}, false
}

// FocusWindow: Windows gives keys to the window in front only, and an agent's
// page takes the person's keys through the browser, so nothing is focused.
func (b *windowsBackend) FocusWindow(int, AppWindow) error { return nil }

// WindowPlace is where the browser window placed at r really is.
func (b *windowsBackend) WindowPlace(r image.Rectangle) (image.Rectangle, bool) {
	best, area := image.Rectangle{}, 0
	for _, w := range chromeWindows(r) {
		on := w.Bounds.Intersect(r)
		if a := on.Dx() * on.Dy(); a > area {
			best, area = w.Bounds, a
		}
	}
	return best, area > 0
}

// PageArea is the page's area of the browser window at place: its render
// widget, the child window Chrome draws pages in.
func (b *windowsBackend) PageArea(place image.Rectangle) (image.Rectangle, bool) {
	for _, w := range chromeWindows(place) {
		if w.Bounds != place {
			continue
		}
		if page, ok := renderWidget(windows.HWND(uintptr(w.ID))); ok {
			return page, true
		}
	}
	return image.Rectangle{}, false
}

// WindowAround is the browser window holding the page at content.
func (b *windowsBackend) WindowAround(content image.Rectangle) (image.Rectangle, bool) {
	for _, w := range chromeWindows(content) {
		if page, ok := renderWidget(windows.HWND(uintptr(w.ID))); ok && page.Overlaps(content) {
			return w.Bounds, true
		}
	}
	return image.Rectangle{}, false
}

var (
	childMu    sync.Mutex
	childFound []windows.HWND
	childProc  = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		childFound = append(childFound, windows.HWND(hwnd))
		return 1
	})
)

// renderWidget is the largest visible Chrome_RenderWidgetHostHWND in a window.
func renderWidget(top windows.HWND) (image.Rectangle, bool) {
	childMu.Lock()
	childFound = nil
	_, _, _ = procEnumChildWindows.Call(uintptr(top), childProc, 0)
	children := append([]windows.HWND(nil), childFound...)
	childMu.Unlock()
	best, area := image.Rectangle{}, 0
	for _, c := range children {
		var buf [64]uint16
		n, _, _ := procGetClassNameW.Call(uintptr(c), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if windows.UTF16ToString(buf[:n]) != "Chrome_RenderWidgetHostHWND" {
			continue
		}
		if v, _, _ := procIsWindowVisible.Call(uintptr(c)); v == 0 {
			continue
		}
		r := windowRect(c)
		if a := r.Dx() * r.Dy(); a > area {
			best, area = r, a
		}
	}
	return best, area > 0
}
