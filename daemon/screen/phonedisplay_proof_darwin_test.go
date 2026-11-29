//go:build darwin && !screenfake

package screen

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/ebitengine/purego"
)

// The phone-shaped desktop on a real Mac (or a macOS runner with a display):
//
//	MEWLA_PHONE_DISPLAY=1 go test ./screen -run PhoneDisplay -v
//
// While it lasts the phone's display is the main one, of the phone's shape
// doubled, every other display mirrors it, and its capture is that size.
// Closing it puts the layout back as it was; so does the process dying
// without closing it (the change is for this app only).
func TestPhoneDisplayLaysTheMacOutAndPutsItBack(t *testing.T) {
	if os.Getenv("MEWLA_PHONE_DISPLAY") == "" {
		t.Skip("set MEWLA_PHONE_DISPLAY=1 on a Mac with a display (it changes the display layout for a few seconds)")
	}
	before := layout(t)
	t.Logf("before: %s", before)
	frames := windowFrames(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	backend := newBackend().(*macBackend)
	var session Session
	var err error
	if os.Getenv("MEWLA_PHONE_DISPLAY_NOCAPTURE") != "" {
		display, derr := newPhoneDisplay(412, 860)
		session, err = &shapedSession{Session: noCapture{}, display: display}, derr
	} else {
		session, err = backend.StartShaped(ctx, 412, 860)
	}
	if err != nil {
		t.Fatal(err)
	}
	during := layout(t)
	t.Logf("during: %s", during)
	main, ok := mainDisplay(t)
	if !ok || main.Bounds.Dx() != 824 || main.Bounds.Dy() != 1720 {
		session.Close()
		t.Fatalf("the main display is %v, want the phone's 824x1720", main.Bounds)
	}
	// Every window fits the phone's desktop.
	t.Logf("during: %d windows fitted by this process (Accessibility %t)", session.(*shapedSession).display.fitted, axTrusted())
	if wins, err := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop); err == nil {
		for _, w := range wins {
			if w.Layer == 0 {
				t.Logf("during: window %d of %d at %v (was %s)", w.ID, w.PID, w.Bounds, frames[w.ID])
			}
			if w.Layer == 0 && w.Bounds.Dx() > main.Bounds.Dx() {
				t.Errorf("window %q of %d is %v, wider than the phone's desktop", w.Name, w.PID, w.Bounds)
			}
		}
	}
	// What someone at the Mac sees: every other display mirrors the phone's.
	for _, id := range session.(*shapedSession).display.mirrors {
		t.Logf("during: display %d mirrors %d", id, proofCG().mirrorOf(id))
		if got := proofCG().mirrorOf(id); got != main.ID {
			t.Errorf("display %d mirrors %d, want the phone's %d", id, got, main.ID)
		}
	}
	// MEWLA_PHONE_DISPLAY_NOCAPTURE=1 (a person's own Mac): no picture of their screen is taken.
	if os.Getenv("MEWLA_PHONE_DISPLAY_NOCAPTURE") == "" {
		frame, err := session.Frame(ctx, 0)
		if err != nil {
			session.Close()
			t.Fatal(err)
		}
		if b := frame.Image.Bounds(); b.Dx() != 824 || b.Dy() != 1720 {
			session.Close()
			t.Fatalf("the capture is %v, want 824x1720", b)
		}
	}
	// MEWLA_PHONE_DISPLAY_HOLD=N keeps the phone's layout N seconds, for a screenshot of how it looks.
	if hold, _ := time.ParseDuration(os.Getenv("MEWLA_PHONE_DISPLAY_HOLD")); hold > 0 {
		time.Sleep(hold)
	}
	session.Close()
	waitLayout(t, before, "after Close")
	// The windows are back where they were, at their size.
	deadline := time.Now().Add(5 * time.Second)
	for {
		now := windowFrames(t)
		moved := ""
		for id, was := range frames {
			if is, ok := now[id]; ok && is != was {
				moved += fmt.Sprintf("%d %v (was %v); ", id, is, was)
			}
		}
		if moved == "" {
			t.Logf("after Close: %d windows back where they were", len(frames))
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after Close windows are not back: %s", moved)
		}
		time.Sleep(200 * time.Millisecond)
	}

	// A process that dies holding the phone's layout leaves the Mac as it was.
	if os.Getenv("MEWLA_PHONE_DISPLAY_CHILD") == "" {
		cmd := exec.Command(os.Args[0], "-test.run", "^TestPhoneDisplayChildDies$", "-test.v")
		cmd.Env = append(os.Environ(), "MEWLA_PHONE_DISPLAY_CHILD=1")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		_ = cmd.Wait()
		waitLayout(t, before, "after the process died")
	}
}

