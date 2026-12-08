package vdisplay

import (
	"math"
	"testing"

	"pgregory.net/rapid"
)

// The page an agent's display is laid out in for a view: even, within the
// bounds, the view's shape, at most ViewScale display points a view point
// (more only for a browser's narrowest window), and at least one point a point
// or a browser's narrowest window unless the bounds cut it.
func TestPropViewShape(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		width := rapid.IntRange(MinViewWidth, 3000).Draw(t, "width")
		height := rapid.IntRange(MinViewHeight, 3000).Draw(t, "height")
		maxW := rapid.IntRange(500, 3200).Draw(t, "maxW")
		maxH := rapid.IntRange(500, 3200).Draw(t, "maxH")
		maxPixels := rapid.IntRange(500_000, 4_000_000).Draw(t, "maxPixels")
		w, h, ok := ViewShape(width, height, 500, maxW, maxH, maxPixels)
		if !ok {
			t.Fatalf("ViewShape(%d, %d) refused", width, height)
		}
		if w%2 != 0 || h%2 != 0 || w > maxW || h > maxH {
			t.Fatalf("ViewShape(%d, %d) = %dx%d: odd or beyond %dx%d", width, height, w, h, maxW, maxH)
		}
		scale := float64(w) / float64(width)
		if got := float64(h) / float64(height); w > 502 && math.Abs(got-scale)*float64(min(width, height)) > 3 {
			t.Fatalf("ViewShape(%d, %d) = %dx%d: not the view's shape", width, height, w, h)
		}
		cut := math.Min(float64(maxW)/float64(width), float64(maxH)/float64(height))
		if scale > math.Max(ViewScale, 500/float64(width))+0.01 {
			t.Fatalf("ViewShape(%d, %d) = %dx%d, more than %d points a point", width, height, w, h, ViewScale)
		}
		if least := math.Min(math.Max(1, 500/float64(width)), cut); scale < least-0.01 {
			t.Fatalf("ViewShape(%d, %d) = %dx%d, %.3f points a point, less than %.3f", width, height, w, h, scale, least)
		}
	})
}

func TestViewShapePhone(t *testing.T) {
	// A phone upright: its shape at two points a point, as the Mac's own screen.
	if w, h, ok := ViewShape(390, 750, 500, 3200, 3200, 1600*1000); !ok || w != 780 || h != 1500 {
		t.Fatalf("phone: %dx%d %v", w, h, ok)
	}
	// Too small to lay out (a float).
	if _, _, ok := ViewShape(200, 300, 500, 3200, 3200, 1600*1000); ok {
		t.Fatal("a float was laid out")
	}
}
