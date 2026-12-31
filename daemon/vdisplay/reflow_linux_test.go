//go:build linux

package vdisplay

import (
	"context"
	"image"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"
)

func TestReflowSize(t *testing.T) {
	for _, c := range []struct {
		width, height int
		dpr           float64
		w, h          int
		zoom          float64
		ok            bool
	}{
		// A phone: its view's shape at two display points a point, the page as wide as the phone, whatever its dpr.
		{360, 640, 2, 720, 1280, 2, true},
		{360, 640, 3.5, 720, 1280, 2, true},
		// A taller phone: a monitor's pixels (1280x800) at most, even.
		{412, 760, 2.625, 744, 1374, 744.0 / 412, true},
		// A tablet: a monitor's pixels too, never under one point a point.
		{800, 1200, 2, 826, 1238, 826.0 / 800, true},
		{1000, 1400, 2, 1000, 1400, 1, true},
		// Wider than the monitor at one point a point: the monitor's width, in the view's shape.
		{1600, 900, 1, 1280, 720, 1, true},
		// A narrow view: at least the narrowest window Chrome makes.
		{250, 600, 2, 500, 1200, 2, true},
		// A phone on its side: the stage leaves about 915x236 points.
		{915, 236, 2.625, 1280, 330, 1280.0 / 915, true},
		// Too short (the keyboard up in landscape), too narrow (the float), no dpr.
		{915, 120, 2.625, 0, 0, 0, false},
		{200, 800, 2, 0, 0, 0, false},
		{412, 870, 0, 0, 0, 0, false},
	} {
		w, h, zoom, ok := reflowSize(c.width, c.height, c.dpr)
		if ok != c.ok || w != c.w || h != c.h || (ok && (zoom-c.zoom > 1e-9 || c.zoom-zoom > 1e-9)) {
			t.Errorf("reflowSize(%d, %d, %v) = %d, %d, %v, %v; want %d, %d, %v, %v", c.width, c.height, c.dpr, w, h, zoom, ok, c.w, c.h, c.zoom, c.ok)
		}
	}
	if h := layoutHeight(nil); h != MonitorHeight {
		t.Errorf("layoutHeight() = %d", h)
	}
	if h := layoutHeight([]int{0, 2155}); h != 2155 {
		t.Errorf("layoutHeight(2155) = %d", h)
	}
	if h := layoutHeight([]int{9000}); h != maxReflowHeight {
		t.Errorf("layoutHeight(9000) = %d", h)
	}
}

type fakeReflower struct {
	mu       sync.Mutex
	calls    []string
	restored int
	zooms    []float64
	noZoom   bool // an extension too old to zoom a page its agent works on
}

func (f *fakeReflower) Reflow(worker string, at image.Point, width, height int, zoom float64) (image.Rectangle, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.zooms = append(f.zooms, zoom)
	if f.noZoom && zoom != 1 {
		return image.Rectangle{}, "", ErrNoPageZoom
	}
	f.calls = append(f.calls, worker)
	// The window's page starts below its toolbar.
	return image.Rect(at.X, at.Y+80, at.X+width, at.Y+80+height), "example.com", nil
}

func (f *fakeReflower) Restore(worker string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restored++
	return nil
}

// 12-30: a phone's view showed pages 744 pixels wide, text at half its size. The page is as wide as the view, drawn
// in more pixels; a browser that cannot zoom it yet lays it out at its own size rather than not at all.
func TestAPageIsAsWideAsTheView(t *testing.T) {
	for _, noZoom := range []bool{false, true} {
		s := newService(t)
		if _, err := s.Monitor(context.Background(), "w1"); err != nil {
			t.Fatal(err)
		}
		f := &fakeReflower{noZoom: noZoom}
		s.SetReflower(f)
		s.Windows("w1", 1)
		v, err := s.View("w1")
		if err != nil {
			t.Fatal(err)
		}
		if r := v.Fit(412, 760, 2.625); !r.On {
			t.Fatalf("noZoom %v: not laid out", noZoom)
		}
		v.Close()
		want := []float64{744.0 / 412}
		if noZoom {
			want = append(want, 1)
		}
		if !slices.Equal(f.zooms, want) {
			t.Fatalf("noZoom %v: asked for zooms %v, want %v", noZoom, f.zooms, want)
		}
	}
}

