package stills

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentstep"
	"github.com/daoleno/mewla/daemon/vdisplay"
	"github.com/gen2brain/webp"
)

// fakeScreens is one Worker's screen whose picture is a page of one colour with lines on it, or nothing on it (empty).
type fakeScreens struct {
	mu      sync.Mutex
	info    []vdisplay.Info
	colour  byte
	empty   bool
	changed chan struct{}
	open    int
	// What the page was asked to be laid out as, and how often that was kept; pinned: the page keeps its size.
	fits   []Shape
	away   int
	pinned bool
}

func newFakeScreens() *fakeScreens {
	return &fakeScreens{info: []vdisplay.Info{{ID: "mh-1", Browser: 1}}, changed: make(chan struct{}, 1)}
}

func (f *fakeScreens) paint(c byte) {
	f.mu.Lock()
	f.colour = c
	f.mu.Unlock()
	select {
	case f.changed <- struct{}{}:
	default:
	}
}

// goTo is the page turning into an empty one, or back.
func (f *fakeScreens) goTo(empty bool, c byte) {
	f.mu.Lock()
	f.empty = empty
	f.mu.Unlock()
	f.paint(c)
}

func (f *fakeScreens) set(info ...vdisplay.Info) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.info = info
}

func (f *fakeScreens) List() []vdisplay.Info {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.info
}

func (f *fakeScreens) opened() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.open
}

func (f *fakeScreens) Glance(worker string) (*vdisplay.Viewer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.open++
	var once sync.Once
	return &vdisplay.Viewer{
		Next: vdisplay.Pictures(func([]byte) ([]byte, int, int) {
			f.mu.Lock()
			defer f.mu.Unlock()
			pix := bytes.Repeat([]byte{f.colour, 0, 0, 0}, 1440*900)
			for y := 400; y < 700 && !f.empty; y += 60 {
				copy(pix[(y*1440+700)*4:], bytes.Repeat([]byte{f.colour + 128, 128, 0, 0}, 600))
				copy(pix[((y+1)*1440+700)*4:], bytes.Repeat([]byte{f.colour + 128, 128, 0, 0}, 600))
				copy(pix[((y+2)*1440+700)*4:], bytes.Repeat([]byte{f.colour + 128, 128, 0, 0}, 600))
			}
			return pix, 1440, 900
		}, f.changed),
		Close: func() { once.Do(func() { f.mu.Lock(); f.open--; f.mu.Unlock() }) },
	}, nil
}

func (f *fakeScreens) View(string) (*vdisplay.Viewer, error) {
	return &vdisplay.Viewer{
		Fit: func(width, height int, dpr float64) vdisplay.Reflow {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.fits = append(f.fits, Shape{width, height, dpr})
			if !f.pinned {
				f.info[0].Laid = true
			}
			return vdisplay.Reflow{On: !f.pinned}
		},
		Away:  func() { f.mu.Lock(); f.away++; f.mu.Unlock() },
		Close: func() {},
	}, nil
}

func TestAChatsPageIsLaidOutForItsPhoneAndKeptSo(t *testing.T) {
	screens := newFakeScreens()
	b := New(t.TempDir(), screens)
	now := time.Now()
	b.now = func() time.Time { return now }
	phone := Shape{390, 760, 3}
	b.Lay("mh-1", phone)
	b.Lay("mh-1", phone)
	if len(screens.fits) != 1 || screens.fits[0] != phone || screens.away != 1 {
		t.Fatalf("laid out %v, kept %d times", screens.fits, screens.away)
	}
	now = now.Add(vdisplay.AwayKeep - 30*time.Second)
	b.Lay("mh-1", phone)
	if len(screens.fits) != 2 || screens.away != 2 {
		t.Fatalf("a chat still open let the layout run out: %v", screens.fits)
	}
	now = now.Add(time.Hour)
	for name, info := range map[string]vdisplay.Info{
		"somebody's open view":       {ID: "mh-1", Browser: 1, Viewers: 1},
		"a page left for the person": {ID: "mh-1", Browser: 1, Left: true},
		"no browser window":          {ID: "mh-1", Apps: 1},
	} {
		screens.set(info)
		if b.Lay("mh-1", phone); len(screens.fits) != 2 {
			t.Errorf("%s was laid out for a chat", name)
		}
	}
	screens.set(vdisplay.Info{ID: "mh-1", Browser: 1})
	screens.pinned = true
	b.Lay("mh-1", phone)
	b.Lay("mh-1", phone)
	if len(screens.fits) != 3 || screens.away != 2 {
		t.Fatalf("a pinned page was asked %d times, kept %d", len(screens.fits)-2, screens.away-2)
	}
}

