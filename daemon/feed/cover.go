package feed

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Cover is the words a card without a picture shows large in the app's own
// designs: the round writes them with the card, the app draws them.
type Cover struct {
	// Lines are the hook, broken where its meaning breaks.
	Lines []string `json:"lines"`
	// Stress is the word or two of one line that carry it; empty: none.
	Stress string `json:"stress,omitempty"`
	Emoji  string `json:"emoji,omitempty"`
	// Subject chooses the design and its colours.
	Subject string `json:"subject,omitempty"`
}

var coverSubjects = []string{"money", "tech", "science", "play", "read", "stage", "film", "art", "place", "life"}

const (
	coverLines = 4
	// coverWide is the longest line in letters, a Chinese character counting two.
	coverWide = 22
)

// fit is the cover as it can be drawn, nil when its words cannot: the app then
// makes one of the headline.
func (c Cover) fit() *Cover {
	out := Cover{Subject: c.Subject}
	for _, line := range c.Lines {
		if line = tidy(line); line == "" {
			continue
		}
		wide := 0
		for _, r := range line {
			if wide++; r >= 0x1100 {
				wide++
			}
		}
		if wide > coverWide {
			return nil
		}
		out.Lines = append(out.Lines, line)
	}
	if len(out.Lines) == 0 || len(out.Lines) > coverLines {
		return nil
	}
	if stress := tidy(c.Stress); stress != "" && slices.ContainsFunc(out.Lines, func(line string) bool { return strings.Contains(line, stress) }) {
		out.Stress = stress
	}
	if !slices.Contains(coverSubjects, out.Subject) {
		out.Subject = ""
	}
	if one := strings.TrimSpace(c.Emoji); emoji(one) {
		out.Emoji = one
	}
	return &out
}

// emoji says whether a text is one emoji, not words or several.
func emoji(text string) bool {
	if text == "" || utf8.RuneCountInString(text) > 8 {
		return false
	}
	drawn, joined := 0, false
	for _, r := range text {
		switch {
		case r == 0x200d:
			joined = true
			continue
		case r == 0xfe0f, r >= 0x1f3fb && r <= 0x1f3ff:
			continue
		case unicode.Is(unicode.So, r):
			if !joined {
				drawn++
			}
		default:
			return false
		}
		joined = false
	}
	return drawn == 1
}
