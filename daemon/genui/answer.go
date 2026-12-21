package genui

// The answer format (guide.md): a card written as the answer it is part of, not as a module. Markdown prose, markup
// (JSX of mewla/card's parts and NSH's) and <script> blocks, in the order they show; `{expr}` in prose is live. It has
// no imports and no export: answerModule turns it into the TSX module Build compiles, and while the agent is still
// writing it (partial) into the module of what has come so far, with the markup still open closed for it.

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type partKind int

const (
	partProse  partKind = iota
	partScript          // <script>…</script>: statements of the card's body
	partMarkup          // one JSX element
	partExpr            // a {expression} on lines of its own
)

type part struct {
	kind partKind
	text string
	line int // the source line it starts on, 1-based
}

// moduleMark is what a TSX module has and an answer never does: an import or a default export at a line's start.
var moduleMark = regexp.MustCompile(`(?m)^[ \t]*(?:export\s+default\b|import\s+(?:\{|\*|"|'|type\s|[A-Za-z_$][\w$]*\s*(?:,|\s+from\b)))`)

// isAnswer is whether a card's source is in the answer format rather than a TSX module.
func isAnswer(source string) bool { return !moduleMark.MatchString(source) }

// rawElements hold text, not markup: what is between their tags is kept as it is (HTML and its scripts and styles).
var rawElements = map[string]bool{"Html": true}

// wholeElements show only once whole: their children are a function (Each, If's else) or their content is raw.
var wholeElements = map[string]bool{"Each": true, "If": true, "Html": true, "Show": true, "For": true}

// answerParts reads an answer into its parts. With partial, the source is still being written: an unfinished
// <script>, start tag or expression ends the parts before it, and markup whose start tag is whole is closed where
// the source stops (closing lists, outermost first, what was open there). A finished answer with any of those is a
// *Problem.
func answerParts(src string, partial bool) ([]part, error) {
	var parts []part
	line := func(at int) int { return strings.Count(src[:at], "\n") + 1 }
	addProse := func(text string, at int) {
		if n := len(parts); n > 0 && parts[n-1].kind == partProse {
			parts[n-1].text += text
			return
		}
		parts = append(parts, part{kind: partProse, text: text, line: line(at)})
	}
	i := 0
	for i < len(src) {
		end := strings.IndexByte(src[i:], '\n')
		if end < 0 {
			end = len(src)
		} else {
			end += i + 1
		}
		lead := i
		for lead < end && (src[lead] == ' ' || src[lead] == '\t') {
			lead++
		}
		rest := src[lead:end]
		switch {
		case strings.HasPrefix(rest, "<script>") || strings.HasPrefix(rest, "<script "):
			open := strings.IndexByte(src[lead:], '>') + lead + 1
			close := strings.Index(src[open:], "</script>")
			if close < 0 {
				if partial {
					return parts, nil
				}
				return nil, &Problem{fmt.Sprintf("line %d: this <script> is never closed: end it with </script>", line(lead))}
			}
			parts = append(parts, part{kind: partScript, text: src[open : open+close], line: line(open)})
			i = skipLineEnd(src, open+close+len("</script>"))
		case len(rest) > 1 && rest[0] == '<' && (isUpper(rest[1]) || rest[1] == '>'):
			r := scanElement(src, lead)
			if r.invalid {
				addProse(src[i:end], i)
				i = end
				continue
			}
			if !r.whole {
				if !partial {
					return nil, &Problem{fmt.Sprintf("line %d: this <%s> is never closed", line(lead), elementName(src, lead))}
				}
				if text := closeOpen(src, lead, r); text != "" {
					parts = append(parts, part{kind: partMarkup, text: text, line: line(lead)})
				}
				return parts, nil
			}
			parts = append(parts, part{kind: partMarkup, text: src[lead:r.end], line: line(lead)})
			i = skipLineEnd(src, r.end)
		case strings.HasPrefix(rest, "{"):
			e, ok := scanBraces(src, lead)
			if !ok {
				if partial {
					return parts, nil
				}
				return nil, &Problem{fmt.Sprintf("line %d: this { is never closed", line(lead))}
			}
			parts = append(parts, part{kind: partExpr, text: src[lead:e], line: line(lead)})
			i = skipLineEnd(src, e)
		default:
			addProse(src[i:end], i)
			i = end
		}
	}
	return parts, nil
}

