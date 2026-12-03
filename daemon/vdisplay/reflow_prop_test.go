//go:build linux

package vdisplay

import (
	"math"
	"testing"

	"pgregory.net/rapid"
)

// Bug 53fc9866e: a phone's page was zoomed to the phone's own sharpness with
// no bound on its area (3.5x gave 1270x2128, 2.6 monitors, streamed at half
// the rate) and at odd sizes the video cannot take. Property: for any screen
// and dpr, the page size is even in both directions, fits the monitor's width
// and the reflow height, and draws no more pixels than a monitor's, except
// where the narrowest window Chrome makes already forces more.
func TestPropReflowSizeEvenAndBounded(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		width := rapid.IntRange(240, 2600).Draw(t, "width")
		height := rapid.IntRange(240, 3200).Draw(t, "height")
		dpr := rapid.Float64Range(0.25, 6).Draw(t, "dpr")
		w, h, _, ok := reflowSize(width, height, dpr)
		if !ok {
			t.Fatalf("reflowSize(%d, %d, %v) refused a screen it can lay out", width, height, dpr)
		}
		if w%2 != 0 || h%2 != 0 {
			t.Fatalf("reflowSize(%d, %d, %v) = %dx%d, not even", width, height, dpr, w, h)
		}
		if w > MonitorWidth || h > maxReflowHeight-reflowChrome {
			t.Fatalf("reflowSize(%d, %d, %v) = %dx%d, beyond the monitor or reflow height", width, height, dpr, w, h)
		}
		// The zoom the narrowest window forces, whatever the sharpness asked.
		forced := math.Max(1, math.Min(float64(minReflowWidth)/float64(width), float64(MonitorWidth)/float64(width)))
		fw := min(int(math.Round(float64(width)*forced)), MonitorWidth)
		fh := min(int(math.Round(float64(height)*forced)), maxReflowHeight-reflowChrome)
		limit := max(MonitorWidth*MonitorHeight, fw*fh) + w + h // + rounding
		if w*h > limit {
			t.Fatalf("reflowSize(%d, %d, %v) = %dx%d = %d pixels, more than %d", width, height, dpr, w, h, w*h, limit)
		}
	})
}
