//go:build darwin && !screenfake

package screen

import (
	"context"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// colorWindow is an app with one window of one color at a place given in global points from the top left of the
// main display (x y w h r g b), as a Mac's window list says it.
const colorWindow = `import AppKit
let a = CommandLine.arguments.dropFirst().map { Double($0)! }
let app = NSApplication.shared
app.setActivationPolicy(.regular)
let top = NSScreen.screens[0].frame.height
let window = NSWindow(contentRect: NSRect(x: a[0], y: top - a[1] - a[3], width: a[2], height: a[3]), styleMask: [.borderless], backing: .buffered, defer: false)
window.backgroundColor = NSColor(srgbRed: a[4], green: a[5], blue: a[6], alpha: 1)
window.setFrameTopLeftPoint(NSPoint(x: a[0], y: top - a[1]))
window.orderFrontRegardless()
DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { print("ready"); fflush(stdout) }
app.run()
`

// openColorWindow starts a colorWindow app and waits for its window.
func openColorWindow(t *testing.T, bin string, r image.Rectangle, red, green, blue float64) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(bin, fmt.Sprint(r.Min.X), fmt.Sprint(r.Min.Y), fmt.Sprint(r.Dx()), fmt.Sprint(r.Dy()), fmt.Sprint(red), fmt.Sprint(green), fmt.Sprint(blue))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	ready := make(chan struct{})
	go func() {
		buf := make([]byte, 16)
		if n, _ := out.Read(buf); n > 0 {
			close(ready)
		}
	}()
	select {
	case <-ready:
	case <-time.After(30 * time.Second):
		t.Fatal("the window app did not open its window")
	}
	return cmd
}

// colorWindowOf is the on-screen window of pid, and the whole list it is in.
func colorWindowOf(t *testing.T, pid int) (windowInfo, []windowInfo) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		list, err := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range list {
			if w.PID == pid && w.Layer == 0 {
				return w, list
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no window of pid %d on the screen", pid)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// 12-01, the owner's phone: a Finder window lay on the agent display over two thirds of an agent's browser window,
// and the view of that window, a part of the display's picture, showed it. On the agent display Mewla makes, a
// window of another app over the agent's window is found (leaveOut, with the system's own word on what is an app)
// and the view's capture leaves it out: the agent's window shows where it lay, and comes back when let in again.
func TestPhoneViewOfAnAgentWindowLeavesOutAWindowOverIt(t *testing.T) {
	phoneViewGate(t)
	b, ok := newBackend().(*macBackend)
	if !ok || !b.AgentDisplayAvailable() {
		t.Skip("no agent display on this Mac")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "color.swift")
	if err := os.WriteFile(src, []byte(colorWindow), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "color")
	if out, err := exec.Command("xcrun", "swiftc", "-o", bin, src).CombinedOutput(); err != nil {
		t.Fatalf("swiftc: %v: %s", err, out)
	}

	// Both windows are a plain app's, which the agent display's guard would put back on the person's screen
	// (agentdisplayguard_darwin_test.go); here they stand for an agent's window and one that got over it.
	agentDisplayGuardOff.Store(true)
	defer agentDisplayGuardOff.Store(false)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	session, bounds, release, err := b.ViewAgentDisplay(withoutCursor(ctx), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	defer session.Close()
	t.Logf("agent display %v", bounds)

	// The agent's window (red) in the display's first quarter, below its menu bar, and another app's (blue) over
	// most of it, as the Finder window lay.
	agentRect := image.Rect(bounds.Min.X, bounds.Min.Y+40, bounds.Min.X+600, bounds.Min.Y+440)
	agentApp := openColorWindow(t, bin, agentRect, 0.9, 0.1, 0.1)
	overRect := image.Rect(bounds.Min.X+200, bounds.Min.Y+80, bounds.Min.X+900, bounds.Min.Y+600)
	overApp := openColorWindow(t, bin, overRect, 0.1, 0.1, 0.9)
	agent, _ := colorWindowOf(t, agentApp.Process.Pid)
	over, list := colorWindowOf(t, overApp.Process.Pid)
	t.Logf("agent's window %d at %v, the other app's %d at %v", agent.ID, agent.Bounds, over.ID, over.Bounds)
	if !isApp(overApp.Process.Pid) {
		t.Fatal("a regular app's process was not taken for an app")
	}
	if isApp(os.Getpid()) {
		t.Log("(the test process itself counts as an app)")
	}
	browser := func(pid int) bool { return pid == agentApp.Process.Pid }
	ids := leaveOut(list, agent.Bounds, nil, browser, func(pid int) bool { return pid != os.Getpid() && isApp(pid) })
	if !slices.Equal(ids, []uint32{over.ID}) {
		t.Fatalf("left out %v, want the other app's window %d", ids, over.ID)
	}

	// A point where both lie, in the display's frame.
	probe := image.Pt(agent.Bounds.Min.X+300, agent.Bounds.Min.Y+200).Sub(bounds.Min)
	colorAt := func(want string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		var after uint64
		for {
			fctx, fcancel := context.WithTimeout(ctx, 2*time.Second)
			f, err := session.Frame(fctx, after)
			fcancel()
			if err == nil {
				after = f.Seq
				scale := float64(f.Image.Rect.Dx()) / float64(bounds.Dx())
				at := f.Image.PixOffset(int(float64(probe.X)*scale), int(float64(probe.Y)*scale))
				r, g, bl := f.Image.Pix[at], f.Image.Pix[at+1], f.Image.Pix[at+2]
				got := "other"
				switch {
				case r > 150 && bl < 100:
					got = "red"
				case bl > 150 && r < 100:
					got = "blue"
				}
				if got == want {
					t.Logf("frame #%d: %s at %v (%d,%d,%d)", f.Seq, got, probe, r, g, bl)
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("frame #%d: %s at %v (%d,%d,%d), want %s", f.Seq, got, probe, r, g, bl, want)
				}
			} else if time.Now().After(deadline) {
				t.Fatalf("no frame showing %s: %v", want, err)
			}
		}
	}
	colorAt("blue")
	excluder, ok := session.(pictureExcluder)
	if !ok {
		t.Fatal("a Mac capture cannot leave windows out")
	}
	start := time.Now()
	if err := excluder.Exclude(ids); err != nil {
		t.Fatal(err)
	}
	colorAt("red")
	t.Logf("the other app's window left out in %v", time.Since(start).Round(time.Millisecond))
	if err := excluder.Exclude(nil); err != nil {
		t.Fatal(err)
	}
	colorAt("blue")
	if err := session.Close(); err != nil && !strings.Contains(err.Error(), "ended") {
		t.Fatal(err)
	}
	if err := excluder.Exclude(ids); err == nil {
		t.Fatal("a closed capture took a change")
	}
}
