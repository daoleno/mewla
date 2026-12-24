package brain

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/daoleno/mewla/daemon/asks"
)

// A Brain reply about several Works opens each part with a line holding that
// Work's link, and the chat draws the line as the Work's heading
// (client/core/timeline/workHeaders.ts). The computer cuts the reply at the
// same lines, so a Work takes only its own part: its page, the files and pages
// it shows, and every judge that reads what Brain said of it (owner 12-24: one
// reply put two films and a vendor's page on a phone build). The two rules are
// held to one set of cases, client/core/timeline/workHeaderCases.json.

// replyHeading is a line that heads a Work's part, or an ask block: the lines
// [from, to) it takes.
type replyHeading struct {
	workID   string
	from, to int
}

type replyCut struct {
	lines    []string
	headings []replyHeading
	// asks are the reply's ```mewla-ask blocks; workID is their work= word.
	asks []replyHeading
	// parts says the headings cut the reply. Links alone at its end, with the
	// reply above them and nothing under them, head no part: they name the
	// Works the whole reply is about.
	parts bool
}

var (
	replyFence   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})[ \\t]*([^`]*)$")
	replyATX     = regexp.MustCompile(`^ {0,3}#{1,6}([ \t]+|$)`)
	replyRule    = regexp.MustCompile(`^ {0,3}(([-*_])([ \t]*([-*_])){2,}|=+|-+)[ \t]*$`)
	replyMarker  = regexp.MustCompile(`^ {0,3}([-+*]|\d{1,9}[.)])([ \t]|$)`)
	replyComment = regexp.MustCompile(`^ {0,3}<!--.*-->[ \t]*$`)
	replyWorkID  = regexp.MustCompile(`^[0-9A-Za-z_.:-]+$`)
)

// cutReply finds a reply's Work headings and ask blocks. A heading is a link
// that opens a top-level paragraph or heading: never one in code, a quote, a
// list or table, or in the middle of a paragraph.
func cutReply(body string) replyCut {
	cut := replyCut{lines: strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")}
	fence, fenceAt := "", 0
	// open: the line above belongs to a block this line carries on.
	open, inList := false, false
	for i, line := range cut.lines {
		marks := replyFence.FindStringSubmatch(line)
		if fence != "" {
			if marks != nil && strings.TrimSpace(marks[2]) == "" && marks[1][0] == fence[0] && len(marks[1]) >= len(fence) {
				cut.noteAsk(fenceAt, i+1)
				fence, open = "", false
			}
			continue
		}
		if marks != nil {
			fence, fenceAt = marks[1], i
			inList = inList && strings.HasPrefix(line, "  ")
			continue
		}
		if strings.TrimSpace(line) == "" {
			open = false
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if inList && indent >= 2 {
			open = true
			continue
		}
		if replyATX.MatchString(line) {
			words := strings.TrimRight(strings.TrimRight(replyATX.ReplaceAllString(line, ""), " \t#"), " \t")
			if id, rest, ok := workHeading(words); ok && quiet(rest) {
				cut.headings = append(cut.headings, replyHeading{workID: id, from: i})
			}
			open, inList = false, false
			continue
		}
		if replyRule.MatchString(line) || replyComment.MatchString(line) {
			open = false
			continue
		}
		if replyMarker.MatchString(line) {
			open, inList = true, true
			continue
		}
		if open {
			continue
		}
		inList = false
		if indent >= 4 {
			continue
		}
		open = true
		if id, rest, ok := workHeading(strings.TrimLeft(line, " \t")); ok {
			if quiet(rest) {
				rest = ""
				if i+1 < len(cut.lines) && continuesParagraph(cut.lines[i+1]) {
					rest = cut.lines[i+1]
				}
			}
			if !carriesOn(rest) {
				cut.headings = append(cut.headings, replyHeading{workID: id, from: i})
			}
		}
	}
	if fence != "" {
		cut.noteAsk(fenceAt, len(cut.lines))
	}
	for index := range cut.headings {
		cut.headings[index].to = len(cut.lines)
		if index+1 < len(cut.headings) {
			cut.headings[index].to = cut.headings[index+1].from
		}
	}
	cut.parts = len(cut.headings) > 0 && (!cut.says(0, cut.headings[0].from) || slices.ContainsFunc(cut.headings, cut.saysUnder))
	return cut
}

// noteAsk keeps the block at [from, to) when it is an ask.
func (c *replyCut) noteAsk(from, to int) {
	for _, block := range asks.Blocks(strings.Join(c.lines[from:to], "\n")) {
		c.asks = append(c.asks, replyHeading{workID: block.WorkID, from: from, to: to})
	}
}

// says reports words of the reply's own in [from, to): not blank, not a rule,
// not an ask.
func (c replyCut) says(from, to int) bool {
	for i := from; i < to; i++ {
		if strings.TrimSpace(c.lines[i]) == "" || replyRule.MatchString(c.lines[i]) {
			continue
		}
		if !slices.ContainsFunc(c.asks, func(ask replyHeading) bool { return i >= ask.from && i < ask.to }) {
			return true
		}
	}
	return false
}

// saysUnder reports words under a heading, on its own line or below.
func (c replyCut) saysUnder(heading replyHeading) bool {
	line := replyATX.ReplaceAllString(c.lines[heading.from], "")
	if _, rest, ok := workHeading(strings.TrimLeft(line, " \t")); ok && !quiet(rest) && strings.Trim(rest, " \t#") != "" {
		return true
	}
	return c.says(heading.from+1, heading.to)
}

// quietRunes say nothing around a heading's link: blanks and the colon or dash
// that end a heading.
func quietRune(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(":：—–-·", r) }

func quiet(text string) bool { return strings.TrimLeftFunc(text, quietRune) == "" }

// continuesParagraph says line is more of the paragraph above it.
func continuesParagraph(line string) bool {
	trimmed := strings.TrimSpace(line)
	return trimmed != "" && !strings.HasPrefix(trimmed, ">") && !replyATX.MatchString(line) && !replyRule.MatchString(line) &&
		!replyMarker.MatchString(line) && !replyFence.MatchString(line)
}

// carriesOn says the words after a link go on with its sentence ("… is
// waiting"): the link is its subject, not its heading.
func carriesOn(rest string) bool {
	separated := strings.TrimLeftFunc(rest, unicode.IsSpace)
	if separated != "" && quietRune([]rune(separated)[0]) {
		return false
	}
	return separated != "" && (separated[0] >= 'a' && separated[0] <= 'z' || strings.ContainsRune(",.;'’)", []rune(separated)[0]))
}

// workHeading reads words that open with a Work's link, bold or italic around
// it fine, and returns the Work and what follows.
func workHeading(words string) (id, rest string, ok bool) {
	words = strings.TrimLeftFunc(words, quietRune)
	emphasis := ""
	for _, mark := range []string{"***", "___", "**", "__", "*", "_"} {
		if strings.HasPrefix(words, mark) {
			emphasis, words = mark, strings.TrimLeftFunc(words[len(mark):], quietRune)
			break
		}
	}
	if !strings.HasPrefix(words, "[") {
		return "", "", false
	}
	depth, end := 0, -1
	for i := 0; i < len(words) && end < 0; i++ {
		switch words[i] {
		case '\\':
			i++
		case '[':
			depth++
		case ']':
			if depth--; depth == 0 {
				end = i
			}
		}
	}
	if end < 0 || !strings.HasPrefix(words[end+1:], "(") {
		return "", "", false
	}
	address, rest, closed := strings.Cut(words[end+2:], ")")
	if !closed {
		return "", "", false
	}
	address, _, _ = strings.Cut(strings.TrimSpace(address), " ")
	address, found := strings.CutPrefix(strings.Trim(address, "<>"), "mewla://brain/work/")
	if !found {
		return "", "", false
	}
	id = strings.TrimSuffix(address, "/")
	if decoded, err := url.PathUnescape(id); err == nil {
		id = decoded
	}
	if !replyWorkID.MatchString(id) {
		return "", "", false
	}
	if emphasis != "" {
		rest, found = strings.CutPrefix(strings.TrimLeftFunc(rest, quietRune), emphasis)
		if !found {
			return "", "", false
		}
	}
	return id, rest, true
}

// render is the lines of the spans, without the asks that are another Work's.
func (c replyCut) render(spans []replyHeading, ours func(string) bool) string {
	sort := slices.Clone(spans)
	slices.SortFunc(sort, func(a, b replyHeading) int { return a.from - b.from })
	var blocks []string
	next := 0
	for _, span := range sort {
		var kept []string
		for i := max(span.from, next); i < span.to; i++ {
			if !slices.ContainsFunc(c.asks, func(ask replyHeading) bool {
				return i >= ask.from && i < ask.to && ask.workID != "" && !ours(ask.workID)
			}) {
				kept = append(kept, c.lines[i])
			}
		}
		next = max(next, span.to)
		if block := strings.TrimSpace(strings.Join(kept, "\n")); block != "" {
			blocks = append(blocks, block)
		}
	}
	return strings.Join(blocks, "\n\n")
}

// replyFor is what of a Brain reply counts for the Work ids name (it and the
// Works merged into it), false when none of it does. tied says the Host turn
// that wrote the reply is the Work's; named, when given, finds the Work named
// some other way than by a link (its title).
//
// A reply with parts gives a Work its own parts. One it heads no part for
// takes what stands before the first heading only when those words name it:
// the turn alone does not give it another Work's reply (most of what it gave
// was another matter). An ask tagged work=<id> counts for that Work wherever
// it stands, and for no other.
func replyFor(body string, ids map[string]bool, tied bool, named func(string) bool) (string, bool) {
	// Most replies name no id of this Work at all: not worth cutting.
	mayLink := false
	for id := range ids {
		mayLink = mayLink || strings.Contains(body, id[:min(8, len(id))])
	}
	if !mayLink && !tied && named == nil {
		return "", false
	}
	cut := cutReply(body)
	ours := func(linked string) bool {
		for id := range ids {
			if linksWork(linked, id) {
				return true
			}
		}
		return false
	}
	links := func(text string) bool {
		for _, match := range mewlaWorkLink.FindAllStringSubmatch(text, -1) {
			if ours(match[1]) {
				return true
			}
		}
		return false
	}
	names := func(text string) bool { return links(text) || (named != nil && named(text)) }
	var spans []replyHeading
	for _, ask := range cut.asks {
		if ask.workID != "" && ours(ask.workID) {
			spans = append(spans, ask)
		}
	}
	if !cut.parts {
		if tied || names(body) {
			spans = []replyHeading{{to: len(cut.lines)}}
		}
	} else {
		own := false
		for _, heading := range cut.headings {
			if ours(heading.workID) {
				spans, own = append(spans, heading), true
			}
		}
		if before := (replyHeading{to: cut.headings[0].from}); !own {
			if text := cut.render([]replyHeading{before}, ours); text != "" && names(text) {
				spans = append(spans, before)
			}
		}
	}
	text := cut.render(spans, ours)
	return text, text != ""
}
