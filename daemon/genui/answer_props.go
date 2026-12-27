package genui

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// The props each of mewla/card's parts reads (shell.tsx). The compiler checks NSH's own components against their
// specs; a part takes any props in TypeScript, so a misspelt one (`<Stat lable>`) would do nothing and say nothing.
var partProps = map[string][]string{
	"Text":     {"size", "tone", "bold", "mono", "center", "lines"},
	"Heading":  {},
	"Box":      {"row"},
	"Row":      {},
	"Stack":    {},
	"Panel":    {},
	"Tiles":    {},
	"Divider":  {},
	"Badge":    {"tone"},
	"Stat":     {"label", "value", "delta", "note", "format"},
	"Progress": {"label", "value", "max"},
	"Chart":    {"data", "x", "y", "kind", "title", "names", "format", "xFormat", "pick", "height", "stacked"},
	"Table":    {"rows", "columns"},
	"Steps":    {"items", "done"},
	"Diff":     {"before", "after", "patch", "language", "split"},
	"Image":    {"query", "alt", "height", "fit"},
	"Gallery":  {"queries", "height", "width"},
	"Slider":   {"label", "accessibilityLabel", "value", "min", "max", "step", "format", "disabled", "onChange"},
	"Action":   {"kind", "selected", "send", "context", "disabled", "onPress"},
	"Button":   {"kind", "selected", "send", "context", "disabled", "onPress"},
	"Choice":   {"options", "value", "send", "context", "onChange"},
	"Toggle":   {"label", "value", "disabled", "onChange"},
	"Field":    {"label", "value", "placeholder", "number", "onChange"},
	"Html":     {"height"},
}

// Every part takes these as well.
var everyPartTakes = []string{"class", "style", "key", "ref", "children"}

var declaredName = regexp.MustCompile(`\b(?:function|const|let|var|class)\s+([A-Z][A-Za-z0-9_$]*)\b`)

// checkAnswerParts refuses, in an answer, a tag naming nothing (a part that does not exist would throw where the
// person sees it) and a prop a part does not take, each with the line it is on and what there is instead.
func checkAnswerParts(src string) error {
	known := map[string]bool{"If": true, "Each": true, "Show": true, "For": true}
	for _, group := range answerNames {
		for _, name := range group.names {
			known[name] = true
		}
	}
	for _, m := range declaredName.FindAllStringSubmatch(src, -1) {
		known[m[1]] = true
	}
	var problems []string
	for i := 0; i < len(src); i++ {
		if src[i] != '<' || i+1 >= len(src) || src[i+1] < 'A' || src[i+1] > 'Z' || (i > 0 && (isNameChar(src[i-1]) || src[i-1] == '`')) {
			continue
		}
		j := i + 1
		for j < len(src) && isNameChar(src[j]) {
			j++
		}
		name := src[i+1 : j]
		at := answerLine(src, i)
		if !known[name] {
			problems = append(problems, fmt.Sprintf("line %d: there is no part <%s>; the parts are %s", at, name, strings.Join(publicPartNames(), ", ")))
			continue
		}
		takes, isPart := partProps[name]
		if !isPart {
			continue
		}
		for _, prop := range tagProps(src, j) {
			if contains(takes, prop) || contains(everyPartTakes, prop) {
				continue
			}
			list := "only class and style"
			if len(takes) > 0 {
				list = strings.Join(takes, ", ") + ", and class and style"
			}
			problems = append(problems, fmt.Sprintf("line %d: <%s> has no prop `%s` (it would do nothing); it takes %s", at, name, prop, list))
		}
		if name == "Html" {
			// Its content is HTML, not parts.
			if end := strings.Index(src[j:], "</Html>"); end >= 0 {
				i = j + end
			}
		}
	}
	if len(problems) == 0 {
		return nil
	}
	if len(problems) > 6 {
		problems = append(problems[:6], fmt.Sprintf("and %d more", len(problems)-6))
	}
	return &Problem{strings.Join(problems, "\n")}
}

// tagProps are the names of the props in the start tag whose name ends at s[i].
func tagProps(s string, i int) []string {
	var names []string
	for i < len(s) {
		c := s[i]
		switch {
		case c == '>' || strings.HasPrefix(s[i:], "/>"):
			return names
		case c == '{':
			e, ok := scanBraces(s, i)
			if !ok {
				return names
			}
			i = e
		case c == '"' || c == '\'':
			e := strings.IndexByte(s[i+1:], c)
			if e < 0 {
				return names
			}
			i += e + 2
		case isNameStart(c):
			j := i
			for j < len(s) && (isNameChar(s[j]) || s[j] == '-') {
				j++
			}
			names = append(names, s[i:j])
			i = j
		default:
			i++
		}
	}
	return names
}

func answerLine(s string, at int) int {
	return strings.Count(s[:at], "\n") + 1
}

func publicPartNames() []string {
	var out []string
	for name := range partProps {
		if name != "Action" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
