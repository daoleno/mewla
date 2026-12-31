package stills

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/vdisplay"
	"github.com/gen2brain/webp"
)

func page(w, h int, back color.RGBA, marks ...image.Rectangle) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(back), image.Point{}, draw.Src)
	for _, m := range marks {
		draw.Draw(img, m, image.NewUniform(color.RGBA{back.R ^ 0x90, back.G ^ 0x90, back.B ^ 0x90, 255}), image.Point{}, draw.Src)
	}
	return img
}

func TestAPageWithNothingOnItIsNoPicture(t *testing.T) {
	white, dark := color.RGBA{255, 255, 255, 255}, color.RGBA{18, 18, 18, 255}
	lines := func(x, y, w, n int) (out []image.Rectangle) {
		for i := range n {
			out = append(out, image.Rect(x, y+i*24, x+w, y+i*24+8))
		}
		return out
	}
	bar := image.Rect(0, 0, 720, 50)
	for name, c := range map[string]struct {
		img   *image.RGBA
		blank bool
	}{
		"white":                                {page(720, 1500, white), true},
		"dark":                                 {page(720, 1500, dark), true},
		"white with a speck":                   {page(720, 450, white, image.Rect(0, 224, 5, 236)), true},
		"a window with only its bar and edge":  {page(720, 450, white, bar, image.Rect(0, 449, 720, 450), image.Rect(0, 224, 4, 236)), true},
		"a spinner in the middle":              {page(720, 1500, white, image.Rect(330, 720, 390, 726), image.Rect(330, 774, 390, 780), image.Rect(330, 720, 336, 780), image.Rect(384, 720, 390, 780)), true},
		"a few lines on a phone":               {page(720, 1500, white, lines(40, 60, 500, 3)...), false},
		"one large word on a phone":            {page(720, 1500, dark, image.Rect(200, 700, 500, 760)), false},
		"a window with a few lines":            {page(720, 450, white, append(lines(200, 150, 240, 4), bar)...), false},
		"a page half one colour, half another": {page(720, 1500, white, image.Rect(0, 0, 720, 700)), false},
	} {
		if got := nothingOn(c.img); got != c.blank {
			t.Errorf("%s: nothing on it %t, want %t", name, got, c.blank)
		}
	}
}

// The owner's phone, 12-31: an agent done with its browser left it on about:blank, and the chat stood there with a
// large white picture. The page before it is what the agent's screen is known by.
func TestABlankPageIsNeitherKeptNorSent(t *testing.T) {
	screens := newFakeScreens()
	b := New(t.TempDir(), screens)
	at := time.Now()
	b.now = func() time.Time { return at }
	if _, err := b.keep("mh-1"); err != nil {
		t.Fatal(err)
	}
	want, _ := b.Before("mh-1", time.Time{}, false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, err := b.Live(ctx, "mh-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	at = at.Add(time.Minute)
	screens.goTo(true, 255)
	if _, err := b.keep("mh-1"); !errors.Is(err, ErrNone) {
		t.Fatalf("an empty page was kept: %v", err)
	}
	if got, err := b.Before("mh-1", time.Time{}, false); err != nil || !got.At.Equal(want.At) {
		t.Fatalf("the last picture is from %v, want %v (%v)", got.At, want.At, err)
	}
	short, stop := context.WithTimeout(ctx, 800*time.Millisecond)
	defer stop()
	if got, err := b.Live(short, "mh-1", first.Seq); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("an empty page was sent as the newest picture: %d %v", got.Seq, err)
	}
	if got, err := b.Live(ctx, "mh-1", 0); err != nil || got.Seq != first.Seq {
		t.Fatalf("one who looks now sees picture %d, want %d (%v)", got.Seq, first.Seq, err)
	}
	screens.goTo(false, 90)
	if got, err := b.Live(ctx, "mh-1", first.Seq); err != nil || got.Seq <= first.Seq {
		t.Fatalf("the next page's picture is %d (%v)", got.Seq, err)
	}
}

// Pictures of empty pages from before that rule are left out of every answer.
func TestEmptyPicturesKeptBeforeAreLeftOut(t *testing.T) {
	dir := t.TempDir()
	file := func(marks ...image.Rectangle) []byte {
		var buf bytes.Buffer
		if err := webp.Encode(&buf, page(720, 450, color.RGBA{255, 255, 255, 255}, append(marks, image.Rect(0, 0, 720, 50))...), webp.Options{Quality: quality, Method: 2}); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	blank, real := file(image.Rect(0, 224, 4, 236), image.Rect(0, 449, 720, 450)), file(image.Rect(100, 100, 600, 140), image.Rect(100, 200, 500, 208))
	now := time.Now().UnixMilli()
	for worker, pictures := range map[string]map[int64][]byte{
		"mh-1": {now - 900_000: real, now - 300_000: blank, now - 1000: blank},
		"mh-2": {now - 1000: blank},
	} {
		_ = os.MkdirAll(filepath.Join(dir, worker), 0o700)
		for at, raw := range pictures {
			if err := os.WriteFile(filepath.Join(dir, worker, strconv.FormatInt(at, 10)+".webp"), raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	screens := newFakeScreens()
	screens.set([]vdisplay.Info{}...)
	b := New(dir, screens)
	kept := b.Kept()
	if len(kept) != 1 || kept[0].ID != "mh-1" || kept[0].Last != now-900_000 || len(kept[0].Starts) != 1 {
		t.Fatalf("kept %+v", kept)
	}
	if got, err := b.Before("mh-1", time.Time{}, false); err != nil || got.At.UnixMilli() != now-900_000 {
		t.Fatalf("the last picture is from %v (%v)", got.At, err)
	}
	if _, err := b.Before("mh-2", time.Time{}, false); !errors.Is(err, ErrNone) {
		t.Fatalf("an empty picture was given: %v", err)
	}
}
