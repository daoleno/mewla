package livetext

import (
	"regexp"
	"strings"
	"time"
)

// HoldBack is how old streamed text must be before it shows. Claude keeps,
// when the person presses Esc, every word it received before the key and
// none after; the reply's connection closes right after the key, so text this
// old was received before it (9 of 9 interrupts measured, 12-03).
const HoldBack = 500 * time.Millisecond

// Shown is the part of a reply's streamed Markdown that may show before the
// reply is written. complete is a reply the model finished; all of it shows.
// Otherwise all of it shows as it comes, word by word (the app draws open
// syntax as if closed and types the words out at the reply's pace), except
// where what shows would change shape once the next characters come: a last
// line that is only a block marker so far ("-", "1.", "#", "|---", "```": a
// paragraph above a lone "-" reads as a heading) or a code fence's line not
// yet whole, a run of "*", "_", "`",
// "~", "[" that has not started its text, and a mermaid diagram (drawn only
// once final) with everything after it.
func Shown(text string, complete bool) string {
	if complete {
		return text
	}
	cut := beforeMermaid(text)
	cut = safeEnd(text, cut)
	return strings.TrimRight(text[:cut], " \t\n")
}

var fenceLine = regexp.MustCompile("^ {0,3}(```+|~~~+)\\s*([A-Za-z0-9_+-]*)")

// markerOnly is a line that is only the start of a block marker so far.
var markerOnly = regexp.MustCompile("^[ \\t]*(?:[-*+>#|=_`~:]+|[0-9]+[.)]?)?[ \\t]*$")

// safeEnd moves cut back off a last line that is only a block marker and off
// a trailing run of inline openers, as the app's reveal does
// (client/core/timeline/reveal.ts safeRevealEnd).
func safeEnd(text string, cut int) int {
	lineStart := strings.LastIndexByte(text[:cut], '\n') + 1
	if markerOnly.MatchString(text[lineStart:cut]) || fenceLine.MatchString(text[lineStart:cut]) {
		// A fence's line shows once it is whole: "```m" may yet be "```mermaid".
		return lineStart
	}
	end := cut
	for end > lineStart && strings.IndexByte("*_`~[!\\<", text[end-1]) >= 0 {
		end--
	}
	if end < cut && markerOnly.MatchString(text[lineStart:end]) {
		return lineStart
	}
	return end
}

// beforeMermaid is where a mermaid fence starts (open or closed), or the
// text's end: a diagram is drawn only once the reply is final.
func beforeMermaid(text string) int {
	offset := 0
	fenceMark := ""
	for _, line := range strings.SplitAfter(text, "\n") {
		if line == "" {
			continue
		}
		body := strings.TrimRight(line, "\n")
		m := fenceLine.FindStringSubmatch(body)
		switch {
		case fenceMark != "":
			if m != nil && strings.HasPrefix(m[1], fenceMark) && strings.TrimSpace(body) == strings.TrimSpace(m[1]) {
				fenceMark = ""
			}
		case m != nil:
			if strings.EqualFold(m[2], "mermaid") {
				return offset
			}
			fenceMark = m[1]
		}
		offset += len(line)
	}
	return len(text)
}
