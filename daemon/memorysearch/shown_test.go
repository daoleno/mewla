package memorysearch

import "testing"

func TestShownIsTheTextAsDrawn(t *testing.T) {
	cases := []struct{ name, who, in, want string }{
		{"person as typed", WhoUser, "**keep** [x](y)", "**keep** [x](y)"},
		{"bold and italic", WhoBrain, "**bold**, __also__, *it* and _it_ but snake_case_name", "bold, also, it and it but snake_case_name"},
		{"adjacent italics", WhoBrain, "*a* *b*", "a b"},
		{"strike", WhoBrain, "~~old~~ new", "old new"},
		{"link label only", WhoBrain, "see [the sheet](https://example.com/s \"t\") now", "see the sheet now"},
		{"work link in bold", WhoBrain, "**[E16 analysis](mewla://brain/work/cf0c6f87-cdef)**: done", "E16 analysis: done"},
		{"autolink keeps address", WhoBrain, "<https://example.com>", "https://example.com"},
		{"image alt", WhoBrain, "![a cat](cat.png)", "a cat"},
		{"code span as written", WhoBrain, "run `go **test**` and `` a`b ``", "run go **test** and a`b"},
		{"fence kept, marks gone", WhoBrain, "```go\nx := **y**\n```", "x := **y**"},
		{"heading and quote", WhoBrain, "## Title ##\n> quoted *word*", "Title\nquoted word"},
		{"lists", WhoBrain, "- one\n2) two\n- [x] done\n- [ ] open", "• one\n2. two\n☑ done\n☐ open"},
		{"rule dropped", WhoBrain, "a\n\n---\n\nb", "a\n\n\nb"},
		{"table", WhoWork, "| Item | Status |\n|---|---|\n| **Mara** | `ok \\| fine` |", "Item\tStatus\nMara\tok | fine"},
		{"escapes", WhoBrain, `\*not bold\* and \[x\](y)`, "*not bold* and [x](y)"},
	}
	for _, c := range cases {
		if got := Shown(c.who, c.in); got != c.want {
			t.Errorf("%s: Shown(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}
