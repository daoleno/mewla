package feed

import (
	"context"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"

	"github.com/daoleno/mewla/daemon/applog"
)

// Look is how a picture may be cut into a cover, seen in its pixels on this
// computer: no model is asked. The whole picture stands on the card's page.
type Look struct {
	// Kind is "" for a picture that may be cut, "whole" for a drawing or a chart
	// on a plain ground, which is shown whole on that ground, and "words" for a
	// page of text or a bare mark, which is no cover, or for what another card
	// of the day shows (Store.apart).
	Kind string `json:"kind,omitempty"`
	// Plain is true for a drawing, a chart or a logo on one colour: large, it
	// has little more to show.
	Plain bool `json:"plain,omitempty"`
	// X and Y are where what matters in it is, from 0 to 1.
	X float64 `json:"x"`
	Y float64 `json:"y"`
	// Shape is what it is cut to, its width by its height.
	Shape float64 `json:"shape"`
	// Ground is the colour at its edges, "#rrggbb".
	Ground string `json:"ground"`
}

const (
	lookWide = 96
	// inkWide is how fine strokes are looked for.
	inkWide = 480
)

type pixels struct {
	wide, high int
	at         [][3]float64
}

// shrunk is the picture so many points wide, each the mean of what it stands for.
func shrunk(picture image.Image, wide int) pixels {
	b := picture.Bounds()
	wide = min(wide, b.Dx())
	high := max(1, wide*b.Dy()/b.Dx())
	out := pixels{wide, high, make([][3]float64, wide*high)}
	for y := range high {
		y0, y1 := b.Min.Y+y*b.Dy()/high, b.Min.Y+max((y+1)*b.Dy()/high, y*b.Dy()/high+1)
		for x := range wide {
			x0, x1 := b.Min.X+x*b.Dx()/wide, b.Min.X+max((x+1)*b.Dx()/wide, x*b.Dx()/wide+1)
			var sum [3]float64
			n := 0.0
			for py := y0; py < y1; py++ {
				for px := x0; px < x1; px++ {
					r, g, bl, _ := picture.At(px, py).RGBA()
					sum[0], sum[1], sum[2] = sum[0]+float64(r>>8), sum[1]+float64(g>>8), sum[2]+float64(bl>>8)
					n++
				}
			}
			out.at[y*wide+x] = [3]float64{sum[0] / n, sum[1] / n, sum[2] / n}
		}
	}
	return out
}

func lightOf(c [3]float64) float64 { return .3*c[0] + .59*c[1] + .11*c[2] }
func apartOf(a, b [3]float64) float64 {
	return max(math.Abs(a[0]-b[0]), math.Abs(a[1]-b[1]), math.Abs(a[2]-b[2]))
}

// signs are what a picture is told by.
type signs struct {
	// Plain is how much of it is one colour next to another like it, Edge how much of its edge is the ground.
	Plain, Edge float64
	// Lines is how much of its height carries lines of small strokes, Ink how much of it is not the ground.
	Lines, Ink float64
}

func signsOf(picture image.Image) (signs, pixels, [3]float64) {
	small, fine := shrunk(picture, lookWide), shrunk(picture, inkWide)
	// The ground: the colour most of the edge is close to.
	var edge [][3]float64
	for x := range small.wide {
		edge = append(edge, small.at[x], small.at[(small.high-1)*small.wide+x])
	}
	for y := range small.high {
		edge = append(edge, small.at[y*small.wide], small.at[(y+1)*small.wide-1])
	}
	var ground [3]float64
	best := -1
	for _, one := range edge {
		n := 0
		for _, other := range edge {
			if apartOf(one, other) < 24 {
				n++
			}
		}
		if n > best {
			best, ground = n, one
		}
	}
	s := signs{Edge: float64(best) / float64(len(edge))}
	calm, all := 0, 0
	for y := range fine.high {
		for x := 1; x < fine.wide; x++ {
			all++
			if apartOf(fine.at[y*fine.wide+x], fine.at[y*fine.wide+x-1]) < 5 {
				calm++
			}
		}
	}
	s.Plain = float64(calm) / float64(all)
	// A line of text: hard turns from light to dark and back, close together, over a calm row above or below.
	rows := make([]bool, fine.high)
	for y := range fine.high {
		turns, last, was := 0, -99, 0
		for x := 1; x < fine.wide; x++ {
			step := lightOf(fine.at[y*fine.wide+x]) - lightOf(fine.at[y*fine.wide+x-1])
			sign := 0
			if step > 28 {
				sign = 1
			} else if step < -28 {
				sign = -1
			}
			if sign != 0 && sign != was {
				if x-last < 9 {
					turns++
				}
				last, was = x, sign
			}
		}
		rows[y] = turns >= 12
	}
	n := 0
	for _, row := range rows {
		if row {
			n++
		}
	}
	s.Lines = float64(n) / float64(len(rows))
	n = 0
	for _, one := range small.at {
		if apartOf(one, ground) > 40 {
			n++
		}
	}
	s.Ink = float64(n) / float64(len(small.at))
	return s, small, ground
}

// A cover is between square and 3:4; only a wide picture may stay a little wide.
const (
	shapeWide = 4. / 3
	shapeTall = 3. / 4
)

