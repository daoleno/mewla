//go:build darwin && !screenfake

package screen

import (
	"context"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/screencast"
)

// A phone's view of this Mac, as the daemon serves it (a Cast), on a real Mac or a macOS runner with a display:
//
//	MEWLA_PHONE_DISPLAY=1 go test ./screen -run 'PhoneView' -v
//
// It changes the display layout for a few seconds at a time, so it only runs when asked (.github/workflows/
// macos-screen.yml runs it on demand and when daemon/screen changes).

const (
	portraitW, portraitH   = 411, 782
	landscapeW, landscapeH = 844, 390
)

func phoneViewGate(t *testing.T) {
	t.Helper()
	if os.Getenv("MEWLA_PHONE_DISPLAY") == "" {
		t.Skip("set MEWLA_PHONE_DISPLAY=1 on a Mac with a display (it changes the display layout for a few seconds)")
	}
}

// phoneViewService is a Screen service that has allowed the device "phone".
func phoneViewService(t *testing.T) *Service {
	t.Helper()
	dir := t.TempDir()
	if err := SaveConfig(dir, Config{Devices: map[string]Approval{"phone": {Name: "test phone", ApprovedAt: time.Now()}}}); err != nil {
		t.Fatal(err)
	}
	return NewService(dir)
}

// wantPhoneShape: the Mac is laid out for a phone's view of w x h points, by one display of its own (each other
// display mirrors it).
func wantPhoneShape(t *testing.T, w, h, online int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		main, ok := mainDisplay(t)
		n := len(proofCG().online())
		if ok && main.Bounds.Dx() == w*phoneDisplayScale && main.Bounds.Dy() == h*phoneDisplayScale && n == online+1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the Mac is %s, want one phone display of %dx%d", layout(t), w*phoneDisplayScale, h*phoneDisplayScale)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// nextSized is the view's next picture of w x h pixels, newer than after. The pointer is moved between tries, so a
// still screen still gives pictures.
func nextSized(t *testing.T, cast *Cast, after uint64, w, h int) screencast.Picture {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	last := "none"
	for i := 0; time.Now().Before(deadline); i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		pic, err := cast.Next(ctx, after)
		cancel()
		if err == nil {
			if pic.Width == w && pic.Height == h {
				return pic
			}
			last = fmt.Sprintf("%dx%d #%d", pic.Width, pic.Height, pic.Seq)
			after = pic.Seq
		} else {
			last = err.Error()
		}
		x, y := 40+(i%8)*20, 60+(i%5)*20
		_ = cast.Input([]byte{5, 0, byte(x >> 8), byte(x), byte(y >> 8), byte(y)})
	}
	t.Fatalf("no %dx%d picture after #%d (last: %s)", w, h, after, last)
	return screencast.Picture{}
}

// closeView closes the view and says how long it took; one that has not returned within bound fails the test.
func closeView(t *testing.T, cast *Cast, bound time.Duration) time.Duration {
	t.Helper()
	start := time.Now()
	done := make(chan struct{})
	go func() {
		cast.Close()
		close(done)
	}()
	select {
	case <-done:
		return time.Since(start)
	case <-time.After(bound):
		t.Errorf("the view's Close has not returned after %v", bound)
		return bound
	}
}

// layoutHelpers is the phone layout helpers this process has running: a child started as this program with no
// arguments (phonehelper_darwin.go).
func layoutHelpers(t *testing.T) []int {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, _ := exec.Command("pgrep", "-P", strconv.Itoa(os.Getpid())).Output()
	var pids []int
	for _, f := range strings.Fields(string(out)) {
		args, _ := exec.Command("ps", "-o", "args=", "-p", f).Output()
		if strings.TrimSpace(string(args)) == exe {
			pid, _ := strconv.Atoi(f)
			pids = append(pids, pid)
		}
	}
	return pids
}