func TestLivePicturesFollowTheScreenAndStopWhenNobodyLooks(t *testing.T) {
	screens := newFakeScreens()
	b := New(t.TempDir(), screens)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, err := b.Live(ctx, "mh-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if first.Width != 720 || first.Height != 450 {
		t.Fatalf("the picture is %dx%d", first.Width, first.Height)
	}
	// Nothing changed: the ask ends with its context, not a picture.
	short, stop := context.WithTimeout(ctx, 60*time.Millisecond)
	defer stop()
	if _, err := b.Live(short, "mh-1", first.Seq); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("an unchanged screen answered %v", err)
	}
	screens.paint(200)
	next, err := b.Live(ctx, "mh-1", first.Seq)
	if err != nil || next.Seq <= first.Seq {
		t.Fatalf("the next picture is %d after %d: %v", next.Seq, first.Seq, err)
	}
	img, err := webp.Decode(bytes.NewReader(next.WebP))
	if err != nil {
		t.Fatal(err)
	}
	if r, _, blue, _ := (fullRange{img}).At(300, 200).RGBA(); blue>>8 < 190 || blue>>8 > 210 || r>>8 > 10 {
		t.Fatalf("the picture's colour is r %d b %d, painted b 200", r>>8, blue>>8)
	}
	if next.Edge != "#0000c8" && next.Edge != "#0000c7" {
		t.Fatalf("the colour at its foot is %s", next.Edge)
	}
	if screens.opened() != 1 {
		t.Fatalf("%d glances are open for one Worker", screens.opened())
	}
	// The display goes: the picture ends with it.
	screens.set()
	if _, err := b.Live(ctx, "mh-1", next.Seq); !errors.Is(err, ErrNone) {
		t.Fatalf("a screen that went answered %v", err)
	}
	if screens.opened() != 0 {
		t.Fatal("a glance stayed open")
	}
	if _, err := b.Live(ctx, "mh-1", 0); !errors.Is(err, ErrNone) {
		t.Fatalf("no screen answered %v", err)
	}
}

func TestAPictureIsKeptAfterToolCallsAndSurvivesARestart(t *testing.T) {
	dir, screens := t.TempDir(), newFakeScreens()
	b := New(dir, screens)
	b.settle = time.Millisecond
	b.SetWorks(func(string) string { return "w1" })
	b.Began("mh-1", agentstep.Step{Do: "open", What: "example.com"})
	if step := b.Step("mh-1"); step == nil || step.What != "example.com" {
		t.Fatalf("step %+v", step)
	}
	b.Ended("mh-1")
	b.Ended("mh-1")
	deadline := time.Now().Add(3 * time.Second)
	for len(b.Kept()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no picture was kept")
		}
		time.Sleep(5 * time.Millisecond)
	}
	again := New(dir, screens)
	still, err := again.Before("mh-1", time.Time{}, false)
	if err != nil || still.Width != 720 || len(still.WebP) == 0 {
		t.Fatalf("after a restart: %dx%d %v", still.Width, still.Height, err)
	}
	if kept := again.Kept(); len(kept) != 1 || kept[0].Work != "w1" {
		t.Fatalf("kept after a restart: %+v", kept)
	}
	if info, err := os.Stat(filepath.Join(dir, "mh-1")); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the directory is %v %v", info.Mode(), err)
	}
	if _, err := again.Before("mh-1", still.At, false); !errors.Is(err, ErrNone) {
		t.Fatalf("before the first picture: %v", err)
	}
}

