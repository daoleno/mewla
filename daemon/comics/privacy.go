package comics

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// What a comic may carry out of this computer. A script is written by the
// person's own agent from a private moment, so before every order it is held
// against three lists that do not trust each other: what the writer says it
// took out, what a second reading of the moment found private, and shapes that
// need no reader (a date, a price, a long number, an address). One hit and
// nothing is sent.
//
// Everyday numbers stay, because they are often the joke: ten minutes, two in
// the morning, one more bowl.

// Kinds of private thing the second reading names.
const (
	kindPerson = "person"
)

// Private is one private thing in a moment: as it is written there, and how it
// would be written in English, because the drawing script is English.
type Private struct {
	Kind    string `json:"kind"`
	Written string `json:"written"`
	English string `json:"english,omitempty"`
}

const (
	numeral = `[零〇一二两三四五六七八九十廿卅百千万亿几\d]`
	digitZh = `[零〇一二三四五六七八九幺]`
)

var shapes = []struct {
	name string
	re   *regexp.Regexp
	// spare are matches that are everyday words after all.
	spare map[string]bool
}{
	{name: "a link", re: regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://|\bwww\.|\b[a-z0-9-]+\.(?:com|net|org|io|ai|dev|app|cn|me|co)\b`)},
	{name: "an address or a handle", re: regexp.MustCompile(`\S@\S|(?:^|\s)@\S`)},
	{name: "a long number", re: regexp.MustCompile(`\d(?:[\s,.:/()-]{0,2}\d){2,}`)},
	{name: "a long number", re: regexp.MustCompile(digitZh + `{4,}`), spare: map[string]bool{"一二三四": true, "五六七八": true, "一二三四五六七": true}},
	{name: "a long number", re: regexp.MustCompile(`(?i)(?:\b(?:zero|oh|one|two|three|four|five|six|seven|eight|nine)\b[\s,-]*){4,}`)},
	{name: "a large number", re: regexp.MustCompile(`[一二两三四五六七八九十几\d][百千万亿]`)},
	{name: "a large number", re: regexp.MustCompile(`(?i)\b(?:hundreds?|thousands?|millions?|billions?)\b`)},
	{name: "a price", re: regexp.MustCompile(`[$€£¥￥₩₹]|` + numeral + `+(?:块钱|块[一二两三四五六七八九\d]|元|美元|美金|欧元|日元|港币|人民币|毛钱|分钱|刀(?:$|[^一-龥]))`)},
	{name: "a price", re: regexp.MustCompile(`(?i)\b(?:usd|eur|gbp|cny|rmb|jpy|dollars?|euros?|yuan|bucks?|cents?|quid)\b`)},
	{name: "a date", re: regexp.MustCompile(numeral + `{1,3}月` + numeral + `{0,3}[日号]?|` + numeral + `{2,4}年` + numeral + `{1,3}月|(?:周年|生日|第)?` + numeral + `{1,3}号|[初廿]` + numeral + `(?:$|[^` + `次中期恋衷心步级` + `])`)},
	{name: "a date", re: regexp.MustCompile(`(?i)\b(?:january|february|april|june|july|august|september|october|november|december)\b|\b(?:jan|feb|mar|march|apr|may|jun|jul|aug|sept?|oct|nov|dec)\.?\s+\d|\b\d{1,2}(?:st|nd|rd|th)?\s+(?:of\s+)?(?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\b|\b\d{1,2}(?:st|nd|rd|th)\b|\b(?:twenty|thirty)[\s-](?:first|second|third|fourth|fifth|sixth|seventh|eighth|ninth)\b|\b\d{1,2}[/.-]\d{1,2}\b`)},
}

// everyday is a private-looking thing that may stay: a clock time (to the
// minute too) or a length of time in small round numbers, or who somebody is to the person.
var everyday = regexp.MustCompile(`^(?:凌晨|半夜|早上|上午|中午|下午|晚上|夜里)?[零一二两三四五六七八九十半几\d]{1,3}(?:点|点半|点钟|点前|点[零一二三四五六七八九十\d]{1,3}分?|点[一三]刻|分钟|秒|小时|个小时|天|晚|次|遍|个|分)$` +
	`|^(?:凌晨|半夜|早上|上午|中午|下午|晚上|夜里)?\d{1,2}:\d{2}$|(?i:^\d{1,2}:\d{2}\s?(?:am|pm)?$)` +
	`|(?i:^(?:\d{1,2}|one|two|three|four|five|six|seven|eight|nine|ten|half an?|an?)[\s-]?(?:am|pm|o'clock|minutes?|mins?|seconds?|hours?|days?|times?|more)(?: in the (?:morning|afternoon|evening))?$)`)

var roles = words("妈 妈妈 老妈 爸 爸爸 老爸 爷爷 奶奶 外婆 外公 姥姥 姥爷 哥哥 姐姐 弟弟 妹妹 老公 老婆 男友 女友 男朋友 女朋友 同事 老板 室友 邻居 朋友 老师 孩子 儿子 女儿 宝宝 猫 狗 我 你 他 她 " +
	"mom mum mother dad father grandma grandpa grandmother grandfather brother sister wife husband boyfriend girlfriend colleague coworker boss roommate neighbour neighbor friend teacher kid son daughter baby cat dog me you")

func words(list string) map[string]bool {
	out := map[string]bool{}
	for _, word := range strings.Fields(list) {
		out[word] = true
	}
	return out
}

// plain writes a text the way the gate reads it: full-width and styled
// characters as ordinary ones, nothing invisible.
func plain(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, norm.NFKC.String(text))
}

