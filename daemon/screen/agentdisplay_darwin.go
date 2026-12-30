//go:build darwin && !screenfake

package screen

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"sync"
	"time"
	"unsafe"

	"github.com/daoleno/mewla/daemon/applog"
)

// agentDisplay is the virtual display agents' apps wait on. It is made when
// the first app or browser window needs it and let go when none does. The
// windows' places before they moved are kept, to put them back.
type agentDisplay struct {
	mu sync.Mutex
	// dir is the daemon's state directory, which names the helper that keeps the display (agentdisplayhelper.go).
	dir    string
	vd     *heldDisplay
	bounds image.Rectangle
	saved  map[int][]image.Point
	// slots are the places on the display where parked apps sit, so two
	// agents' apps never lie over each other.
	slots map[int]int
	holds map[string]bool
	// capture is a stream of the display, started when a picture of a window
	// on it is first asked for.
	capture Session
	// places are where the agents' browser windows are, for the guard
	// (displayguard_darwin.go), which runs until guardStop closes.
	places    func() []image.Rectangle
	guardStop chan struct{}
	// While a person views a window on it, the display takes the shape of
	// their view (ShapeAgentDisplay): shaped then, with the windows that were
	// on it saved (shapeAll, every one remembered; shapeSaved, those on it)
	// to put back when it takes its own shape again. shapeGen counts the
	// shapes it took, and reshaped is closed (and made anew) at each, so a
	// capture of the display starts again at the new size.
	shapeMu    sync.Mutex // one change of shape at a time
	shaped     bool
	shapeAll   []placed
	shapeSaved []placed
	shapeGen   uint64
	reshaped   chan struct{}
	// moved is told when the display moves, and placesAt is where it was
	// when last told, so the agents' places follow it.
	moved    func(was image.Rectangle, by image.Point)
	placesAt image.Rectangle
	// personMain is the person's last main display, the one main goes back
	// to; mainTold says a failure to give it back was logged.
	personMain uint32
	mainTold   bool
	// adoptedAt is when this daemon took back a display an earlier one left (heldDisplay.adopted): the browser
	// windows on it are the ones the person's Chrome kept for it until its extension, which reconnects at its own
	// pace, lists them again, so the guard leaves them alone for adoptedBrowserGrace.
	adoptedAt time.Time
}

// adoptedBrowserGrace is how long the guard leaves the browser windows on a display taken back after a restart: the
// extension's reconnect backs off up to a minute.
const adoptedBrowserGrace = 90 * time.Second

const (
	agentDisplayW, agentDisplayH = 1600, 1000
	agentDisplayName             = "Mewla Agent"
	// agentDisplayMaxPixels is the most either side of the agent display grows to while it takes the shape of the
	// person's view (shapeFor).
	agentDisplayMaxPixels = 3200
)

func (b *macBackend) AgentDisplayAvailable() bool { return loadVDisplay() == nil && loadAX() }

func (b *macBackend) setStateDir(dir string) {
	b.agentDisp.mu.Lock()
	b.agentDisp.dir = dir
	b.agentDisp.mu.Unlock()
}

// AgentDisplaySurvives: a helper keeps the display for this state, unless it could not be had and this daemon made it.
func (b *macBackend) AgentDisplaySurvives() bool {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dir != "" && (d.vd == nil || d.vd.kept())
}

// DetachAgentDisplay lets go of the helper's display as the daemon goes: it stays, with the windows on it, for the
// next daemon. Whatever this one still does on its way out cannot close it.
func (b *macBackend) DetachAgentDisplay() {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.vd == nil || !d.vd.kept() {
		return
	}
	// The guard stops without its last look (stopGuardLocked's), which would put every window on the display, the
	// agents' browser windows too, on the person's screen: the display stays.
	if d.guardStop != nil {
		close(d.guardStop)
		d.guardStop = nil
	}
	if d.capture != nil {
		_ = d.capture.Close()
		d.capture = nil
	}
	d.vd.detach()
	logger.Info("left the agent display to its helper", slog.Uint64("display", uint64(d.vd.ID)))
}