// killFirstHelper kills the first layout helper this process starts before it can say it laid the Mac out, and
// gives its pid: as soon as it appears, or, with online at 0 or more, once its own display has come (more than online
// displays online), the moment the window server is part way through its layout.
func killFirstHelper(t *testing.T, stop <-chan struct{}, online int) <-chan int {
	got := make(chan int, 1)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			if online < 0 || len(proofCG().online()) > online {
				for _, pid := range layoutHelpers(t) {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					got <- pid
					return
				}
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()
	return got
}

func TestPhoneViewTurnedLaysTheMacOutAgainInTheSameView(t *testing.T) {
	phoneViewGate(t)
	before := layout(t)
	online := len(proofCG().online())
	t.Logf("before: %s", before)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cast, err := phoneViewService(t).OpenCast(ctx, "phone", nil, false, image.Pt(portraitW, portraitH))
	if err != nil {
		t.Fatal(err)
	}
	defer cast.Close()
	if p := cast.ShapeProblem(); p != "" {
		t.Fatalf("the view opened with the shape problem %q", p)
	}
	wantPhoneShape(t, portraitW, portraitH, online)
	pic := nextSized(t, cast, 0, portraitW*phoneDisplayScale, portraitH*phoneDisplayScale)
	t.Logf("portrait: picture #%d %dx%d", pic.Seq, pic.Width, pic.Height)

	// Turned, and turned back: the same view goes on in the new shape, its pictures numbered on.
	for _, turn := range []image.Point{{landscapeW, landscapeH}, {portraitW, portraitH}} {
		start := time.Now()
		if p := cast.Reshape(turn.X, turn.Y); p != "" {
			t.Fatalf("turned to %v: shape problem %q", turn, p)
		}
		wantPhoneShape(t, turn.X, turn.Y, online)
		for i := 0; i < 3; i++ {
			next := nextSized(t, cast, pic.Seq, turn.X*phoneDisplayScale, turn.Y*phoneDisplayScale)
			if next.Seq <= pic.Seq {
				t.Fatalf("turned to %v: picture #%d after #%d", turn, next.Seq, pic.Seq)
			}
			pic = next
		}
		t.Logf("turned to %dx%d: laid out in %v, pictures up to #%d at %dx%d", turn.X, turn.Y, time.Since(start).Round(time.Millisecond), pic.Seq, pic.Width, pic.Height)
	}

	// Turned back and forth quickly: it ends on the last shape, with one phone display.
	for _, turn := range []image.Point{{landscapeW, landscapeH}, {portraitW, portraitH}, {landscapeW, landscapeH}} {
		if p := cast.Reshape(turn.X, turn.Y); p != "" {
			t.Fatalf("quick turn to %v: shape problem %q", turn, p)
		}
	}
	wantPhoneShape(t, landscapeW, landscapeH, online)
	pic = nextSized(t, cast, pic.Seq, landscapeW*phoneDisplayScale, landscapeH*phoneDisplayScale)
	t.Logf("after quick turns: %s; picture #%d %dx%d", layout(t), pic.Seq, pic.Width, pic.Height)

	t.Logf("closed in %v", closeView(t, cast, 15*time.Second).Round(time.Millisecond))
	waitLayout(t, before, "after the view closed")
}

func TestPhoneViewWhoseLayoutHelperDiesShowsTheScreenAsItIsAndTheNextLaysOut(t *testing.T) {
	phoneViewGate(t)
	before := layout(t)
	online := len(proofCG().online())
	main, _ := mainDisplay(t)
	plainW, plainH := proofCG().pixels(main.ID)
	for _, when := range []struct {
		name   string
		online int
	}{
		{"before its display came", -1},
		// The window server part way through the layout: undoing it, it shows the main display at another size for a
		// moment (a runner, 12-01: 1920x1080 for 1024x768), and a capture started then kept that size.
		{"after its display came", online},
	} {
		t.Run(when.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			service := phoneViewService(t)

			// The helper killed before it laid the Mac out: the view shows the screen as it is, and says so.
			stop := make(chan struct{})
			killed := killFirstHelper(t, stop, when.online)
			cast, err := service.OpenCast(ctx, "phone", nil, false, image.Pt(portraitW, portraitH))
			close(stop)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case pid := <-killed:
				t.Logf("killed the layout helper %d %s", pid, when.name)
			default:
				cast.Close()
				t.Fatal("no layout helper was killed")
			}
			if p := cast.ShapeProblem(); p != "layout" {
				cast.Close()
				t.Fatalf("shape problem %q, want layout", p)
			}
			if got := layout(t); got != before {
				t.Errorf("with the helper dead the Mac is %s, want %s", got, before)
			}
			pic := nextSized(t, cast, 0, plainW, plainH)
			t.Logf("fallen back: picture #%d %dx%d of the screen as it is", pic.Seq, pic.Width, pic.Height)
			t.Logf("closed in %v", closeView(t, cast, 15*time.Second).Round(time.Millisecond))
			waitLayout(t, before, "after the fallen-back view closed")

			// The next view lays the Mac out.
			next, err := service.OpenCast(ctx, "phone", nil, false, image.Pt(portraitW, portraitH))
			if err != nil {
				t.Fatal(err)
			}
			if p := next.ShapeProblem(); p != "" {
				next.Close()
				t.Fatalf("the next view: shape problem %q", p)
			}
			wantPhoneShape(t, portraitW, portraitH, online)
			pic = nextSized(t, next, 0, portraitW*phoneDisplayScale, portraitH*phoneDisplayScale)
			t.Logf("the next view: picture #%d %dx%d", pic.Seq, pic.Width, pic.Height)
			t.Logf("closed in %v", closeView(t, next, 15*time.Second).Round(time.Millisecond))
			waitLayout(t, before, "after the next view closed")
		})
	}
}

