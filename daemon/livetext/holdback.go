package livetext

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// HoldBack is how old streamed text must be before it shows. Claude keeps,
// when the person presses Esc, every word it received before the key and
// none after; the reply's connection closes right after the key, so text this
// old was received before it (9 of 9 interrupts measured, 12-03).
const HoldBack = 500 * time.Millisecond

// Shown is the part of a reply's streamed Markdown that may show before the
// reply is written: nothing that can still change once more text arrives.
// complete is a reply the model finished; all of it shows. Otherwise the text
// ends at the last sentence or line that is done, before any open code fence,
// any table the reply is still writing, any mermaid diagram (drawn only once
// final), and any inline construct still open on the last line.
func Shown(text string, complete bool) string {
	if complete {
		return text
	}
	cut := lastBoundary(text)
	cut = beforeOpenBlocks(text, cut)
	return strings.TrimRight(text[:cut], " \t\n")
}

var fenceLine = regexp.MustCompile("^ {0,3}(```+|~~~+)\\s*([A-Za-z0-9_+-]*)")

// lastBoundary is the end of the last finished line, or of the last finished
// sentence on the unfinished line when that line has no open inline construct
// before it.
func lastBoundary(text string) int {
	lineEnd := strings.LastIndexByte(text, '\n') + 1
	tail := text[lineEnd:]
	best := 0
	for i, r := range tail {
		size := utf8.RuneLen(r)
		end := i + size
		switch r {
		case '。', '！', '？', '；':
		case '.', '!', '?':
			// An ASCII stop ends a sentence only once the space after it came
			// ("3.14", "e.g." and a path go on).
			if end >= len(tail) || tail[end] != ' ' {
				continue
			}
		default:
			continue
		}
		if inlineClosed(tail[:end]) {
			best = end
		}
	}
	if best > 0 && !strings.HasPrefix(strings.TrimLeft(tail, " "), "|") && !fenceLine.MatchString(tail) {
		return lineEnd + best
	}
	return lineEnd
}

// inlineClosed reports a line prefix whose code spans, strong/emphasis runs
// and links are all closed, so it renders as it will once the line is done.
func inlineClosed(prefix string) bool {
	if strings.Count(prefix, "`")%2 != 0 {
		return false
	}
	plain := stripCodeSpans(prefix)
	if strings.Count(plain, "**")%2 != 0 || strings.Count(plain, "__")%2 != 0 {
		return false
	}
	single := strings.Count(strings.ReplaceAll(plain, "**", ""), "*")
	if single%2 != 0 {
		return false
	}
	if strings.Count(plain, "[") != strings.Count(plain, "]") {
		return false
	}
	if open := strings.LastIndex(plain, "]("); open >= 0 && !strings.Contains(plain[open:], ")") {
		return false
	}
	if strings.Count(plain, "<") != strings.Count(plain, ">") {
		return false
	}
	return true
}

func stripCodeSpans(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		if r == '`' {
			in = !in
			continue
		}
		if !in {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// beforeOpenBlocks moves cut back before a code fence that is still open at
// cut, a mermaid fence (open or closed), or a table whose last row reaches
// cut (a table shows once a line that is not a row follows it).
func beforeOpenBlocks(text string, cut int) int {
	lines := strings.SplitAfter(text[:cut], "\n")
	offset := 0
	fenceStart, fenceMark := -1, ""
	tableStart := -1
	for _, line := range lines {
		if line == "" {
			continue
		}
		body := strings.TrimRight(line, "\n")
		if fenceStart >= 0 {
			if m := fenceLine.FindStringSubmatch(body); m != nil && strings.HasPrefix(m[1], fenceMark) && strings.TrimSpace(body) == strings.TrimSpace(m[1]) {
				fenceStart, fenceMark = -1, ""
			}
			offset += len(line)
			continue
		}
		if m := fenceLine.FindStringSubmatch(body); m != nil {
			if strings.EqualFold(m[2], "mermaid") {
				return offset
			}
			fenceStart, fenceMark = offset, m[1]
			tableStart = -1
			offset += len(line)
			continue
		}
		if !strings.Contains(body, "|") {
			tableStart = -1
		} else if tableStart < 0 {
			tableStart = offset
		}
		offset += len(line)
	}
	if fenceStart >= 0 {
		return fenceStart
	}
	if tableStart >= 0 {
		return tableStart
	}
	return cut
}
