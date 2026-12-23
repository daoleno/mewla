package comics

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"

	"golang.org/x/text/unicode/norm"
)

// Script is what an image service is told about a comic, and all it is told:
// generic people, plain things, four pictures and their captions. It is what
// the privacy gate (privacy.go) reads before every order.
type Script struct {
	Cast   []string `json:"cast"`
	Things []string `json:"things"`
	Panels []Panel  `json:"panels"`
}

// Panel is one of the four pictures and the words under it.
type Panel struct {
	Picture string `json:"picture"`
	Caption string `json:"caption"`
}

// The limits of a script. Lengths are counted in UTF-16 units; at all of them
// at once the prompt still fits the 8000 the drawing service takes.
const (
	panelCount    = 4
	maxCast       = 2
	maxThings     = 8
	maxCastRunes  = 240
	maxThingRunes = 320
	maxPicture    = 560
	maxCaption    = 48
	catName       = "THE CAT"
)

func (s Script) texts() []string {
	out := append(append([]string{}, s.Cast...), s.Things...)
	for _, panel := range s.Panels {
		out = append(out, panel.Picture, panel.Caption)
	}
	return out
}

// Captions are the comic's words, in reading order.
func (s Script) Captions() []string {
	out := make([]string, len(s.Panels))
	for i, panel := range s.Panels {
		out[i] = panel.Caption
	}
	return out
}

// tidy trims a script the way the drawing service reads it: no quotation marks
// round a caption (the image model draws them), no empty lines.
func (s *Script) tidy() {
	keep := func(lines []string) []string {
		out := []string{}
		for _, line := range lines {
			if line = oneLine(line); line != "" {
				out = append(out, line)
			}
		}
		return out
	}
	s.Cast, s.Things = keep(s.Cast), keep(s.Things)
	for i := range s.Panels {
		s.Panels[i].Picture = oneLine(s.Panels[i].Picture)
		s.Panels[i].Caption = tidyCaption(s.Panels[i].Caption)
	}
}

func tidyCaption(caption string) string {
	return strings.TrimSpace(strings.Trim(oneLine(caption), "“”\"「」『』"))
}

// oneLine joins a text's lines and drops what cannot be seen in it.
func oneLine(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, text)
	return strings.Join(strings.Fields(text), " ")
}

// never is what no line of a script holds, whatever the privacy gate spares: a
// link, an e-mail address, a handle, a number of three digits or more (a clock
// time is one), a line break or a hidden character.
var never = []struct {
	name string
	re   *regexp.Regexp
}{
	{"a link", regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://|\bwww\.`)},
	{"an e-mail address", regexp.MustCompile(`[^\s\p{Z}]@[^\s\p{Z}]+\.[^\s\p{Z}]`)},
	{"a handle", regexp.MustCompile(`(?:^|[\s\p{Z}])@\w`)},
	{"a number of three digits or more", regexp.MustCompile(`\p{Nd}(?:[\s\p{Z},.:/-]?\p{Nd}){2,}`)},
	{"a line break or a hidden character", regexp.MustCompile(`[\p{Cc}\p{Cf}]`)},
}

// forbidden names what a line holds that no comic is drawn with, or "".
func forbidden(line string) string {
	read := norm.NFKC.String(line)
	for _, shape := range never {
		if shape.re.MatchString(read) {
			return shape.name
		}
	}
	return ""
}

// problem says why a script cannot be drawn, or "" when it is a whole comic.
func (s Script) problem() string {
	long := func(name, text string, max int) string {
		if n := units(text); n > max {
			return fmt.Sprintf("%s is %d characters long; the limit is %d", name, n, max)
		}
		if holds := forbidden(text); holds != "" {
			return name + " holds " + holds
		}
		return ""
	}
	if len(s.Panels) != panelCount {
		return fmt.Sprintf("there are %d panels; a comic has exactly four", len(s.Panels))
	}
	if len(s.Cast) > maxCast {
		return "there are more than two people in the cast"
	}
	if len(s.Things) > maxThings {
		return "there are more than eight things"
	}
	for _, line := range s.Cast {
		if p := long("a cast line", line, maxCastRunes); p != "" {
			return p
		}
	}
	for _, line := range s.Things {
		if p := long("a thing", line, maxThingRunes); p != "" {
			return p
		}
	}
	cat := false
	for i, panel := range s.Panels {
		if panel.Picture == "" || panel.Caption == "" {
			return fmt.Sprintf("panel %d has no picture or no caption", i+1)
		}
		if p := long(fmt.Sprintf("the picture of panel %d", i+1), panel.Picture, maxPicture); p != "" {
			return p
		}
		if p := long(fmt.Sprintf("the caption of panel %d", i+1), panel.Caption, maxCaption); p != "" {
			return p
		}
		cat = cat || strings.Contains(panel.Picture, catName)
	}
	if !cat {
		return "no panel shows " + catName
	}
	return ""
}

// units is a text's length in UTF-16 units.
func units(text string) int { return len(utf16.Encode([]rune(text))) }
