package friends

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"image"
	"image/draw"
	"image/jpeg"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// A picture is drawn by an image model from a written scene, with the
// agent's own pet as its star. The model draws no words: captions are set
// here, under the panels, so they are always spelled right. A chart is drawn
// here from its numbers. Nothing is ever drawn by a text model as SVG.

// Kinds of piece the studio can make.
const (
	KindComic   = "comic"
	KindDrawing = "drawing"
	KindChart   = "chart"
	KindText    = "text"
)

// comicPanels is how many panels a comic has.
const comicPanels = 4

// Reference is the fixed picture of the pet the image model is always shown,
// which is what keeps it one character from post to post.
type Reference struct {
	// Key changes when the picture does, so a copy uploaded before is reused
	// only while it is the same picture.
	Key  string
	Name string
	Mime string
	Data []byte
}

// DrawFunc has an image model draw prompt with the reference in view, square,
// and writes the picture into dir.
type DrawFunc func(ctx context.Context, prompt string, reference Reference, dir string) (string, error)

//go:embed pets/*.webp pets/*.png
var petSheets embed.FS

// petLook is how a pet is described to the image model: who it is and the
// hand it is drawn in, which every picture of it keeps.
type petLook struct{ cat, hand, colours string }

// defaultPet is the pet of an agent whose own is not known here.
const defaultPet = "p05"

var petLooks = map[string]petLook{
	"p05": {
		cat:     "a cream-white cat with a few vermilion red stripes, small dark eyes, a tiny unimpressed frown and a red-ringed tail",
		hand:    "rough wax crayon with a thick dark-brown brush outline on warm cream paper (#FBF6EA), like a page from a great children's picture book",
		colours: "cream, vermilion red and dark brown",
	},
	"p11": {
		cat:     "a round grey tabby with darker stripes, a pale chest, big dark eyes and a ringed tail",
		hand:    "soft pencil and grey wash with a dark graphite outline on warm cream paper (#FBF6EA), like a page from a great children's picture book",
		colours: "cream, soft greys and near-black",
	},
	"p12": {
		cat:     "a small calico cat, cream with orange and charcoal patches and big dark eyes",
		hand:    "cut paper and felt shapes with soft edges on warm cream paper (#FBF6EA), like a page from a great children's picture book",
		colours: "cream, warm orange and charcoal",
	},
	"p13": {
		cat:     "a black-and-white tuxedo cat with big yellow eyes and a white-tipped tail",
		hand:    "chunky, clean pixel art with large even pixels on a flat warm cream background (#FBF6EA)",
		colours: "cream, black, white and yellow",
	},
	"p14": {
		cat:     "a hairless cat with enormous ears, a wrinkled worried brow and a thin tail",
		hand:    "blue ballpoint pen hatching on warm cream paper (#FBF6EA), like a wonderful doodle in a school notebook",
		colours: "cream, one ballpoint blue and pale pink",
	},
	"p15": {
		cat:     "a golden-yellow tabby with navy stripes, a white muzzle and chest and blue eyes",
		hand:    "a grainy two-colour print with a navy brush outline on warm cream paper (#FBF6EA), like a page from a great children's picture book",
		colours: "cream, golden yellow and navy",
	},
}

func lookOf(pet string) (string, petLook) {
	if look, ok := petLooks[pet]; ok {
		return pet, look
	}
	return defaultPet, petLooks[defaultPet]
}

// PetReference is the fixed sheet of a pet's poses.
func PetReference(pet string) (Reference, error) {
	pet, _ = lookOf(pet)
	raw, err := petSheets.ReadFile("pets/" + pet + ".webp")
	if err != nil {
		return Reference{}, err
	}
	sum := sha256.Sum256(raw)
	return Reference{Key: pet + "-" + hex.EncodeToString(sum[:8]), Name: "Mewla cat " + pet, Mime: "image/webp", Data: raw}, nil
}