// skipLineEnd moves past the spaces and the one line break after a part; other text after it on its line is the
// next part.
func skipLineEnd(src string, at int) int {
	j := at
	for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r') {
		j++
	}
	if j < len(src) && src[j] == '\n' {
		return j + 1
	}
	if j == len(src) {
		return j
	}
	return at
}

func elementName(src string, at int) string {
	j := at + 1
	for j < len(src) && isNameChar(src[j]) {
		j++
	}
	if j == at+1 {
		return ""
	}
	return src[at+1 : j]
}

// closeOpen is the whole part of an unfinished element with its open elements closed. An open element that shows
// only once whole is left out with everything inside it.
func closeOpen(src string, start int, r scan) string {
	cut, open := r.cut, r.open
	for n, o := range open {
		if wholeElements[o.name] {
			cut, open = o.start, open[:n]
			break
		}
	}
	text := src[start:cut]
	// A partial text child: a lone "<" or "{" that has not begun its tag or expression stays out.
	text = strings.TrimRight(text, "<{")
	if len(open) == 0 {
		if cut == start {
			return ""
		}
		return text
	}
	var b strings.Builder
	b.WriteString(text)
	for k := len(open) - 1; k >= 0; k-- {
		b.WriteString("</" + open[k].name + ">")
	}
	return b.String()
}

type openTag struct {
	name  string
	start int
}

// scan is what scanElement found: a whole element (end just past it), one the source ends inside (cut: the source up
// to there is whole; open: the elements open there, outermost first) or no element at all (invalid: a "<" of text).
type scan struct {
	end     int
	whole   bool
	cut     int
	open    []openTag
	invalid bool
}

func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }
func isNameStart(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '$'
}
func isNameChar(c byte) bool {
	return isNameStart(c) || c >= '0' && c <= '9' || c == '.' || c == '-' || c == ':'
}
func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func skipSpace(s string, i int) int {
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	return i
}

// scanElement reads the JSX element at s[i] ('<').
func scanElement(s string, i int) scan {
	start := i
	i++
	j := i
	for j < len(s) && isNameChar(s[j]) {
		j++
	}
	name := s[i:j]
	if name == "" && (j >= len(s) || s[j] != '>') {
		if j >= len(s) {
			return scan{cut: start}
		}
		return scan{invalid: true}
	}
	i = j
	// The start tag.
	for {
		i = skipSpace(s, i)
		if i >= len(s) {
			return scan{cut: start}
		}
		switch {
		case strings.HasPrefix(s[i:], "/>"):
			return scan{end: i + 2, whole: true}
		case s[i] == '/':
			if i+1 >= len(s) {
				return scan{cut: start}
			}
			return scan{invalid: true}
		case s[i] == '>':
			i++
		case s[i] == '{':
			e, ok := scanBraces(s, i)
			if !ok {
				return scan{cut: start}
			}
			i = e
			continue
		case isNameStart(s[i]):
			for i < len(s) && isNameChar(s[i]) {
				i++
			}
			k := skipSpace(s, i)
			if k >= len(s) {
				return scan{cut: start}
			}
			if s[k] != '=' {
				continue
			}
			k = skipSpace(s, k+1)
			if k >= len(s) {
				return scan{cut: start}
			}
			switch s[k] {
			case '"', '\'':
				e := strings.IndexByte(s[k+1:], s[k])
				if e < 0 {
					return scan{cut: start}
				}
				i = k + 1 + e + 1
			case '{':
				e, ok := scanBraces(s, k)
				if !ok {
					return scan{cut: start}
				}
				i = e
			case '<':
				r := scanElement(s, k)
				if r.invalid {
					return scan{invalid: true}
				}
				if !r.whole {
					return scan{cut: start}
				}
				i = r.end
			default:
				return scan{invalid: true}
			}
			continue
		default:
			return scan{invalid: true}
		}
		break
	}
	self := openTag{name: name, start: start}
	if rawElements[name] {
		close := strings.Index(s[i:], "</"+name+">")
		if close < 0 {
			return scan{cut: start, open: nil}
		}
		return scan{end: i + close + len("</"+name+">"), whole: true}
	}
	// Its children.
	for {
		if i >= len(s) {
			return scan{cut: i, open: []openTag{self}}
		}
		switch {
		case strings.HasPrefix(s[i:], "</"):
			k := strings.IndexByte(s[i:], '>')
			if k < 0 {
				return scan{cut: i, open: []openTag{self}}
			}
			return scan{end: i + k + 1, whole: true}
		case s[i] == '<':
			if i+1 >= len(s) {
				return scan{cut: i, open: []openTag{self}}
			}
			if isNameStart(s[i+1]) || s[i+1] == '>' {
				r := scanElement(s, i)
				if r.invalid {
					i++
					continue
				}
				if !r.whole {
					return scan{cut: r.cut, open: append([]openTag{self}, r.open...)}
				}
				i = r.end
				continue
			}
			i++
		case s[i] == '{':
			e, ok := scanBraces(s, i)
			if !ok {
				return scan{cut: i, open: []openTag{self}}
			}
			i = e
		default:
			i++
		}
	}
}

