//go:build darwin && !screenfake

package screen

import (
	"context"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The person's windows and the agent display, on a real Mac or a macOS runner with a display:
//
//	MEWLA_PHONE_DISPLAY=1 go test ./screen -run 'AgentDisplay(PutsBack|HasItsOwn|StaysOut)' -v
//
// 12-01, the owner's MacBook: his Finder window and Mewla's own lay on the agent display, out of his sight, for an
// hour, and a phone-shaped layout of his screen was refused while it was there.

// titledWindow is a regular app with one titled window (a document's, as the person's are) at a place given in
// global points from the top left of the main display (x y w h).
const titledWindow = `import AppKit
let a = CommandLine.arguments.dropFirst().map { Double($0)! }
let app = NSApplication.shared
app.setActivationPolicy(.regular)
let top = NSScreen.screens[0].frame.height
let window = NSWindow(contentRect: NSRect(x: a[0], y: top - a[1] - a[3], width: a[2], height: a[3]), styleMask: [.titled, .closable, .resizable, .miniaturizable], backing: .buffered, defer: false)
window.title = "A person's window"
window.isRestorable = false
window.setFrameTopLeftPoint(NSPoint(x: a[0], y: top - a[1]))
window.orderFrontRegardless()
DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { print("ready"); fflush(stdout) }
app.run()
`

// oneIdentity is the product number both made displays had before 12-01.
const oneIdentity = 0x4d45

func buildSwift(t *testing.T, name, source string) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, name+".swift")
	if err := os.WriteFile(src, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, name)
	if out, err := exec.Command("xcrun", "swiftc", "-o", bin, src).CombinedOutput(); err != nil {
		t.Fatalf("swiftc: %v: %s", err, out)
	}
	return bin
}

// windowNow is the window's frame now (global points), from the window server's list.
func windowNow(t *testing.T, id uint32) (image.Rectangle, bool) {
	t.Helper()
	list, err := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range list {
		if w.ID == id {
			return w.Bounds, true
		}
	}
	return image.Rectangle{}, false
}

