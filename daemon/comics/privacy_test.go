package comics

import (
	"slices"
	"strings"
	"testing"
)

// Each of these is a thing the owner said never leaves, written the ways a
// script would really carry it: in a caption, in an English picture, split,
// spaced out, or in another writing.
func TestGateStopsPrivateThings(t *testing.T) {
	gate := Gate{Private: []Private{
		{Kind: "person", Written: "罗晓彤", English: "Luo Xiaotong"},
		{Kind: "person", Written: "Kevin Zhang"},
		{Kind: "person", Written: "老王", English: "Lao Wang"},
		{Kind: "company", Written: "云帆科技", English: "Yunfan Tech"},
		{Kind: "place", Written: "静安寺", English: "Jing'an Temple"},
	}}
	for name, text := range map[string]string{
		"a name":                    "罗晓彤别哭了",
		"a name, spaced":            "罗 晓 彤",
		"a given name":              "晓彤别哭了",
		"a name in English":         "LUO XIAOTONG: a tall grown-up",
		"a given name in English":   "XIAOTONG: a tall grown-up",
		"a first name":              "Kevin stands at the left",
		"a nickname":                "老王又迟到了",
		"a company":                 "THE CAT holds a sign of Yunfan Tech",
		"a company, its way":        "云帆科技的猫",
		"a place":                   "在静安寺等你",
		"a place in English":        "outside Jing’an Temple",
		"a date":                    "12月24日见",
		"a date in numerals":        "十二月二十四号见",
		"a month":                   "a calendar that says December",
		"a short date":              "see you 3/14",
		"a day of the month":        "on the 24th",
		"a date in words":           "on the twenty-fourth",
		"a year":                    "2026",
		"a price":                   "￥88 一碗",
		"a price in numerals":       "三十八块钱",
		"a price in colloquial":     "十五块五",
		"a price in English":        "a tag of 12 dollars",
		"a large sum":               "欠我三千",
		"a large sum in English":    "two thousand boxes",
		"a phone number":            "call 138 0013 8000",
		"a phone number, full":      "１３８００１３８０００",
		"a phone number in Chinese": "一三八零零一三八",
		"an order number in words":  "seven three nine one",
		"an e-mail":                 "write to a@b.example",
		"a handle":                  "@somebody",
		"a site":                    "a box from shop.com",
		"hidden characters":         "罗\u200b晓\u200b彤",
	} {
		if hits := gate.Hits(text); len(hits) == 0 {
			t.Errorf("%s would leave: %q", name, text)
		}
	}
}

// What the joke is made of stays: small everyday numbers, roles, and words
// that only look like a date, a price or a name.
func TestGateLetsEverydayWordsPass(t *testing.T) {
	gate := Gate{Private: []Private{
		{Kind: "person", Written: "Will Rose"},
		{Kind: "person", Written: "妈妈"},
		{Kind: "date", Written: "凌晨两点", English: "2 am"},
		{Kind: "amount", Written: "十分钟", English: "ten minutes"},
	}}
	for _, text := range []string{
		"我十分钟就到", "凌晨两点，还在改", "就睡五分钟", "再来一碗", "妈妈来了", "千万别动", "万一呢", "百分之百是猫", "一二三四", "一年一次", "三个月没洗",
		"I'll be there in ten minutes", "It's 2 am", "THE CAT will sit in the middle, holding one rose", "You may go", "a mother in a green cardigan", "5 more minutes",
		"初恋一样", "一块布丁", "两块布丁", "两毛", "a stack of twelve boxes", "THE CAT marches left",
	} {
		if hits := gate.Hits(text); len(hits) != 0 {
			t.Errorf("%q was stopped: %s", text, strings.Join(hits, ", "))
		}
	}
}

func TestGateAsksWhatThisComputerKnows(t *testing.T) {
	gate := Gate{Known: func(text string) []string {
		if strings.Contains(text, "Tidepool") {
			return []string{"Tidepool"}
		}
		return nil
	}}
	if hits := gate.Hits("a plain box", "the Tidepool box"); len(hits) != 1 || hits[0] != "Tidepool" {
		t.Fatalf("hits %q", hits)
	}
}

// The number under Share is what was private in the moment, counted once.
func TestLeftOutCountsWhatWasPrivate(t *testing.T) {
	office := Source{Text: "老板在群里说：下午五点前把周报交了。\n四点五十八分，我的猫从键盘上走过去，发出去一串 jjjjjjjj。"}
	parcel := Source{Text: "栖木公寓群里，林小满说她 12 月 19 号买的 268 块的猫爬架"}
	written := func(names ...string) (out []Private) {
		for _, name := range names {
			out = append(out, Private{Kind: "other", Written: name})
		}
		return out
	}
	for _, c := range []struct {
		source  Source
		private []Private
		want    []string
	}{
		// What the writer really took out of a moment without a name (12-23).
		{office, written("下午五点", "四点五十八分"), nil},
		{office, written("下午五点前", "4:58", "16:58", "the boss's name"), nil},
		{parcel, written("栖木公寓", "林小满", "12月19号", "268 块", "林小满", "小满"), []string{"栖木公寓", "林小满", "12月19号", "268 块"}},
		{Source{Picture: "/a.png"}, written("云帆科技", "云帆科技 产品群 (12)", "周启航"), []string{"云帆科技 产品群 (12)", "周启航"}},
	} {
		if got := leftOut(c.source, c.private); !slices.Equal(got, c.want) {
			t.Errorf("%q: left out %q, want %q", c.source.Text+c.source.Picture, got, c.want)
		}
	}
	for _, stays := range []string{"四点五十八分", "晚上九点零三", "三点一刻", "下午3:20", "4:58 pm"} {
		if !mayStay(stays) {
			t.Errorf("%q is an everyday time", stays)
		}
	}
	for _, goes := range []string{"12月19号", "268 块", "3:20:11", "五点公司"} {
		if mayStay(goes) {
			t.Errorf("%q may not stay", goes)
		}
	}
}

