//go:build darwin && !screenfake

package screen

import (
	"image"
	"os"
	"testing"
	"time"
)

// 12-30, a hosted Mac: a page laid out for the person's phone was moved off the agent display up to half a second
// later (the guard moved its place by as much as the display had moved, and it was at its new place already), and the
// person's view ended on "the window isn't on the agent display". The page stays where it was laid out, however the
// guard's look falls. On a Mac of its own only (MEWLA_PROMPT_PROBE, as the taps in front): it makes a display.
func TestAPageLaidOutStaysOnTheAgentDisplay(t *testing.T) {
	if os.Getenv("MEWLA_PROMPT_PROBE") == "" {
		t.Skip("set MEWLA_PROMPT_PROBE on a Mac that may show a display")
	}
	b, ok := newBackend().(*macBackend)
	if !ok || !b.AgentDisplayAvailable() {
		t.Skip("no agent display here")
	}
	own, err := b.HoldAgentDisplay("shape-test")
	if err != nil {
		t.Skipf("no agent display: %v", err)
	}
	defer b.ReleaseAgentDisplay("shape-test")
	a := newAgentWindows(b)
	b.SetAgentWindowPlaces(a.places, a.displayMoved)
	a.SetReflow(func(_ string, content image.Rectangle, _ float64) (image.Rectangle, string, error) {
		return content, "", nil
	})
	window := image.Rectangle{Min: own.Min.Add(image.Pt(0, 31)), Max: own.Min.Add(image.Pt(800, 531))}
	a.Opened("c1", "mh-a", window)
	a.mu.Lock()
	owner := a.owners["mh-a"]
	a.mu.Unlock()
	if owner == nil {
		t.Fatal("the window has no owner")
	}
	for i := range 6 {
		if got := a.fitWindow("mh-a", owner, image.Rectangle{}, 390, 750, 3); !got.On {
			t.Fatalf("round %d: not laid out: %+v", i, got)
		}
		a.mu.Lock()
		laid := owner.fit.content
		a.mu.Unlock()
		time.Sleep(2*agentDisplayGuardEvery + time.Duration(i)*70*time.Millisecond)
		a.mu.Lock()
		now, rect := owner.fit.content, a.windows["c1"].rect
		a.mu.Unlock()
		at, _, _ := b.AgentDisplayBounds()
		t.Logf("shape %d: display %v, page laid out at %v, a second later at %v, window %v", i, at, laid, now, rect)
		if now != laid || !now.In(at) {
			t.Errorf("shape %d: the page was moved from %v to %v, the display is at %v", i, laid, now, at)
		}
		a.unfitWindow(owner)
		time.Sleep(2 * agentDisplayGuardEvery)
		a.mu.Lock()
		rect = a.windows["c1"].rect
		a.mu.Unlock()
		if rect != window {
			t.Errorf("shape %d: back in its own shape the window's place is %v, was %v", i, rect, window)
		}
	}
}
