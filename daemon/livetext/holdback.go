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
// "~", "[" that has not started its text, a table whose delimiter row is not
// whole yet (its header line alone is a line of plain text for a frame), and
// a mermaid diagram (drawn only once final) with everything after it.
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
	return holdTable(text, plainSafeEnd(text, cut))
}

func plainSafeEnd(text string, cut int) int {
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

var (
	pipeLine     = regexp.MustCompile(`^ {0,3}\|`)
	delimiterRow = regexp.MustCompile(`^ {0,3}\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
)

// tableCells counts a table row's cells: its pipes (not an escaped one)
// outside the row's own first and last.
func tableCells(row string) int {
	inner := strings.TrimSpace(row)
	inner = strings.TrimPrefix(inner, "|")
	if strings.HasSuffix(inner, "|") && !strings.HasSuffix(inner, "\\|") {
		inner = inner[:len(inner)-1]
	}
	cells := 1
	for i := 0; i < len(inner); i++ {
		if inner[i] == '|' && (i == 0 || inner[i-1] != '\\') {
			cells++
		}
	}
	return cells
}

// holdTable keeps the end before a table's block of lines (every line
// starting with "|") until its second line is a whole delimiter row with as
// many cells as the header: drawn from the header alone, the table is a
// line of plain text first (Android, 12-04). A block inside a code fence is
// code and shows as it comes. It mirrors the app's reveal
// (client/core/timeline/reveal.ts holdTable).
func holdTable(text string, end int) int {
	last := end
	whole := end < len(text) && text[end] == '\n'
	if end > 0 && text[end-1] == '\n' {
		last = end - 1
		whole = true
	}
	lineStart := strings.LastIndexByte(text[:last], '\n') + 1
	if last <= lineStart || !pipeLine.MatchString(text[lineStart:last]) {
		return end
	}
	blockStart := lineStart
	for blockStart > 0 {
		before := strings.LastIndexByte(text[:blockStart-1], '\n') + 1
		if !pipeLine.MatchString(text[before : blockStart-1]) {
			break
		}
		blockStart = before
	}
	rows := strings.Split(text[blockStart:last], "\n")
	settled := len(rows) > 2 || (len(rows) == 2 && whole)
	if settled && delimiterRow.MatchString(rows[1]) && tableCells(rows[1]) == tableCells(rows[0]) {
		return end
	}
	if insideFence(text[:blockStart]) {
		return end
	}
	return len(strings.TrimRight(text[:blockStart], " \t\n"))
}

// insideFence is whether the text ends inside a code fence.
func insideFence(text string) bool {
	open := ""
	for _, line := range strings.Split(text, "\n") {
		m := fenceLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		mark := m[1]
		switch {
		case open == "":
			open = mark
		case mark[0] == open[0] && len(mark) >= len(open) && strings.TrimSpace(line) == mark:
			open = ""
		}
	}
	return open != ""
}