// The ways a listed name or a private shape got past the gate in the review of
// 12-23, each as a script or a caption would carry it.
func TestGateStopsWhatTheReviewFound(t *testing.T) {
	gate := Gate{Private: []Private{
		{Kind: "person", Written: "罗晓彤", English: "Luo Xiaotong"},
		{Kind: "person", Written: "Kevin"},
		{Kind: "person", Written: "Lisa Wong"},
		{Kind: "person", Written: "José Álvarez"},
		{Kind: "person", Written: "Amy姐"},
		{Kind: "person", Written: "K"},
		{Kind: "person", Written: "彤"},
		{Kind: "person", Written: "tong_1998"},
		{Kind: "company", Written: "云帆科技", English: "Yunfan Tech"},
		{Kind: "company", Written: "Starbucks"},
		{Kind: "company", Written: "Northwind Labs"},
		{Kind: "company", Written: "字节跳动", English: "ByteDance"},
		{Kind: "number", Written: "CA1837"},
	}}
	for _, text := range []string{
		// An English name with no space beside Chinese.
		"Kevin又迟到了", "等Kevin来", "去Starbucks等", "Lisa别走", "Northwind Labs的猫", "坐CA1837走", "tong_1998你好", "找@kevin", "Amy来了",
		// Accents, and a name in two pieces.
		"Jose Alvarez waves", "JOSE: a man", "XIAO TONG: a tall grown-up", "Xiao-tong waves", "K e v i n",
		// One letter, one character.
		"K说他到了", "K: a tall colleague", "tell K to wait", "彤别哭",
		// A company's short form.
		"云帆的猫", "a box from Yunfan", "Northwind box", "字节的猫",
		// Prices.
		"三十八块", "欠我五十块", "88块", "88块不亏", "35k", "月薪3w5", "3.5w", "38 kuai", "给你五块",
		// Dates.
		"26年见", "二十四日", "腊月二十三", "the fifth of May", "May the fourth", "廿四见",
	} {
		if hits := gate.Hits(text); len(hits) == 0 {
			t.Errorf("%q would leave", text)
		}
	}
}

// What the writer took out has no kind, so its short forms are held to both a
// person's and a company's: 罗晓彤 is also 晓彤, 云帆科技 also 云帆. What a place
// is called after everywhere tells nothing.
func TestAThingWithoutAKindIsHeldToEveryShortForm(t *testing.T) {
	gate := Gate{Private: []Private{{Kind: kindUnsaid, Written: "罗晓彤"}, {Kind: kindUnsaid, Written: "栖木公寓"}, {Kind: kindUnsaid, Written: "Yunfan Tech"}, {Kind: kindUnsaid, Written: "周末聚餐"}, {Kind: kindUnsaid, Written: "3"}}}
	// 聚餐 is stopped too, as the end of a four-character name would be: the script is written again without it.
	for _, text := range []string{"晓彤别哭", "栖木的猫", "a box from Yunfan", "又聚餐"} {
		if len(gate.Hits(text)) == 0 {
			t.Errorf("%q would leave", text)
		}
	}
	for _, text := range []string{"公寓门口", "a tech giant", "3只猫"} {
		if hits := gate.Hits(text); len(hits) != 0 {
			t.Errorf("%q was stopped: %q", text, hits)
		}
	}
}

// A clock time in digits is as everyday as one in words, and a word that only
// begins like a month is no date.
func TestGateLetsClockTimesPass(t *testing.T) {
	for _, text := range []string{
		"It's 9:30", "It’s 9:30", "2:00 am", "10:30了", "a clock that says 23:59",
		"2 markers on the desk", "2 separate boxes", "3 decorations", "2 mayors", "4 novels", "再来一块", "十块饼干", "一日三餐", "生日快乐", "过了十年",
	} {
		if hits := (Gate{}).Hits(text); len(hits) != 0 {
			t.Errorf("%q was stopped: %q", text, hits)
		}
	}
	for _, text := range []string{"9:30:11 5", "138:0013:8000", "25:61", "9:30 8000", "2 march", "3 sept", "24 Dec"} {
		if hits := (Gate{}).Hits(text); len(hits) == 0 {
			t.Errorf("%q would leave", text)
		}
	}
	// One name of one letter does not stop the article, the pronoun or an ending.
	for _, text := range []string{"A box in the middle. THE CAT'S paw", "I am late", "it's fine", "DON'T"} {
		gate := Gate{Private: []Private{{Kind: "person", Written: "A"}, {Kind: "person", Written: "I"}, {Kind: "person", Written: "S"}, {Kind: "person", Written: "T"}}}
		if hits := gate.Hits(text); len(hits) != 0 {
			t.Errorf("%q was stopped: %q", text, hits)
		}
	}
	for _, text := range []string{"A: a tall roommate", "A说不是我", "give A the box", "我是A"} {
		if hits := (Gate{Private: []Private{{Kind: "person", Written: "A"}}}).Hits(text); len(hits) == 0 {
			t.Errorf("%q would leave", text)
		}
	}
}
