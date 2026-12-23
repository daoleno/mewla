package comics

// What the picture model is told, and what it is shown: a script in the frame
// that was tried on 50 comics, and the cat's reference sheet. The whole page is
// drawn in one go, words included.

import (
	"embed"
	"fmt"
	"strings"
	"unicode"
)

//go:embed sheets/*.webp
var sheets embed.FS

// sheet is the reference picture of a cat the model is shown.
func sheet(pet string) ([]byte, error) { return sheets.ReadFile("sheets/" + Pet(pet) + ".webp") }

// looks is how a cat is drawn, and what it looks like.
type looks struct{ medium, look string }

var cats = map[string]looks{
	"p05": {
		medium: "drawn in rough wax crayon with a thick dark-brown brush outline on warm cream paper, like a page from a great children's picture book. Limited palette: cream, vermilion red, dark brown, plus two soft accent colours.",
		look:   "Cream-white, two short vermilion stripes on the forehead, two red whisker marks on each cheek, a few red stripes on the back, half-lidded dark eyes, a tiny unimpressed frown, one thick red-ringed tail. One single round lumpy mass with stubby legs growing out of the body, no joints.",
	},
	"p11": {
		medium: "drawn in soft graphite pencil and grey wash with a dark soft outline on warm white paper, like a tender picture book, with one single accent colour, brick red, used for the important thing.",
		look:   "A round grey tabby with darker stripes, white muzzle and chest, white paws, pink inner ears, very big glossy dark eyes, a ringed grey tail.",
	},
	"p12": {
		medium: "made as a cut-paper collage: layered matte craft paper with soft real shadows and slightly torn edges, on pale oatmeal paper. Palette: cream, charcoal, orange, plus one teal accent.",
		look:   "A cream calico with a charcoal patch over one ear, an orange patch over the other, charcoal and orange patches on its flanks, round black eyes, three whiskers a side, an orange tail with a cream tip.",
	},
	"p13": {
		medium: "drawn as crisp 16-bit pixel art with big square pixels, thick black pixel outlines, flat colours and no smoothing, like a scene from a beloved handheld game. Light warm-grey background, a small bright palette. The lettering is a clean pixel font.",
		look:   "A black-and-white tuxedo cat: black body, white muzzle, chest and paws, white tail tip, big round yellow eyes.",
	},
	"p14": {
		medium: "drawn entirely in blue ballpoint pen on off-white notebook paper without lines: fine hatching, sure loose strokes, a pale lilac-pink tint only on the cat, everything else plain blue ink, the way a gifted student doodles in a margin.",
		look:   "A hairless sphynx cat with enormous pointed ears, wrinkles on the forehead, big worried blue eyes, a round pear-shaped body and a thin tail.",
	},
	"p15": {
		medium: "printed as a two-colour risograph: only mustard yellow and deep navy blue plus their overprint on off-white paper, visible grain, slight misregistration, flat bold shapes.",
		look:   "A golden-yellow tabby with deep navy stripes, white muzzle and belly, big shiny navy eyes, a ringed tail.",
	},
}

// comicPrompt is the whole prompt of a comic.
func comicPrompt(pet string, s Script) string {
	cat := cats[Pet(pet)]
	captions := s.Captions()
	parts := []string{
		"A finished four-panel comic, " + cat.medium,
		catName + " is the star: exactly the cat on the reference sheet, the same character in every panel. " + cat.look + " Exactly one tail, two front paws and two back paws and never a fifth limb: a paw that holds, points or lifts is one of the two front paws, not an extra one. Its poses are pushed to a funny extreme with a bold clear silhouette; its face stays deadpan unless said. The reference sheet shows only the character: do not copy its layout or white background.",
		"LAYOUT: a strict grid of two columns and two rows of equal panels, read top-left, top-right, bottom-left, bottom-right, each with a drawn border, even plain gutters and an even plain margin all round. Under each panel, outside its border, a plain strip with that panel's caption, centred, on one line, large and easy to read on a phone. Nothing crosses a border.",
	}
	if len(s.Cast) > 0 {
		parts = append(parts, "PEOPLE (simple generic figures in the same hand, round plain faces with dot eyes; same look in every panel): "+strings.Join(s.Cast, " "))
	}
	if len(s.Things) > 0 {
		parts = append(parts, "THINGS (same look every time, blank, no writing): "+strings.Join(s.Things, " "))
	}
	places := [panelCount]string{"top-left", "top-right", "bottom-left", "bottom-right"}
	for i, panel := range s.Panels {
		parts = append(parts, fmt.Sprintf("PANEL %d (%s): %s", i+1, places[i], panel.Picture))
	}
	words := "in one clear even hand-lettered style that fits the drawing, spelled exactly."
	if strings.IndexFunc(strings.Join(captions, ""), func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0 {
		words = "all in Simplified Chinese, in one clear even hand-lettered style that fits the drawing, every character complete and correct."
	}
	under := make([]string, len(captions))
	for i, caption := range captions {
		under[i] = fmt.Sprintf("under panel %d: %s", i+1, caption)
	}
	parts = append(parts,
		"WORDS: "+words+" The captions, character for character, with exactly this punctuation, no quotation marks, nothing left out and nothing turned into a sign:\n"+strings.Join(under, "\n")+"\nThere is no other text, letter, number, sign, logo, signature or watermark anywhere in the picture.",
		"Big simple shapes, plenty of empty space, few details, the important thing in each panel large. Readable at a glance on a phone.",
	)
	return strings.Join(parts, "\n\n")
}

// panelRegion is one panel with its caption strip: the 2:3 shape the engine
// draws natively. The other three panels stay as they are.
func panelRegion(panel int) map[string]any {
	x, y := 0.0, 0.0
	if panel%2 == 0 {
		x = 0.5
	}
	if panel > 2 {
		y = 0.5
	}
	return map[string]any{"x": x, "y": y, "w": 0.5, "h": 0.5}
}

// captionPrompt is what the model is told to change the words under a panel.
func captionPrompt(text string) string {
	return "One panel of a comic with its caption strip under it. Redraw it exactly as it is, same framing, same figures, same lines and colours, and change only the words in the caption strip. They now read, on one line, centred, in the same hand lettering:\n\n" + text + "\n\nThose are all the words: nothing before or after them, no other text anywhere."
}
