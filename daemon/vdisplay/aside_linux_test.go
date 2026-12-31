//go:build linux

package vdisplay

import (
	"context"
	"image"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// asideReflower is a browser that can set a pinned page size aside, and says where a page is in its window.
type asideReflower struct {
	sizedReflower
	aside []bool
}

func (f *asideReflower) PinAside(worker string, aside bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.aside = append(f.aside, aside)
	return nil
}

func (f *asideReflower) Page(string) (image.Rectangle, error) {
	return image.Rect(MonitorWidth, 86, 2*MonitorWidth, MonitorHeight), nil
}

func (f *asideReflower) set() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.aside)
}

func (f *asideReflower) last() image.Point {
	sizes := f.asked()
	return sizes[len(sizes)-1]
}

// 12-31: an agent that was done had its page's desktop size stand on the person's phone. The size an agent pins is for
// its work: once its turn is over the page lays itself out for the person's view, and it is the agent's again as it goes on.
func TestAPinnedSizeGivesWayOnceItsAgentIsDone(t *testing.T) {
	s := newService(t)
	if _, err := s.Monitor(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	f := &asideReflower{}
	s.SetReflower(f)
	var done atomic.Bool
	s.SetResting(func(string) bool { return done.Load() })
	s.Windows("w1", 1)
	if err := s.Pin("w1", 1280, 700); err != nil {
		t.Fatal(err)
	}
	v, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	v.Fit(390, 780, 3)
	if f.last() != image.Pt(1280, 700) || len(f.set()) != 0 {
		t.Fatalf("while the agent works its page is %v, set aside %v", f.last(), f.set())
	}
	// Its turn ends under the open view.
	done.Store(true)
	s.Rested("w1")
	phone, _, _, _ := reflowSize(390, 780, 3)
	if f.last().X != phone || !slices.Equal(f.set(), []bool{true}) {
		t.Fatalf("done, its page is %v, set aside %v", f.last(), f.set())
	}
	// It goes on with its work, the view still open.
	done.Store(false)
	if err := s.Begin("w1"); err != nil {
		t.Fatal(err)
	}
	s.End("w1")
	if f.last() != image.Pt(1280, 700) || !slices.Equal(f.set(), []bool{true, false}) {
		t.Fatalf("at work again its page is %v, set aside %v", f.last(), f.set())
	}
	v.Close()
	// Opened after the end: laid out at once, and the agent's size is back as the view goes.
	done.Store(true)
	if v, err = s.View("w1"); err != nil {
		t.Fatal(err)
	}
	if r := v.Fit(390, 780, 3); !r.On || f.last().X != phone {
		t.Fatalf("opened after the end, its page is %v", f.last())
	}
	v.Close()
	if f.last() != image.Pt(1280, 700) || !slices.Equal(f.set(), []bool{true, false, true, false}) {
		t.Fatalf("after the view its page is %v, set aside %v", f.last(), f.set())
	}
}

// The last picture of a page is taken in the phone's shape whatever its agent pinned, and the agent hears nothing of it.
func TestAPartingViewLeavesNoTrace(t *testing.T) {
	s := newService(t)
	if _, err := s.Monitor(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	f := &asideReflower{}
	s.SetReflower(f)
	s.Windows("w1", 1)
	s.End("w1") // what every agent hears of its new window
	if err := s.Pin("w1", 1280, 700); err != nil {
		t.Fatal(err)
	}
	v, err := s.View("w1")
	if err != nil {
		t.Fatal(err)
	}
	v.Parting()
	if r := v.Fit(390, 780, 3); !r.On || f.last().X > 900 {
		t.Fatalf("the last picture would be of a page %v", f.last())
	}
	v.Close()
	if f.last() != image.Pt(1280, 700) {
		t.Fatalf("its page was left %v", f.last())
	}
	if notes := strings.Join(s.End("w1"), " "); notes != "" {
		t.Fatalf("the agent heard %q", notes)
	}
}

// A window laid out for nobody is shown without Chrome's tabs and address.
func TestAPictureOfAWindowIsOfItsPageAlone(t *testing.T) {
	s := newService(t)
	if _, err := s.Monitor(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	s.SetReflower(&asideReflower{})
	s.Windows("w1", 1)
	v, err := s.Glance("w1")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := v.Next(ctx, 0)
	if err != nil || p.Width != MonitorWidth || p.Height != MonitorHeight-86 {
		t.Fatalf("the picture is %dx%d: %v", p.Width, p.Height, err)
	}
}