// scanBraces reads the JavaScript expression in braces at s[i] ('{'), markup in it included, to just past its '}'.
func scanBraces(s string, i int) (int, bool) {
	depth := 0
	prev := byte('{')
	word := ""
	for i < len(s) {
		c := s[i]
		switch {
		case c == '{':
			depth++
			i++
			prev, word = c, ""
		case c == '}':
			depth--
			i++
			prev, word = c, ""
			if depth == 0 {
				return i, true
			}
		case c == '"' || c == '\'':
			e := strings.IndexByte(s[i+1:], c)
			for e >= 0 && escaped(s, i+1+e) {
				n := strings.IndexByte(s[i+1+e+1:], c)
				if n < 0 {
					e = -1
					break
				}
				e += n + 1
			}
			if e < 0 {
				return 0, false
			}
			i += e + 2
			prev, word = 'a', ""
		case c == '`':
			e, ok := skipTemplate(s, i)
			if !ok {
				return 0, false
			}
			i = e
			prev, word = 'a', ""
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			e := strings.IndexByte(s[i:], '\n')
			if e < 0 {
				return 0, false
			}
			i += e
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			e := strings.Index(s[i+2:], "*/")
			if e < 0 {
				return 0, false
			}
			i += e + 4
		case c == '/' && expressionStarts(prev, word):
			e, ok := skipRegex(s, i)
			if !ok {
				return 0, false
			}
			i = e
			prev, word = 'a', ""
		case c == '<' && expressionStarts(prev, word) && i+1 < len(s) && (isNameStart(s[i+1]) || s[i+1] == '>'):
			r := scanElement(s, i)
			if r.invalid {
				i++
				prev, word = c, ""
				continue
			}
			if !r.whole {
				return 0, false
			}
			i = r.end
			prev, word = 'a', ""
		case isNameStart(c):
			j := i
			for j < len(s) && (isNameStart(s[j]) || s[j] >= '0' && s[j] <= '9') {
				j++
			}
			word = s[i:j]
			prev = 'a'
			i = j
		case isSpace(c):
			i++
		default:
			prev, word = c, ""
			i++
		}
	}
	return 0, false
}

func escaped(s string, at int) bool {
	n := 0
	for k := at - 1; k >= 0 && s[k] == '\\'; k-- {
		n++
	}
	return n%2 == 1
}

// expressionStarts is whether an expression may start after prev (the last character that was not space) or word
// (the last word): there a "<" opens markup and a "/" a regular expression.
func expressionStarts(prev byte, word string) bool {
	switch word {
	case "return", "yield", "await", "typeof", "case", "do", "else", "in", "of", "new", "void", "delete", "throw":
		return true
	case "":
	default:
		return false
	}
	return strings.IndexByte("({[,;:=?&|!~+-*%^<>", prev) >= 0
}

func skipTemplate(s string, i int) (int, bool) {
	i++
	for i < len(s) {
		switch {
		case s[i] == '\\':
			i += 2
		case s[i] == '`':
			return i + 1, true
		case s[i] == '$' && i+1 < len(s) && s[i+1] == '{':
			e, ok := scanBraces(s, i+1)
			if !ok {
				return 0, false
			}
			i = e
		default:
			i++
		}
	}
	return 0, false
}

func skipRegex(s string, i int) (int, bool) {
	i++
	class := false
	for i < len(s) {
		switch s[i] {
		case '\\':
			i += 2
			continue
		case '[':
			class = true
		case ']':
			class = false
		case '\n':
			return 0, false
		case '/':
			if !class {
				i++
				for i < len(s) && isNameStart(s[i]) {
					i++
				}
				return i, true
			}
		}
		i++
	}
	return 0, false
}