func lookAt(picture image.Image) Look {
	s, small, ground := signsOf(picture)
	own := float64(picture.Bounds().Dx()) / float64(max(1, picture.Bounds().Dy()))
	look := Look{Ground: fmt.Sprintf("#%02x%02x%02x", int(ground[0]), int(ground[1]), int(ground[2])), Shape: max(shapeTall, own), Plain: s.Edge > .85 || s.Plain > .9 && s.Edge > .6}
	var held float64
	if look.X, look.Y, held = middleOf(small, ground, s, look.Shape); own > 1 {
		// As upright as leaves in it most of what there is to see.
		for _, shape := range []float64{1, 1.16, shapeWide} {
			look.Shape = min(shape, own)
			if look.X, look.Y, held = middleOf(small, ground, s, look.Shape); held > .72 {
				break
			}
		}
	}
	switch {
	case s.Plain > .97 && s.Edge > .95 && s.Ink < .3:
		look.Kind = "words" // a mark
	case s.Plain > .77 && s.Edge > .6 && s.Lines > .1 && s.Ink < .3:
		look.Kind = "words"
	case look.Plain && held < .85:
		look.Kind, look.Shape = "whole", min(max(look.Shape, own*.7), shapeWide)
	}
	look.Shape = math.Round(look.Shape*1000) / 1000
	return look
}

// lookIn is lookAt for a picture as it is kept; nil when it cannot be read.
func lookIn(kept io.Reader) *Look {
	picture, _, err := image.Decode(kept)
	if err != nil {
		return nil
	}
	look := lookAt(picture)
	return &look
}

// middleOf is where the picture has most to see, by colour, contrast and skin,
// when it is cut to shape, and how much of that stays.
func middleOf(p pixels, ground [3]float64, s signs, shape float64) (x, y, held float64) {
	weight := make([]float64, len(p.at))
	for row := range p.high {
		for col := range p.wide {
			i := row*p.wide + col
			c := p.at[i]
			w := 0.0
			if col > 0 {
				w += math.Abs(lightOf(c)-lightOf(p.at[i-1])) / 40
			}
			if row > 0 {
				w += math.Abs(lightOf(c)-lightOf(p.at[i-p.wide])) / 40
			}
			high, low := max(c[0], c[1], c[2]), min(c[0], c[1], c[2])
			if high > 60 {
				w += .5 * (high - low) / high
			}
			if c[0] > 95 && c[1] > 40 && c[2] > 20 && c[0] > c[1] && c[1] > c[2]*.9 && c[0]-c[2] > 15 && c[0]-c[1] > 12 && c[0]-c[1] < 90 {
				w += .7
			}
			far := apartOf(c, ground) / 255
			if s.Edge > .5 {
				w += 1.2 * far
			} else {
				w += .4 * far
			}
			weight[i] = w
		}
	}
	best := func(length, window int, sum []float64) (middle, share float64) {
		window = max(1, min(window, length))
		at, most := (length-window)/2, -1.0
		for from := range length - window + 1 {
			total := 0.0
			for k := range window {
				off := (float64(k)+.5)/float64(window)*2 - 1
				total += sum[from+k] * (1 - .5*off*off)
			}
			off := (float64(from)+float64(window)/2)/float64(length)*2 - 1
			if total *= 1 - .1*math.Abs(off); total > most {
				at, most = from, total
			}
		}
		in, all := 0.0, 0.0
		for i, w := range sum {
			if all += w; i >= at && i < at+window {
				in += w
			}
		}
		return (float64(at) + float64(window)/2) / float64(length), in / max(all, .001)
	}
	cols, rows := make([]float64, p.wide), make([]float64, p.high)
	for i, w := range weight {
		cols[i%p.wide] += w
		rows[i/p.wide] += w
	}
	x, across := best(p.wide, int(math.Round(float64(p.high)*shape)), cols)
	y, down := best(p.high, int(math.Round(float64(p.wide)/shape)), rows)
	return math.Round(x*1000) / 1000, math.Round(y*1000) / 1000, across * down
}

// everyPicture gives each picture of a card with where its look is kept.
func (c *Card) everyPicture(give func(file string, look **Look)) {
	if c.Picture != "" {
		give(c.Picture, &c.Look)
	}
	for i := range c.More {
		give(c.More[i].File, &c.More[i].Look)
	}
	if c.Film != nil {
		give(c.Film.Still.File, &c.Film.Still.Look)
	}
}

// lookAgain looks at the pictures kept before their looks were: once, the file
// says it all. One that cannot be read stays without.
func (s *Store) lookAgain(ctx context.Context) {
	kept, err := s.now()
	if err != nil {
		return
	}
	seen := map[string]*Look{}
	for i := range kept.Rounds {
		for j := range kept.Rounds[i].Cards {
			kept.Rounds[i].Cards[j].everyPicture(func(file string, look **Look) {
				if *look != nil || ctx.Err() != nil {
					return
				}
				raw, err := os.Open(filepath.Join(s.Dir, filepath.Base(file)))
				if err != nil {
					return
				}
				defer raw.Close()
				if found := lookIn(raw); found != nil {
					*look, seen[file] = found, found
				}
			})
		}
	}
	for i := range kept.Rounds {
		var cards []*Card
		for j := range kept.Rounds[i].Cards {
			cards = append(cards, &kept.Rounds[i].Cards[j])
		}
		s.apart(cards, ofTheDay(kept.Rounds[:i], kept.Rounds[i].MadeAt))
		for _, card := range cards {
			card.everyPicture(func(file string, look **Look) {
				if seen[file] != nil {
					seen[file] = *look
				}
			})
		}
	}
	if len(seen) == 0 {
		return
	}
	if err := s.change(func(kept *state) error {
		for i := range kept.Rounds {
			for j := range kept.Rounds[i].Cards {
				kept.Rounds[i].Cards[j].everyPicture(func(file string, look **Look) {
					if *look == nil {
						*look = seen[file]
					}
				})
			}
		}
		return nil
	}); err != nil {
		logger.Warn("the looks of the feed's pictures could not be kept", applog.Err(err))
	}
}
