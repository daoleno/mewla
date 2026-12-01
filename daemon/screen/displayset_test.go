package screen

import (
	"image"
	"testing"
)

type testDisplay struct {
	ID     uint32
	Main   bool
	Bounds image.Rectangle
}

func TestTheDisplaysAreAsTheyWereOnlyWhenEachIsBackAsItWas(t *testing.T) {
	builtIn := testDisplay{1, true, image.Rect(0, 0, 1024, 768)}
	want := []testDisplay{builtIn}
	cases := []struct {
		name string
		now  []testDisplay
		same bool
	}{
		{"as before", []testDisplay{builtIn}, true},
		// A helper that died part way: the layout being undone (seen on a runner).
		{"undoing", []testDisplay{{1, true, image.Rect(0, 0, 1920, 1080)}, {3, false, image.Rect(-824, 0, 0, 1720)}}, false},
		{"its display gone, the main one not back", []testDisplay{{1, true, image.Rect(0, 0, 1920, 1080)}}, false},
		{"its display still there", []testDisplay{builtIn, {3, false, image.Rect(-824, 0, 0, 1720)}}, false},
		{"none", nil, false},
	}
	for _, c := range cases {
		if got := sameDisplays(c.now, want); got != c.same {
			t.Errorf("%s: sameDisplays = %t, want %t", c.name, got, c.same)
		}
	}
	two := []testDisplay{builtIn, {2, false, image.Rect(1024, 0, 2944, 1080)}}
	if !sameDisplays([]testDisplay{two[1], two[0]}, two) {
		t.Error("the same two displays in another order are not the same")
	}
}
