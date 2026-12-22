package comics

import (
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
