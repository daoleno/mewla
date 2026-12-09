//go:build windows && !screenfake

package screen

import (
	"image"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/winvdd"
	"golang.org/x/sys/windows"
)

// The agents' display's guard on Windows (displayguard.go): a window of the
// person's that comes to lie on it (Windows puts a new window where the last
// one of its app was, or on the display the pointer is on) goes back to their
// screen at once; when the display goes, what is still on it goes first.

const winGuardEvery = 500 * time.Millisecond

var (
	procIsZoomed = user32.NewProc("IsZoomed")
	// agentDisplayGuardOff stops the guard, for tests that put windows there.
	agentDisplayGuardOff atomic.Bool
)

// SetAgentWindowPlaces tells the guard where the agents' browser windows are.
// The guard never moves the display here, so it has no move to tell.
func (b *windowsBackend) SetAgentWindowPlaces(places func() []image.Rectangle, _ func(was image.Rectangle, by image.Point)) {
	d := &b.agentDisp
	d.mu.Lock()
	d.places = places
	d.mu.Unlock()
}

func (d *winAgentDisplay) startGuardLocked() {
	if d.guardStop != nil {
		close(d.guardStop)
	}
	stop := make(chan struct{})
	d.guardStop = stop
	go func() {
		t := time.NewTicker(winGuardEvery)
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
			d.sweepLocked(&clock, agentWindows, false)
			d.mu.Unlock()
		}
	}()
}

func (d *winAgentDisplay) stopGuardLocked() {
	if d.attached {
		d.sweepLocked(nil, nil, true)
	}
	if d.guardStop != nil {
		close(d.guardStop)
		d.guardStop = nil
	}
}

// sweepLocked puts back on the person's screen the windows on the display that
// are not agents'. last: the display is going, and every window on it goes.
func (d *winAgentDisplay) sweepLocked(clock *strayClock, agentWindows []image.Rectangle, last bool) {
	if !d.attached || agentDisplayGuardOff.Load() {
		return
	}
	// Shaped for a person's view, the windows on it are where Windows fitted them: they go back when it takes its
	// own shape again.
	if d.shaped && !last {
		return
	}
	bounds, ok := winvdd.Bounds()
	if !ok {
		return
	}
	d.bounds = bounds
	onScreen, _ := topWindows()
	names := map[int]string{}
	for _, w := range onScreen {
		names[w.PID] = w.Name
	}
	browser := func(pid int) bool { return isChromium(names[pid]) }
	keep := strayKeep{browser: browser, agentWindows: agentWindows, self: os.Getpid()}
	if !last {
		keep.parked = map[int]bool{}
		for pid := range d.saved {
			keep.parked[pid] = true
		}
	}
	strays := strayWindows(onScreen, bounds, keep)
	if clock != nil {
		strays = clock.due(strays, browser, time.Now())
	}
	if len(strays) == 0 {
		return
	}
	home, _ := (&windowsBackend{}).PersonScreen()
	for _, w := range strays {
		at := strayHome(w.Bounds, bounds, home)
		hwnd := windows.HWND(uintptr(w.ID))
		if zoomed, _, _ := procIsZoomed.Call(uintptr(hwnd)); zoomed != 0 {
			_, _, _ = procShowWindowAsync.Call(uintptr(hwnd), 9) // SW_RESTORE: a maximized window moves as itself
		}
		if err := moveWindow(hwnd, at); err != nil {
			logger.Warn("couldn't put a window back from the agents' display", slog.String("app", w.Name), applog.Err(err))
		} else {
			logger.Info("put a window back on the person's screen from the agents' display", slog.String("app", w.Name), slog.String("to", at.String()))
		}
		if clock != nil && clock.tried(w.ID) {
			logger.Warn("a window keeps coming back to the agents' display; leaving it", slog.String("app", w.Name))
		}
	}
}