// proseTemplate is a prose part as a template literal: its `{expr}` become `${expr}`; `\{` is a brace and Markdown's
// code spans are kept as written. With partial, an expression the source ends inside ends the prose before it.
func proseTemplate(text string, partial bool) (string, error) {
	var b strings.Builder
	b.WriteByte('`')
	lit := func(s string) {
		s = strings.ReplaceAll(s, "\\", "\\\\")
		s = strings.ReplaceAll(s, "`", "\\`")
		s = strings.ReplaceAll(s, "${", "\\${")
		b.WriteString(s)
	}
	i := 0
	for i < len(text) {
		c := text[i]
		switch {
		case c == '\\' && i+1 < len(text) && (text[i+1] == '{' || text[i+1] == '}'):
			lit(text[i+1 : i+2])
			i += 2
		case c == '`':
			run := 0
			for i+run < len(text) && text[i+run] == '`' {
				run++
			}
			fence := strings.Repeat("`", run)
			close := strings.Index(text[i+run:], fence)
			if close < 0 {
				lit(text[i:])
				i = len(text)
				continue
			}
			lit(text[i : i+run+close+run])
			i += run + close + run
		case c == '{':
			e, ok := scanBraces(text, i)
			if !ok {
				if partial {
					i = len(text)
					continue
				}
				return "", &Problem{"a { in the text is never closed: write \\{ for a brace"}
			}
			b.WriteString("${__mText(" + text[i+1:e-1] + ")}")
			i = e
		default:
			j := i
			for j < len(text) && text[j] != '\\' && text[j] != '`' && text[j] != '{' {
				j++
			}
			if j == i {
				j++
			}
			lit(text[i:j])
			i = j
		}
	}
	b.WriteByte('`')
	return b.String(), nil
}

// keyedState finds `const name = state(…)` and `= signal(…)` at a script's top level: their state is kept by name, so a
// value the person set survives each new version of the card while it streams and its reopening later.
var keyedState = regexp.MustCompile(`\b(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=;\n]+)?=\s*(state|signal)\s*(<[^()\n]*>)?\s*\(`)

func keyState(script string) string {
	top := topLevel(script)
	var b strings.Builder
	last := 0
	for _, m := range keyedState.FindAllStringSubmatchIndex(script, -1) {
		if !top(m[0]) {
			continue
		}
		if callArgs(script, m[1]-1) > 1 {
			continue // state("key", initial): already named
		}
		name := script[m[2]:m[3]]
		b.WriteString(script[last:m[4]])
		b.WriteString("state")
		b.WriteString(script[m[5]:m[1]])
		b.WriteString(strconv.Quote(name) + ", ")
		last = m[1]
	}
	b.WriteString(script[last:])
	return b.String()
}

// callArgs counts the arguments of the call whose "(" is at open (0 for none; an unfinished call counts what came).
func callArgs(script string, open int) int {
	depth, args, empty := 0, 1, true
	for i := open; i < len(script); i++ {
		c := script[i]
		switch c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				if empty {
					return 0
				}
				return args
			}
		case '"', '\'', '`':
			if c == '`' {
				if e, ok := skipTemplate(script, i); ok {
					i = e - 1
				}
			} else if e := strings.IndexByte(script[i+1:], c); e >= 0 {
				i += e + 1
			}
			empty = false
		case ',':
			if depth == 1 {
				args++
			}
		default:
			if !isSpace(c) {
				empty = false
			}
		}
	}
	return args
}

// topLevel is whether an offset of a script is outside every brace, paren and bracket.
func topLevel(script string) func(int) bool {
	depth := make([]int, len(script)+1)
	d := 0
	i := 0
	for i < len(script) {
		c := script[i]
		next := i + 1
		switch c {
		case '{', '(', '[':
			d++
		case '}', ')', ']':
			d--
		case '"', '\'':
			e := strings.IndexByte(script[i+1:], c)
			for e >= 0 && escaped(script, i+1+e) {
				n := strings.IndexByte(script[i+1+e+1:], c)
				if n < 0 {
					e = -1
					break
				}
				e += n + 1
			}
			if e >= 0 {
				next = i + e + 2
			}
		case '`':
			if e, ok := skipTemplate(script, i); ok {
				next = e
			}
		case '/':
			if i+1 < len(script) && script[i+1] == '/' {
				if e := strings.IndexByte(script[i:], '\n'); e >= 0 {
					next = i + e
				} else {
					next = len(script)
				}
			} else if i+1 < len(script) && script[i+1] == '*' {
				if e := strings.Index(script[i+2:], "*/"); e >= 0 {
					next = i + e + 4
				}
			}
		}
		for k := i; k < next && k < len(script); k++ {
			depth[k] = d
		}
		if c == '{' || c == '(' || c == '[' {
			depth[i] = d - 1
		}
		i = next
	}
	return func(at int) bool { return at < len(depth) && depth[at] == 0 }
}

