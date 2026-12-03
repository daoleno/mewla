//go:build linux

package vdisplay

import (
	"testing"

	"pgregory.net/rapid"
)

// Bug 05ebfb4a5: a narrow phone's page asked Chrome for a window narrower
// than the 500 px Chrome makes, so the page was laid out wider than the view.
// Property: for any screen the page is laid out on, the window is at least
// 500 px wide (or the monitor's width, if that is less).
func TestPropReflowNeverNarrowerThanChromeAllows(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		width := rapid.IntRange(240, 3000).Draw(t, "width")
		height := rapid.IntRange(160, 3000).Draw(t, "height")
		dpr := rapid.Float64Range(0.5, 5).Draw(t, "dpr")
		w, _, _, ok := reflowSize(width, height, dpr)
		if !ok {
			return
		}
		if least := min(500, MonitorWidth); w < least {
			t.Fatalf("reflowSize(%d, %d, %v) width %d < %d", width, height, dpr, w, least)
		}
	})
}
