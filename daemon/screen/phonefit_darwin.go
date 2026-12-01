//go:build darwin && !screenfake

package screen

import (
	"image"
	"unsafe"
)

// The windows the phone-shaped desktop moves, to put back after. macOS moves
// every window onto the new main display at its own size, so a window wider
// than a phone's desktop runs off its edge (a 1024-point Finder on an
// 824-point desktop, runner 11-29); it also shrinks some of them, and the
// layout coming back does not undo that (a TextEdit window came back 17
// points smaller, runner 11-29). So every window's frame is taken before the
// layout changes and put back after it is restored.

// placed is a window and its frame before the phone desktop.
type placed struct {
	window   uintptr // retained AXUIElement
	position cgPoint
	size     cgSize
}

// phoneMenuBar is the room the menu bar takes at the top of a display.
const phoneMenuBar = 25

// rememberWindows is every window of every app on the screen with its frame
// (none without Accessibility; the window server's own put-back is then all
// there is).
func rememberWindows() []placed {
	if !loadApps() || !loadAX() || loadVDisplay() != nil {
		return nil
	}
	apps, err := runningApps()
	if err != nil {
		return nil
	}
	var out []placed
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
			if at, size, ok := windowFrame(w); ok {
				appsLib.retain(w)
				out = append(out, placed{window: w, position: at, size: size})
			}
		}
		axLib.release(windows)
		axLib.release(app)
	}
	return out
}

// fitWindows shrinks and moves each window on the phone desktop (bounds,
// global points) now larger than it to fit inside it below the menu bar, and
// says how many it fitted. A window elsewhere (an agent's, on the agent
// display, which the layout leaves alone) is not the desktop's.
func fitWindows(windows []placed, bounds image.Rectangle) int {
	room := cgSize{float64(bounds.Dx()), float64(bounds.Dy() - phoneMenuBar)}
	n := 0
	for _, p := range windows {
		at, size, ok := windowFrame(p.window)
		if !ok || size.W <= room.W && size.H <= room.H {
			continue
		}
		if !image.Rect(int(at.X), int(at.Y), int(at.X+size.W), int(at.Y+size.H)).Overlaps(bounds) {
			continue
		}
		fit := cgSize{min(size.W, room.W), min(size.H, room.H)}
		to := cgPoint{float64(bounds.Min.X), float64(bounds.Min.Y + phoneMenuBar)}
		if setWindowFrame(p.window, to, fit) {
			n++
		}
	}
	return n
}

// putBackWindows returns each window that moved or changed size to the frame
// it had, and lets go of them. It moves the window first (sized where it was
// put, a window is cut to the display below it: a Finder came back 44 points
// short, runner 11-29), then sizes it, then moves it again (a window sized
// from its corner can shift).
func putBackWindows(windows []placed) {
	putBackMoved(windows)
	releaseWindows(windows)
}

// putBackMoved returns each window that moved or changed size to the frame it
// had, and says how many it moved.
func putBackMoved(windows []placed) int {
	n := 0
	for _, p := range windows {
		if at, size, ok := windowFrame(p.window); ok && (at != p.position || size != p.size) {
			moveWindow(p.window, p.position)
			setWindowFrame(p.window, p.position, p.size)
			n++
		}
	}
	return n
}

func releaseWindows(windows []placed) {
	for _, p := range windows {
		axLib.release(p.window)
	}
}

// onDisplays are the windows whose frame was mostly on one of displays.
func onDisplays(windows []placed, displays []image.Rectangle) []placed {
	var out []placed
	for _, p := range windows {
		r := image.Rect(int(p.position.X), int(p.position.Y), int(p.position.X+p.size.W), int(p.position.Y+p.size.H))
		for _, d := range displays {
			on := r.Intersect(d)
			if on.Dx()*on.Dy()*2 > r.Dx()*r.Dy() {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

func moveWindow(w uintptr, at cgPoint) {
	if pos := vdLib.valueCreate(axValueCGPoint, unsafe.Pointer(&at)); pos != 0 {
		appsLib.setAttribute(w, axLib.attrs["AXPosition"], pos)
		axLib.release(pos)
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
