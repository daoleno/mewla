//go:build windows && !screenfake

package screen

import (
	"context"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/winvdd"
)

// The Windows agents' display, on a computer where the driver is installed
// (Settings › Agents › Virtual screen on): held, it comes onto the desktop at
// its own shape, off the person's screen; an app moved there is on it and in
// the picture; a view's shape (a phone's, portrait) is a mode of the same
// monitor and the window stays on it; the own shape puts the window back where
// it was; let go, it leaves the desktop and the app is on the person's screen.
// Run it in the signed-in session:
//
//	set MEWLA_ACCEPT=agentdisplay
//	screen.test.exe -test.run AcceptWindowsAgentDisplay -test.v
//
// MEWLA_ACCEPT_OUT names a folder for the pictures.
func TestAcceptWindowsAgentDisplay(t *testing.T) {
	if os.Getenv("MEWLA_ACCEPT") != "agentdisplay" {
		t.Skip("set MEWLA_ACCEPT=agentdisplay to run the Windows agents' display acceptance")
	}
	if !winvdd.Installed() {
		t.Fatal("the agents' display driver isn't running: turn on Settings › Agents › Virtual screen first")
	}
	b := newBackend().(*windowsBackend)
	b.SetAgentDisplayOn(true, t.TempDir(), nil)
	person, _ := b.PersonScreen()
	bounds, err := b.HoldAgentDisplay("accept")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("agents' display %v, the person's %v", bounds, person)
	if bounds.Overlaps(person) || bounds.Size() != image.Pt(winvdd.Own.W, winvdd.Own.H) {
		t.Fatalf("the agents' display is at %v", bounds)
	}
	cmd := exec.Command("notepad.exe")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var pid int
	for deadline := time.Now().Add(10 * time.Second); pid == 0 && time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		onScreen, _ := topWindows()
		for _, w := range onScreen {
			if strings.EqualFold(w.Name, "Notepad") {
				pid = w.PID
			}
		}
	}
	if pid == 0 {
		t.Fatal("Notepad never showed a window")
	}
	if err := b.ParkApp(context.Background(), pid); err != nil {
		t.Fatal(err)
	}
	if !b.ParkedOnDisplay(pid) {
		t.Fatal("Notepad isn't on the agents' display")
	}
	hwnd := windowsOf(pid)[0]
	parked := windowRect(hwnd)
	save := func(name string) {
		dir := os.Getenv("MEWLA_ACCEPT_OUT")
		if dir == "" {
			return
		}
		time.Sleep(1500 * time.Millisecond) // Windows paints a display that just changed
		now, _, _ := b.AgentDisplayBounds()
		img, err := captureRect(now)
		if err != nil {
			t.Errorf("picture %s: %v", name, err)
			return
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Error(err)
			return
		}
		defer f.Close()
		_ = png.Encode(f, img)
	}
	save("agent-display-own")
	// A phone's view: 390x844 points at two pixels a point, and the window's bars.
	shaped, err := b.ShapeAgentDisplay(780, 1688+160)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("shaped for a phone: %v", shaped)
	if shaped.Dy() <= shaped.Dx() || shaped.Min != bounds.Min {
		t.Fatalf("a phone's shape gave %v", shaped)
	}
	if r := windowRect(hwnd); !r.Overlaps(shaped) {
		t.Fatalf("the window left the display when it took a shape: %v", r)
	}
	save("agent-display-phone")
	own, err := b.ShapeAgentDisplay(0, 0)
	if err != nil || own.Size() != bounds.Size() {
		t.Fatalf("own shape: %v %v", own, err)
	}
	if r := windowRect(hwnd); r != parked {
		t.Errorf("the window came back at %v, not %v", r, parked)
	}
	if err := b.RestoreApp(pid); err != nil {
		t.Fatal(err)
	}
	b.ReleaseAgentDisplay("accept")
	if _, attached := winvdd.Bounds(); attached {
		t.Fatal("the agents' display stayed on the desktop")
	}
	if r := windowRect(hwnd); !r.Overlaps(person) {
		t.Fatalf("Notepad isn't on the person's screen: %v", r)
	}
	_, _, _ = user32.NewProc("PostMessageW").Call(uintptr(hwnd), 0x0010, 0, 0) // WM_CLOSE
}
