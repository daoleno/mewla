//go:build linux

package vdisplay

import (
	"context"
	"image"
	"strings"
	"sync"
	"testing"
)

// sizedReflower is a browser whose window's page is the size asked for, below
// an 80-pixel toolbar, recording each size it was asked for.
type sizedReflower struct {
	mu       sync.Mutex
	sizes    []image.Point
	restored int
}

func (f *sizedReflower) Reflow(worker string, at image.Point, width, height int, zoom float64) (image.Rectangle, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sizes = append(f.sizes, image.Pt(width, height))
	return image.Rect(at.X, at.Y+80, at.X+width, at.Y+80+height), "app.example.com", nil
}

func (f *sizedReflower) Restore(string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restored++
	return nil
}

func (f *sizedReflower) asked() []image.Point {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]image.Point(nil), f.sizes...)
}

// 12-09 (owner, 0G App test site): an agent's Playwright pinned its page to
// 1440x900 and 390x844 while the person watched its window from a phone, which
// had laid the window out in the phone's shape: Chrome drew the page at the
// window's top left, cut off on the right, an empty band below. A pinned page
// is what every view shows, whole: the window takes the page's size, a view's
// shape only scales it, and a page larger than the window can be is refused.
func TestAPinnedPageIsWhatEveryViewShows(t *testing.T) {
	s := newService(t)
	ctx := context.Background()
	if _, err := s.Monitor(ctx, "w1"); err != nil {
		t.Fatal(err)
	}
	f := &sizedReflower{}
	s.SetReflower(f)
	s.Windows("w1", 1)
	v, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { v.Close() }()
	first, err := v.Next(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	// The person's phone lays the window out in its shape, as before.
	if r := v.Fit(412, 915, 2.625); !r.On {
		t.Fatalf("Fit = %+v", r)
	}

	// The agent pins a phone's page: the window takes it (Chrome's narrowest window is wider, the page is drawn at
	// its left), and the view shows that page, nothing beside it.
	if err := s.Pin("w1", 390, 844); err != nil {
		t.Fatal(err)
	}
	if got := f.asked(); got[len(got)-1] != image.Pt(minReflowWidth, 844) {
		t.Fatalf("the window was laid out at %v for a 390x844 page", got)
	}
	pic := pictureSized(t, v, first.Seq, 390, 844)
	// The size is the agent's own: it is not told its window was laid out for the person (also not the phone's
	// layout just before, which its page no longer has).
	if notes := strings.Join(s.End("w1"), " "); strings.Contains(notes, "laid out") || strings.Contains(notes, "put back") {
		t.Fatalf("the agent heard about its own page size: %q", notes)
	}
	// A view of another shape (a desktop's) scales the page; it does not lay the window out again.
	asked := len(f.asked())
	if r := v.Fit(1280, 800, 1); !r.On {
		t.Fatalf("Fit while pinned = %+v", r)
	}
	if len(f.asked()) != asked {
		t.Fatalf("a view laid out a pinned window again: %v", f.asked())
	}
	// The view closing keeps the page; a new view shows it.
	v.Close()
	if f.restored != 0 {
		t.Fatal("the view closing put a pinned window back")
	}
	v, err = s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	pic = pictureSized(t, v, 0, 390, 844)

	// Wider than the window can be: refused with what to do, the page as it was.
	err = s.Pin("w1", 1440, 900)
	if err == nil || !strings.Contains(err.Error(), "at most 1280x2240") || !strings.Contains(err.Error(), "headless") {
		t.Fatalf("Pin(1440x900) = %v", err)
	}
	if err := s.Pin("w1", 390, 2500); err == nil {
		t.Fatal("a page taller than the screen can be was pinned")
	}
	// A desktop's page: the window and the monitor take it.
	if err := s.Pin("w1", 1280, 1000); err != nil {
		t.Fatal(err)
	}
	pic = pictureSized(t, v, pic.Seq, 1280, 1000)
	if _, h := s.shared.client.Size(); h < 80+1000 {
		t.Fatalf("the screen is %d tall, the page reaches %d", h, 80+1000)
	}

	// The agent lets go with a view open that asked for a layout: the window is laid out for that view again, and
	// the agent hears so.
	if r := v.Fit(412, 915, 2.625); !r.On {
		t.Fatalf("Fit = %+v", r)
	}
	if err := s.Pin("w1", 0, 0); err != nil {
		t.Fatal(err)
	}
	w, h, _, _ := reflowSize(412, 915, 2.625)
	if got := f.asked(); got[len(got)-1] != image.Pt(w, h) {
		t.Fatalf("after the pin went the window was laid out at %v, want the view's %dx%d", got[len(got)-1], w, h)
	}
	pic = pictureSized(t, v, pic.Seq, w, h)
	if notes := strings.Join(s.End("w1"), " "); !strings.Contains(notes, "laid out for their view") {
		t.Fatalf("notes = %q", notes)
	}
	// With no view, letting go puts the window back, and the agent, who did it, is not told.
	if err := s.Pin("w1", 390, 844); err != nil {
		t.Fatal(err)
	}
	v.Close()
	if err := s.Pin("w1", 0, 0); err != nil {
		t.Fatal(err)
	}
	if f.restored != 1 {
		t.Fatalf("restored %d times", f.restored)
	}
	if notes := strings.Join(s.End("w1"), " "); strings.Contains(notes, "put back") {
		t.Fatalf("the agent heard its own let-go: %q", notes)
	}
	// The window going takes its pin with it: the next window is laid out for its view.
	if err := s.Pin("w1", 390, 844); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	d := s.displays["w1"]
	s.mu.Unlock()
	d.mu.Lock()
	d.apps = append(d.apps, &App{Done: make(chan struct{})}) // a desktop app keeps the display
	d.mu.Unlock()
	s.Windows("w1", 0)
	s.Windows("w1", 1)
	v, err = s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	if r := v.Fit(412, 915, 2.625); !r.On {
		t.Fatalf("Fit = %+v", r)
	}
	if got := f.asked(); got[len(got)-1] != image.Pt(w, h) {
		t.Fatalf("a new window kept the old one's pin: laid out at %v", got[len(got)-1])
	}
	// A Worker with no display has nothing to lay out.
	if err := s.Pin("nobody", 390, 844); err != nil {
		t.Fatal(err)
	}
}
