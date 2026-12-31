package screen

import (
	"image"
	"io"
	"math"
	"strings"
	"sync"
	"testing"
)

// 12-09 (owner, the 0G App test site, on Linux; the Mac had the same): an
// agent's Playwright pinned its page to 390x844 or 1280x800 while the person
// viewed its window, which the view had laid out in its own shape; Chrome drew
// the page at the window's top left, cut off or beside an empty band. On a Mac
// the view lays the agent display and the window out for the pinned page
// instead, shows that page alone, whatever the view's shape, and a tap lands
// where it was made on it.
func TestAPinnedPageIsWhatAMacViewShows(t *testing.T) {
	a, inner, _ := newTestWindows(t)
	bounds := testAgentDisplay
	var shapes []image.Point
	var mu sync.Mutex
	a.Opened("c1-1", "mh-test", testCell)
	around := image.Rect(1512, 30, 2292, 1617)
	a.viewer = pinViewer{shapingViewer: shapingViewer{aroundViewer: aroundViewer{fakeWindowViewer: inner}, mu: &mu, bounds: &bounds, shapes: &shapes}, around: &around}
	var asked []string
	// The extension's answer: the window below the menu bar, 87 points of tabs and toolbar over its page.
	a.SetReflow(func(key string, to image.Rectangle, zoom float64) (image.Rectangle, string, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, key+","+sprint(to.Min.X, to.Min.Y, to.Dx(), to.Dy(), int(math.Round(zoom*1000))))
		if zoom == 0 {
			return image.Rectangle{}, "", nil
		}
		return image.Rect(to.Min.X, 117, to.Max.X, 117+to.Dy()), "app.example.com", nil
	})
	var sent []PageInput
	a.SetPageInput(func(key string, in PageInput) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, in)
		return nil
	})
	view, err := a.View("mh-test")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	if got := view.Fit(390, 750, 3); !got.On {
		t.Fatalf("fit %+v", got)
	}
	a.End("mh-test")
	last := func() (string, image.Point) {
		mu.Lock()
		defer mu.Unlock()
		return asked[len(asked)-1], shapes[len(shapes)-1]
	}
	picture := func(w, h int) {
		t.Helper()
		for i := 0; i < 100; i++ {
			pic, err := view.Next(t.Context(), 0)
			if err != nil {
				t.Fatal(err)
			}
			if pic.Width == w && pic.Height == h {
				return
			}
		}
		t.Fatalf("no %dx%d picture", w, h)
	}

	// The agent pins a phone's page: the display and the window take it (Chrome's narrowest window is wider: the
	// page is at its left), and the view shows that page alone, at 2 pixels a point.
	mu.Lock()
	around = image.Rect(1512, 30, 2012, 961)
	mu.Unlock()
	if err := a.Pin("c1-1", 390, 844); err != nil {
		t.Fatal(err)
	}
	if req, shape := last(); req != "c1-1,1512,0,500,844,1000" || shape != image.Pt(500, 844+macMenuBar+macReflowChrome) {
		t.Fatalf("laid out %s on a display of %v", req, shape)
	}
	picture(780, 1688)
	if notes := strings.Join(a.End("mh-test"), " "); strings.Contains(notes, "laid out") || strings.Contains(notes, "put back") {
		t.Fatalf("the agent heard about its own page size: %q", notes)
	}
	// A view of another shape scales the page; it lays nothing out again.
	n := len(asked)
	if got := view.Fit(1200, 800, 1); !got.On {
		t.Fatalf("fit %+v", got)
	}
	if len(asked) != n {
		t.Fatalf("a view laid a pinned window out again: %v", asked)
	}
	// A tap at the page's bottom right corner reaches that corner of the page (the extension takes the bars off).
	src, in := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- view.Input(src) }()
	for _, m := range [][]byte{{5, 1, 770 >> 8, 770 & 255, 1678 >> 8, 1678 & 255}, {5, 0, 770 >> 8, 770 & 255, 1678 >> 8, 1678 & 255}} {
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
	x, y := sent[0].Params["x"].(float64), sent[0].Params["y"].(float64)
	mu.Unlock()
	if math.Abs(x-385) > 0.5 || math.Abs(y-(87+839)) > 0.5 {
		t.Fatalf("the tap lands at %.1f,%.1f in the window, want 385,%d", x, y, 87+839)
	}

	// Larger than the agent display can be: refused, with what to do.
	if err := a.Pin("c1-1", 3000, 2000); err == nil || !strings.Contains(err.Error(), "headless") {
		t.Fatalf("Pin(3000x2000) = %v", err)
	}
	// A desktop's page.
	if err := a.Pin("c1-1", 1440, 900); err != nil {
		t.Fatal(err)
	}
	if req, _ := last(); req != "c1-1,1512,0,1440,900,1000" {
		t.Fatalf("laid out %s", req)
	}
	mu.Lock()
	around = image.Rect(1512, 30, 2952, 1017)
	mu.Unlock()
	picture(2880, 1800)
	// The agent lets go: the view's own shape again (the newest view's, a desktop's), the page as wide as the view, and the agent hears so.
	if err := a.Pin("c1-1", 0, 0); err != nil {
		t.Fatal(err)
	}
	page, _, _ := macShape(1200, 800)
	if req, _ := last(); req != "c1-1,1512,0,"+sprint(page.X, page.Y, int(math.Round(float64(page.X)*1000/1200))) {
		t.Fatalf("after the pin went: laid out %s, want the view's %v", req, page)
	}
	if notes := strings.Join(a.End("mh-test"), " "); !strings.Contains(notes, "laid out for their view") {
		t.Fatalf("notes %q", notes)
	}
	// A pin with nobody viewing is laid out when a view comes; the window closing takes it with it.
	view.Close()
	if err := a.Pin("c1-1", 390, 844); err != nil {
		t.Fatal(err)
	}
	if req, _ := last(); req != "c1-1,0,0,0,0,0" {
		t.Fatalf("a pin with nobody viewing laid the window out: %s", req)
	}
	a.Opened("c1-2", "mh-test", testCell)
	a.Closed("c1-1")
	a.mu.Lock()
	pin := a.owners["mh-test"].pin
	a.mu.Unlock()
	if pin != (image.Point{}) {
		t.Fatalf("the pin outlived its window: %v", pin)
	}
}

