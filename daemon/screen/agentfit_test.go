package screen

import (
	"image"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/vdisplay"
)

// A view's shape on a Mac's agent display: the page in the view's shape at
// two points a point (fewer for a large view, never under one, never narrower
// than Chrome's narrowest window), the display that much with room above for
// the menu bar and the window's bars.
func TestMacShapeIsTheViewsShape(t *testing.T) {
	cases := []struct {
		name          string
		width, height int
		page, display image.Point
	}{
		{"upright", 390, 750, image.Pt(780, 1500), image.Pt(780, 1690)},
		{"sideways", 915, 236, image.Pt(1830, 472), image.Pt(1830, 662)},
		{"desktop pane", 1200, 800, image.Pt(1896, 1264), image.Pt(1896, 1454)},
	}
	for _, c := range cases {
		page, display, ok := macShape(c.width, c.height)
		if !ok || page != c.page || display != c.display {
			t.Errorf("%s: page %v display %v (%v), want %v %v", c.name, page, display, ok, c.page, c.display)
		}
	}
	if _, _, ok := macShape(200, 700); ok {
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

// shapingViewer is an agent display that takes the view's shape, as a Mac's does.
type shapingViewer struct {
	aroundViewer
	mu     *sync.Mutex
	bounds *image.Rectangle
	shapes *[]image.Point
}

func (v shapingViewer) ShapeAgentDisplay(w, h int) (image.Rectangle, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if w <= 0 {
		w, h = testAgentDisplay.Dx(), testAgentDisplay.Dy()
	}
	*v.shapes = append(*v.shapes, image.Pt(w, h))
	*v.bounds = image.Rect(testAgentDisplay.Min.X, 0, testAgentDisplay.Min.X+w, h)
	v.session.mu.Lock()
	v.session.img = newFakeWindowSession(w*2, h*2).img
	v.session.seq++
	v.session.mu.Unlock()
	return *v.bounds, nil
}

func (v shapingViewer) AgentDisplayBounds() (image.Rectangle, uint64, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return *v.bounds, uint64(len(*v.shapes)), true
}

// A view of an agent's window on a Mac lays the agent display out in the
// view's shape and the window fills it, as the Mac's own screen is laid out
// for a phone; with no hold. The view is its page alone, a tap lands where it
// was made on the page, the agent goes on and hears its window was laid out,
// a page that moves on is said, and the view closing puts the window and the
// display back.
func TestAViewLaysTheMacAgentDisplayOutInItsShape(t *testing.T) {
	a, inner, _ := newTestWindows(t)
	bounds := testAgentDisplay
	var shapes []image.Point
	var mu sync.Mutex
	// The extension's answer: the window put below the menu bar, 87 points of tabs and toolbar over the page.
	content := image.Rect(1512, 117, 2292, 1617)
	window := image.Rect(1512, 30, 2292, 1617)
	a.Opened("c1-1", "mh-signin", testCell)
	a.viewer = shapingViewer{aroundViewer: aroundViewer{fakeWindowViewer: inner, around: window}, mu: &mu, bounds: &bounds, shapes: &shapes}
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
	if got := view.Fit(390, 750, 3); !got.On || got.Host != "github.com" {
		t.Fatalf("fit %+v", got)
	}
	mu.Lock()
	if want := []image.Point{{780, 1690}}; !slices.Equal(shapes, want) {
		t.Fatalf("the display took %v, want %v", shapes, want)
	}
	if want := []string{"c1-1,1512,0,780,1500,2000"}; !slices.Equal(asked, want) {
		t.Fatalf("asked %v, want %v", asked, want)
	}
	mu.Unlock()
	// The agent goes on, and hears its window was laid out for the person's view.
	if err := a.Begin("mh-signin"); err != nil {
		t.Fatalf("a view held the agent off: %v", err)
	}
	if notes := strings.Join(a.End("mh-signin"), " "); !strings.Contains(notes, "laid out for their view") {
		t.Fatalf("notes %q", notes)
	}
	var pic vdisplay.Picture
	for i := 0; i < 100; i++ {
		if pic, err = view.Next(t.Context(), 0); err != nil {
			t.Fatal(err)
		}
		if pic.Width == 1560 {
			break
		}
	}
	// The capture is at 2 pixels a point: the page alone.
	if pic.Width != 1560 || pic.Height != 3000 {
		t.Fatalf("picture %dx%d, want the page's 1560x3000", pic.Width, pic.Height)
	}
	// A tap in the middle of the picture: the middle of the page in its own pixels (390x750, zoomed by 2), once the
	// extension takes off what the window has beyond them (its outer size less the page's own, as the page measures it).
	src, in := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- view.Input(src) }()
	for _, m := range [][]byte{{5, 1, 780 >> 8, 780 & 255, 1500 >> 8, 1500 & 255}, {5, 0, 780 >> 8, 780 & 255, 1500 >> 8, 1500 & 255}} {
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
	x, y := press["x"].(float64), press["y"].(float64)
	x, y = x-(780-390), y-(1587-750)
	if math.Abs(x-195) > 0.5 || math.Abs(y-375) > 0.5 {
		t.Fatalf("the tap lands at %.1f,%.1f in the page, want 195,375", x, y)
	}
	a.PageHost("c1-1", "auth.github.com")
	view.Close()
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"c1-1,1512,0,780,1500,2000", "c1-1,0,0,0,0,0"}; !slices.Equal(asked, want) {
		t.Fatalf("asked %v, want %v: the view's end puts the window back", asked, want)
	}
	if want := []image.Point{{780, 1690}, {1600, 1000}}; !slices.Equal(shapes, want) {
		t.Fatalf("the display took %v, want its own shape back last", shapes)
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

// The person's app goes to the background (12-13: the owner's phone left Mewla while watching a Mac agent's window):
// the view says so and closes, and the display keeps the view's shape for the view that comes back, which lays
// nothing out again. One that does not come back within the keep gets the display put back.
func TestAViewGoneAwayKeepsTheMacAgentDisplaysShapeForTheViewThatComesBack(t *testing.T) {
	a, inner, _ := newTestWindows(t)
	a.awayKeep = 150 * time.Millisecond
	bounds := testAgentDisplay
	var shapes []image.Point
	var mu sync.Mutex
	content := image.Rect(1512, 117, 2292, 1617)
	window := image.Rect(1512, 30, 2292, 1617)
	a.Opened("c1-1", "mh-signin", testCell)
	a.viewer = shapingViewer{aroundViewer: aroundViewer{fakeWindowViewer: inner, around: window}, mu: &mu, bounds: &bounds, shapes: &shapes}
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
	took := func() ([]image.Point, []string) {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(shapes), slices.Clone(asked)
	}
	view, err := a.View("mh-signin")
	if err != nil {
		t.Fatal(err)
	}
	view.Fit(390, 750, 3)
	view.Away()
	view.Close()
	// Back before the keep ends: the same shape, and the display was never put back in between.
	time.Sleep(50 * time.Millisecond)
	back, err := a.View("mh-signin")
	if err != nil {
		t.Fatal(err)
	}
	if got := back.Fit(390, 750, 3); !got.On {
		t.Fatalf("the view that came back: %+v", got)
	}
	time.Sleep(300 * time.Millisecond)
	if s, q := took(); slices.Contains(s, image.Pt(1600, 1000)) || slices.Contains(q, "c1-1,0,0,0,0,0") {
		t.Fatalf("the display was put back while the person was away: shapes %v, layouts %v", s, q)
	}
	// Away again, and not back: the display takes its own shape once the keep ends, not before.
	back.Away()
	back.Close()
	if s, _ := took(); slices.Contains(s, image.Pt(1600, 1000)) {
		t.Fatalf("put back at once: %v", s)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		s, q := took()
		if len(s) > 0 && s[len(s)-1] == image.Pt(1600, 1000) && slices.Contains(q, "c1-1,0,0,0,0,0") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not put back after the keep: shapes %v, layouts %v", s, q)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The Mac's agent display is one for every Worker: while another Worker has a window on it, a view that went away
// puts the display's own shape back at once, as before, so that Worker's window is not kept displaced for minutes.
func TestAViewGoneAwayPutsASharedMacAgentDisplayBackAtOnce(t *testing.T) {
	a, inner, _ := newTestWindows(t)
	a.awayKeep = time.Hour
	bounds := testAgentDisplay
	var shapes []image.Point
	var mu sync.Mutex
	content := image.Rect(1512, 117, 2292, 1617)
	window := image.Rect(1512, 30, 2292, 1617)
	a.Opened("c1-1", "mh-signin", testCell)
	a.Opened("c2-1", "mh-other", testCell.Add(image.Pt(800, 0)))
	a.viewer = shapingViewer{aroundViewer: aroundViewer{fakeWindowViewer: inner, around: window}, mu: &mu, bounds: &bounds, shapes: &shapes}
	a.SetReflow(func(key string, to image.Rectangle, zoom float64) (image.Rectangle, string, error) {
		if zoom == 0 {
			return image.Rectangle{}, "", nil
		}
		return content, "github.com", nil
	})
	view, err := a.View("mh-signin")
	if err != nil {
		t.Fatal(err)
	}
	view.Fit(390, 750, 3)
	view.Away()
	view.Close()
	mu.Lock()
	defer mu.Unlock()
	if len(shapes) == 0 || shapes[len(shapes)-1] != image.Pt(1600, 1000) {
		t.Fatalf("shapes %v: want the display's own shape back at once while another Worker has a window on it", shapes)
	}
}
