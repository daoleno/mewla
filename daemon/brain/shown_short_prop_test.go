package brain

import (
	"testing"
	"time"
	"unicode/utf8"

	"pgregory.net/rapid"
)

// Bug e3c84474a: a judge answer of a word or two ("矫正") replaced a Work's
// title or line, so the row read as one bare word. Property: for any prior
// text and any judge answer, the title, line and next step shown afterwards
// are each either what was shown before or at least four characters long.
func TestPropShownNeverShrinksToAWord(t *testing.T) {
	text := rapid.OneOf(
		rapid.StringOfN(rapid.RuneFrom([]rune("矫正完成好的ok 修复")), 0, 3, -1),
		rapid.StringMatching(`[a-z]{0,3}`),
		rapid.String(),
	)
	rapid.Check(t, func(t *rapid.T) {
		prior := &WorkShown{
			Title: rapid.StringMatching(`(|Fix the login page|整理发布说明)`).Draw(t, "prior title"),
			Line:  rapid.StringMatching(`(|Worker is reading the logs|等待用户确认)`).Draw(t, "prior line"),
			Next:  rapid.StringMatching(`(|Ask the owner for the key)`).Draw(t, "prior next"),
		}
		verdict := shownVerdict{
			Title:   text.Draw(t, "title"),
			Line:    text.Draw(t, "line"),
			Next:    text.Draw(t, "next"),
			Project: text.Draw(t, "project"),
		}
		got, _ := applyShownVerdict(prior, verdict, time.Date(2026, 11, 19, 22, 0, 0, 0, time.UTC))
		for _, field := range []struct{ name, before, after string }{
			{"title", prior.Title, got.Title},
			{"line", prior.Line, got.Line},
			{"next", prior.Next, got.Next},
		} {
			if field.after != field.before && utf8.RuneCountInString(field.after) < 4 {
				t.Fatalf("%s %q replaced by %q", field.name, field.before, field.after)
			}
		}
	})
}
