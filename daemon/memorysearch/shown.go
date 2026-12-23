package memorysearch

import (
	"regexp"
	"strings"

	"github.com/daoleno/mewla/daemon/asks"
)

// Shown is the text of an indexed message as the app draws it, which Find
// matches and cuts its snippets from. The person's own message is drawn as
// typed. Brain's replies and Work rows are Markdown: they lose their marks
// (emphasis, headings, code ticks and fences, quote marks, table pipes), and a
// link shows only its words, never its address or a Work's id. A list keeps
// its numbers, and a bullet is "•", as the thread draws them. This follows the
// app's "Copy message" text (client/core/timeline/messageCopy.ts), except that
// Copy also keeps a link's address.
func Shown(who, body string) string {
	if who != WhoBrain && who != WhoWork {
		return body
	}
	return markdownShown(asks.Readable(body))
}

var (
	fenceOpen     = regexp.MustCompile("^( {0,3})(`{3,}|~{3,})")
	ruleLine      = regexp.MustCompile(`^ {0,3}(?:(?:-[ ]*){3,}|(?:\*[ ]*){3,}|(?:_[ ]*){3,}|=+ *)$`)
	quoteMark     = regexp.MustCompile(`^ {0,3}(?:> ?)+`)
	headingMark   = regexp.MustCompile(`^ {0,3}#{1,6}(?:\s+|$)`)
	headingClose  = regexp.MustCompile(`\s+#+\s*$`)
	listMark      = regexp.MustCompile(`^(\s*)([-*+]|\d{1,9}[.)])\s+(\[[ xX]\]\s+)?`)
	listNumbered  = regexp.MustCompile(`\d`)
	tablePiped    = regexp.MustCompile(`^ {0,3}\|.*\|\s*$`)
	tableLead     = regexp.MustCompile(`^ {0,3}\S`)
	tableListLike = regexp.MustCompile(`^ {0,3}(?:[-*+]|\d+[.)])\s`)
	tableDelim    = regexp.MustCompile(`^ {0,3}\|?\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?\s*$`)
	escapedMark   = regexp.MustCompile("\\\\([\\\\`*_{}\\[\\]()#+\\-.!|>~<])")
	imageMark     = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	linkMark      = regexp.MustCompile(`\[([^\]]+)\]\(\s*<?[^)\s>]*>?(?:\s+"[^"]*")?\s*\)`)
	autoLink      = regexp.MustCompile(`<((?:https?|mailto):[^>\s]+)>`)
	strongMarks   = []*regexp.Regexp{
		regexp.MustCompile(`\*\*(\S|\S[\s\S]*?\S)\*\*`),
		regexp.MustCompile(`__(\S|\S[\s\S]*?\S)__`),
		regexp.MustCompile(`~~(\S|\S[\s\S]*?\S)~~`),
	}
	// Italic: a mark against a word on each side ("*so*", "_so_"), never one
	// inside a word (snake_case) or alone. The character after it is matched
	// and given back (RE2 has no lookahead).
	italicMark = regexp.MustCompile(`(^|[^\w*])[*_](\S|\S[^*_\n]*?\S)[*_]($|[^\w*])`)
)

// escapedBase is where an escaped ASCII mark waits (a private-use character)
// while the marks are taken out.
const escapedBase = 0xE000