func han(text string) bool {
	return strings.IndexFunc(text, func(r rune) bool {
		return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
	}) >= 0
}

// letters keeps a text's letters and digits only, lower case, so spacing and
// punctuation hide nothing.
func letters(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, text)
}

func wordsOf(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// carries says whether text holds the name: anywhere in a script written
// without spaces, on word boundaries in one written with them.
func carries(text, name string) bool {
	want := letters(name)
	if want == "" {
		return false
	}
	if han(want) {
		return strings.Contains(letters(text), want)
	}
	tokens := wordsOf(strings.ToLower(text))
	for start := range tokens {
		built := ""
		for end := start; end < len(tokens) && len(built) < len(want); end++ {
			built += tokens[end]
			if built == want || built == want+"s" {
				return true
			}
		}
	}
	return false
}

// carriesPart says whether text holds one part of a person's name: a first or
// last name written with a capital, or a Chinese given name.
func carriesPart(text, name string) string {
	if runes := []rune(letters(name)); han(name) {
		if len(runes) == 3 || len(runes) == 4 {
			if given := string(runes[len(runes)-2:]); strings.Contains(letters(text), given) {
				return given
			}
		}
		return ""
	}
	parts := wordsOf(name)
	if len(parts) < 2 {
		return ""
	}
	for _, part := range parts {
		if len(part) < 2 || roles[strings.ToLower(part)] || !unicode.IsUpper([]rune(part)[0]) {
			continue
		}
		for _, token := range wordsOf(text) {
			// THE CAST'S tags are capitals: compare those too, but not a plain
			// lower-case word that happens to be spelled like a name.
			if strings.EqualFold(token, part) && unicode.IsUpper([]rune(token)[0]) {
				return part
			}
		}
	}
	return ""
}

func mayStay(written string) bool {
	written = strings.TrimSpace(plain(written))
	return roles[strings.ToLower(written)] || everyday.MatchString(written)
}

// Gate is what every text is held against before it leaves.
type Gate struct {
	// Private is what this moment holds that is private.
	Private []Private
	// Known checks a text for names this computer knows to be private (its
	// projects, accounts and computers) and for secrets; nil checks nothing more.
	Known func(text string) []string
}

// Hits is every private thing found in texts, in words the writer can act on.
// Empty means the texts may be sent.
func (g Gate) Hits(texts ...string) []string {
	var hits []string
	seen := map[string]bool{}
	add := func(hit string) {
		if !seen[hit] {
			seen[hit] = true
			hits = append(hits, hit)
		}
	}
	for _, raw := range texts {
		text := plain(raw)
		for _, shape := range shapes {
			for _, match := range shape.re.FindAllString(text, -1) {
				if match = strings.TrimSpace(match); !shape.spare[match] {
					add(shape.name + ": " + match)
				}
			}
		}
		for _, private := range g.Private {
			for _, name := range []string{private.Written, private.English} {
				name = strings.TrimSpace(plain(name))
				if len([]rune(letters(name))) < 2 || mayStay(name) {
					continue
				}
				if carries(text, name) {
					add(name)
				} else if private.Kind == kindPerson {
					if part := carriesPart(text, name); part != "" {
						add(part)
					}
				}
			}
		}
		if g.Known != nil {
			for _, known := range g.Known(text) {
				add(known)
			}
		}
	}
	return hits
}