// ensureLocked makes the display, or finds it again: a display the Mac's
// sleep took is made anew.
func (d *agentDisplay) ensureLocked() error {
	if d.vd != nil {
		if bounds, ok := listedDisplay(d.vd.ID); ok {
			d.bounds = bounds
			return nil
		}
		d.closeLocked()
	}
	if displays, err := activeDisplays(); err == nil {
		for _, display := range displays {
			if display.Main && !isAgentDisplay(display.ID) {
				d.personMain = display.ID
			}
		}
	}
	vd, err := heldAgentDisplay(d.dir)
	if err != nil {
		return err
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if bounds, ok := listedDisplay(vd.ID); ok {
			// One an earlier daemon left in a person's view's shape takes its own again: no view of this daemon's
			// has it.
			if bounds.Dx() != agentDisplayW || bounds.Dy() != agentDisplayH {
				if err := vd.SetMode(agentDisplayW, agentDisplayH, 60, false); err != nil {
					logger.Warn("couldn't give the agent display its own shape back", applog.Err(err))
				}
			}
			d.vd = vd
			if vd.adopted {
				d.adoptedAt = time.Now()
			}
			// The window server may make it main at once (an arrangement it
			// kept for this identity).
			d.keepOffMainLocked()
			d.bounds, _ = listedDisplay(vd.ID)
			d.startGuardLocked()
			return nil
		}
	}
	vd.Close()
	return errors.New("the new display never appeared")
}

func listedDisplay(id uint32) (image.Rectangle, bool) {
	displays, err := activeDisplays()
	if err != nil {
		return image.Rectangle{}, false
	}
	for _, d := range displays {
		if d.ID == id {
			return d.Bounds, true
		}
	}
	return image.Rectangle{}, false
}

func (d *agentDisplay) closeLocked() {
	if d.shaped {
		releaseWindows(d.shapeAll)
		d.shaped, d.shapeAll, d.shapeSaved = false, nil, nil
	}
	d.stopGuardLocked()
	if d.capture != nil {
		_ = d.capture.Close()
		d.capture = nil
	}
	d.vd.Close()
	d.vd = nil
}

// releaseIfIdleLocked lets the display go when nothing is on it.
func (d *agentDisplay) releaseIfIdleLocked() {
	if len(d.saved) == 0 && len(d.holds) == 0 && d.vd != nil {
		d.closeLocked()
	}
}

// windowPositions are the app's windows' top lefts, in AXWindows order, in
// global points; ok is false for a window that has none.
func windowPositions(pid int) (positions []image.Point, ok []bool, err error) {
	if err := loadVDisplay(); err != nil {
		return nil, nil, err
	}
	withPool(func() {
		app := appsLib.createApplication(int32(pid))
		if app == 0 {
			err = errors.New("no such app")
			return
		}
		defer axLib.release(app)
		axLib.setTimeout(app, 2)
		windows, code := axCopy(app, "AXWindows")
		if code != 0 || windows == 0 {
			err = fmt.Errorf("no windows (accessibility error %d)", code)
			return
		}
		defer axLib.release(windows)
		for i, n := int64(0), axLib.arrayCount(windows); i < n; i++ {
			value, code := axCopy(axLib.arrayAt(windows, i), "AXPosition")
			var at cgPoint
			good := code == 0 && value != 0 && axLib.valueGetValue(value, axValueCGPoint, unsafe.Pointer(&at))
			if value != 0 {
				axLib.release(value)
			}
			positions = append(positions, image.Pt(int(at.X), int(at.Y)))
			ok = append(ok, good)
		}
	})
	return positions, ok, err
}

// setWindowPosition moves one window (AXWindows order) through accessibility.
func setWindowPosition(pid, index int, p image.Point) error {
	var err error
	withPool(func() {
		app := appsLib.createApplication(int32(pid))
		if app == 0 {
			err = errors.New("no such app")
			return
		}
		defer axLib.release(app)
		axLib.setTimeout(app, 2)
		windows, code := axCopy(app, "AXWindows")
		if code != 0 || windows == 0 {
			err = fmt.Errorf("no windows (accessibility error %d)", code)
			return
		}
		defer axLib.release(windows)
		if int64(index) >= axLib.arrayCount(windows) {
			err = errors.New("no such window")
			return
		}
		at := cgPoint{float64(p.X), float64(p.Y)}
		value := vdLib.valueCreate(axValueCGPoint, unsafe.Pointer(&at))
		if value == 0 {
			err = errors.New("couldn't make a position")
			return
		}
		defer axLib.release(value)
		if code := appsLib.setAttribute(axLib.arrayAt(windows, int64(index)), axLib.attrs["AXPosition"], value); code != 0 {
			err = fmt.Errorf("the app refused to move (accessibility error %d)", code)
		}
	})
	return err
}