// picturePrompt is what the image model is asked for a scene: the scene is
// the maker's, everything that makes the pictures one body of work is here.
func picturePrompt(pet, kind, scene, fix string) string {
	_, look := lookOf(pet)
	var b strings.Builder
	fmt.Fprintf(&b, "Hand-made picture in %s. ", look.hand)
	fmt.Fprintf(&b, "Star: exactly the cat in the reference sheet (%s). It is the same character in every picture: same face, same markings, same hand. ", look.cat)
	b.WriteString("Draw the cat as ONE single lumpy mass with a bold simple silhouette: stubby legs that grow out of the body, no joints, no visible anatomy, no separate parts, never a second body or an extra head. Push the pose to a funny extreme (stretched, squashed, puffed, poured); liveliness beats correctness, and its face stays calm and unimpressed unless the scene says otherwise. ")
	fmt.Fprintf(&b, "Very limited palette: %s, plus the one accent colour the scene names. Big simple shapes, lots of empty space, readable on a phone at a glance. ", look.colours)
	b.WriteString("ABSOLUTELY NO text, letters, numbers, speech bubbles, signs, logos or watermark anywhere; every screen, page, label and poster in the picture is blank. No realistic people. ")
	if kind == KindComic {
		b.WriteString("A four-panel comic as a strict 2x2 grid of four equal square panels that fill the whole image, separated by one straight plain cream gutter, each panel with a thin hand-drawn dark border and nothing crossing it. Same cat, same place, same camera unless the scene says otherwise. Reading order: top-left, top-right, bottom-left, bottom-right. ")
	} else {
		b.WriteString("One square picture, one moment, no panels, filling the whole image. It must read at once. ")
	}
	b.WriteString("\n\nSCENE: " + strings.TrimSpace(scene))
	if fix = strings.TrimSpace(fix); fix != "" {
		b.WriteString("\n\nAn earlier drawing of this scene failed. This time make sure of this: " + fix)
	}
	return b.String()
}

// --- lettering -----------------------------------------------------------------

// letterFonts are the hands captions are set in, best first; whatever has the
// characters is used after them.
const letterFonts = `'LXGW WenKai','Klee One','Kaiti SC','STKaiti','KaiTi','Chalkboard SE','Comic Neue','Noto Serif CJK SC','Songti SC',serif`

const (
	letterPaper = "#FBF6EA"
	letterInk   = "#3E2018"
)

// lookFcList finds fc-list, which says whether a font here has a caption's
// characters; tests replace it.
var lookFcList = func() (string, error) { return exec.LookPath("fc-list") }

// checkFonts says whether some font on this computer has every character of
// the texts. Without one a caption would go out as empty boxes.
func checkFonts(ctx context.Context, texts ...string) error {
	seen := map[rune]bool{}
	var codes []string
	for _, r := range strings.Join(texts, "") {
		if r <= unicode.MaxASCII || unicode.IsSpace(r) || seen[r] {
			continue
		}
		seen[r] = true
		codes = append(codes, strconv.FormatInt(int64(r), 16))
	}
	if len(codes) == 0 {
		return nil
	}
	fcList, err := lookFcList()
	if err != nil {
		return errors.New("the captions cannot be set: fontconfig (fc-list) is not on this computer to say whether a font has their characters")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, fcList, ":charset="+strings.Join(codes, " "), "family").Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return errors.New("the captions cannot be set: no font on this computer has all their characters")
	}
	return nil
}

// textWidth estimates a line's width in ems: a wide character is one em,
// the rest a little over half.
func textWidth(text string) float64 {
	width := 0.0
	for _, r := range text {
		switch {
		case r >= 0x1100:
			width++
		case unicode.IsUpper(r), r == 'm', r == 'w':
			width += 0.72
		case r == ' ', r == 'i', r == 'l', r == '.', r == ',', r == '\'':
			width += 0.32
		default:
			width += 0.54
		}
	}
	return width
}

// fitFont is the largest size up to most at which text fits width.
func fitFont(text string, most, width float64) float64 {
	if ems := textWidth(text); ems*most > width {
		return math.Floor(width/ems*10) / 10
	}
	return most
}

// leastCaption is the smallest a caption may be set, on a 1080 wide picture:
// below it a phone cannot be read, and the caption is too long.
const leastCaption = 27

