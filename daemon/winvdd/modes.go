// Package winvdd is the agents' display on Windows: one monitor of the Virtual
// Display Driver (an Indirect Display driver, VirtualDrivers/Virtual-Display-Driver,
// MIT, signed by SignPath Foundation), installed once with the person's
// administrator consent and from then on driven by Mewla as the signed-in
// user: attached to the desktop while agents need it, given the shape of the
// person's view while they look at it, detached when nothing is on it.
//
// The driver offers the modes listed in its option.txt, read when it starts
// (or reloads); Mewla writes a grid of shapes there once, so taking the shape
// of a view is a mode change of a monitor that stays, never a reload, and the
// windows on it stay on it.
package winvdd

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Mode is one of the monitor's modes, in pixels.
type Mode struct{ W, H int }

func (m Mode) String() string { return fmt.Sprintf("%dx%d", m.W, m.H) }

// Own is the agents' display's own shape, when nobody is looking: the Mac's
// agent display's (screen/agentdisplay_darwin.go).
var Own = Mode{1600, 1000}

const (
	// gridMin and gridMax bound either side of the grid's modes; a step is
	// gridStep larger than the one before, rounded to 8 pixels. Windows
	// refuses the driver's monitor when it offers much more than 96 modes
	// (STATUS_NOT_SUPPORTED at arrival: 96 came, 128 did not), so the grid
	// stays under MaxModes.
	gridMin  = 640
	gridMax  = 3200
	gridStep = 1.25
	// MaxModes is the most modes the monitor offers.
	MaxModes = 90
	// refresh is the one rate every mode has.
	refresh = 60
)

// sides are the lengths a side of a grid mode can have.
func sides() []int {
	var out []int
	for v := float64(gridMin); ; v *= gridStep {
		n := int(math.Round(v/8)) * 8
		if n >= gridMax {
			out = append(out, gridMax)
			break
		}
		if len(out) == 0 || out[len(out)-1] != n {
			out = append(out, n)
		}
	}
	return out
}

// Grid is every mode the driver offers: each pair of sides, the own shape and
// the person's usual ones, so any view's shape lies within a step of one.
func Grid() []Mode {
	s := sides()
	seen := map[Mode]bool{}
	var out []Mode
	add := func(m Mode) {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	add(Own)
	for _, m := range []Mode{{1920, 1080}, {1280, 800}, {1280, 720}, {2560, 1440}} {
		add(m)
	}
	for _, w := range s {
		for _, h := range s {
			add(Mode{w, h})
		}
	}
	return out
}

// Fit is the smallest mode of modes that holds w x h (by area, then the
// closer shape), or the largest one when none does.
func Fit(modes []Mode, w, h int) Mode {
	var best Mode
	found := false
	for _, m := range modes {
		if m.W < w || m.H < h {
			continue
		}
		if !found || m.W*m.H < best.W*best.H || (m.W*m.H == best.W*best.H && shapeOff(m, w, h) < shapeOff(best, w, h)) {
			best, found = m, true
		}
	}
	if found {
		return best
	}
	for _, m := range modes {
		if m.W*m.H > best.W*best.H {
			best = m
		}
	}
	return best
}

func shapeOff(m Mode, w, h int) float64 {
	return math.Abs(math.Log(float64(m.W)/float64(m.H)) - math.Log(float64(max(w, 1))/float64(max(h, 1))))
}

// Options is the driver's option.txt for count monitors with modes: the count
// on the first line, then one "width,height,rate" a line.
func Options(count int, modes []Mode) string {
	sorted := append([]Mode(nil), modes...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i] == Own && sorted[j] != Own })
	var b strings.Builder
	fmt.Fprintf(&b, "%d\n", count)
	for _, m := range sorted {
		fmt.Fprintf(&b, "%d,%d,%d\n", m.W, m.H, refresh)
	}
	return b.String()
}
