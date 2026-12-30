package feed

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestACoverIsOnlyWhatCanBeDrawn(t *testing.T) {
	good := Cover{Lines: []string{" The kettle ", "", "that waits at 80°"}, Stress: "80°", Emoji: "🫖", Subject: "life"}
	if got := good.fit(); !reflect.DeepEqual(got, &Cover{Lines: []string{"The kettle", "that waits at 80°"}, Stress: "80°", Emoji: "🫖", Subject: "life"}) {
		t.Fatalf("cover = %+v", got)
	}
	for name, bad := range map[string]Cover{
		"no lines":           {Emoji: "🫖"},
		"five lines":         {Lines: []string{"a", "b", "c", "d", "e"}},
		"a whole sentence":   {Lines: []string{"The kettle that waits at 80 degrees for an hour"}},
		"a Chinese sentence": {Lines: []string{"能在八十度停一个小时的水壶"}},
	} {
		if got := bad.fit(); got != nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
	odd := Cover{Lines: []string{"Kettle"}, Stress: "pan", Emoji: "tea 🫖", Subject: "kitchen"}
	if got := odd.fit(); !reflect.DeepEqual(got, &Cover{Lines: []string{"Kettle"}}) {
		t.Errorf("what does not fit stays out: %+v", got)
	}
	for text, want := range map[string]bool{"🫖": true, "🏜️": true, "👩‍🚀": true, "👍🏽": true, "🫖🫖": false, "a": false, "": false, "1": false} {
		if emoji(text) != want {
			t.Errorf("emoji(%q) = %v", text, !want)
		}
	}
	if !json.Valid([]byte(writerSchema)) {
		t.Error("the writer's schema is no JSON")
	}
}

func TestARoundWritesTheCover(t *testing.T) {
	r := newRig(t)
	r.write.answer = `{"cards":[{"find":1,"headline":"Kettle 4 is out","why":"","cover":{"lines":["Kettle 4","is out"],"stress":"4","emoji":"🫖","subject":"life"}}]}`
	if got := r.make(t).Cards[0].Cover; got == nil || got.Stress != "4" || got.Subject != "life" {
		t.Errorf("cover = %+v", got)
	}
}

// scene is a picture with something at one place of it.
func scene(wide, high int, at image.Rectangle) image.Image {
	out := image.NewRGBA(image.Rect(0, 0, wide, high))
	for y := range high {
		for x := range wide {
			c := color.RGBA{uint8(90 + x*40/wide), uint8(120 + y*40/high), 150, 255}
			if (image.Point{X: x, Y: y}).In(at) {
				c = color.RGBA{uint8(200 + (x*37+y*11)%55), uint8((x*53 + y*29) % 200), 40, 255}
			}
			out.Set(x, y, c)
		}
	}
	return out
}

func TestAPictureIsCutAroundWhatIsInIt(t *testing.T) {
	left, right := lookAt(scene(800, 400, image.Rect(60, 80, 260, 340))), lookAt(scene(800, 400, image.Rect(560, 80, 760, 340)))
	if left.Kind != "" || left.Shape > 1.16 || left.X > .4 || right.X < .6 {
		t.Errorf("left %+v, right %+v", left, right)
	}
	all := lookAt(scene(800, 400, image.Rect(0, 0, 800, 400)))
	if all.Shape != 1.333 {
		t.Errorf("a picture full of things is cut least: %+v", all)
	}
	if tall := lookAt(scene(400, 900, image.Rect(100, 40, 300, 240))); tall.Shape != .75 || tall.Y > .4 {
		t.Errorf("a tall one is cut at its foot: %+v", tall)
	}
	drawing := image.NewRGBA(image.Rect(0, 0, 900, 400))
	for y := range 400 {
		for x := range 900 {
			c := color.RGBA{250, 250, 250, 255}
			if y > 60 && y < 340 && x > 30 && x < 870 && x/60%2 == 0 {
				c = color.RGBA{40, 90, uint8(x / 4), 255}
			}
			drawing.Set(x, y, c)
		}
	}
	if chart := lookAt(drawing); chart.Kind != "whole" || chart.Ground != "#fafafa" {
		t.Errorf("a drawing on a plain ground stays whole: %+v", chart)
	}
}

func TestOldPicturesAreLookedAtOnce(t *testing.T) {
	r := newRig(t)
	var raw bytes.Buffer
	if err := png.Encode(&raw, scene(800, 400, image.Rect(60, 80, 260, 340))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.Store.Dir, "a.png"), raw.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.Store.change(func(kept *state) error {
		kept.Rounds = append(kept.Rounds, Round{ID: "r1", Cards: []Card{{ID: "a", Headline: "A", Picture: "a.png", Width: 800, Height: 400, More: []Picture{{File: "gone.png", Width: 9, Height: 9}}}}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.Store.lookAgain(context.Background())
	kept, err := r.Store.now()
	if err != nil {
		t.Fatal(err)
	}
	if card := kept.Rounds[0].Cards[0]; card.Look == nil || card.Look.Shape < 1 || card.More[0].Look != nil {
		t.Errorf("card = %+v", card)
	}
}