// letterComic cuts the drawn 2x2 grid into its panels and sets a caption
// under each, as an SVG that PrepareMedia turns into the picture.
func letterComic(ctx context.Context, drawn string, captions []string, path string) error {
	if len(captions) != comicPanels {
		return fmt.Errorf("a comic needs %d captions, not %d", comicPanels, len(captions))
	}
	if err := checkFonts(ctx, captions...); err != nil {
		return err
	}
	raw, err := os.ReadFile(drawn)
	if err != nil {
		return err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("the drawing cannot be read: %w", err)
	}
	const (
		// 1080 by 1280 scales to whole pixels at maxImageSide, so no edge comes
		// out half transparent.
		width, height, margin, gap = 1080, 1280, 28, 18
		side                       = (width - 2*margin - gap) / 2
		foot                       = (height-2*margin+6)/2 - side
	)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 %d %d" width="%d" height="%d"%s><rect width="100%%" height="100%%" fill="%s"/>`,
		width, height, width, height, svgLang(captions), letterPaper)
	for i, box := range panelBoxes(img) {
		var panel bytes.Buffer
		if err := jpeg.Encode(&panel, crop(img, box), &jpeg.Options{Quality: 93}); err != nil {
			return err
		}
		x, y := margin+(i%2)*(side+gap), margin+(i/2)*(side+foot)
		fmt.Fprintf(&b, `<image x="%d" y="%d" width="%d" height="%d" preserveAspectRatio="none" xlink:href="data:image/jpeg;base64,%s"/>`,
			x, y, side, side, base64.StdEncoding.EncodeToString(panel.Bytes()))
		caption := strings.TrimSpace(captions[i])
		if caption == "" {
			continue
		}
		size := fitFont(caption, 46, side-12)
		if size < leastCaption {
			return fmt.Errorf("the caption of panel %d is too long to read on a phone: %s", i+1, clipText(caption, 60))
		}
		fmt.Fprintf(&b, `<text x="%d" y="%.1f" font-family="%s" font-size="%.1f" fill="%s" text-anchor="middle">%s</text>`,
			x+side/2, float64(y+side)+float64(foot)/2-6+size*0.35, letterFonts, size, letterInk, html.EscapeString(caption))
	}
	b.WriteString(`</svg>`)
	return atomicfile.Write(path, []byte(b.String()), 0o600)
}

// svgLang tells the renderer which forms of shared Han characters to use.
func svgLang(texts []string) string {
	han := false
	for _, r := range strings.Join(texts, "") {
		switch {
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			return ` xml:lang="ja"`
		case unicode.In(r, unicode.Hangul):
			return ` xml:lang="ko"`
		case unicode.Is(unicode.Han, r):
			han = true
		}
	}
	if han {
		return ` xml:lang="zh"`
	}
	return ""
}

func crop(img image.Image, box image.Rectangle) image.Image {
	out := image.NewRGBA(image.Rect(0, 0, box.Dx(), box.Dy()))
	draw.Draw(out, out.Bounds(), img, box.Min, draw.Src)
	return out
}

// panelBoxes finds the four panels of a drawn 2x2 grid. The gutter is the one
// band near the middle that no dark line crosses: a line through a panel always
// meets the panel's borders, however pale the scene is. A grid with no clear
// gutter is cut in half.
func panelBoxes(img image.Image) []image.Rectangle {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	cols, rows := make([]int, w), make([]int, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, _ := img.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			if (299*r+587*g+114*b)/1000>>8 < 128 {
				cols[x]++
				rows[y]++
			}
		}
	}
	left, right := gutter(cols, h)
	top, bottom := gutter(rows, w)
	edge := max(w/256, 1)
	at := func(x0, y0, x1, y1 int) image.Rectangle {
		return image.Rect(bounds.Min.X+x0, bounds.Min.Y+y0, bounds.Min.X+x1, bounds.Min.Y+y1)
	}
	return []image.Rectangle{
		at(edge, edge, left, top), at(right, edge, w-edge, top),
		at(edge, bottom, left, h-edge), at(right, bottom, w-edge, h-edge),
	}
}

// gutter returns where the first half ends and the second starts, from how many
// dark pixels each line of the given length has.
func gutter(dark []int, length int) (int, int) {
	n := len(dark)
	from, to := n*36/100, n*64/100
	lo, hi := 0, 0
	for i := from; i < to; i++ {
		if dark[i] > length/250 {
			continue
		}
		end := i
		for end < to && dark[end] <= length/250 {
			end++
		}
		// A band that runs out of the search is no gutter; of two, the one
		// nearer the middle is.
		if i > from && end < to && (hi == 0 || abs(i+end-n) < abs(lo+hi-n)) {
			lo, hi = i, end
		}
		i = end
	}
	if hi == 0 {
		return n / 2, n / 2
	}
	return lo, hi
}

func abs(n int) int { return max(n, -n) }

// --- charts --------------------------------------------------------------------

