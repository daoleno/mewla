package screen

import (
	"image"
	"io"
	"math"
	"slices"
	"sync"
	"testing"

	"github.com/daoleno/mewla/daemon/vdisplay"
)

// A phone's view on a Mac's 1600x1000 agent display: the page at the
// phone's width, as sharp as the display has room for, never narrower than
// Chrome's narrowest window, never taller than the display below its menu bar
// and the window's own bars.
func TestMacReflowSizeFitsThePhoneOnTheAgentDisplay(t *testing.T) {
	cases := []struct {
		name          string
		width, height int
		dpr           float64
		w, h          int
		zoom          float64
	}{
		// Upright: Chrome's narrowest window sets the zoom; the page is as tall as there is room for.
		{"upright", 390, 750, 3, 500, 810, 500.0 / 390},
		// On its side: as wide as the display.
		{"sideways", 915, 236, 3, 1600, 412, 1600.0 / 915},
		// A tablet: its own size at 1x where its sharpness has no room.
		{"tablet", 800, 600, 2, 1080, 810, 810.0 / 600},
	}
	for _, c := range cases {
		w, h, zoom, ok := macReflowSize(c.width, c.height, c.dpr, testAgentDisplay)
		if !ok || w != c.w || h != c.h || math.Abs(zoom-c.zoom) > 1e-9 {
			t.Errorf("%s: %dx%d at %v (%v), want %dx%d at %v", c.name, w, h, zoom, ok, c.w, c.h, c.zoom)
		}
	}
	if _, _, _, ok := macReflowSize(200, 700, 3, testAgentDisplay); ok {
		t.Error("a view narrower than any page was laid out for")
	}
}

// The window around a page laid out for the phone: as wide as the page, its
// bottom the page's; another window there is not it.
func TestWindowAroundIsTheBrowserWindowHoldingThePage(t *testing.T) {
	browser := func(pid int) bool { return pid == 10 }
	content := image.Rect(2312, 117, 2812, 927)
	finder := windowInfo{PID: 30, ID: 5, OnScreen: true, Bounds: image.Rect(2312, 30, 2812, 927)}
	popup := windowInfo{PID: 10, ID: 6, OnScreen: true, Bounds: image.Rect(2400, 200, 2700, 500)}
	own := windowInfo{PID: 10, ID: 2, OnScreen: true, Bounds: image.Rect(2312, 30, 2812, 927)}
	got, ok := windowAround([]windowInfo{finder, popup, own}, testAgentDisplay, content, browser)
	if !ok || got != own.Bounds {
		t.Fatalf("window around %v (%v), want %v", got, ok, own.Bounds)
	}
	if _, ok := windowAround([]windowInfo{finder, popup}, testAgentDisplay, content, browser); ok {
		t.Fatal("found a window around the page where there is none")
	}
}

// A window laid out for the phone is larger than its quarter of the agent
// display: another agent's window over it, at its own quarter, is left out
// of its picture.
func TestALaidOutWindowLeavesOutAnotherAgentsWindowOverIt(t *testing.T) {
	browser := func(pid int) bool { return pid == 10 }
	app := func(int) bool { return false }
	place := image.Rect(2312, 30, 2812, 927)
	otherCell := image.Rect(2312, 500, 3112, 1000)
	other := windowInfo{PID: 10, ID: 7, OnScreen: true, Bounds: otherCell}
	popup := windowInfo{PID: 10, ID: 6, OnScreen: true, Bounds: image.Rect(2400, 200, 2700, 500)}
	own := windowInfo{PID: 10, ID: 2, OnScreen: true, Bounds: place}
	got := leaveOut([]windowInfo{other, popup, own}, place, []image.Rectangle{otherCell}, browser, app)
	if !slices.Equal(got, []uint32{7}) {
		t.Fatalf("left out %v, want the other agent's window", got)
	}
}

type aroundViewer struct {
	*fakeWindowViewer
	around image.Rectangle
}

func (v aroundViewer) WindowAround(content image.Rectangle) (image.Rectangle, bool) {
	return v.around, !v.around.Empty()
}

