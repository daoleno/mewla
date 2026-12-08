package vdisplay

import "math"

// ViewScale is how many display points one point of the person's view takes
// while an agent's display is laid out for that view: two, as a Mac lays its
// own screen out for a phone (screen.phoneDisplayScale), so an agent's page
// on a phone looks the way the Mac's own desktop does there.
const ViewScale = 2

// The smallest view, in points, a display is laid out for (the client's MIN_FIT_WIDTH and MIN_FIT_HEIGHT): a phone
// on its side leaves the stage about 915x236.
const (
	MinViewWidth  = 240
	MinViewHeight = 160
)

// ViewShape is the page an agent's display shows a view of width x height
// points in, in display points: the view's shape at ViewScale points a point,
// fewer where that would draw more than maxPixels (but at least one point a
// point, and at least minW wide), and fewer again where the shape would not
// fit within maxW x maxH: the page always keeps the view's shape. Both sides
// are even, as the video needs. ok is false for a view too small to lay a
// display out for.
func ViewShape(width, height, minW, maxW, maxH, maxPixels int) (w, h int, ok bool) {
	if width < MinViewWidth || height < MinViewHeight || maxW <= 0 || maxH <= 0 {
		return 0, 0, false
	}
	scale := math.Min(ViewScale, math.Sqrt(float64(maxPixels)/float64(width*height)))
	scale = math.Max(scale, 1)
	// The narrowest window a browser makes: a narrow view is laid out at least that wide.
	scale = math.Max(scale, float64(minW)/float64(width))
	scale = math.Min(scale, math.Min(float64(maxW)/float64(width), float64(maxH)/float64(height)))
	w = min(int(math.Round(float64(width)*scale)), maxW) &^ 1
	h = min(int(math.Round(float64(height)*scale)), maxH) &^ 1
	// A browser never makes its window narrower, whatever the height left: the page is that wide.
	w = max(w, min(minW+minW%2, maxW&^1))
	return w, h, w > 0 && h > 0
}