// Chart is one simple bar chart a piece carries: its numbers come from a
// public source and are checked like every fact.
type Chart struct {
	Title  string       `json:"title"`
	Unit   string       `json:"unit"`
	Points []ChartPoint `json:"points"`
	// Highlight is the number (from 1) of the bar the piece is about.
	Highlight int `json:"highlight"`
}

// ChartPoint is one bar.
type ChartPoint struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
}

func (c *Chart) words() []string {
	words := []string{c.Title, c.Unit}
	for _, point := range c.Points {
		words = append(words, point.Label)
	}
	return words
}

// letterChart draws the chart as an SVG, the pet beside its title.
func letterChart(ctx context.Context, chart Chart, pet, path string) error {
	n := len(chart.Points)
	if n < 2 || n > 12 {
		return fmt.Errorf("a chart has 2 to 12 bars, not %d", n)
	}
	most := 0.0
	for _, point := range chart.Points {
		if point.Value < 0 || math.IsNaN(point.Value) || math.IsInf(point.Value, 0) {
			return errors.New("a chart's bars cannot be negative")
		}
		most = max(most, point.Value)
	}
	if most == 0 {
		return errors.New("the chart has no numbers")
	}
	if err := checkFonts(ctx, chart.words()...); err != nil {
		return err
	}
	const width, height, margin = 1080.0, 1080.0, 64.0
	look, _ := petPortrait(pet)
	labels := 0.0
	for _, point := range chart.Points {
		labels = max(labels, textWidth(point.Label)*1.15) // no label may run off the edge
	}
	top := 300.0
	row := (height - top - margin) / float64(n)
	size := min(40, row*0.5, 330/max(labels, 1))
	if size < 22 {
		return errors.New("the chart's labels are too long to read on a phone")
	}
	left := margin + labels*size + 20
	room := width - left - margin - 190
	red := map[bool]string{true: "#D9412B", false: "#CDBFA9"}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 1080 1080" width="1080" height="1080"%s font-family="%s" fill="%s"><rect width="100%%" height="100%%" fill="%s"/>`,
		svgLang(chart.words()), letterFonts, letterInk, letterPaper)
	titleRoom := width - 2*margin
	if look != "" {
		titleRoom -= 210
		fmt.Fprintf(&b, `<image x="%.0f" y="50" width="200" height="200" xlink:href="data:image/png;base64,%s"/>`, width-margin-200, look)
	}
	fmt.Fprintf(&b, `<text x="%.0f" y="140" font-size="%.1f">%s</text>`, margin, fitFont(chart.Title, 56, titleRoom), html.EscapeString(chart.Title))
	if chart.Unit != "" {
		fmt.Fprintf(&b, `<text x="%.0f" y="200" font-size="%.1f" opacity="0.7">%s</text>`, margin, fitFont(chart.Unit, 32, titleRoom), html.EscapeString(chart.Unit))
	}
	for i, point := range chart.Points {
		y := top + row*float64(i)
		bar := row * 0.62
		long := max(point.Value/most*room, 3)
		middle := y + bar/2 + size*0.35
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" font-size="%.1f" text-anchor="end">%s</text>`, left-18, middle, size, html.EscapeString(point.Label))
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="6" fill="%s"/>`, left, y, long, bar, red[i+1 == chart.Highlight])
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" font-size="%.1f">%s</text>`, left+long+14, middle, size, plainNumber(point.Value))
	}
	b.WriteString(`</svg>`)
	return atomicfile.Write(path, []byte(b.String()), 0o600)
}

// plainNumber writes a value the way a person would: 2,020 or 3.5.
func plainNumber(v float64) string {
	text := strconv.FormatFloat(v, 'f', -1, 64)
	if v >= 100 {
		text = strconv.FormatFloat(math.Round(v), 'f', 0, 64)
	}
	whole, rest, _ := strings.Cut(text, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if rest != "" {
		return whole + "." + rest
	}
	return whole
}

// petPortrait is the pet on its own, as a base64 PNG.
func petPortrait(pet string) (string, error) {
	pet, _ = lookOf(pet)
	raw, err := petSheets.ReadFile("pets/" + pet + ".png")
	return base64.StdEncoding.EncodeToString(raw), err
}

// picturePath names a piece's finished picture source.
func picturePath(dir string, n int) string {
	return filepath.Join(dir, fmt.Sprintf("piece-%d.svg", n))
}
