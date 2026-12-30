package feed

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"time"
)

// sketch is a picture small and grey, to tell it from others by.
type sketch struct {
	wide, high int
	at         []float64
}

// sketchHigh is how many rows of a picture are held against another's.
const sketchHigh = 14

// sized is a small picture as a sketch so many rows high.
func sized(p pixels, high int) sketch {
	out := sketch{wide: max(1, int(math.Round(float64(p.wide*high)/float64(p.high)))), high: high}
	for y := range out.high {
		y0 := y * p.high / out.high
		y1 := max((y+1)*p.high/out.high, y0+1)
		for x := range out.wide {
			x0 := x * p.wide / out.wide
			x1 := max((x+1)*p.wide/out.wide, x0+1)
			sum := 0.0
			for py := y0; py < y1; py++ {
				for px := x0; px < x1; px++ {
					sum += lightOf(p.at[py*p.wide+px])
				}
			}
			out.at = append(out.at, sum/float64((y1-y0)*(x1-x0)))
		}
	}
	return out
}

// within is how much a picture looks like a part of another, up to 1: that
// part may be all of it or a cut from it, no smaller than two thirds as high.
func within(part, whole pixels) float64 {
	a := sized(part, sketchHigh)
	most := 0.0
	for share := 1.0; share > .64; share -= .04 {
		b := sized(whole, int(math.Round(sketchHigh/share)))
		for down := 0; down+a.high <= b.high; down++ {
			for across := 0; across+a.wide <= b.wide; across++ {
				most = max(most, matched(a, b, across, down))
			}
		}
	}
	return most
}

// matched is how alike the light of a and of the piece of b under it rise and fall.
func matched(a, b sketch, across, down int) float64 {
	n := float64(len(a.at))
	var sa, sb, aa, bb, ab float64
	for y := range a.high {
		for x := range a.wide {
			p, q := a.at[y*a.wide+x], b.at[(y+down)*b.wide+x+across]
			sa, sb, aa, bb, ab = sa+p, sb+q, aa+p*p, bb+q*q, ab+p*q
		}
	}
	va, vb := aa/n-sa*sa/n/n, bb/n-sb*sb/n/n
	// Nothing but one colour is like anything.
	if va < 40 || vb < 40 {
		return 0
	}
	return (ab/n - sa*sb/n/n) / math.Sqrt(va*vb)
}

// samePicture says whether two pictures are one, or one a cut from the other.
func samePicture(a, b pixels) bool { return max(within(a, b), within(b, a)) > sameFrom }

// sameFrom: of the first 114 pictures the two that were one, a cut and the
// whole, came to .95, two that were not to .89 at most.
const sameFrom = .93

// face is the picture a card shows in the stream, nil when its words are its cover.
func (c *Card) face() (file string, look **Look) {
	if c.Film != nil {
		return c.Film.Still.File, &c.Film.Still.Look
	}
	c.everyPicture(func(one string, seen **Look) {
		if file == "" && *seen != nil && (*seen).Kind != "words" {
			file, look = one, seen
		}
	})
	return file, look
}

// another says whether a card has one more picture to show when it gives up
// the one it shows.
func (c *Card) another() bool {
	n := 0
	c.everyPicture(func(_ string, seen **Look) {
		if *seen != nil && (*seen).Kind != "words" {
			n++
		}
	})
	return c.Film == nil && n > 1
}

// apart sees to it that no card shows the picture another one of the last day
// shows: of two, the one with one more picture of its own shows that, else the
// later one its words. The picture stays on its page. cards may be changed,
// the shown ones stay as the person has seen them.
func (s *Store) apart(cards []*Card, shown []*Card) {
	kept := map[string]*pixels{}
	seen := func(file string) *pixels {
		if known, ok := kept[file]; ok {
			return known
		}
		kept[file] = nil
		raw, err := os.Open(filepath.Join(s.Dir, filepath.Base(file)))
		if err != nil {
			return nil
		}
		defer raw.Close()
		if picture, _, err := image.Decode(raw); err == nil {
			small := shrunk(picture, 64)
			kept[file] = &small
		}
		return kept[file]
	}
	same := func(a, b *Card) bool {
		one, _ := a.face()
		other, _ := b.face()
		if one == "" || other == "" {
			return false
		}
		p, q := seen(one), seen(other)
		return p != nil && q != nil && samePicture(*p, *q)
	}
	giveUp := func(c *Card) {
		_, look := c.face()
		changed := **look
		changed.Kind = "words"
		*look = &changed
	}
	// Each turn takes one picture off a cover.
	for again := true; again; {
		again = false
		for i, card := range cards {
			for j, other := range append(append([]*Card{}, shown...), cards[:i]...) {
				if !same(other, card) {
					continue
				}
				switch may := j >= len(shown) && other.Film == nil; {
				case may && (card.Film != nil || other.another() && !card.another()):
					giveUp(other)
				case card.Film == nil:
					giveUp(card)
				default:
					continue
				}
				again = true
				break
			}
		}
	}
}

// ofTheDay are the cards of the rounds made less than a day before then.
func ofTheDay(rounds []Round, then time.Time) (out []*Card) {
	for i := range rounds {
		if ago := then.Sub(rounds[i].MadeAt); ago < 0 || ago >= 24*time.Hour {
			continue
		}
		for j := range rounds[i].Cards {
			out = append(out, &rounds[i].Cards[j])
		}
	}
	return out
}