func markdownShown(body string) string {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n"), "\n")
	out := make([]string, 0, len(lines))
	fenceMark, fenceIndent := "", 0
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if fenceMark != "" {
			if closesFence(line, fenceMark) {
				fenceMark = ""
				continue
			}
			out = append(out, trimIndent(line, fenceIndent))
			continue
		}
		if m := fenceOpen.FindStringSubmatch(line); m != nil {
			fenceMark, fenceIndent = m[2], len(m[1])
			continue
		}
		if isTableRow(line) && i+1 < len(lines) && isTableDelimiter(lines[i+1]) {
			out = append(out, strings.Join(tableCells(line), "\t"))
			i++
			for i+1 < len(lines) && isTableRow(lines[i+1]) {
				i++
				out = append(out, strings.Join(tableCells(lines[i]), "\t"))
			}
			continue
		}
		if ruleLine.MatchString(line) {
			continue
		}
		out = append(out, blockLine(line))
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func closesFence(line, mark string) bool {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 {
		return false
	}
	run := strings.TrimLeft(trimmed, mark[:1])
	return len(trimmed)-len(run) >= len(mark) && strings.TrimSpace(run) == ""
}

func trimIndent(line string, indent int) string {
	for n := 0; n < indent && strings.HasPrefix(line, " "); n++ {
		line = line[1:]
	}
	return line
}

// blockLine is one line of a block: its heading, quote and list marks made
// plain, then its inline marks.
func blockLine(line string) string {
	rest := line
	if m := quoteMark.FindString(rest); m != "" {
		rest = rest[len(m):]
	}
	if m := headingMark.FindString(rest); m != "" {
		return inlineShown(headingClose.ReplaceAllString(rest[len(m):], ""))
	}
	lead := ""
	if m := listMark.FindStringSubmatch(rest); m != nil {
		indent, marker, task := m[1], m[2], strings.TrimSpace(m[3])
		shown := "•"
		switch {
		case task == "[ ]":
			shown = "☐"
		case task != "":
			shown = "☑"
		case listNumbered.MatchString(marker):
			shown = strings.Replace(marker, ")", ".", 1)
		}
		lead = indent + shown + " "
		rest = rest[len(m[0]):]
	}
	return lead + inlineShown(rest)
}

// inlineShown is a line's inline Markdown made plain; code spans keep their
// text as written.
func inlineShown(text string) string {
	var out strings.Builder
	at := 0
	for at < len(text) {
		open := strings.IndexByte(text[at:], '`')
		if open < 0 {
			break
		}
		open += at
		n := tickRun(text, open)
		end := closingTicks(text, open+n, n)
		if end < 0 {
			// No closing run: the ticks are text.
			out.WriteString(proseShown(text[at : open+n]))
			at = open + n
			continue
		}
		out.WriteString(proseShown(text[at:open]))
		inner := text[open+n : end]
		if len(inner) > 2 && inner[0] == ' ' && inner[len(inner)-1] == ' ' && strings.TrimSpace(inner) != "" {
			inner = inner[1 : len(inner)-1]
		}
		out.WriteString(inner)
		at = end + n
	}
	out.WriteString(proseShown(text[at:]))
	return out.String()
}

func tickRun(text string, at int) int {
	n := 0
	for at+n < len(text) && text[at+n] == '`' {
		n++
	}
	return n
}

// closingTicks finds the next run of exactly n backticks at or after from.
func closingTicks(text string, from, n int) int {
	for at := from; at < len(text); {
		i := strings.IndexByte(text[at:], '`')
		if i < 0 {
			return -1
		}
		i += at
		run := tickRun(text, i)
		if run == n && i > from {
			return i
		}
		at = i + run
	}
	return -1
}

// proseShown is text outside code spans: pictures, links, emphasis and escapes
// made plain. A link is its words only.
func proseShown(text string) string {
	text = escapedMark.ReplaceAllStringFunc(text, func(m string) string {
		return string(rune(escapedBase + int(m[1])))
	})
	text = imageMark.ReplaceAllString(text, "$1")
	text = linkMark.ReplaceAllString(text, "$1")
	text = autoLink.ReplaceAllString(text, "$1")
	for _, mark := range strongMarks {
		text = mark.ReplaceAllString(text, "$1")
	}
	// Twice: one pass takes the character after a mark, which may open the next.
	for range 2 {
		text = italicMark.ReplaceAllString(text, "$1$2$3")
	}
	return strings.Map(func(r rune) rune {
		if r >= escapedBase && r < escapedBase+0x80 {
			return r - escapedBase
		}
		return r
	}, text)
}

func isTableRow(line string) bool {
	if tablePiped.MatchString(line) {
		return true
	}
	return strings.Contains(line, "|") && tableLead.MatchString(line) && len(tableCells(line)) > 1 && !tableListLike.MatchString(line)
}

func isTableDelimiter(line string) bool {
	return strings.Contains(line, "-") && tableDelim.MatchString(line)
}

// tableCells splits a row at its unescaped pipes outside code, outer ones
// dropped, each cell made plain.
func tableCells(line string) []string {
	row := strings.TrimSpace(line)
	row = strings.TrimPrefix(row, "|")
	if strings.HasSuffix(row, "|") && !strings.HasSuffix(row, `\|`) {
		row = row[:len(row)-1]
	}
	var cells []string
	var cell strings.Builder
	inCode := false
	for i := 0; i < len(row); i++ {
		c := row[i]
		if c == '`' {
			inCode = !inCode
		}
		if c == '\\' && i+1 < len(row) && row[i+1] == '|' {
			cell.WriteByte('|')
			i++
			continue
		}
		if c == '|' && !inCode {
			cells = append(cells, cell.String())
			cell.Reset()
			continue
		}
		cell.WriteByte(c)
	}
	cells = append(cells, cell.String())
	for i, c := range cells {
		cells[i] = inlineShown(strings.TrimSpace(c))
	}
	return cells
}
