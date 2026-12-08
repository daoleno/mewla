//go:build darwin && !screenfake

package screen

import (
	"errors"
	"fmt"
	"image"
	"log/slog"
	"os"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/daoleno/mewla/daemon/applog"
)

// The guard of the agent display (see displayguard.go): while the display is
// there it looks at what lies on it every agentDisplayGuardEvery, and once more
// before the display goes.

var (
	agentDisplayGuardEvery = 500 * time.Millisecond
	// agentDisplayGuardOff stops the guard, for a test to show what happens
	// without it.
	agentDisplayGuardOff atomic.Bool
	// guardBrowser says whether pid is the browser agents' windows are in.
	guardBrowser = func(pid int) bool { return appBundle(pid).chromium }
)

// SetAgentWindowPlaces tells the guard where the agents' browser windows are.
func (b *macBackend) SetAgentWindowPlaces(places func() []image.Rectangle) {
	d := &b.agentDisp
	d.mu.Lock()
	d.places = places
	d.mu.Unlock()
}

// startGuardLocked starts the guard of a display just made.
func (d *agentDisplay) startGuardLocked() {
	if d.guardStop != nil {
		close(d.guardStop)
	}
	stop := make(chan struct{})
	d.guardStop = stop
	vd := d.vd
	go func() {
		t := time.NewTicker(agentDisplayGuardEvery)
		defer t.Stop()
		var clock strayClock
		for {
			select {
			case <-stop:
				return
			case <-t.C:
			}
			d.mu.Lock()
			places := d.places
			d.mu.Unlock()
			var agentWindows []image.Rectangle
			if places != nil {
				agentWindows = places()
			}
			d.mu.Lock()
			select {
			case <-stop:
				d.mu.Unlock()
				return
			default:
			}
			if d.vd == vd {
				d.sweepLocked(&clock, agentWindows, false)
			}
			d.mu.Unlock()
		}
	}()
}

// stopGuardLocked stops the guard, after a last look: what is still on the
// display goes to the person's screen now, at its size, before the window
// server moves it (and, a display of the same identity coming back, moves it
// back there).
func (d *agentDisplay) stopGuardLocked() {
	if d.vd != nil {
		if _, listed := listedDisplay(d.vd.ID); listed {
			d.sweepLocked(nil, nil, true)
		}
	}
	if d.guardStop != nil {
		close(d.guardStop)
		d.guardStop = nil
	}
}

// sweepLocked puts back on the person's screen the windows on the display
// that are not agents'. last: the display is going, and every window on it
// goes, browser windows too, without waiting.
func (d *agentDisplay) sweepLocked(clock *strayClock, agentWindows []image.Rectangle, last bool) {
	if d.vd == nil || agentDisplayGuardOff.Load() {
		return
	}
	// Shaped for a person's view, the windows on it are where the window server fitted them, off their listed
	// places: they are put back when it takes its own shape again (ShapeAgentDisplay), not taken away now.
	if d.shaped && !last {
		return
	}
	// Where the display is now: a change of the displays (a phone-shaped
	// desktop coming or going) can move it.
	bounds, listed := listedDisplay(d.vd.ID)
	if !listed {
		return
	}
	d.bounds = bounds
	onScreen, err := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop)
	if err != nil {
		return
	}
	parked := map[int]bool{}
	for pid := range d.saved {
		parked[pid] = true
	}
	browser := guardBrowser
	keep := strayKeep{parked: parked, app: isApp, browser: browser, agentWindows: agentWindows, self: os.Getpid()}
	if last {
		keep.browser = nil // an agent's window still there has outlived its hold
	}
	strays := strayWindows(onScreen, d.bounds, keep)
	if len(strays) == 0 {
		if clock != nil {
			clock.due(nil, nil, time.Now())
		}
		return
	}
	due := strays
	if clock != nil {
		due = clock.due(strays, browser, time.Now())
	}
	if len(due) == 0 {
		return
	}
	home, ok := d.homeLocked()
	if !ok {
		return
	}
	for _, w := range due {
		at := strayHome(w.Bounds, d.bounds, home)
		err := moveNumberedWindow(w.PID, w.ID, at)
		giveUp := clock == nil
		if clock != nil {
			giveUp = clock.tried(w.ID)
		}
		switch {
		case err == nil:
			logger.Info("put a window that is not an agent's back on the person's screen", slog.String("window", w.Name), slog.Int("window_id", int(w.ID)), slog.String("was_at", w.Bounds.Min.String()), slog.String("now_at", at.String()))
		case giveUp:
			logger.Warn("a window that is not an agent's lies on the agent display and couldn't be put back", slog.String("window", w.Name), slog.Int("window_id", int(w.ID)), slog.String("at", w.Bounds.Min.String()), applog.Err(err))
		}
	}
}

// homeLocked is the person's display a stray goes to: the main display (the
// phone-shaped desktop while there is one), or else any other that is not
// the agent display.
func (d *agentDisplay) homeLocked() (image.Rectangle, bool) {
	displays, err := activeDisplays()
	if err != nil {
		return image.Rectangle{}, false
	}
	var other image.Rectangle
	found := false
	for _, display := range displays {
		if display.ID == d.vd.ID || isAgentDisplay(display.ID) {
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

// moveNumberedWindow moves the app's window with that number (the window
// server's) to at, through Accessibility, at its size.
func moveNumberedWindow(pid int, number uint32, at image.Point) error {
	return withNumberedWindow(pid, number, func(window uintptr) error {
		p := cgPoint{float64(at.X), float64(at.Y)}
		value := vdLib.valueCreate(axValueCGPoint, unsafe.Pointer(&p))
		if value == 0 {
			return errors.New("couldn't make a position")
		}
		defer axLib.release(value)
		if code := appsLib.setAttribute(window, axLib.attrs["AXPosition"], value); code != 0 {
			return fmt.Errorf("the app refused the move (accessibility error %d)", code)
		}
		return nil
	})
}

// withNumberedWindow runs fn on the app's window with that number.
func withNumberedWindow(pid int, number uint32, fn func(window uintptr) error) error {
	if !loadOwnWindow() {
		return errors.New("window numbers are unavailable")
	}
	var err error
	withPool(func() {
		app := appsLib.createApplication(int32(pid))
		if app == 0 {
			err = fmt.Errorf("couldn't reach the app with pid %d", pid)
			return
		}
		defer axLib.release(app)
		axLib.setTimeout(app, 1)
		windows, code := axCopy(app, "AXWindows")
		if code != 0 || windows == 0 {
			err = fmt.Errorf("its windows can't be read (accessibility error %d)", code)
			return
		}
		defer axLib.release(windows)
		for i, n := int64(0), axLib.arrayCount(windows); i < n; i++ {
			window := axLib.arrayAt(windows, i)
			var id uint32
			if ownWindowLib.getWindow(window, &id) != 0 || id != number {
				continue
			}
			err = fn(window)
			return
		}
		err = errors.New("the app doesn't list that window")
	})
	return err
}

var _ agentDisplayGuard = (*macBackend)(nil)