// Take over on a Mac lays the agent's window out for the phone, as on Linux:
// the view is its page alone, a tap lands where it was made on the zoomed
// page, a page that moves on is said, and Give back puts the window back.
func TestTakeOverLaysAMacAgentsWindowOutForThePhone(t *testing.T) {
	a, inner, _ := newTestWindows(t)
	// The extension's answer: the window put below the menu bar, 87 points of
	// tabs and toolbar over the page.
	content := image.Rect(2312, 117, 2812, 927)
	window := image.Rect(2312, 30, 2812, 927)
	a.viewer = aroundViewer{fakeWindowViewer: inner, around: window}
	a.Opened("c1-1", "mh-signin", testCell)
	var mu sync.Mutex
	var asked []string
	a.SetReflow(func(key string, to image.Rectangle, zoom float64) (image.Rectangle, string, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, key+","+sprint(to.Min.X, to.Min.Y, to.Dx(), to.Dy(), int(math.Round(zoom*1000))))
		if zoom == 0 {
			return image.Rectangle{}, "", nil
		}
		return content, "github.com", nil
	})
	var sent []PageInput
	a.SetPageInput(func(key string, in PageInput) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, in)
		return nil
	})
	view, err := a.View("mh-signin")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	var heard []vdisplay.Reflow
	view.Notify(func(r vdisplay.Reflow) {
		mu.Lock()
		heard = append(heard, r)
		mu.Unlock()
	})
	// Only the view that holds the window lays it out.
	if got := view.Fit(390, 750, 3); got.On || len(asked) != 0 {
		t.Fatalf("an unheld view laid the window out: %+v %v", got, asked)
	}
	view.Hold(true)
	if got := view.Fit(390, 750, 3); !got.On || got.Host != "github.com" {
		t.Fatalf("fit %+v", got)
	}
	if want := []string{"c1-1,2312,0,500,810,1282"}; !slices.Equal(asked, want) {
		t.Fatalf("asked %v, want %v", asked, want)
	}
	pic, err := view.Next(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	// The capture is at 2 pixels a point: the page alone.
	if pic.Width != 1000 || pic.Height != 1620 {
		t.Fatalf("picture %dx%d, want the page's 1000x1620", pic.Width, pic.Height)
	}
	// A tap in the middle of the picture: the middle of the page, in its own
	// (zoomed) pixels, once the extension takes off the window's bars as the
	// page measures them (the window's points less the page's own pixels).
	src, in := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- view.Input(src) }()
	for _, m := range [][]byte{{5, 1, 500 >> 8, 500 & 255, 810 >> 8, 810 & 255}, {5, 0, 500 >> 8, 500 & 255, 810 >> 8, 810 & 255}} {
		if _, err := in.Write(m); err != nil {
			t.Fatal(err)
		}
	}
	_ = in.Close()
	<-done
	mu.Lock()
	if len(sent) != 2 {
		mu.Unlock()
		t.Fatalf("sent %+v", sent)
	}
	press := sent[0].Params
	mu.Unlock()
	zoom := 500.0 / 390
	x, y := press["x"].(float64), press["y"].(float64)
	pageX, pageY := x-(500-500/zoom), y-(897-810/zoom)
	if math.Abs(pageX-195) > 0.5 || math.Abs(pageY-405/zoom) > 0.5 {
		t.Fatalf("the tap lands at %.1f,%.1f on the page, want 195,%.1f (sent %.1f,%.1f)", pageX, pageY, 405/zoom, x, y)
	}
	a.PageHost("c1-1", "auth.github.com")
	view.Hold(false)
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"c1-1,2312,0,500,810,1282", "c1-1,0,0,0,0,0"}; !slices.Equal(asked, want) {
		t.Fatalf("asked %v, want %v: Give back puts the window back", asked, want)
	}
	want := []vdisplay.Reflow{{On: true, Host: "github.com"}, {On: true, Host: "auth.github.com"}, {}}
	if !slices.Equal(heard, want) {
		t.Fatalf("heard %+v, want %+v", heard, want)
	}
}

