//go:build darwin && !screenfake

package screen

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/ebitengine/purego"
)

// The agent display and the main display, on a real Mac with a monitor. It sleeps the monitor and wakes it, and makes
// the agent display main for a moment, so the person's screen goes dark for some seconds and may lock:
//
//	MEWLA_AGENT_MAIN=1 go test ./screen -run 'AgentDisplay(GivesMainBack|IsNotMain)' -v
//
// 12-07, a Mac mini: its one monitor slept, the agent display was made main and stayed main when the monitor woke, and
// Screen Sharing showed black (the menu bar, the desktop and the lock screen were on the agent display).

func agentMainGate(t *testing.T) *macBackend {
	t.Helper()
	if os.Getenv("MEWLA_AGENT_MAIN") == "" {
		t.Skip("set MEWLA_AGENT_MAIN=1 on a Mac with a window server (it moves main for some seconds, and may sleep and wake the monitor)")
	}
	b, ok := newBackend().(*macBackend)
	if !ok || !b.AgentDisplayAvailable() || loadMac() != nil {
		t.Skip("no agent display on this Mac")
	}
	displays, err := activeDisplays()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range displays {
		if isAgentDisplay(d.ID) {
			// One a test before let go of goes in a moment.
			for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline) && listed(t, d.ID); time.Sleep(100 * time.Millisecond) {
			}
			if listed(t, d.ID) {
				t.Skip("an agent display is already there (a computer-use agent is running)")
			}
		}
	}
	return b
}

// mainNow is the main display now, and whether it is an agent display.
func mainNow(t *testing.T) (uint32, bool) {
	t.Helper()
	displays, err := activeDisplays()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range displays {
		if d.Main {
			return d.ID, isAgentDisplay(d.ID)
		}
	}
	return 0, false
}

// waitMain waits up to within for main to be the person's display (person) and says how long it took.
func waitMain(t *testing.T, person uint32, within time.Duration) (time.Duration, bool) {
	t.Helper()
	start := time.Now()
	for {
		if id, _ := mainNow(t); id == person {
			return time.Since(start), true
		}
		if time.Since(start) > within {
			return time.Since(start), false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func listed(t *testing.T, id uint32) bool {
	t.Helper()
	_, ok := listedDisplay(id)
	return ok
}

// While the monitor sleeps the agent display is the only one and macOS makes it main; once the monitor wakes, main
// is the monitor's again within a few seconds. Without the fix it stays on the agent display (12-07).
func TestAgentDisplayGivesMainBackWhenTheMonitorWakes(t *testing.T) {
	b := agentMainGate(t)
	person, _ := mainNow(t)
	if _, err := b.HoldAgentDisplay("main-test"); err != nil {
		t.Fatal(err)
	}
	defer b.ReleaseAgentDisplay("main-test")
	if !listed(t, person) {
		t.Skip("no monitor: macOS's own display of a headless Mac went when the agent display came (TestAgentDisplayIsNotMainForLong stands a display in for one)")
	}
	if id, agent := mainNow(t); id != person || agent {
		t.Fatalf("making the agent display made it main: main %d (agent %t), want %d", id, agent, person)
	}
	t.Logf("before: %s", describeDisplays())
	defer exec.Command("caffeinate", "-u", "-t", "2").Run()
	if out, err := exec.Command("pmset", "displaysleepnow").CombinedOutput(); err != nil {
		t.Fatalf("pmset displaysleepnow: %v: %s", err, out)
	}
	asleep := false
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if !listed(t, person) || mac.CGDisplayIsAsleep(person) {
			asleep = true
			break
		}
	}
	time.Sleep(3 * time.Second)
	t.Logf("monitor asleep %t: %s", asleep, describeDisplays())
	if out, err := exec.Command("caffeinate", "-u", "-t", "2").CombinedOutput(); err != nil {
		t.Fatalf("caffeinate -u: %v: %s", err, out)
	}
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if listed(t, person) && !mac.CGDisplayIsAsleep(person) {
			break
		}
	}
	took, ok := waitMain(t, person, 5*time.Second)
	t.Logf("monitor awake after %v: %s", took, describeDisplays())
	if !ok {
		id, agent := mainNow(t)
		t.Fatalf("the monitor woke and main is %d (agent display %t), not the monitor %d", id, agent, person)
	}
}

// configureOriginOf is CGConfigureDisplayOrigin and its transaction, bound here so the test also builds without the
// fix (to show the fault).
var configureOriginOf struct {
	begin    func(config *uintptr) int32
	origin   func(config uintptr, display uint32, x, y int32) int32
	complete func(config uintptr, option uint32) int32
}

// testMonitorProduct is the identity of the display that stands in for a monitor.
const testMonitorProduct = 0x4d54 // "MT"

// standInMonitor makes a display of the person's kind (not an agent display) and waits for it.
func standInMonitor(t *testing.T) *virtualDisplay {
	t.Helper()
	vd, err := newVirtualDisplay("Mewla Test Monitor", testMonitorProduct, 1920, 1080, 60, false)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if listed(t, vd.ID) {
			return vd
		}
	}
	vd.Close()
	t.Fatal("the stand-in monitor never appeared")
	return nil
}