// 12-31: the size an agent pins is for its work. Once its turn is over the page takes the view's shape, as on Linux, and
// the agent's size is back as the view goes; a last picture is never taken over another agent's windows.
func TestAPinnedMacPageGivesWayOnceItsAgentIsDone(t *testing.T) {
	a, inner, _ := newTestWindows(t)
	bounds := testAgentDisplay
	var shapes []image.Point
	var mu sync.Mutex
	a.Opened("c1-1", "mh-test", testCell)
	around := image.Rect(1512, 30, 2292, 1617)
	a.viewer = pinViewer{shapingViewer: shapingViewer{aroundViewer: aroundViewer{fakeWindowViewer: inner}, mu: &mu, bounds: &bounds, shapes: &shapes}, around: &around}
	var width int
	a.SetReflow(func(key string, to image.Rectangle, zoom float64) (image.Rectangle, string, error) {
		if zoom == 0 {
			return image.Rectangle{}, "", nil
		}
		width = to.Dx()
		return image.Rect(to.Min.X, 117, to.Max.X, 117+to.Dy()), "app.example.com", nil
	})
	var aside []bool
	a.SetPinAside(func(key string, on bool) error { aside = append(aside, on); return nil })
	done := false
	a.SetResting(func(string) bool { return done })
	if err := a.Pin("c1-1", 1280, 800); err != nil {
		t.Fatal(err)
	}
	view, err := a.View("mh-test")
	if err != nil {
		t.Fatal(err)
	}
	if view.Fit(390, 750, 3); width != 1280 || len(aside) != 0 {
		t.Fatalf("while the agent works its page is %d wide, set aside %v", width, aside)
	}
	done = true
	a.Rested("mh-test")
	phone, _, _ := macShape(390, 750)
	if width != phone.X || len(aside) != 1 || !aside[0] {
		t.Fatalf("done, its page is %d wide (a phone's is %d), set aside %v", width, phone.X, aside)
	}
	view.Close()
	if len(aside) != 2 || aside[1] {
		t.Fatalf("after the view the size was not put back: %v", aside)
	}

	a.Opened("c2-1", "mh-other", testCell)
	parting, err := a.View("mh-test")
	if err != nil {
		t.Fatal(err)
	}
	defer parting.Close()
	parting.Parting()
	n := len(shapes)
	if got := parting.Fit(390, 750, 3); got.On || len(shapes) != n {
		t.Fatalf("a last picture moved another agent's window: %+v", got)
	}
}

// pinViewer is a shaping agent display whose window around the page is where the test says.
type pinViewer struct {
	shapingViewer
	around *image.Rectangle
}

func (v pinViewer) WindowAround(image.Rectangle) (image.Rectangle, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return *v.around, true
}
