//go:build darwin && !screenfake

package screen

import (
	"os"
	"testing"
	"time"
)

// A probe, not a test: run on a Mac to see that a made display takes another shape in place.
//
//	MEWLA_VDISPLAY_RESHAPE=1 go test ./screen -run VirtualDisplayReshape -v
//
// It makes a display of a probe's own identity (never the agent display's, which may be up) that can grow to
// 3200x3200, gives it a phone's shape and back, and checks the window server's bounds each time.
func TestVirtualDisplayReshape(t *testing.T) {
	if os.Getenv("MEWLA_VDISPLAY_RESHAPE") == "" {
		t.Skip("set MEWLA_VDISPLAY_RESHAPE=1 to run")
	}
	if err := loadMac(); err != nil {
		t.Fatal(err)
	}
	const probeProduct = 0x4d58 // "MX"
	vd, err := newVirtualDisplayUpTo("Mewla Probe", probeProduct, agentDisplayW, agentDisplayH, agentDisplayMaxPixels, agentDisplayMaxPixels, 60, false)
	if err != nil {
		t.Fatal(err)
	}
	defer vd.Close()
	bounds := func() string {
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if b, ok := listedDisplay(vd.ID); ok {
				return b.String()
			}
		}
		return "not listed"
	}
	t.Logf("made: %s", bounds())
	for _, size := range [][2]int{{780, 1878}, {1688, 970}, {agentDisplayW, agentDisplayH}} {
		started := time.Now()
		if err := vd.SetMode(size[0], size[1], 60, false); err != nil {
			t.Fatalf("%v: %v", size, err)
		}
		var got string
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if b, ok := listedDisplay(vd.ID); ok && b.Dx() == size[0] && b.Dy() == size[1] {
				got = b.String()
				break
			}
		}
		if got == "" {
			t.Fatalf("%v: the display is %s", size, bounds())
		}
		t.Logf("%dx%d: %s in %s", size[0], size[1], got, time.Since(started).Round(time.Millisecond))
	}
}

// A probe: what this process may do on this Mac (run over ssh, it says what an ssh-started daemon would have).
//
//	MEWLA_VDISPLAY_RESHAPE=1 go test ./screen -run MacGrantsProbe -v
func TestMacGrantsProbe(t *testing.T) {
	if os.Getenv("MEWLA_VDISPLAY_RESHAPE") == "" {
		t.Skip("set MEWLA_VDISPLAY_RESHAPE=1 to run")
	}
	b := &macBackend{}
	t.Logf("capability: %+v", b.Capability(t.Context()))
}
