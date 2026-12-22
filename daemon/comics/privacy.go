package comics

import (
	"regexp"
	"slices"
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

// Kinds of private thing the second reading names. The writer says what it took
// out but not what it was: that is held to every kind's short forms.
const (
	kindPerson  = "person"
	kindCompany = "company"
	kindUnsaid  = "unsaid"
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
	month   = `(?:january|february|march|april|may|june|july|august|september|october|november|december|jan|feb|mar|apr|jun|jul|aug|sept?|oct|nov|dec)`
	ordinal = `(?:(?:twenty|thirty)[\s-])?(?:first|second|third|fourth|fifth|sixth|seventh|eighth|ninth|tenth|eleventh|twelfth|thirteenth|fourteenth|fifteenth|sixteenth|seventeenth|eighteenth|nineteenth|twentieth|thirtieth)`
)

// clock is a time of day in digits, and nothing beside it: it may stay, though
// it is a run of digits. 9:30:11 and 138:0013 are none.
var clock = regexp.MustCompile(`^(?:[01]?\d|2[0-3]):[0-5]\d$`)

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
	// 三十八块 and 88块 are a price whatever follows; 五块 only at the end of
	// what is said, because 五块饼干 are biscuits.
	{name: "a price", re: regexp.MustCompile(numeral + `{2,}块|[两三四五六七八九十\d]块(?:$|[^一-龥])`)},
	{name: "a price", re: regexp.MustCompile(`(?i)\d\s?[kw]\d?(?:$|[^a-z\d])|\d\s?(?:grand|kuai)\b`)},
	{name: "a price", re: regexp.MustCompile(`(?i)\b(?:usd|eur|gbp|cny|rmb|jpy|dollars?|euros?|yuan|bucks?|cents?|quid)\b`)},
	{name: "a date", re: regexp.MustCompile(numeral + `{1,3}月` + numeral + `{0,3}[日号]?|` + numeral + `{2,4}年` + numeral + `{1,3}月|(?:周年|生日|第)?` + numeral + `{1,3}号|[初廿]` + numeral + `(?:$|[^` + `次中期恋衷心步级` + `])`)},
	// 26年 and 二六年 are a year, 十年 is a long time; 二十四日 is a day, 三日 may be a while.
	{name: "a date", re: regexp.MustCompile(`(?:\d{2,4}|` + digitZh + `{2,4})年|(?:\d{1,2}|[二三]?十[一二三四五六七八九]?|廿[一二三四五六七八九]?)日|[腊正冬]月`)},
	{name: "a date", re: regexp.MustCompile(`(?i)\b(?:january|february|april|june|july|august|september|october|november|december)\b|\b` + month + `\.?\s+\d|\b\d{1,2}(?:st|nd|rd|th)?\s+(?:of\s+)?` + month + `\b|\b\d{1,2}(?:st|nd|rd|th)\b|\b(?:twenty|thirty)[\s-](?:first|second|third|fourth|fifth|sixth|seventh|eighth|ninth)\b|\b\d{1,2}[/.-]\d{1,2}\b`)},
	{name: "a date", re: regexp.MustCompile(`(?i)\b` + ordinal + `\s+of\s+` + month + `\b|\b` + month + `\s+the\s+` + ordinal + `\b`)},
}

// everyday is a private-looking thing that may stay: a clock time (to the
// minute too) or a length of time in small round numbers, or who somebody is to the person.
var everyday = regexp.MustCompile(`^(?:凌晨|半夜|早上|上午|中午|下午|晚上|夜里)?[零一二两三四五六七八九十半几\d]{1,3}(?:点|点半|点钟|点前|点[零一二三四五六七八九十\d]{1,3}分?|点[一三]刻|分钟|秒|小时|个小时|天|晚|次|遍|个|分)$` +
	`|^(?:凌晨|半夜|早上|上午|中午|下午|晚上|夜里)?\d{1,2}:\d{2}$|(?i:^\d{1,2}:\d{2}\s?(?:am|pm)?$)` +
	`|(?i:^(?:\d{1,2}|one|two|three|four|five|six|seven|eight|nine|ten|half an?|an?)[\s-]?(?:am|pm|o'clock|minutes?|mins?|seconds?|hours?|days?|times?|more)(?: in the (?:morning|afternoon|evening))?$)`)

var roles = words("妈 妈妈 老妈 爸 爸爸 老爸 爷爷 奶奶 外婆 外公 姥姥 姥爷 哥哥 姐姐 弟弟 妹妹 老公 老婆 男友 女友 男朋友 女朋友 同事 老板 室友 邻居 朋友 老师 孩子 儿子 女儿 宝宝 猫 狗 我 你 他 她 " +
	"mom mum mother dad father grandma grandpa grandmother grandfather brother sister wife husband boyfriend girlfriend colleague coworker boss roommate neighbour neighbor friend teacher kid son daughter baby cat dog me you mr mrs ms miss dr")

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
	return strings.IndexFunc(text, cjk) >= 0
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

// wordsOf are a text's words. A Latin word also ends where Chinese, Japanese or
// Korean begins (Kevin又迟到了), and accents make no difference.
func wordsOf(text string) []string {
	return strings.FieldsFunc(unaccent(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) || cjk(r)
	})
}

func cjk(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

func unaccent(text string) string {
	return norm.NFC.String(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, norm.NFD.String(text)))
}