// With a display standing in for the monitor (this works on a headless Mac too), the 12-07 sequence: the monitor goes
// (sleeps) and the agent display is the only one, so main, which macOS has no choice about; the monitor comes back,
// and main is the monitor's again within a second or two. Then the window server makes the agent display main with
// the monitor there (here the test does): main goes back again, and the agent display lies to its right.
func TestAgentDisplayIsNotMainForLong(t *testing.T) {
	b := agentMainGate(t)
	cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Fatal(err)
	}
	purego.RegisterLibFunc(&configureOriginOf.begin, cg, "CGBeginDisplayConfiguration")
	purego.RegisterLibFunc(&configureOriginOf.origin, cg, "CGConfigureDisplayOrigin")
	purego.RegisterLibFunc(&configureOriginOf.complete, cg, "CGCompleteDisplayConfiguration")
	monitor := standInMonitor(t)
	defer func() { monitor.Close() }()
	t.Logf("monitor: %s", describeDisplays())
	// The stand-in is the person's only display on a headless Mac, where macOS's own display goes when it comes. A Mac
	// with a display of its own (a MacBook's) keeps main there, and the steps below would wait for the wrong display.
	if _, ok := waitMain(t, monitor.ID, 2*time.Second); !ok {
		t.Skip("this Mac has a display of its own; the stand-in is not main (run it on a headless Mac)")
	}
	if _, err := b.HoldAgentDisplay("main-test"); err != nil {
		t.Fatal(err)
	}
	defer b.ReleaseAgentDisplay("main-test")
	b.agentDisp.mu.Lock()
	agent := b.agentDisp.vd.ID
	b.agentDisp.mu.Unlock()
	t.Logf("agent display made: %s", describeDisplays())
	if _, ok := waitMain(t, monitor.ID, 2*time.Second); !ok {
		t.Errorf("making the agent display left main off the monitor: %s", describeDisplays())
	}

	// The monitor sleeps: the agent display is the only one, and main.
	monitor.Close()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline) && listed(t, monitor.ID); time.Sleep(100 * time.Millisecond) {
	}
	time.Sleep(time.Second)
	t.Logf("monitor gone: %s", describeDisplays())
	if !listed(t, agent) {
		t.Fatal("the agent display went with the monitor")
	}
	// It wakes.
	monitor = standInMonitor(t)
	took, ok := waitMain(t, monitor.ID, 3*time.Second)
	t.Logf("monitor back, after %v: %s", took, describeDisplays())
	if !ok {
		id, isAgent := mainNow(t)
		t.Errorf("the monitor came back and main is %d (agent display %t), not the monitor %d", id, isAgent, monitor.ID)
	}

	// The window server makes the agent display main with the monitor there.
	var config uintptr
	if code := configureOriginOf.begin(&config); code != 0 {
		t.Fatalf("begin %d", code)
	}
	if code := configureOriginOf.origin(config, agent, 0, 0); code != 0 {
		t.Fatalf("origin %d", code)
	}
	if code := configureOriginOf.origin(config, monitor.ID, 1600, 0); code != 0 {
		t.Fatalf("origin %d", code)
	}
	if code := configureOriginOf.complete(config, 0); code != 0 { // for this process only
		t.Fatalf("complete %d", code)
	}
	time.Sleep(100 * time.Millisecond)
	t.Logf("agent display made main: %s", describeDisplays())
	took, ok = waitMain(t, monitor.ID, 3*time.Second)
	t.Logf("after %v: %s", took, describeDisplays())
	if !ok {
		id, isAgent := mainNow(t)
		t.Errorf("main is %d (agent display %t), not the monitor %d", id, isAgent, monitor.ID)
	} else if bounds, _ := listedDisplay(agent); bounds.Min.X <= 0 {
		t.Errorf("the agent display is at %v, want it to the right of the monitor", bounds)
	}
}
