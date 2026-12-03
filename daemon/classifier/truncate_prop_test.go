package classifier

import (
	"strings"
	"testing"
	"unicode/utf8"

	"pgregory.net/rapid"
)

// Bug d66c3e67c: truncate cut a summary at a byte count, splitting a
// character into invalid UTF-8 (and panicked for a limit under 3). Property:
// for any text and any limit, the result is valid UTF-8, no longer than the
// limit, the trimmed text itself when it fits, and otherwise a prefix of it
// followed by "...".
func TestPropTruncateKeepsWholeCharacters(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		text := rapid.String().Draw(t, "text")
		limit := rapid.IntRange(0, 40).Draw(t, "limit")
		got := truncate(text, limit)
		trimmed := strings.TrimSpace(text)
		if !utf8.ValidString(got) {
			t.Fatalf("truncate(%q, %d) = %q: invalid UTF-8", text, limit, got)
		}
		if len(got) > limit {
			t.Fatalf("truncate(%q, %d) = %q: %d bytes", text, limit, got, len(got))
		}
		if len(trimmed) <= limit {
			if got != trimmed {
				t.Fatalf("truncate(%q, %d) = %q, want the text", text, limit, got)
			}
			return
		}
		if limit >= 3 {
			if !strings.HasSuffix(got, "...") || !strings.HasPrefix(trimmed, strings.TrimSuffix(got, "...")) {
				t.Fatalf("truncate(%q, %d) = %q: not a prefix and an ellipsis", text, limit, got)
			}
		}
	})
}