// answerNames are what an answer may use without importing, by module. mewla/card's parts are named after what they
// are; NSH's own come under their names where mewla/card has none of the same name.
var answerNames = []struct {
	from  string
	names []string
}{
	{"nsh", []string{"View", "Canvas", "Scroll", "computed", "effect", "untracked", "batch"}},
	{"nsh/base", []string{"Switch", "NumberInput", "Select", "RadioGroup", "Radio", "Checkbox", "Tabs", "Tab", "Input", "TextView"}},
	{"nsh/base/plot", []string{"Plot", "Line", "Area", "Bar", "Dot", "Grid", "PlotAxis", "Rule"}},
	{"mewla/card", cardParts},
}

// answerModule is an answer as the TSX module Build compiles, and for each of the module's lines the answer's line it
// came from (0: a line of its own).
func answerModule(src string, partial bool) (string, []int, error) {
	// A first line `// Title` names the card; it is not prose.
	if first, rest, _ := strings.Cut(src, "\n"); strings.HasPrefix(strings.TrimSpace(first), "//") {
		src = "\n" + rest
	}
	parts, err := answerParts(src, partial)
	if err != nil {
		return "", nil, err
	}
	var b strings.Builder
	var lines []int
	emit := func(text string, from int) {
		for n, l := range strings.Split(text, "\n") {
			b.WriteString(l)
			b.WriteByte('\n')
			if from > 0 {
				lines = append(lines, from+n)
			} else {
				lines = append(lines, 0)
			}
		}
	}
	for _, group := range answerNames {
		emit(fmt.Sprintf("import { %s } from %q;", strings.Join(group.names, ", "), group.from), 0)
	}
	emit("export default function Card() {", 0)
	for _, p := range parts {
		if p.kind == partScript {
			emit(keyState(p.text), p.line)
			emit(";", 0)
		}
	}
	emit("return (<__Answer>", 0)
	for _, p := range parts {
		switch p.kind {
		case partProse:
			if strings.TrimSpace(p.text) == "" {
				continue
			}
			text, err := proseTemplate(strings.Trim(p.text, "\n"), partial)
			if err != nil {
				return "", nil, &Problem{fmt.Sprintf("line %d: %s", p.line, err.(*Problem).Message)}
			}
			emit("<__Prose text={"+text+"} />", p.line+leadingLines(p.text))
		case partMarkup:
			emit(htmlAsProp(p.text), p.line)
		case partExpr:
			emit(p.text, p.line)
		}
	}
	emit("</__Answer>);", 0)
	emit("}", 0)
	return b.String(), lines, nil
}

func leadingLines(text string) int {
	return len(text) - len(strings.TrimLeft(text, "\n"))
}

var htmlElement = regexp.MustCompile(`(?s)<Html\b([^>]*)>(.*?)</Html>`)

// htmlAsProp gives an <Html> element's raw content to it as its `html` prop: markup cannot hold it as children.
func htmlAsProp(markup string) string {
	return htmlElement.ReplaceAllStringFunc(markup, func(el string) string {
		m := htmlElement.FindStringSubmatch(el)
		attrs := strings.TrimSuffix(strings.TrimSpace(m[1]), "/")
		return "<Html " + attrs + " html={" + strconv.Quote(m[2]) + "} />"
	})
}

// moduleLine finds a place in the module in a compile error: `Card.tsx:L:C` (a refused prop) or `,-[L:C]` and the
// code frame's numbered lines (the compiler's).
var (
	moduleLine = regexp.MustCompile(`Card\.tsx:(\d+):(\d+)|-\[(\d+):(\d+)\]`)
	frameLine  = regexp.MustCompile(`(?m)^(\s*)(\d+)( \|)`)
)