// The helper dies while the view shows the phone-shaped Mac (the system puts the layout back by itself): the same
// view goes on with the screen as it is, at its real size, and says so; the next turn lays the Mac out again, and
// the view still closes in time.
func TestPhoneViewWhoseLayoutHelperDiesWhileItShowsGoesOn(t *testing.T) {
	phoneViewGate(t)
	before := layout(t)
	online := len(proofCG().online())
	main, _ := mainDisplay(t)
	plainW, plainH := proofCG().pixels(main.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	service := phoneViewService(t)
	cast, err := service.OpenCast(ctx, "phone", nil, false, image.Pt(portraitW, portraitH))
	if err != nil {
		t.Fatal(err)
	}
	var heard []string
	cast.OnShapeProblem(func(problem string) { heard = append(heard, problem) })
	wantPhoneShape(t, portraitW, portraitH, online)
	pic := nextSized(t, cast, 0, portraitW*phoneDisplayScale, portraitH*phoneDisplayScale)
	helpers := layoutHelpers(t)
	if len(helpers) != 1 {
		cast.Close()
		t.Fatalf("layout helpers %v, want one", helpers)
	}
	_ = syscall.Kill(helpers[0], syscall.SIGKILL)
	died := time.Now()
	t.Logf("killed the layout helper %d while the view showed picture #%d", helpers[0], pic.Seq)
	waitLayout(t, before, "after the helper died")

	// The same view goes on: pictures of the screen as it is, at its real size, numbered on (a picture taken just
	// before the display went may still come first; nextSized passes over it).
	for i := 0; i < 3; i++ {
		next := nextSized(t, cast, pic.Seq, plainW, plainH)
		if next.Seq <= pic.Seq {
			t.Fatalf("after the helper died: picture #%d after #%d", next.Seq, pic.Seq)
		}
		pic = next
	}
	t.Logf("went on with the screen as it is %v after the helper died: pictures up to #%d at %dx%d", time.Since(died).Round(time.Millisecond), pic.Seq, pic.Width, pic.Height)
	if p := cast.ShapeProblem(); p != "layout" || len(heard) != 1 || heard[0] != "layout" {
		t.Errorf("shape problem %q, the phone heard %v; want layout, told once", p, heard)
	}

	// The next turn lays the Mac out again, in the same view.
	if p := cast.Reshape(landscapeW, landscapeH); p != "" {
		t.Fatalf("the turn after: shape problem %q", p)
	}
	wantPhoneShape(t, landscapeW, landscapeH, online)
	pic = nextSized(t, cast, pic.Seq, landscapeW*phoneDisplayScale, landscapeH*phoneDisplayScale)
	t.Logf("the turn after laid the Mac out again: picture #%d %dx%d", pic.Seq, pic.Width, pic.Height)
	t.Logf("closed in %v", closeView(t, cast, 30*time.Second).Round(time.Millisecond))
	waitLayout(t, before, "after the view closed")

	next, err := service.OpenCast(ctx, "phone", nil, false, image.Pt(portraitW, portraitH))
	if err != nil {
		t.Fatal(err)
	}
	if p := next.ShapeProblem(); p != "" {
		next.Close()
		t.Fatalf("the next view: shape problem %q", p)
	}
	wantPhoneShape(t, portraitW, portraitH, online)
	t.Logf("closed the next view in %v", closeView(t, next, 15*time.Second).Round(time.Millisecond))
	waitLayout(t, before, "after the next view closed")
}

// sheetApp is a window wider than a phone's desktop with a Save panel open on it as a sheet.
const sheetApp = `import AppKit
let app = NSApplication.shared
app.setActivationPolicy(.regular)
let window = NSWindow(contentRect: NSRect(x: 12, y: 60, width: 1000, height: 640), styleMask: [.titled, .resizable], backing: .buffered, defer: false)
window.title = "Mewla sheet test"
window.makeKeyAndOrderFront(nil)
app.activate(ignoringOtherApps: true)
DispatchQueue.main.asyncAfter(deadline: .now() + 1) {
  let panel = NSSavePanel()
  panel.nameFieldStringValue = "Mewla-test.zip"
  panel.beginSheetModal(for: window) { _ in }
  DispatchQueue.main.asyncAfter(deadline: .now() + 1) {
    if let sheet = window.attachedSheet { sheet.setContentSize(NSSize(width: 900, height: 420)) }
    print("ready"); fflush(stdout)
  }
}
app.run()
`

// A window with a Save panel open on it as a sheet comes back as it was, the sheet with it. Accessibility lists
// the window, not its sheet, so only the window is fitted and put back and the sheet goes where it goes. (On a
// MacBook, 12-01, Chrome's Save panel came back 58 points narrower: the panel cut itself to the 822-point phone
// desktop, which Mewla never fitted, and did not grow back; this sheet, of an AppKit app, keeps its size.)
func TestPhoneViewPutsBackAWindowWithASheetAsItWas(t *testing.T) { putsBackAWindowWithASheet(t, false) }

// The same with the agent display there, which the layout leaves out: the windows come back exactly as without it.
func TestPhoneViewPutsBackAWindowWithASheetAsItWasWithTheAgentDisplay(t *testing.T) {
	putsBackAWindowWithASheet(t, true)
}

func putsBackAWindowWithASheet(t *testing.T, agentDisplay bool) {
	phoneViewGate(t)
	if !axTrusted() || !loadApps() || !loadAX() {
		t.Skip("windows are put back by Accessibility, and this process has none")
	}
	if agentDisplay {
		b, ok := newBackend().(*macBackend)
		if !ok || !b.AgentDisplayAvailable() {
			t.Skip("no agent display on this Mac")
		}
		bounds, err := b.HoldAgentDisplay("sheet-test")
		if err != nil {
			t.Fatal(err)
		}
		defer b.ReleaseAgentDisplay("sheet-test")
		t.Logf("the agent display at %v", bounds)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "sheet.swift")
	if err := os.WriteFile(src, []byte(sheetApp), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "sheet")
	if out, err := exec.Command("xcrun", "swiftc", "-o", bin, src).CombinedOutput(); err != nil {
		t.Fatalf("swiftc: %v: %s", err, out)
	}
	app := exec.Command(bin)
	stdout, err := app.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Process.Kill(); _, _ = app.Process.Wait() }()
	ready := make(chan struct{})
	go func() {
		buf := make([]byte, 64)
		if n, _ := stdout.Read(buf); n > 0 {
			close(ready)
		}
	}()
	select {
	case <-ready:
	case <-time.After(30 * time.Second):
		t.Fatal("the sheet app did not open its sheet")
	}
	time.Sleep(time.Second)
	if ax := appsLib.createApplication(int32(app.Process.Pid)); ax != 0 {
		if windows, code := axCopy(ax, "AXWindows"); code == 0 && windows != 0 {
			for i := int64(0); i < axLib.arrayCount(windows); i++ {
				w := axLib.arrayAt(windows, i)
				at, size, _ := windowFrame(w)
				t.Logf("the app's window %d: role %q subrole %q at %v size %v", i, axString(w, "AXRole"), axString(w, "AXSubrole"), at, size)
			}
			axLib.release(windows)
		}
		axLib.release(ax)
	}
	frames := windowFrames(t)
	for id, f := range frames {
		t.Logf("before: window %d %s", id, f)
	}
	before := layout(t)
	online := len(proofCG().online())

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cast, err := phoneViewService(t).OpenCast(ctx, "phone", nil, false, image.Pt(portraitW, portraitH))
	if err != nil {
		t.Fatal(err)
	}
	wantPhoneShape(t, portraitW, portraitH, online)
	nextSized(t, cast, 0, portraitW*phoneDisplayScale, portraitH*phoneDisplayScale)
	for id, f := range windowFrames(t) {
		t.Logf("during: window %d %s (was %s)", id, f, frames[id])
	}
	closeView(t, cast, 15*time.Second)
	waitLayout(t, before, "after the view closed")
	deadline := time.Now().Add(5 * time.Second)
	for {
		moved := ""
		for id, is := range windowFrames(t) {
			if was, ok := frames[id]; ok && was != is {
				moved += fmt.Sprintf("window %d %s (was %s); ", id, is, was)
			}
		}
		if moved == "" {
			// And still there a while after: the window server can move a window again once the layout is undone.
			const still = 3 * time.Second
			time.Sleep(still)
			for id, is := range windowFrames(t) {
				if was, ok := frames[id]; ok && was != is {
					t.Fatalf("%v after the windows were back: window %d %s (was %s)", still, id, is, was)
				}
			}
			t.Logf("after: %d windows where they were, and still %v later", len(frames), still)
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after the view closed: %s", moved)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