// joined says whether some words of a text, run together, spell want, with or
// without an s; begins may refuse a word to start at.
func joined(words []string, want string, begins func(string) bool) bool {
	for start := range words {
		if begins != nil && !begins(words[start]) {
			continue
		}
		built := ""
		for end := start; end < len(words) && len(built) < len(want); end++ {
			built += strings.ToLower(words[end])
			if built == want || built == want+"s" {
				return true
			}
		}
	}
	return false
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
	want = letters(unaccent(name))
	if len(want) == 1 {
		return carriesInitial(text, want)
	}
	return joined(wordsOf(text), want, nil)
}

// carriesInitial says whether text calls somebody by one letter: K说他到了,
// "K: a tall colleague", "tell K". It counts as a capital on its own, or beside
// Chinese; not in "THE CAT'S", and an A or an I that may be the English word
// only where it cannot be one.
func carriesInitial(text, letter string) bool {
	runes := []rune(unaccent(text))
	latin := func(r rune) bool { return (unicode.IsLetter(r) || unicode.IsDigit(r)) && !cjk(r) }
	at := func(i int) rune {
		if i < 0 || i >= len(runes) {
			return 0
		}
		return runes[i]
	}
	for i, r := range runes {
		if strings.ToLower(string(r)) != letter || latin(at(i-1)) || latin(at(i+1)) || strings.ContainsRune("'’", at(i-1)) {
			continue
		}
		if cjk(at(i-1)) || cjk(at(i+1)) || at(i+1) == ':' {
			return true
		}
		if !unicode.IsUpper(r) {
			continue
		}
		switch letter {
		case "a":
			// "gives A the box": an article is no capital after a word.
			if at(i-1) != ' ' || !unicode.IsLower(at(i-2)) {
				continue
			}
		case "i":
			continue
		}
		return true
	}
	return false
}

// Words a company's name may end in or be made up with, which name no company.
var (
	generalZh = strings.Fields("股份有限公司 有限责任公司 有限公司 分公司 公司 集团 科技 网络 信息 技术 软件 传媒 文化 教育 国际 工作室 事务所 咖啡馆 咖啡店 咖啡 便利店 超市 餐厅 饭店 酒店 银行 医院 大学 学院 中学 小学 幼儿园 书店 商店 商场 广场 公寓 小区")
	generalEn = words("the and of for a an tech technology technologies lab labs inc co corp corporation company ltd llc limited group holdings studio studios software systems media coffee cafe bank school university college hospital hotel store shop market restaurant")
)

// carriesPart says whether text holds a short form of a name: a person's first
// or last name written with a capital, a Chinese given name, or what a company
// is called without its Tech, 科技 or 有限公司.
func carriesPart(text, name, kind string) string {
	person, company := kind != kindCompany, kind != kindPerson
	if han(name) {
		bare := letters(text)
		var short []string
		runes := []rune(letters(name))
		if person && (len(runes) == 3 || len(runes) == 4) {
			// Of a name nobody said the kind of, 公寓 and 科技 tell nothing.
			if given := string(runes[len(runes)-2:]); kind == kindPerson || !slices.Contains(generalZh, given) {
				short = append(short, given)
			}
		}
		if company {
			head := string(runes)
			for cut := true; cut; {
				cut = false
				for _, word := range generalZh {
					if rest, ok := strings.CutSuffix(head, word); ok && len([]rune(rest)) >= 2 {
						head, cut = rest, true
						break
					}
				}
			}
			if head != string(runes) {
				short = append(short, head)
			} else if len(runes) == 4 {
				short = append(short, string(runes[:2]))
			}
		}
		for _, part := range short {
			if !mayStay(part) && strings.Contains(bare, part) {
				return part
			}
		}
		// Amy姐 is also Amy.
		for _, part := range wordsOf(name) {
			if len(part) > 1 && strings.IndexFunc(part, unicode.IsLetter) >= 0 && !mayStay(part) && carries(text, part) {
				return part
			}
		}
		return ""
	}
	parts := wordsOf(name)
	if len(parts) < 2 {
		return ""
	}
	// THE CAST'S tags are capitals: compare those too, but not a plain
	// lower-case word that happens to be spelled like a name.
	capital := func(word string) bool { return unicode.IsUpper([]rune(word)[0]) }
	said := wordsOf(text)
	for _, part := range parts {
		low := strings.ToLower(part)
		if len(part) < 2 || roles[low] || !capital(part) || company && generalEn[low] {
			continue
		}
		if joined(said, low, capital) {
			return part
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
				if match = strings.TrimSpace(match); !shape.spare[match] && !clock.MatchString(match) {
					add(shape.name + ": " + match)
				}
			}
		}
		for _, private := range g.Private {
			for _, name := range []string{private.Written, private.English} {
				name = strings.TrimSpace(plain(name))
				bare := []rune(letters(name))
				if len(bare) == 0 || mayStay(name) || len(bare) == 1 && (private.Kind != kindPerson && private.Kind != kindUnsaid || !unicode.IsLetter(bare[0])) {
					continue
				}
				if carries(text, name) {
					add(name)
				} else if private.Kind == kindPerson || private.Kind == kindCompany || private.Kind == kindUnsaid {
					if part := carriesPart(text, name, private.Kind); part != "" {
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