// Viewing a browser display lays it out for the person's view, with no hold:
// the monitor takes the view's shape (the screen grows tall enough), the view
// shows the window's page, the agent is told and keeps acting; the newest view
// that fits has the layout, and that view closing puts all of it back.
func TestViewingLaysTheDisplayOutForTheView(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	if _, err := s.Monitor(ctx, "w1"); err != nil {
		t.Fatal(err)
	}
	f := &fakeReflower{}
	s.SetReflower(f)
	v, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	heard := make(chan Reflow, 8)
	v.Notify(func(r Reflow) { heard <- r })

	// No browser window: nothing to lay out.
	if r := v.Fit(412, 760, 2.625); r.On {
		t.Fatal("a display with no browser window was laid out")
	}
	first, err := v.Next(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Its window opens under the open view: it takes the layout the view asked for before it was there.
	s.Windows("w1", 1)
	if got := <-heard; !got.On {
		t.Fatalf("heard %+v as the window opened", got)
	}

	r := v.Fit(412, 760, 2.625)
	if !r.On || r.Host != "example.com" {
		t.Fatalf("Fit = %+v", r)
	}
	if got := <-heard; !got.On {
		t.Fatalf("heard %+v", got)
	}
	// The agent keeps acting, and hears its window was laid out for the person's view.
	if err := s.Begin("w1"); err != nil {
		t.Fatalf("the agent was held off by a view: %v", err)
	}
	if notes := s.End("w1"); len(notes) == 0 || !strings.Contains(strings.Join(notes, " "), "laid out for their view") {
		t.Fatalf("notes = %q", notes)
	}
	// Another view (the float) that never fits changes nothing, also when it closes.
	other, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	if r := other.Fit(0, 0, 0); !r.On || f.restored != 0 {
		t.Fatalf("another view's Fit = %+v, restored %d", r, f.restored)
	}
	other.Close()
	if f.restored != 0 {
		t.Fatal("another view closing put the window back")
	}
	// A monitor's pixels at most (reflowSize): 744x1374 for this phone.
	if _, h := s.shared.client.Size(); h < 80+1374 {
		t.Fatalf("the screen is %d tall, the window's page reaches %d", h, 80+1374)
	}
	// The view's pictures are the page, all of it.
	page := pictureSized(t, v, first.Seq, 744, 1374)
	s.PageHost("w1", "accounts.example.com")
	if got := <-heard; got.Host != "accounts.example.com" {
		t.Fatalf("heard %+v after the page moved", got)
	}

	// A newer view that fits has the layout; the first one closing then leaves it.
	newer, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	if r := newer.Fit(390, 700, 3); !r.On {
		t.Fatalf("the newer view's Fit = %+v", r)
	}
	<-heard
	v.Close()
	if f.restored != 0 {
		t.Fatal("a view that no longer had the layout put it back")
	}
	// The view that has it closing puts it back.
	newer.Close()
	if f.restored != 1 {
		t.Fatalf("restored %d times", f.restored)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, h := s.shared.client.Size(); h == MonitorHeight {
			break
		}
		if time.Now().After(deadline) {
			_, h := s.shared.client.Size()
			t.Fatalf("the screen stayed %d tall", h)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if notes := s.End("w1"); !strings.Contains(strings.Join(notes, " "), "put back") {
		t.Fatalf("notes after the layout ended = %q", notes)
	}
	_ = page
}

// pictureSized waits for the view's picture to be w x h.
func pictureSized(t *testing.T, v *Viewer, after uint64, w, h int) Picture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		p, err := v.Next(ctx, after)
		if err != nil {
			t.Fatalf("waiting for a %dx%d picture: %v", w, h, err)
		}
		if p.Width == w && p.Height == h {
			return p
		}
		after = p.Seq
	}
}

// The floating window lays the display out for itself; the full view takes the
// layout over while it is open, and gives it back to the float as it closes
// (not put back); the float closing last puts the window back.
func TestTheLayoutGoesBackToTheViewThatRemains(t *testing.T) {
	s := newService(t)
	if _, err := s.Monitor(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	f := &fakeReflower{}
	s.SetReflower(f)
	s.Windows("w1", 1)
	float, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	full, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	if r := float.Fit(300, 520, 3); !r.On {
		t.Fatalf("the float's fit = %+v", r)
	}
	if r := full.Fit(412, 760, 2.625); !r.On {
		t.Fatalf("the full view's fit = %+v", r)
	}
	full.Close()
	f.mu.Lock()
	calls, restored := len(f.calls), f.restored
	f.mu.Unlock()
	if calls != 3 || restored != 0 {
		t.Fatalf("after the full view closed: %d layouts, %d put back; want the float's shape again", calls, restored)
	}
	w := s.live("w1")
	w.mu.Lock()
	page := w.reflowed
	w.mu.Unlock()
	if page.Dx() != 600 || page.Dy() != 1040 {
		t.Fatalf("the page is %v, want the float's 600x1040", page)
	}
	float.Close()
	if f.restored != 1 {
		t.Fatalf("put back %d times after the last view", f.restored)
	}
}

// The float opens the full view (12-09, lane phone): the float's view ends before the full view has said its size.
// The window is put back, then laid out for the full view once it asks.
func TestAViewThatAsksAfterTheFloatWentLaysTheWindowOut(t *testing.T) {
	s := newService(t)
	if _, err := s.Monitor(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	f := &fakeReflower{}
	s.SetReflower(f)
	s.Windows("w1", 1)
	float, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	if r := float.Fit(300, 520, 3); !r.On {
		t.Fatalf("the float's fit = %+v", r)
	}
	full, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	float.Close()
	if r := full.Fit(412, 760, 2.625); !r.On {
		t.Fatalf("the full view's fit after the float went = %+v", r)
	}
	w := s.live("w1")
	w.mu.Lock()
	page := w.reflowed
	w.mu.Unlock()
	if page.Empty() {
		t.Fatal("the window is not laid out for the full view")
	}
}

// The float stays up a while under the full view and asks again (12-09, lane phone); when it goes, the window is laid
// out for the full view.
func TestTheFullViewKeepsTheLayoutWhenTheFloatUnderItGoes(t *testing.T) {
	s := newService(t)
	if _, err := s.Monitor(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	f := &fakeReflower{}
	s.SetReflower(f)
	s.Windows("w1", 1)
	float, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	float.Fit(346, 216, 2.625)
	full, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	full.Fit(412, 835, 2.625)
	float.Fit(346, 216, 2.625)
	float.Close()
	w := s.live("w1")
	w.mu.Lock()
	page := w.reflowed
	w.mu.Unlock()
	f.mu.Lock()
	t.Logf("layouts %v, put back %d", f.calls, f.restored)
	f.mu.Unlock()
	if page.Empty() || page.Dy() < page.Dx() {
		t.Fatalf("the page is %v, want the full view's upright shape", page)
	}
}

// The person's app goes to the background (12-13): the view says so and closes; the window keeps its layout for the
// view that comes back, and is put back only when nobody came back within the keep.
func TestAViewGoneAwayKeepsTheLayoutForTheViewThatComesBack(t *testing.T) {
	s := newService(t)
	s.awayKeep = 150 * time.Millisecond
	if _, err := s.Monitor(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	f := &fakeReflower{}
	s.SetReflower(f)
	s.Windows("w1", 1)
	restored := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.restored
	}
	view, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	if r := view.Fit(412, 760, 2.625); !r.On {
		t.Fatalf("fit = %+v", r)
	}
	view.Away()
	view.Close()
	w := s.live("w1")
	w.mu.Lock()
	page := w.reflowed
	w.mu.Unlock()
	if page.Empty() || restored() != 0 {
		t.Fatalf("away: page %v, put back %d times; want the layout kept", page, restored())
	}
	time.Sleep(50 * time.Millisecond)
	back, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	if r := back.Fit(412, 760, 2.625); !r.On {
		t.Fatalf("the view that came back: %+v", r)
	}
	time.Sleep(300 * time.Millisecond)
	if restored() != 0 {
		t.Fatalf("put back %d times while a view that came back has it", restored())
	}
	back.Away()
	back.Close()
	deadline := time.Now().Add(2 * time.Second)
	for restored() != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("not put back after the keep (%d)", restored())
		}
		time.Sleep(20 * time.Millisecond)
	}
	// A view that simply ends (no away) still puts it back at once.
	last, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	last.Fit(412, 760, 2.625)
	last.Close()
	if restored() != 2 {
		t.Fatalf("a view that ended without away: put back %d times, want 2", restored())
	}
}

// 12-30: a tap on a page laid out for the phone left the screen's own arrow standing on it, beside the agent's
// pointer. A view with the page laid out for it shows none; the arrow is back in the picture as that view closes.
func TestAPageLaidOutForTheViewHasNoArrowOnIt(t *testing.T) {
	s := newService(t)
	if _, err := s.Monitor(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	s.SetReflower(&fakeReflower{})
	s.Windows("w1", 1)
	w, err := s.get(context.Background(), "w1", false)
	if err != nil {
		t.Fatal(err)
	}
	client := w.screen.client
	// The empty screen has no arrow of its own: the font's.
	x := w.screen.mover.conn
	font, _ := xproto.NewFontId(x)
	cursor, _ := xproto.NewCursorId(x)
	xproto.OpenFont(x, font, uint16(len("cursor")), "cursor")
	xproto.CreateGlyphCursor(x, cursor, font, font, 68, 69, 0xffff, 0xffff, 0xffff, 0, 0, 0)
	if err := xproto.ChangeWindowAttributesChecked(x, xproto.Setup(x).DefaultScreen(x).Root, xproto.CwCursor, []uint32{uint32(cursor)}).Check(); err != nil {
		t.Fatal(err)
	}
	// The arrow's own pixels are the only ones that are not the empty screen's.
	arrow := func(want bool, when string) {
		t.Helper()
		var there bool
		held := 0 // a picture is a moment behind the pointer: it has to stay so
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			// The pointer, moved again: a layout moves the monitors under it.
			w.mu.Lock()
			at := w.rect.Min.Add(image.Pt(200, 200))
			w.mu.Unlock()
			if err := client.Pointer(at.X, at.Y, 0); err != nil {
				t.Fatal(err)
			}
			around := image.Rectangle{Min: at.Sub(image.Pt(20, 20)), Max: at.Add(image.Pt(40, 40))}
			pix := client.Crop(around)
			there = false
			for i := 4; i < len(pix); i++ {
				if i%4 != 3 && pix[i] != pix[i%4] {
					there = true
				}
			}
			if there != want {
				held = 0
			} else if held++; held == 8 {
				return
			}
		}
		t.Fatalf("%s: arrow in the picture = %v, want %v", when, there, want)
	}
	arrow(true, "before the view")
	v, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	for range 2 { // asked twice (the phone turned): still one arrow taken away
		if r := v.Fit(412, 760, 2.625); !r.On {
			t.Fatal("not laid out")
		}
	}
	arrow(false, "laid out for the view")
	v.Away()
	v.Close()
	arrow(false, "still laid out, for its card")
	s.Forget("w1")
	if _, err := s.Monitor(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if w, err = s.get(context.Background(), "w1", false); err != nil {
		t.Fatal(err)
	}
	arrow(true, "a new window, not laid out")
}
