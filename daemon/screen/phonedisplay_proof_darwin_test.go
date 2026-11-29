//go:build darwin && !screenfake

package screen

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"testing"
	"time"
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

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	backend := newBackend().(*macBackend)
	session, err := backend.StartShaped(ctx, 412, 860)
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
	frame, err := session.Frame(ctx, 0)
	if err != nil {
		session.Close()
		t.Fatal(err)
	}
	if b := frame.Image.Bounds(); b.Dx() != 824 || b.Dy() != 1720 {
		session.Close()
		t.Fatalf("the capture is %v, want 824x1720", b)
	}
	// MEWLA_PHONE_DISPLAY_HOLD=N keeps the phone's layout N seconds, for a screenshot of how it looks.
	if hold, _ := time.ParseDuration(os.Getenv("MEWLA_PHONE_DISPLAY_HOLD")); hold > 0 {
		time.Sleep(hold)
	}
	session.Close()
	waitLayout(t, before, "after Close")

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

// layout is the active displays, main first, as text that compares.
func layout(t *testing.T) string {
	t.Helper()
	displays, err := activeDisplays()
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(displays, func(i, j int) bool { return displays[i].Main || displays[i].ID < displays[j].ID && !displays[j].Main })
	out := ""
	for _, d := range displays {
		out += fmt.Sprintf("%d main=%t %v; ", d.ID, d.Main, d.Bounds)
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

