package winvdd

import (
	"strings"
	"testing"
)

func TestGridStaysUnderWhatWindowsTakes(t *testing.T) {
	g := Grid()
	if len(g) > MaxModes {
		t.Fatalf("%d modes; Windows refuses the monitor above about 96", len(g))
	}
	seen := map[Mode]bool{}
	for _, m := range g {
		if seen[m] {
			t.Fatalf("%v twice", m)
		}
		seen[m] = true
		if m.W%8 != 0 || m.H%8 != 0 || m.W < gridMin || m.H < gridMin || m.W > gridMax || m.H > gridMax {
			t.Fatalf("mode %v out of the grid", m)
		}
	}
	if g[0] != Own {
		t.Fatalf("the own shape comes first, got %v", g[0])
	}
}

func TestFitHoldsTheWindowInTheSmallestMode(t *testing.T) {
	g := Grid()
	for _, c := range []struct{ w, h int }{{780, 1688 + 90}, {1280, 760 + 90}, {2400, 900}, {640, 640}, {1600, 1000}, {3000, 3000}} {
		m := Fit(g, c.w, c.h)
		if m.W < c.w || m.H < c.h {
			t.Fatalf("%dx%d: %v doesn't hold it", c.w, c.h, m)
		}
		for _, o := range g {
			if o.W >= c.w && o.H >= c.h && o.W*o.H < m.W*m.H {
				t.Fatalf("%dx%d: %v is smaller than %v and holds it", c.w, c.h, o, m)
			}
		}
	}
	// A portrait window gets a portrait mode.
	if m := Fit(g, 780, 1778); m.H <= m.W {
		t.Fatalf("a phone's page got %v", m)
	}
	// Larger than any: the largest.
	if m := Fit(g, 5000, 5000); m != (Mode{gridMax, gridMax}) {
		t.Fatalf("too large got %v", m)
	}
}

func TestOptionsIsTheDriversFormat(t *testing.T) {
	got := Options(1, []Mode{{800, 600}, Own})
	if got != "1\n1600,1000,60\n800,600,60\n" {
		t.Fatalf("%q", got)
	}
	if !strings.HasPrefix(Options(0, Grid()), "0\n1600,1000,60\n") {
		t.Fatal("count and own shape first")
	}
}
