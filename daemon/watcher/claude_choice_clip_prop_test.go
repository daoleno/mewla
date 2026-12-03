package watcher

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug 9a4cd92ee: a question card taller than the Terminal pane lost its tab
// bar off the top, parsed as no prompt at all, and the App said the question
// had passed. Property: for any recorded choice prompt cut from the top by any
// number of rows that still leaves its option 1 and what follows, the screen
// never parses as no prompt.
func TestPropClaudeChoiceCutFromTheTopIsNeverReadAsGone(t *testing.T) {
	// Fixtures recorded before the fix, so the same screens are read on both sides.
	fixtures := []string{
		"narrow_cjk_q1.txt", "narrow_q1_cursor2.txt", "narrow_q2_multi_empty.txt",
		"narrow_q2_multi_other.txt", "narrow_q2_multi_tests.txt", "narrow_q2_submit_row.txt",
		"narrow_review.txt", "wide_long_question_gutter.txt", "wide_long_review_gutter.txt",
		"wide_preview_q1.txt", "wide_preview_q1_cursor2.txt", "wide_q2_single.txt", "wide_review.txt",
		"wide_single_multi_after_submit.txt", "wide_single_multi_submit_row.txt", "wide_single_question_multi.txt",
	}
	screens := map[string][]string{}
	for _, name := range fixtures {
		raw, err := os.ReadFile(filepath.Join("testdata", "claude_choice", name))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(raw), "\r\n", "\n")
		if parseClaudeChoiceScreen(text).Kind == claudeChoiceScreenNone {
			t.Fatalf("%s: the whole screen is no prompt", name)
		}
		screens[name] = strings.Split(text, "\n")
	}
	rowOne := regexp.MustCompile(`^\s*(❯)?\s*1\.\s`)
	rapid.Check(t, func(t *rapid.T) {
		name := rapid.SampledFrom(fixtures).Draw(t, "fixture")
		lines := screens[name]
		// The lowest option 1: the first row of the question, or the review's
		// "1. Submit answers".
		one := -1
		for index, line := range lines {
			if rowOne.MatchString(line) {
				one = index
			}
		}
		if one < 0 {
			t.Fatalf("%s has no option 1", name)
		}
		cut := rapid.IntRange(0, one).Draw(t, "rows cut from the top")
		if got := parseClaudeChoiceScreen(strings.Join(lines[cut:], "\n")); got.Kind == claudeChoiceScreenNone {
			t.Fatalf("%s with %d rows cut from the top reads as no prompt", name, cut)
		}
	})
}