// A tap lands on the front window the picture shows at its point: a popup
// the page opened at the window's own place, a dialog over the page, Touch
// ID's prompt (answered only at the Mac); a window left out of the picture or
// the menu bar is not it, and where nothing lies over the page the page is.
func TestATapGoesToWhatLiesInFrontOfThePage(t *testing.T) {
	browser := func(pid int) bool { return pid == 10 }
	app := func(pid int) bool { return pid == 30 }
	place := image.Rect(2312, 30, 3112, 530)
	own := windowInfo{PID: 10, ID: 2, OnScreen: true, Bounds: place}
	otherAgent := windowInfo{PID: 10, ID: 7, OnScreen: true, Bounds: place.Add(image.Pt(0, 470))}
	followed := windowInfo{PID: 10, ID: 3, OnScreen: true, Bounds: place}
	dialog := windowInfo{PID: 10, ID: 4, OnScreen: true, Bounds: image.Rect(2500, 100, 2950, 400)}
	finder := windowInfo{PID: 30, ID: 5, OnScreen: true, Name: "Finder", Bounds: image.Rect(2312, 30, 3112, 900)}
	touchID := windowInfo{PID: 40, ID: 6, OnScreen: true, Name: "coreautha", Layer: 8, Bounds: image.Rect(2600, 200, 2900, 450)}
	menubar := windowInfo{PID: 60, ID: 9, Layer: 24, OnScreen: true, Bounds: image.Rect(1512, 0, 3112, 40)}
	in, out := image.Pt(2700, 300), image.Pt(2400, 500)
	cases := []struct {
		name    string
		list    []windowInfo
		at      image.Point
		leftOut []uint32
		want    uint32
		route   tapRoute
	}{
		{"a dialog over the page", []windowInfo{menubar, finder, dialog, own}, in, []uint32{5}, 4, tapFront},
		{"beside the dialog", []windowInfo{menubar, finder, dialog, own}, out, []uint32{5}, 2, tapPage},
		{"a popup at the window's own place", []windowInfo{followed, own}, out, nil, 3, tapFront},
		{"Touch ID", []windowInfo{touchID, dialog, own}, in, nil, 6, tapAtTheMac},
		{"the menu bar's corner", []windowInfo{menubar, own}, image.Pt(2400, 35), nil, 2, tapPage},
		// The person's Finder came over the page, before the picture left it out: never theirs.
		{"an app not yet left out", []windowInfo{finder, dialog, own}, out, nil, 2, tapPage},
		{"another agent's window", []windowInfo{otherAgent, own}, image.Pt(2400, 510), nil, 2, tapPage},
	}
	for _, c := range cases {
		w, route := tapTarget(c.list, place, nil, c.leftOut, c.at, browser, app)
		if w.ID != c.want || route != c.route {
			t.Errorf("%s: window %d route %d, want %d route %d", c.name, w.ID, route, c.want, c.route)
		}
	}
}

type frontViewer struct {
	*fakeWindowViewer
	mu      sync.Mutex
	target  windowInfo
	route   tapRoute
	press   bool
	gone    bool // the window in front went
	pressed []image.Point
	taps    []image.Point
}

func (f *frontViewer) TapTarget(place image.Rectangle, others []image.Rectangle, leftOut []uint32, p image.Point) (windowInfo, tapRoute) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.taps = append(f.taps, p)
	return f.target, f.route
}

func (f *frontViewer) OnScreen(id uint32) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.gone
}

func (f *frontViewer) PressInFront(w windowInfo, p image.Point) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.press {
		f.pressed = append(f.pressed, p)
		return "Button", true
	}
	return "", false
}

