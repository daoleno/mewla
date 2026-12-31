package stills

import (
	"bytes"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/vdisplay"
	"github.com/gen2brain/webp"
)

var phone = Shape{390, 780, 3}

// laidScreens is fakeScreens whose page takes the shape a view asks for: 720 wide and a phone tall, until the view goes.
type laidScreens struct {
	*fakeScreens
	parting int
}

func (f *laidScreens) View(worker string) (*vdisplay.Viewer, error) {
	var mu sync.Mutex
	w, h := 1440, 900
	v, _ := f.fakeScreens.View(worker)
	fit := v.Fit
	v.Fit = func(width, height int, dpr float64) vdisplay.Reflow {
		mu.Lock()
		defer mu.Unlock()
		if !f.pinned {
			w, h = 2*width, 2*height
		}
		return fit(width, height, dpr)
	}
	v.Parting = func() { f.mu.Lock(); f.parting++; f.mu.Unlock() }
	v.Close = func() { f.mu.Lock(); f.info[0].Laid = false; f.mu.Unlock() }
	v.Next = vdisplay.Pictures(func([]byte) ([]byte, int, int) {
		mu.Lock()
		defer mu.Unlock()
		pix := bytes.Repeat([]byte{200, 0, 0, 0}, w*h)
		for y := h / 4; y < h/2; y += 20 {
			copy(pix[(y*w)*4:], bytes.Repeat([]byte{40, 128, 0, 0}, w/2))
		}
		return pix, w, h
	}, make(chan struct{}))
	return v, nil
}

func used(t *testing.T, b *Book) {
	t.Helper()
	b.Ended("mh-1")
	for deadline := time.Now().Add(3 * time.Second); len(b.Kept()) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no picture was kept")
		}
	}
}

// 12-31: an agent opened a sign-in page nobody watched and closed it; on the phone its last picture was a desktop's
// window, a strip across an empty view. The page's last picture is taken as the phone would have it, before it goes.
func TestAPageThatGoesLeavesAPictureForThePhone(t *testing.T) {
	dir, screens := t.TempDir(), &laidScreens{fakeScreens: newFakeScreens()}
	first := New(dir, screens)
	first.settle = time.Millisecond
	used(t, first)
	first.Part("mh-1")
	if screens.parting != 0 {
		t.Fatal("a page was laid out for a phone nobody has")
	}
	first.Phone(phone)
	first.Phone(Shape{1200, 800, 2}) // a desktop's view is none of a phone's
	b := New(dir, screens)           // the phone's shape is known after a restart
	b.settle = time.Millisecond
	used(t, b)
	b.Part("mh-1")
	screens.set() // the page is gone
	still, err := b.Before("mh-1", time.Time{}, true)
	if err != nil || still.Width != 720 || still.Height != 1440 {
		t.Fatalf("the phone gets %dx%d: %v", still.Width, still.Height, err)
	}
	if _, err := webp.Decode(bytes.NewReader(still.WebP)); err != nil {
		t.Fatal(err)
	}
	if wide, err := b.Before("mh-1", time.Time{}, false); err != nil || wide.Width != 720 || wide.Height != 450 {
		t.Fatalf("a desktop gets %dx%d: %v", wide.Width, wide.Height, err)
	}
	if kept := b.Kept(); len(kept) != 1 || kept[0].Last != still.At.UnixMilli() {
		t.Fatalf("kept %+v, the last at %d", kept, still.At.UnixMilli())
	}
	if again, err := New(dir, screens).Before("mh-1", time.Time{}, true); err != nil || again.Height != 1440 {
		t.Fatalf("after a restart the phone gets %dx%d: %v", again.Width, again.Height, err)
	}
	if screens.parting != 1 {
		t.Fatalf("%d last pictures for one use", screens.parting)
	}
	// Nothing used since: nothing to take again.
	screens.set(vdisplay.Info{ID: "mh-1", Browser: 1})
	if b.Part("mh-1"); screens.parting != 1 {
		t.Fatal("a page not used since had its last picture taken again")
	}
}

func TestATurnThatEndsLeavesItsPagesLastPicture(t *testing.T) {
	screens := &laidScreens{fakeScreens: newFakeScreens()}
	b := New(t.TempDir(), screens)
	defer b.Close()
	b.settle = time.Millisecond
	b.Phone(phone)
	var over atomic.Bool
	rested := make(chan string, 1)
	b.SetEnded(func(string) bool { return over.Load() }, func(worker string) { rested <- worker })
	used(t, b)
	select {
	case <-rested:
		t.Fatal("a working agent's page was taken for its last")
	case <-time.After(endedEvery + 200*time.Millisecond):
	}
	over.Store(true)
	select {
	case <-rested:
	case <-time.After(3 * endedEvery):
		t.Fatal("the end of the turn was missed")
	}
	if still, err := b.Before("mh-1", time.Time{}, true); err != nil || still.Height != 1440 {
		t.Fatalf("the phone gets %dx%d: %v", still.Width, still.Height, err)
	}
}

func TestSomePagesHaveNoLastPictureOfTheirOwn(t *testing.T) {
	for name, info := range map[string]vdisplay.Info{
		"left for the person":      {ID: "mh-1", Browser: 1, Left: true},
		"on the computer's screen": {ID: "mh-1", Browser: 1, Front: true},
		"a program, not a browser": {ID: "mh-1", Apps: 1},
	} {
		screens := &laidScreens{fakeScreens: newFakeScreens()}
		b := New(t.TempDir(), screens)
		b.Phone(phone)
		b.toPart["mh-1"] = true
		screens.set(info)
		if b.Part("mh-1"); len(screens.fits) != 0 {
			t.Errorf("%s: laid out for its last picture", name)
		}
	}
}

// loadingScreens is fakeScreens whose page is empty at the first look and has
// loaded by the time that look is over.
type loadingScreens struct {
	*fakeScreens
	once   sync.Once
	loaded func()
}

func (f *loadingScreens) Glance(worker string) (*vdisplay.Viewer, error) {
	v, err := f.fakeScreens.Glance(worker)
	over := v.Close
	v.Close = func() { over(); f.once.Do(f.loaded) }
	return v, err
}

// The agent closed its last page and its window stands on about:blank: the window says so, for the app to show the last picture.
func TestAWindowOnAnEmptyPageSaysSo(t *testing.T) {
	fake := newFakeScreens()
	fake.goTo(true, 255)
	screens := &loadingScreens{fakeScreens: fake}
	b := New(t.TempDir(), screens)
	b.settle, b.again = time.Millisecond, []time.Duration{time.Millisecond}
	var said atomic.Bool
	screens.loaded = func() {
		said.Store(b.Blank("mh-1"))
		fake.goTo(false, 40)
		// A chat that watches the page sees it first.
		v, _ := fake.Glance("mh-1")
		defer v.Close()
		if picture, err := v.Next(t.Context(), 0); err == nil {
			_, _ = b.encode("mh-1", picture)
		}
	}
	// It was only loading: looked at again, it has something on it, and a picture is kept.
	used(t, b)
	if !said.Load() || b.Blank("mh-1") {
		t.Fatalf("blank: %v while it was empty, %v once it had loaded", said.Load(), b.Blank("mh-1"))
	}
	// After a restart nobody has looked yet.
	fake.goTo(true, 255)
	b = New(t.TempDir(), fake)
	b.Look("mh-1")
	for deadline := time.Now().Add(3 * time.Second); !b.Blank("mh-1"); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("an empty page looked at after a restart is not said to be blank")
		}
	}
}
