package feed

import (
	"context"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// landscape is a picture with hills and a light in it, another for each seed.
func landscape(width, height int, seed float64) image.Image {
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			u, v := float64(x)/float64(height), float64(y)/float64(height)
			light := 120 + 60*math.Sin(3*u*seed+seed) + 50*math.Cos(5*v+u*seed*1.7)
			if (u-seed/3)*(u-seed/3)+(v-.3)*(v-.3) < .02 {
				light = 250
			}
			l := uint8(max(0, min(255, light)))
			out.Set(x, y, color.RGBA{l, l / 2, 90, 255})
		}
	}
	return out
}

func TestOnePictureIsKnownInACutFromIt(t *testing.T) {
	small := func(picture image.Image) pixels { return shrunk(picture, 64) }
	whole := landscape(900, 500, 1.3).(*image.RGBA)
	cut := whole.SubImage(image.Rect(210, 60, 610, 460))
	if !samePicture(small(whole), small(cut)) || !samePicture(small(cut), small(whole)) || !samePicture(small(whole), small(landscape(450, 250, 1.3))) {
		t.Error("a cut from a picture, or it smaller, is another")
	}
	for _, seed := range []float64{.6, 2.1, 2.9} {
		if samePicture(small(whole), small(landscape(900, 500, seed))) || samePicture(small(cut), small(landscape(900, 500, seed))) {
			t.Errorf("%v is the same", seed)
		}
	}
	plain := image.NewRGBA(image.Rect(0, 0, 400, 400))
	if samePicture(small(plain), small(plain)) {
		t.Error("nothing but one colour is like another")
	}
}

func TestNoTwoCardsOfADayShowOnePicture(t *testing.T) {
	store := &Store{Dir: t.TempDir()}
	keep := func(name string, picture image.Image) string {
		raw := drawn(t, picture.Bounds().Dx(), picture.Bounds().Dy(), func(x, y int) color.Color {
			return picture.At(picture.Bounds().Min.X+x, picture.Bounds().Min.Y+y)
		})
		if err := os.WriteFile(filepath.Join(store.Dir, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	hills := landscape(900, 500, 1.3).(*image.RGBA)
	whole, cut, other := keep("whole.png", hills), keep("cut.png", hills.SubImage(image.Rect(210, 60, 610, 460))), keep("other.png", landscape(900, 500, 2.1))
	card := func(id string, files ...string) Card {
		out := Card{ID: id, Headline: id, Picture: files[0], Look: &Look{Shape: 1}}
		for _, file := range files[1:] {
			out.More = append(out.More, Picture{File: file, Look: &Look{Shape: 1}})
		}
		return out
	}
	faces := func(cards ...*Card) string {
		var out []string
		for _, one := range cards {
			file, _ := one.face()
			out = append(out, file)
		}
		return strings.Join(out, " ")
	}
	film := func(id, file string) Card {
		return Card{ID: id, Film: &CardFilm{Still: Picture{File: file, Look: &Look{Shape: 1}}}}
	}
	for _, one := range []struct {
		name  string
		shown []Card
		cards []Card
		want  string
	}{
		{"the later one has its words", nil, []Card{card("a", whole), card("b", cut)}, "whole.png "},
		{"the one with another picture shows that", nil, []Card{card("a", cut, other), card("b", whole)}, "other.png whole.png"},
		{"what they have seen stays", []Card{card("s", cut, other)}, []Card{card("a", whole)}, ""},
		{"a video keeps its still", nil, []Card{card("a", whole), film("b", cut)}, " cut.png"},
		{"nor is the next picture another's", nil, []Card{card("a", other), card("b", cut, other), card("c", whole)}, "other.png  whole.png"},
		{"different ones stay", nil, []Card{card("a", whole), card("b", other)}, "whole.png other.png"},
	} {
		var cards, shown []*Card
		for i := range one.cards {
			cards = append(cards, &one.cards[i])
		}
		for i := range one.shown {
			shown = append(shown, &one.shown[i])
		}
		store.apart(cards, shown)
		if got := faces(cards...); got != one.want {
			t.Errorf("%s: %q, want %q", one.name, got, one.want)
		}
		if one.shown != nil && faces(shown...) != cut {
			t.Errorf("%s: the shown one shows %q", one.name, faces(shown...))
		}
	}

	// The cards kept before are looked at together too, a day at a time.
	now := time.Now()
	bare := func(id, file string) []Card {
		return []Card{{ID: id, Headline: id, Picture: file, Width: 900, Height: 500}}
	}
	if err := store.change(func(kept *state) error {
		kept.Rounds = []Round{{ID: "r1", MadeAt: now.Add(-50 * time.Hour), Cards: bare("old", whole)}, {ID: "r2", MadeAt: now.Add(-5 * time.Hour), Cards: bare("a", whole)}, {ID: "r3", MadeAt: now, Cards: bare("b", cut)}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	store.lookAgain(context.Background())
	kept, err := store.now()
	if err != nil {
		t.Fatal(err)
	}
	if got := faces(&kept.Rounds[0].Cards[0], &kept.Rounds[1].Cards[0], &kept.Rounds[2].Cards[0]); got != "whole.png whole.png " {
		t.Errorf("kept: %q", got)
	}
}