func (b *macBackend) ParkApp(ctx context.Context, pid int) error {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.ensureLocked(); err != nil {
		return err
	}
	positions, ok, err := windowPositions(pid)
	if err != nil {
		return err
	}
	if len(positions) == 0 {
		return errors.New("the app has no window to move")
	}
	if _, kept := d.saved[pid]; !kept {
		var home []image.Point
		for i, p := range positions {
			if ok[i] && p.In(d.bounds) {
				// Already on the display, by the person's own doing: its
				// home is the main display.
				p = image.Pt(60, 60)
			}
			home = append(home, p)
		}
		if d.saved == nil {
			d.saved = map[int][]image.Point{}
		}
		d.saved[pid] = home
	}
	moved := 0
	for i, p := range positions {
		if !ok[i] {
			continue
		}
		if p.In(d.bounds) {
			moved++
			continue
		}
		slot := d.slotLocked(pid)
		target := d.bounds.Min.Add(image.Pt(40+(slot%2)*800+30*i, 60+(slot/2%2)*480+30*i))
		if err := setWindowPosition(pid, i, target); err != nil {
			logger.Warn("couldn't move a window onto the agent display", applog.Err(err))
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
	logger.Debug("parked an app's windows on the agent display", slog.Int("pid", pid), slog.Int("moved", moved), slog.Int("windows", len(positions)))
	// Check where they are now: an app can accept a move and not make it.
	time.Sleep(150 * time.Millisecond)
	if after, ok, err := windowPositions(pid); err == nil {
		on := false
		for i, p := range after {
			if ok[i] && p.In(d.bounds) {
				on = true
			}
		}
		if !on {
			delete(d.saved, pid)
			delete(d.slots, pid)
			d.releaseIfIdleLocked()
			return errors.New("the app took the move but its window did not go")
		}
	}
	return nil
}

func (b *macBackend) RestoreApp(pid int) error {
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
	positions, ok, err := windowPositions(pid)
	if err != nil {
		// The app quit, or its windows can't be read now: what is left on the
		// display is the guard's to put back.
		logger.Warn("an app's windows can't be read to put back", slog.Int("pid", pid), applog.Err(err))
		return nil
	}
	displays, _ := activeDisplays()
	onSomeDisplay := func(p image.Point) bool {
		for _, display := range displays {
			if p.In(display.Bounds) && (d.vd == nil || display.ID != d.vd.ID) {
				return true
			}
		}
		return false
	}
	var failed error
	for i, p := range positions {
		if !ok[i] || !p.In(d.bounds) {
			continue
		}
		target := home[min(i, len(home)-1)]
		if !onSomeDisplay(target) {
			target = image.Pt(60, 60) // the display it came from is gone
		}
		if err := setWindowPosition(pid, i, target); err != nil {
			failed = err
		}
	}
	if failed != nil {
		logger.Warn("an app's windows weren't all put back, the guard will", slog.Int("pid", pid), applog.Err(failed))
	} else {
		logger.Debug("put an app's windows back", slog.Int("pid", pid))
	}
	return failed
}

func (b *macBackend) ParkedOnDisplay(pid int) bool {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.vd == nil {
		return false
	}
	bounds, listed := listedDisplay(d.vd.ID)
	if !listed {
		return false
	}
	positions, ok, err := windowPositions(pid)
	if err != nil {
		return false
	}
	for i, p := range positions {
		if ok[i] && p.In(bounds) {
			return true
		}
	}
	return false
}

// ParkedImage is the display's picture of rect (global points).
func (b *macBackend) ParkedImage(ctx context.Context, rect image.Rectangle) (*image.RGBA, error) {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.ensureLocked(); err != nil {
		return nil, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		if d.capture == nil {
			session, err := b.startOn(ctx, d.vd.ID)
			if err != nil {
				return nil, err
			}
			d.capture = session
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		frame, err := d.capture.Frame(cctx, 0)
		cancel()
		if err != nil {
			// A stream the display's sleep ended is started anew.
			_ = d.capture.Close()
			d.capture = nil
			continue
		}
		r := rect.Sub(d.bounds.Min).Intersect(frame.Image.Rect)
		if r.Empty() {
			return nil, errors.New("the window isn't on the agent display")
		}
		out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
		for y := 0; y < r.Dy(); y++ {
			copy(out.Pix[y*out.Stride:y*out.Stride+r.Dx()*4], frame.Image.Pix[frame.Image.PixOffset(r.Min.X, r.Min.Y+y):])
		}
		return out, nil
	}
	return nil, errors.New("the agent display's picture isn't available")
}

// HoldAgentDisplay makes the display for something other than an app moved
// onto it (a browser window) and returns where it is, in global points.
func (b *macBackend) HoldAgentDisplay(key string) (image.Rectangle, error) {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.ensureLocked(); err != nil {
		return image.Rectangle{}, err
	}
	if d.holds == nil {
		d.holds = map[string]bool{}
	}
	d.holds[key] = true
	return d.bounds, nil
}

// ReleaseAgentDisplay lets go of a hold; the display goes when nothing is on it.
func (b *macBackend) ReleaseAgentDisplay(key string) {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.holds, key)
	d.releaseIfIdleLocked()
}

var _ appParker = (*macBackend)(nil)

// slotLocked is the lowest free place on the agent display for an app.
func (d *agentDisplay) slotLocked(pid int) int {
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

// ShapeAgentDisplay gives the agent display a mode of w x h points for a
// person's view of a window on it, as the Mac's own screen takes a phone's
// shape (phonedisplay_darwin.go); zero puts its own 1600x1000 back. The
// display changes in place, so the windows on it stay on it: those that were
// there before it first took a shape are put back where they were, at their
// size, when it takes its own again. The guard leaves the display alone while
// it is shaped (the window server moves the windows on it to fit, off their
// listed places). It answers the display's bounds now. The display's lock is
// held only for moments, never across the window walk or the wait for the new
// mode: every frame and tap of a view reads where the display is.
func (b *macBackend) ShapeAgentDisplay(w, h int) (image.Rectangle, error) {
	d := &b.agentDisp
	d.shapeMu.Lock()
	defer d.shapeMu.Unlock()
	d.mu.Lock()
	vd, shaped, bounds := d.vd, d.shaped, d.bounds
	d.mu.Unlock()
	if vd == nil {
		return image.Rectangle{}, errors.New("the agent display is gone")
	}
	if w <= 0 || h <= 0 {
		if !shaped {
			return bounds, nil
		}
		w, h = agentDisplayW, agentDisplayH
	}
	w, h = min(w, agentDisplayMaxPixels), min(h, agentDisplayMaxPixels)
	own := w == agentDisplayW && h == agentDisplayH
	if !shaped && !own {
		all := rememberWindows()
		saved := onDisplays(all, []image.Rectangle{bounds})
		d.mu.Lock()
		if d.vd != vd {
			d.mu.Unlock()
			releaseWindows(all)
			return image.Rectangle{}, errors.New("the agent display is gone")
		}
		// Shaped from here on: the guard leaves the display alone while the window server fits what is on it.
		d.shapeAll, d.shapeSaved, d.shaped = all, saved, true
		d.mu.Unlock()
	}
	if err := vd.SetMode(w, h, 60, false); err != nil {
		return bounds, err
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if now, ok := listedDisplay(vd.ID); ok && now.Dx() == w && now.Dy() == h {
			bounds = now
			break
		}
	}
	// Its windows move with it: their places are told before anything is laid out on the new shape. The guard did it
	// up to half a second later, and a page already laid out at its new place was moved off the display (12-30).
	d.mu.Lock()
	moved, was := d.moved, d.placesAt
	if d.vd == vd {
		d.placesAt = bounds
	}
	d.mu.Unlock()
	if moved != nil && !was.Empty() && was.Min != bounds.Min {
		moved(was, bounds.Min.Sub(was.Min))
	}
	d.mu.Lock()
	if d.vd != vd {
		d.mu.Unlock()
		return image.Rectangle{}, errors.New("the agent display is gone")
	}
	d.bounds = bounds
	d.shapeGen++
	if d.reshaped != nil {
		close(d.reshaped)
	}
	d.reshaped = make(chan struct{})
	var all, saved []placed
	if own {
		all, saved = d.shapeAll, d.shapeSaved
		d.shapeAll, d.shapeSaved, d.shaped = nil, nil, false
	}
	d.mu.Unlock()
	if own && len(all) > 0 {
		// The window server moves the windows back into the display's room a moment later: then each is put
		// where it was.
		time.Sleep(phoneSettle)
		putBackMoved(saved)
		releaseWindows(all)
	}
	logger.Debug("the agent display took a shape", slog.Int("width", w), slog.Int("height", h), slog.String("bounds", bounds.String()))
	return bounds, nil
}

// AgentDisplayBounds is where the agent display is now (global points), and
// a number that changes each time it takes another shape.
func (b *macBackend) AgentDisplayBounds() (image.Rectangle, uint64, bool) {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.bounds, d.shapeGen, d.vd != nil
}

// agentDisplayReshaped is closed when the agent display next takes another shape.
func (b *macBackend) agentDisplayReshaped() (<-chan struct{}, uint64) {
	d := &b.agentDisp
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.reshaped == nil {
		d.reshaped = make(chan struct{})
	}
	return d.reshaped, d.shapeGen
}