// answerError words a compile error by the answer's lines.
func answerError(message string, lines []int) string {
	at := func(n int) int {
		if n >= 1 && n <= len(lines) {
			return lines[n-1]
		}
		return 0
	}
	message = moduleLine.ReplaceAllStringFunc(message, func(found string) string {
		m := moduleLine.FindStringSubmatch(found)
		l, c := m[1], m[2]
		if l == "" {
			l, c = m[3], m[4]
		}
		n, _ := strconv.Atoi(l)
		if line := at(n); line > 0 {
			return fmt.Sprintf("line %d:%s", line, c)
		}
		return "the card"
	})
	return frameLine.ReplaceAllStringFunc(message, func(found string) string {
		m := frameLine.FindStringSubmatch(found)
		n, _ := strconv.Atoi(m[2])
		line := at(n)
		if line == 0 {
			return m[1] + strings.Repeat(" ", len(m[2])) + m[3]
		}
		shown := strconv.Itoa(line)
		if pad := len(m[2]) - len(shown); pad > 0 {
			shown = strings.Repeat(" ", pad) + shown
		}
		return m[1] + shown + m[3]
	})
}

// answerTitle is an answer's name for the person: a first line `// Title`, else its first heading.
func answerTitle(src string) string {
	for _, l := range strings.Split(strings.TrimSpace(src), "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if strings.HasPrefix(l, "#") {
			title := strings.TrimSpace(strings.TrimLeft(l, "#"))
			if len(title) > 80 {
				title = title[:80]
			}
			return title
		}
		return ""
	}
	return ""
}

// Piece is one piece of an answer for a place that runs no card engine (a browser): its prose (live values shown as
// "…"), an <Html> part (its HTML and height), or a part of the app's that only an engine draws.
type Piece struct {
	Kind   string `json:"kind"` // prose, html, part
	Text   string `json:"text,omitempty"`
	HTML   string `json:"html,omitempty"`
	Height int    `json:"height,omitempty"`
}

var htmlHeight = regexp.MustCompile(`\bheight=\{?\s*["']?(\d{2,4})`)

// Pieces reads a finished answer into what a browser can show of it.
func Pieces(source string) ([]Piece, error) {
	source = strings.TrimSpace(source)
	if !isAnswer(source) {
		return nil, &Problem{"a module card has no pieces: it runs whole"}
	}
	if first, rest, _ := strings.Cut(source, "\n"); strings.HasPrefix(strings.TrimSpace(first), "//") {
		source = "\n" + rest
	}
	parts, err := answerParts(source, false)
	if err != nil {
		return nil, err
	}
	var out []Piece
	add := func(p Piece) {
		if n := len(out); n > 0 && p.Kind == "part" && out[n-1].Kind == "part" {
			return
		}
		out = append(out, p)
	}
	for _, p := range parts {
		switch p.kind {
		case partProse:
			if text := strings.TrimSpace(staticProse(p.text)); text != "" {
				add(Piece{Kind: "prose", Text: text})
			}
		case partMarkup:
			if m := htmlElement.FindStringSubmatch(p.text); m != nil && strings.HasPrefix(strings.TrimSpace(p.text), "<Html") {
				height := 240
				if h := htmlHeight.FindStringSubmatch(m[1]); h != nil {
					height, _ = strconv.Atoi(h[1])
				}
				add(Piece{Kind: "html", HTML: m[2], Height: min(max(height, 40), 2000)})
				continue
			}
			add(Piece{Kind: "part"})
		case partExpr:
			add(Piece{Kind: "part"})
		}
	}
	return out, nil
}

// staticProse is prose with its live values as "…" (escaped braces and code spans as written).
func staticProse(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); {
		switch c := text[i]; {
		case c == '\\' && i+1 < len(text) && (text[i+1] == '{' || text[i+1] == '}'):
			b.WriteByte(text[i+1])
			i += 2
		case c == '`':
			end := strings.IndexByte(text[i+1:], '`')
			if end < 0 {
				b.WriteString(text[i:])
				return b.String()
			}
			b.WriteString(text[i : i+end+2])
			i += end + 2
		case c == '{':
			if e, ok := scanBraces(text, i); ok {
				b.WriteString("…")
				i = e
				continue
			}
			b.WriteByte(c)
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}