// A page left for the person is theirs: a sign-in, a code, a payment.
func TestAPageLeftForThePersonIsNotKept(t *testing.T) {
	screens := newFakeScreens()
	b := New(t.TempDir(), screens)
	for _, info := range []vdisplay.Info{{ID: "mh-1", Browser: 1, Left: true}, {ID: "mh-1", Browser: 1, Handoff: true}, {ID: "mh-1"}} {
		screens.set(info)
		if _, err := b.keep("mh-1"); !errors.Is(err, ErrNone) {
			t.Fatalf("%+v: %v", info, err)
		}
	}
	if len(b.Kept()) != 0 {
		t.Fatal("something was kept")
	}
}

func TestOlderPicturesAreThinnedAndOldWorkersForgotten(t *testing.T) {
	dir := t.TempDir()
	b := New(dir, newFakeScreens())
	start := time.Now().Add(-time.Hour)
	at := start
	b.now = func() time.Time { return at }
	for i := range 60 { // every 4 s for 4 minutes
		at = start.Add(time.Duration(i) * 4 * time.Second)
		if err := b.write("mh-1", Still{WebP: []byte("x")}); err != nil {
			t.Fatal(err)
		}
	}
	times := b.kept["mh-1"]
	if len(times) < 7 || len(times) > 10 {
		t.Fatalf("%d pictures of 4 minutes are kept", len(times))
	}
	if times[len(times)-1] != at.UnixMilli() {
		t.Fatal("the newest is not kept")
	}
	files, _ := os.ReadDir(filepath.Join(dir, "mh-1"))
	if len(files) != len(times) {
		t.Fatalf("%d files for %d pictures", len(files), len(times))
	}
	// Used again after a rest: another start, and the last picture of the time before stays.
	before := at.UnixMilli()
	at = at.Add(5 * time.Minute)
	if err := b.write("mh-1", Still{WebP: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	if kept := b.Kept(); len(kept[0].Starts) != 2 || kept[0].Starts[0] != start.UnixMilli() || kept[0].Starts[1] != at.UnixMilli() || !slices.Contains(b.kept["mh-1"], before) {
		t.Fatalf("kept %+v", kept)
	}
	at = at.Add(maxAge + time.Hour)
	if err := b.write("mh-2", Still{WebP: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	if kept := b.Kept(); len(kept) != 1 || kept[0].ID != "mh-2" {
		t.Fatalf("kept %+v", kept)
	}
	if _, err := os.Stat(filepath.Join(dir, "mh-1")); !os.IsNotExist(err) {
		t.Fatal("an old Worker's pictures stay on disk")
	}
}

func TestAWorkersNameIsNeverAPath(t *testing.T) {
	b := New(t.TempDir(), newFakeScreens())
	for _, name := range []string{"", "..", "../x", "a/b", `a\b`, ".hidden"} {
		b.Ended(name)
		if _, err := b.Before(name, time.Time{}, true); !errors.Is(err, ErrNone) || len(b.due) != 0 {
			t.Fatalf("%q was taken", name)
		}
	}
}

func TestAKeptPicturesEdgeIsThePagesColour(t *testing.T) {
	for _, painted := range []color.RGBA{{255, 255, 255, 255}, {20, 20, 20, 255}, {246, 246, 239, 255}} {
		page := image.NewRGBA(image.Rect(0, 0, 64, 64))
		draw.Draw(page, page.Bounds(), image.NewUniform(painted), image.Point{}, draw.Src)
		var small bytes.Buffer
		if err := webp.Encode(&small, page, webp.Options{Quality: quality, Method: 2}); err != nil {
			t.Fatal(err)
		}
		img, err := webp.Decode(&small)
		if err != nil {
			t.Fatal(err)
		}
		var r, g, b int
		_, _ = fmt.Sscanf(edge(fullRange{img}), "#%02x%02x%02x", &r, &g, &b)
		for _, d := range []int{r - int(painted.R), g - int(painted.G), b - int(painted.B)} {
			if d < -4 || d > 4 {
				t.Errorf("painted %v, read %d %d %d", painted, r, g, b)
			}
		}
	}
}