// The view sends a tap on a window in front of the page to that window (an
// Accessibility press where one is there, a background click otherwise) and
// the keys after it there too; a tap on Touch ID's prompt is said, not sent;
// a tap on the page again goes the page's way, and the note goes.
func TestAViewTapsWhatLiesInFrontOfThePage(t *testing.T) {
	a, inner, _ := newTestWindows(t)
	inner.place = testCell.Add(image.Pt(0, 30))
	viewer := &frontViewer{fakeWindowViewer: inner}
	a.viewer = viewer
	a.Opened("c1-1", "mh-signin", testCell)
	var mu sync.Mutex
	var sent []PageInput
	a.SetPageInput(func(key string, in PageInput) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, in)
		return nil
	})
	view, err := a.View("mh-signin")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	var problems []string
	view.Trouble(func(p string) {
		mu.Lock()
		problems = append(problems, p)
		mu.Unlock()
	})
	if _, err := view.Next(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	input := func(msgs ...[]byte) {
		src, in := io.Pipe()
		done := make(chan error, 1)
		go func() { done <- view.Input(src) }()
		for _, m := range msgs {
			_, _ = in.Write(m)
		}
		_ = in.Close()
		<-done
	}
	tap := func(x, y int) {
		input([]byte{5, 1, byte(x >> 8), byte(x), byte(y >> 8), byte(y)}, []byte{5, 0, byte(x >> 8), byte(x), byte(y >> 8), byte(y)})
	}
	dialog := windowInfo{PID: 4242, ID: 91, Bounds: image.Rect(2500, 100, 2950, 400)}
	viewer.mu.Lock()
	viewer.target, viewer.route = dialog, tapFront
	viewer.mu.Unlock()
	// A tap at 400,300 of the view: the capture's 2 pixels a point, from the window's place.
	tap(400, 300)
	input([]byte{4, 1, 0, 0, 0, 0, 0, 'a'}, []byte{4, 0, 0, 0, 0, 0, 0, 'a'})
	fake := viewer.session
	fake.mu.Lock()
	clicks, keys := append([]string(nil), fake.clicks...), append([]uint32(nil), fake.keys...)
	fake.mu.Unlock()
	viewer.mu.Lock()
	taps := append([]image.Point(nil), viewer.taps...)
	viewer.mu.Unlock()
	wantPixel := testCell.Add(image.Pt(0, 30)).Min.Sub(testAgentDisplay.Min).Mul(2).Add(image.Pt(400, 300))
	if want := sprint(4242, 91, wantPixel.X, wantPixel.Y, 0, 1); len(clicks) != 1 || clicks[0] != want {
		t.Fatalf("clicks %v, want one background click on the dialog %s", clicks, want)
	}
	if len(taps) != 1 || taps[0] != testCell.Min.Add(image.Pt(200, 180)) {
		t.Fatalf("taps judged at %v, want the screen's %v", taps, testCell.Min.Add(image.Pt(200, 180)))
	}
	if len(keys) != 1 || !slices.Contains(inner.focused, 91) {
		t.Fatalf("the key after the tap went to %v (focused %v), want the dialog", keys, inner.focused)
	}
	// A sheet's button: pressed, no click.
	viewer.mu.Lock()
	viewer.press = true
	viewer.mu.Unlock()
	tap(400, 300)
	fake.mu.Lock()
	n := len(fake.clicks)
	fake.mu.Unlock()
	if n != 1 || len(viewer.pressed) != 1 {
		t.Fatalf("a press in front became %d clicks, %d presses", n, len(viewer.pressed))
	}
	// The dialog was answered and went: the next key goes to the page.
	viewer.mu.Lock()
	viewer.gone = true
	viewer.mu.Unlock()
	input([]byte{4, 1, 0, 0, 0, 0, 0, 'b'}, []byte{4, 0, 0, 0, 0, 0, 0, 'b'})
	mu.Lock()
	if len(sent) != 2 || sent[0].Params["key"] != "b" {
		mu.Unlock()
		t.Fatalf("the key after the window in front went: the page got %+v", sent)
	}
	sent = nil
	mu.Unlock()
	// Touch ID: said, not sent.
	viewer.mu.Lock()
	viewer.target, viewer.route = windowInfo{PID: 77, ID: 92, Name: "coreautha"}, tapAtTheMac
	viewer.mu.Unlock()
	tap(400, 300)
	// The page again.
	viewer.mu.Lock()
	viewer.target, viewer.route = windowInfo{}, tapPage
	viewer.mu.Unlock()
	tap(400, 300)
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 2 || sent[0].Params["type"] != "mousePressed" {
		t.Fatalf("the page got %+v, want only the last tap", sent)
	}
	if !slices.Equal(problems, []string{touchIDNote, ""}) {
		t.Fatalf("the view heard %q, want Touch ID's note and its end", problems)
	}
}

type pageViewer struct {
	*fakeWindowViewer
	page image.Rectangle
}

func (v pageViewer) PageArea(place image.Rectangle) (image.Rectangle, bool) {
	return v.page, !v.page.Empty()
}

// A view of an agent's window shows its page alone, below the window's tabs,
// toolbar and infobar (a tap there reached nothing: the extension drops a
// point above the page); a tap on the picture reaches the page where it was
// made, as a point in the window the extension takes the bars off again.
func TestAViewOfAnAgentWindowIsItsPageAlone(t *testing.T) {
	a, inner, _ := newTestWindows(t)
	place := testCell.Add(image.Pt(0, 30))
	inner.place = place
	page := image.Rect(place.Min.X, place.Min.Y+143, place.Max.X, place.Max.Y)
	a.viewer = pageViewer{fakeWindowViewer: inner, page: page}
	a.Opened("c1-1", "mh-signin", testCell)
	var sent []PageInput
	a.SetPageInput(func(key string, in PageInput) error { sent = append(sent, in); return nil })
	view, err := a.View("mh-signin")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	pic, err := view.Next(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	// The capture is at 2 pixels a point.
	if pic.Width != page.Dx()*2 || pic.Height != page.Dy()*2 {
		t.Fatalf("picture %dx%d, want the page's %dx%d", pic.Width, pic.Height, page.Dx()*2, page.Dy()*2)
	}
	src, in := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- view.Input(src) }()
	_, _ = in.Write([]byte{5, 1, 0, 200, 0, 100})
	_, _ = in.Write([]byte{5, 0, 0, 200, 0, 100})
	_ = in.Close()
	<-done
	if len(sent) != 2 || sent[0].Params["x"] != 100.0 || sent[0].Params["y"] != 50.0+143 {
		t.Fatalf("sent %+v, want the window's point 100,193", sent)
	}
}
