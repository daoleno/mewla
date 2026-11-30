//go:build darwin && !screenfake

package screen

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The phone-shaped desktop's layout call alone, without a Screen device or a capture, on a real Mac:
//
//	MEWLA_PHONE_PROBE=363x660,412x860 MEWLA_PHONE_PROBE_REPEAT=3 go test -c -o probe ./screen && ./probe -test.run PhoneDisplayProbe -test.v
//
// Each size is laid out and put back REPEAT times; every round says whether the main display was asleep, what the
// layout was during and after, and fails when the layout after is not the one before or a "Mewla Phone" display is
// left online. MEWLA_PHONE_PROBE_ASLEEP=1 puts the display to sleep first (pmset displaysleepnow) and wakes it after.
func TestPhoneDisplayProbe(t *testing.T) {
	spec := os.Getenv("MEWLA_PHONE_PROBE")
	if spec == "" {
		t.Skip("set MEWLA_PHONE_PROBE=WxH[,WxH...] on a Mac with a display (it changes the display layout for a second each time)")
	}
	repeat, _ := strconv.Atoi(os.Getenv("MEWLA_PHONE_PROBE_REPEAT"))
	if repeat < 1 {
		repeat = 1
	}
	if err := loadMac(); err != nil {
		t.Fatal(err)
	}
	before := layout(t)
	frames := windowFrames(t)
	t.Logf("before: %s (%d windows)", before, len(frames))
	// MEWLA_PHONE_PROBE_ASLEEP=1 puts the display to sleep before the first round, =each before every round.
	asleepMode := os.Getenv("MEWLA_PHONE_PROBE_ASLEEP")
	sleepDisplay := func() {
		_ = exec.Command("/usr/bin/pmset", "displaysleepnow").Run()
		deadline := time.Now().Add(15 * time.Second)
		for !mac.CGDisplayIsAsleep(mac.CGMainDisplayID()) && time.Now().Before(deadline) {
			time.Sleep(200 * time.Millisecond)
		}
		t.Logf("display asleep: %t", mac.CGDisplayIsAsleep(mac.CGMainDisplayID()))
	}
	if asleepMode != "" {
		defer func() {
			WakeDisplay()
			time.Sleep(2 * time.Second)
			t.Logf("display asleep after the probe: %t", mac.CGDisplayIsAsleep(mac.CGMainDisplayID()))
		}()
	}
	if asleepMode == "1" {
		sleepDisplay()
	}
	// MEWLA_PHONE_PROBE_POLL=1: after the display sleeps (and the layout call wakes it), the first size is tried once
	// a second for up to two minutes, to say how long a layout is refused after a sleep.
	if os.Getenv("MEWLA_PHONE_PROBE_POLL") != "" {
		var w, h int
		_, _ = fmt.Sscanf(strings.Split(spec, ",")[0], "%dx%d", &w, &h)
		sleepDisplay()
		began := time.Now()
		for time.Since(began) < 2*time.Minute {
			display, err := newPhoneDisplay(w, h)
			at := time.Since(began).Round(100 * time.Millisecond)
			if err == nil {
				t.Logf("poll +%v: laid out (%d mirrors)", at, len(display.mirrors))
				display.Close()
				backTo(t, before, 10*time.Second)
				return
			}
			t.Logf("poll +%v: %v", at, err)
			time.Sleep(time.Second)
		}
		t.Errorf("never laid out in two minutes")
		return
	}
	failures := 0
	for _, size := range strings.Split(spec, ",") {
		var w, h int
		if n, err := fmt.Sscanf(size, "%dx%d", &w, &h); err != nil || n != 2 {
			t.Fatalf("bad size %q", size)
		}
		for i := 1; i <= repeat; i++ {
			if asleepMode == "each" {
				sleepDisplay()
			}
			asleep := mac.CGDisplayIsAsleep(mac.CGMainDisplayID())
			start := time.Now()
			display, err := newPhoneDisplay(w, h)
			took := time.Since(start).Round(time.Millisecond)
			if err != nil {
				failures++
				t.Errorf("%dx%d round %d (asleep %t): %v after %v; layout now %s", w, h, i, asleep, err, took, layout(t))
				if !backTo(t, before, 10*time.Second) {
					t.Errorf("%dx%d round %d: after the failure the layout is %s", w, h, i, layout(t))
				}
				continue
			}
			during := layout(t)
			display.Close()
			t.Logf("%dx%d round %d (asleep %t): laid out in %v, %d mirrors; during: %s", w, h, i, asleep, took, len(display.mirrors), during)
			if !backTo(t, before, 10*time.Second) {
				failures++
				t.Errorf("%dx%d round %d: after Close the layout is %s, want %s", w, h, i, layout(t), before)
			}
		}
	}
	// No "Mewla Phone" is left, and every window is where it was.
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
			t.Logf("after: %d windows where they were, layout %s; %d failures", len(frames), layout(t), failures)
			break
		}
		if time.Now().After(deadline) {
			t.Errorf("windows moved: %s", moved)
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// backTo waits up to d for the layout to be the one before, without failing the test.
func backTo(t *testing.T, want string, d time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		if layout(t) == want {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}