// waitWindow waits up to within for the window's frame to satisfy ok, and says how long it took.
func waitWindow(t *testing.T, id uint32, within time.Duration, ok func(image.Rectangle) bool) (image.Rectangle, time.Duration, bool) {
	t.Helper()
	start := time.Now()
	for {
		r, found := windowNow(t, id)
		if found && ok(r) {
			return r, time.Since(start), true
		}
		if time.Since(start) > within {
			return r, time.Since(start), false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func mostlyOn(display image.Rectangle) func(image.Rectangle) bool {
	return func(r image.Rectangle) bool {
		on := r.Intersect(display)
		return on.Dx()*on.Dy()*2 > r.Dx()*r.Dy()
	}
}

func guardGate(t *testing.T) *macBackend {
	t.Helper()
	phoneViewGate(t)
	if !axTrusted() || !loadOwnWindow() {
		t.Skip("windows are moved by Accessibility, and this process has none")
	}
	b, ok := newBackend().(*macBackend)
	if !ok || !b.AgentDisplayAvailable() {
		t.Skip("no agent display on this Mac")
	}
	return b
}

// A window of an app the person uses that comes to lie on the agent display, however it got there, is back on the
// person's screen within a second or two, at the same place from the top left and its own size, and the move is
// logged. Without the guard it stays there (the 12-01 MacBook: an hour). An agent's browser window stays while its
// Worker's window is listed; once it is not (its Worker ended and the window outlived it) it comes to the person's
// screen too. And when the display goes, what is on it is put back first, at its size.
func TestAgentDisplayPutsBackAWindowThatIsNotAnAgents(t *testing.T) {
	b := guardGate(t)
	bin := buildSwift(t, "titled", titledWindow)
	bounds, err := b.HoldAgentDisplay("guard-test")
	if err != nil {
		t.Fatal(err)
	}
	defer b.ReleaseAgentDisplay("guard-test")
	home, ok := mainDisplay(t)
	if !ok {
		t.Fatal("no main display")
	}
	t.Logf("agent display %v, the person's %v", bounds, home.Bounds)
	place := image.Rect(bounds.Min.X+214, bounds.Min.Y+60, bounds.Min.X+214+600, bounds.Min.Y+60+400)

	// Without the guard: the window stays where nobody sees it.
	agentDisplayGuardOff.Store(true)
	before := openColorWindow(t, bin, place, 0, 0, 0)
	w, _ := colorWindowOf(t, before.Process.Pid)
	t.Logf("guard off: the person's window %d opened at %v", w.ID, w.Bounds)
	if r, _, moved := waitWindow(t, w.ID, 5*time.Second, func(r image.Rectangle) bool { return !mostlyOn(bounds)(r) }); moved {
		t.Fatalf("guard off: the window left the agent display by itself, to %v", r)
	} else {
		t.Logf("guard off: after 5 s the window is still on the agent display at %v (the fault)", r)
	}
	agentDisplayGuardOff.Store(false)
	r, took, back := waitWindow(t, w.ID, 3*time.Second, mostlyOn(home.Bounds))
	if !back {
		t.Fatalf("guard on: the window is still at %v after %v", r, took)
	}
	t.Logf("guard on: the window lying there was put back at %v in %v", r, took.Round(time.Millisecond))

	// With the guard: a window that lands there is back at once.
	after := openColorWindow(t, bin, place, 0, 0, 0)
	w2, _ := colorWindowOf(t, after.Process.Pid)
	r, took, back = waitWindow(t, w2.ID, 3*time.Second, mostlyOn(home.Bounds))
	if !back {
		t.Fatalf("a window that landed on the agent display is still at %v after %v", r, took)
	}
	if took > 2*time.Second {
		t.Fatalf("the window took %v to come back", took)
	}
	if r.Size() != w2.Bounds.Size() {
		t.Fatalf("the window came back %v, it was %v", r.Size(), w2.Bounds.Size())
	}
	// (Where it landed is place; it may have been put back already when its frame was first read.)
	landed := image.Rectangle{Min: place.Min, Max: place.Min.Add(w2.Bounds.Size())}
	want := strayHome(landed, bounds, home.Bounds)
	if d := r.Min.Sub(want); d.X*d.X+d.Y*d.Y > 40*40 {
		t.Fatalf("the window came back at %v, want about %v", r.Min, want)
	}
	t.Logf("guard on: a window that landed at %v was back at %v in %v, size kept", landed, r, took.Round(time.Millisecond))

	// An agent's browser window (this app, taken for the browser) stays while it is listed, and comes to the
	// person's screen once it is not.
	// (The only apps on the display here are this test's.)
	cell := image.Rect(bounds.Min.X, bounds.Min.Y, bounds.Min.X+800, bounds.Min.Y+500)
	oldBrowser := guardBrowser
	guardBrowser = func(int) bool { return true }
	b.SetAgentWindowPlaces(func() []image.Rectangle { return []image.Rectangle{cell} }, nil)
	browser := openColorWindow(t, bin, image.Rect(cell.Min.X+20, cell.Min.Y+40, cell.Min.X+780, cell.Min.Y+480), 0, 0, 0)
	bw, _ := colorWindowOf(t, browser.Process.Pid)
	if r, _, moved := waitWindow(t, bw.ID, strayBrowserGrace+2*time.Second, func(r image.Rectangle) bool { return !mostlyOn(bounds)(r) }); moved {
		t.Fatalf("a listed agent's window was moved to %v", r)
	}
	b.SetAgentWindowPlaces(func() []image.Rectangle { return nil }, nil)
	r, took, back = waitWindow(t, bw.ID, strayBrowserGrace+3*time.Second, mostlyOn(home.Bounds))
	if !back {
		t.Fatalf("an agent's window that outlived its listing is still at %v after %v", r, took)
	}
	t.Logf("an agent's browser window no longer listed came to the person's screen at %v in %v", r, took.Round(time.Millisecond))
	b.SetAgentWindowPlaces(nil, nil)
	guardBrowser = oldBrowser

	// The display going: a window on it is put back first, at its size. (A window moved off a display by
	// Accessibility still belongs to it for the window server, which places it again when the display goes, runner
	// 12-01. Whether raising it after the move, a public call, makes it the main display's: logged, raised is a second
	// window put back the same way.)
	agentDisplayGuardOff.Store(true)
	last := openColorWindow(t, bin, place, 0, 0, 0)
	lw, _ := colorWindowOf(t, last.Process.Pid)
	raisedApp := openColorWindow(t, bin, place.Add(image.Pt(300, 300)), 0, 0, 0)
	rw, _ := colorWindowOf(t, raisedApp.Process.Pid)
	raisedAt := strayHome(rw.Bounds, bounds, home.Bounds)
	if err := moveNumberedWindow(raisedApp.Process.Pid, rw.ID, raisedAt); err != nil {
		t.Fatalf("moving the second window: %v", err)
	}
	if err := withNumberedWindow(raisedApp.Process.Pid, rw.ID, raiseWindow); err != nil {
		t.Logf("raising the second window: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	agentDisplayGuardOff.Store(false)
	b.ReleaseAgentDisplay("guard-test")
	defer func() {
		time.Sleep(time.Second)
		r, _ := windowNow(t, rw.ID)
		t.Logf("moved and raised before the display went: at %v, put at %v (stayed: %t)", r, raisedAt, r.Min == raisedAt)
	}()
	r, took, back = waitWindow(t, lw.ID, 3*time.Second, mostlyOn(home.Bounds))
	if !back {
		t.Fatalf("after the display went the window is at %v", r)
	}
	if r.Size() != lw.Bounds.Size() {
		t.Fatalf("after the display went the window is %v, it was %v", r.Size(), lw.Bounds.Size())
	}
	time.Sleep(time.Second)
	r, _ = windowNow(t, lw.ID)
	t.Logf("the display went: its window is at %v, size kept (moved by the guard to %v first: stayed %t)", r, strayHome(lw.Bounds, bounds, home.Bounds), r.Min == strayHome(lw.Bounds, bounds, home.Bounds))
}

// The window server takes a made display's identity for a monitor's. Two displays of one identity: the second is
// refused while the first is there, and a window that was on the first when it went is moved onto the second, as
// onto a monitor plugged in again. The agent display and the phone-shaped desktop each have their own now.
func TestAgentDisplayHasItsOwnIdentity(t *testing.T) {
	guardGate(t)
	bin := buildSwift(t, "titled", titledWindow)
	home, ok := mainDisplay(t)
	if !ok {
		t.Fatal("no main display")
	}
	at := image.Pt(home.Bounds.Min.X+214, home.Bounds.Min.Y+60)
	app := openColorWindow(t, bin, image.Rect(at.X, at.Y, at.X+600, at.Y+400), 0, 0, 0)
	w, _ := colorWindowOf(t, app.Process.Pid)
	t.Logf("the person's window %d at %v", w.ID, w.Bounds)

	makeDisplay := func(name string, product uint32) (*virtualDisplay, image.Rectangle, error) {
		vd, err := newVirtualDisplay(name, product, agentDisplayW, agentDisplayH, 60, false)
		if err != nil {
			return nil, image.Rectangle{}, err
		}
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if r, ok := listedDisplay(vd.ID); ok {
				return vd, r, nil
			}
		}
		vd.Close()
		return nil, image.Rectangle{}, errorString("the display never appeared")
	}

	// A second display while the first is there.
	refused := func(first, second uint32) bool {
		vd1, _, err := makeDisplay("first", first)
		if err != nil {
			t.Fatalf("the first display: %v", err)
		}
		defer vd1.Close()
		vd2, _, err := makeDisplay("second", second)
		if err != nil {
			t.Logf("product %#x then %#x: the second is refused: %v", first, second, err)
			return true
		}
		vd2.Close()
		t.Logf("product %#x then %#x: both are there", first, second)
		return false
	}
	sameRefused := refused(oneIdentity, oneIdentity)
	ownRefused := refused(agentDisplayProduct, phoneDisplayProduct)
	time.Sleep(time.Second)

	// A window on one display when it goes, then a display of the same identity or another.
	jumps := func(first, second uint32, putBack bool) bool {
		vd1, r1, err := makeDisplay("first", first)
		if err != nil {
			t.Fatalf("the first display: %v", err)
		}
		if err := moveNumberedWindow(app.Process.Pid, w.ID, r1.Min.Add(image.Pt(214, 60))); err != nil {
			vd1.Close()
			t.Fatalf("moving the window onto the first display: %v", err)
		}
		if _, _, ok := waitWindow(t, w.ID, 3*time.Second, mostlyOn(r1)); !ok {
			vd1.Close()
			t.Fatal("the window didn't go onto the first display")
		}
		vd1.Close()
		landed, _, _ := waitWindow(t, w.ID, 3*time.Second, func(r image.Rectangle) bool { return !mostlyOn(r1)(r) })
		if putBack {
			_ = moveNumberedWindow(app.Process.Pid, w.ID, at)
			landed, _, _ = waitWindow(t, w.ID, 3*time.Second, func(r image.Rectangle) bool { return r.Min == at })
		}
		time.Sleep(500 * time.Millisecond)
		vd2, r2, err := makeDisplay("second", second)
		if err != nil {
			t.Fatalf("the second display: %v", err)
		}
		r, _, jumped := waitWindow(t, w.ID, 3*time.Second, mostlyOn(r2))
		vd2.Close()
		waitWindow(t, w.ID, 3*time.Second, func(r image.Rectangle) bool { return !mostlyOn(r2)(r) })
		_ = moveNumberedWindow(app.Process.Pid, w.ID, at)
		waitWindow(t, w.ID, 3*time.Second, func(r image.Rectangle) bool { return r.Min == at })
		t.Logf("product %#x then %#x (put back between: %t): after the first went the window was at %v; with the second at %v it is at %v (moved onto it: %t)", first, second, putBack, landed, r2, r, jumped)
		time.Sleep(500 * time.Millisecond)
		return jumped
	}
	sameJumps := jumps(oneIdentity, oneIdentity, false)
	sameJumpsPutBack := jumps(oneIdentity, oneIdentity, true)
	ownJumps := jumps(phoneDisplayProduct, agentDisplayProduct, false)
	ownJumpsPutBack := jumps(phoneDisplayProduct, agentDisplayProduct, true)
	// What the window server does is logged, not asserted: the guard is what holds whatever it does.
	t.Logf("one identity for both (before 12-01): the second refused %t; the window moved onto the next display %t, %t when put back between", sameRefused, sameJumps, sameJumpsPutBack)
	t.Logf("an identity each (now): the second refused %t; the window moved onto the agent display %t, %t when put back between", ownRefused, ownJumps, ownJumpsPutBack)
}

type errorString string

func (e errorString) Error() string { return string(e) }

// A phone-shaped layout of the person's screen while the agent display is there: the layout is made, the agent
// display is left out of it (not mirrored, not moved, an app parked on it stays there), the person's windows are
// laid out and put back, and the agent display is where it was after. What the layout does to the Dock and the
// menu bar is logged.
func TestAgentDisplayStaysOutOfThePhoneLayout(t *testing.T) {
	b := guardGate(t)
	bin := buildSwift(t, "titled", titledWindow)
	home, ok := mainDisplay(t)
	if !ok {
		t.Fatal("no main display")
	}
	person := openColorWindow(t, bin, image.Rect(home.Bounds.Min.X+214, home.Bounds.Min.Y+60, home.Bounds.Min.X+814, home.Bounds.Min.Y+460), 0, 0, 0)
	pw, _ := colorWindowOf(t, person.Process.Pid)
	parkedApp := openColorWindow(t, bin, image.Rect(home.Bounds.Min.X+300, home.Bounds.Min.Y+300, home.Bounds.Min.X+900, home.Bounds.Min.Y+700), 0, 0, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := b.ParkApp(ctx, parkedApp.Process.Pid); err != nil {
		t.Fatalf("parking an app: %v", err)
	}
	defer func() { _ = b.RestoreApp(parkedApp.Process.Pid) }()
	b.agentDisp.mu.Lock()
	agentID, bounds := b.agentDisp.vd.ID, b.agentDisp.bounds
	b.agentDisp.mu.Unlock()
	aw, _ := colorWindowOf(t, parkedApp.Process.Pid)
	if !mostlyOn(bounds)(aw.Bounds) {
		t.Fatalf("the parked app's window is at %v, not on the agent display %v", aw.Bounds, bounds)
	}
	logBars := func(when string) {
		list, err := windowInfos(cgWindowListOnScreenOnly)
		if err != nil {
			return
		}
		for _, w := range list {
			if w.Layer > 0 && (w.Name == "Dock" || w.Name == "Window Server" || w.Name == "ControlCenter") && w.Bounds.Dx() > 100 {
				t.Logf("%s: %s layer %d at %v (on the agent display: %t)", when, w.Name, w.Layer, w.Bounds, w.Bounds.Overlaps(bounds))
			}
		}
	}
	before := layout(t)
	taken := isAgentDisplay(agentID) // loads the calls below
	t.Logf("before: %s; agent display %d at %v (vendor %#x model %#x, taken for the agent display: %t)", before, agentID, bounds, pdLib.vendor(agentID), pdLib.model(agentID), taken)
	logBars("before")

	// Where the person's window is now, with the agent display there, is where it must come back to. (Making the
	// agent display can itself move a window on the main display, runner 12-01: logged.)
	opened := pw.Bounds
	pw.Bounds, _ = windowNow(t, pw.ID)
	t.Logf("the person's window opened at %v, is at %v with the agent display there", opened, pw.Bounds)

	display, err := newPhoneDisplay(portraitW, portraitH)
	if err != nil {
		t.Fatalf("a phone layout with the agent display there: %v", err)
	}
	time.Sleep(time.Second)
	during := layout(t)
	t.Logf("during: %s", during)
	logBars("during")
	if m := proofCG().mirrorOf(agentID); m != 0 {
		display.Close()
		t.Fatalf("the agent display mirrors display %d during the layout", m)
	}
	now, listed := listedDisplay(agentID)
	t.Logf("during: the agent display at %v (listed %t, was %v)", now, listed, bounds)
	if !listed {
		display.Close()
		t.Fatal("the agent display left the active list during the layout")
	}
	// The window server may take it onto the phone's desktop for a moment; the layout puts it back.
	ar, took, _ := waitWindow(t, aw.ID, 2*time.Second, mostlyOn(now))
	pr, _ := windowNow(t, pw.ID)
	t.Logf("during: the parked app's window at %v (after %v), the person's at %v", ar, took.Round(time.Millisecond), pr)
	if !mostlyOn(now)(ar) {
		display.Close()
		t.Fatalf("the parked app's window left the agent display during the layout: %v", ar)
	}
	display.Close()
	waitLayout(t, before, "after the layout")
	logBars("after")
	// Where it was, and still there a while after.
	if r, _, ok := waitWindow(t, pw.ID, 5*time.Second, func(r image.Rectangle) bool { return r == pw.Bounds }); !ok {
		t.Fatalf("the person's window is at %v after the layout, was %v", r, pw.Bounds)
	}
	time.Sleep(3 * time.Second)
	if r, _ := windowNow(t, pw.ID); r != pw.Bounds {
		t.Fatalf("the person's window is at %v 3s after the layout, was %v", r, pw.Bounds)
	}
	after, _ := listedDisplay(agentID)
	ar, _ = windowNow(t, aw.ID)
	t.Logf("after: the agent display at %v (was %v), the parked app's window at %v (was %v)", after, bounds, ar, aw.Bounds)
	if !mostlyOn(after)(ar) {
		t.Fatalf("the parked app's window is at %v after the layout, off the agent display %v", ar, after)
	}
}

// raiseWindow is Accessibility's AXRaise of a window.
func raiseWindow(window uintptr) error {
	raise := axLib.createString(0, "AXRaise", cfStringEncodingUTF8)
	if raise == 0 {
		return errorString("couldn't make AXRaise")
	}
	defer axLib.release(raise)
	if code := appsLib.performAction(window, raise); code != 0 {
		return errorString("AXRaise refused")
	}
	return nil
}