// The child of the test above: lays the phone's desktop out, then dies without closing it.
func TestPhoneDisplayChildDies(t *testing.T) {
	if os.Getenv("MEWLA_PHONE_DISPLAY_CHILD") == "" {
		t.Skip("run by TestPhoneDisplayLaysTheMacOutAndPutsItBack")
	}
	if _, err := newPhoneDisplay(412, 860); err != nil {
		t.Fatal(err)
	}
	if main, ok := mainDisplay(t); !ok || main.Bounds.Dx() != 824 {
		t.Fatalf("the child's phone display is not the main one: %v", main.Bounds)
	}
	os.Exit(3)
}

func mainDisplay(t *testing.T) (displayInfo, bool) {
	t.Helper()
	displays, err := activeDisplays()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range displays {
		if d.Main {
			return d, true
		}
	}
	return displayInfo{}, false
}

// layout is the active displays, main first, then every online one and what it
// mirrors (a display in a mirror set drops out of the active list, so the
// active list alone reads as restored while the phone's display lingers), as
// text that compares.
func layout(t *testing.T) string {
	t.Helper()
	displays, err := activeDisplays()
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(displays, func(i, j int) bool { return displays[i].Main || displays[i].ID < displays[j].ID && !displays[j].Main })
	out := ""
	for _, d := range displays {
		w, h := proofCG().pixels(d.ID)
		out += fmt.Sprintf("%d main=%t %v %dx%dpx; ", d.ID, d.Main, d.Bounds, w, h)
	}
	out += "online:"
	for _, id := range proofCG().online() {
		out += fmt.Sprintf(" %d", id)
		if m := proofCG().mirrorOf(id); m != 0 {
			out += fmt.Sprintf(" (mirrors %d)", m)
		}
	}
	return out
}

func waitLayout(t *testing.T, want, when string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	lastSeen := ""
	for {
		got := layout(t)
		if got == want {
			t.Logf("%s: back to %s", when, got)
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s the layout is %s, want %s", when, got, want)
		}
		if seen := got; seen != lastSeen {
			t.Logf("%s, %.1fs: %s", when, time.Since(deadline.Add(-10*time.Second)).Seconds(), seen)
			lastSeen = seen
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// windowFrames is every app window on the screen by its number.
func windowFrames(t *testing.T) map[uint32]string {
	t.Helper()
	wins, err := windowInfos(cgWindowListOnScreenOnly | cgWindowListExcludeDesktop)
	if err != nil {
		t.Fatal(err)
	}
	out := map[uint32]string{}
	for _, w := range wins {
		if w.Layer == 0 {
			out[w.ID] = w.Bounds.String()
		}
	}
	return out
}

// noCapture stands in for a capture on a person's own Mac (no picture of their screen).
type noCapture struct{ Session }

func (noCapture) Close() error { return nil }

var proofSyms struct {
	once    sync.Once
	mirrors func(id uint32) uint32
	wide    func(id uint32) uintptr
	high    func(id uint32) uintptr
	online  func(max uint32, ids *uint32, count *uint32) int32
}

type proofCGSyms struct{}

func proofCG() proofCGSyms {
	proofSyms.once.Do(func() {
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			panic(err)
		}
		purego.RegisterLibFunc(&proofSyms.mirrors, cg, "CGDisplayMirrorsDisplay")
		purego.RegisterLibFunc(&proofSyms.wide, cg, "CGDisplayPixelsWide")
		purego.RegisterLibFunc(&proofSyms.high, cg, "CGDisplayPixelsHigh")
		purego.RegisterLibFunc(&proofSyms.online, cg, "CGGetOnlineDisplayList")
	})
	return proofCGSyms{}
}

func (proofCGSyms) mirrorOf(id uint32) uint32 { return proofSyms.mirrors(id) }
func (proofCGSyms) online() []uint32 {
	ids := make([]uint32, 16)
	var n uint32
	if proofSyms.online(uint32(len(ids)), &ids[0], &n) != 0 {
		return nil
	}
	ids = ids[:n]
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
func (proofCGSyms) pixels(id uint32) (int, int) {
	return int(proofSyms.wide(id)), int(proofSyms.high(id))
}

func axTrusted() bool { return loadMac() == nil && mac.AXIsProcessTrusted() }
