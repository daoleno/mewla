//go:build darwin && !screenfake

package screen

import (
	"image"
	"unsafe"
)

// The windows the phone-shaped desktop shrank to fit it, to put back after.
// macOS moves every window onto the new main display at its own size, so a
// window wider than a phone's desktop runs off its edge (a 1024-point Finder
// on an 824-point desktop, runner 11-29).

// fitted is a window shrunk for the phone desktop and its frame before.
type fitted struct {
	window   uintptr // retained AXUIElement
	position cgPoint
	size     cgSize
}

// phoneMenuBar is the room the menu bar takes at the top of a display.
const phoneMenuBar = 25

// fitWindows shrinks and moves every app window larger than bounds (the phone
// desktop, global points) to fit inside it below the menu bar, and returns them
// with their frames before.
func fitWindows(bounds image.Rectangle) []fitted {
	if !loadApps() || !loadAX() || loadVDisplay() != nil {
		return nil
	}
	apps, err := runningApps()
	if err != nil {
		return nil
	}
	room := cgSize{float64(bounds.Dx()), float64(bounds.Dy() - phoneMenuBar)}
	var out []fitted
	for _, a := range apps {
		if a.Hidden || a.PID <= 0 {
			continue
		}
		app := appsLib.createApplication(int32(a.PID))
		if app == 0 {
			continue
		}
		axLib.setTimeout(app, 1)
		windows, code := axCopy(app, "AXWindows")
		if code != 0 || windows == 0 {
			axLib.release(app)
			continue
		}
		for i := int64(0); i < axLib.arrayCount(windows); i++ {
			w := axLib.arrayAt(windows, i)
			at, size, ok := windowFrame(w)
			if !ok || size.W <= room.W && size.H <= room.H {
				continue
			}
			fit := cgSize{min(size.W, room.W), min(size.H, room.H)}
			to := cgPoint{float64(bounds.Min.X), float64(bounds.Min.Y + phoneMenuBar)}
			if setWindowFrame(w, to, fit) {
				appsLib.retain(w)
				out = append(out, fitted{window: w, position: at, size: size})
			}
		}
		axLib.release(windows)
		axLib.release(app)
	}
	return out
}

// unfitWindows puts the windows back where they were, at their size.
func unfitWindows(windows []fitted) {
	for _, f := range windows {
		setWindowFrame(f.window, f.position, f.size)
		axLib.release(f.window)
	}
}

func windowFrame(w uintptr) (cgPoint, cgSize, bool) {
	var at cgPoint
	var size cgSize
	pos, code := axCopy(w, "AXPosition")
	if code != 0 || pos == 0 {
		return at, size, false
	}
	defer axLib.release(pos)
	sz, code := axCopy(w, "AXSize")
	if code != 0 || sz == 0 {
		return at, size, false
	}
	defer axLib.release(sz)
	ok := axLib.valueGetValue(pos, axValueCGPoint, unsafe.Pointer(&at)) && axLib.valueGetValue(sz, axValueCGSize, unsafe.Pointer(&size))
	return at, size, ok
}

// setWindowFrame sizes the window, then moves it (a window is sized where it
// is, and a move first could push it against the display's edge).
func setWindowFrame(w uintptr, at cgPoint, size cgSize) bool {
	sz := vdLib.valueCreate(axValueCGSize, unsafe.Pointer(&size))
	pos := vdLib.valueCreate(axValueCGPoint, unsafe.Pointer(&at))
	if sz == 0 || pos == 0 {
		return false
	}
	defer axLib.release(sz)
	defer axLib.release(pos)
	sized := appsLib.setAttribute(w, axLib.attrs["AXSize"], sz) == 0
	moved := appsLib.setAttribute(w, axLib.attrs["AXPosition"], pos) == 0
	return sized || moved
}
