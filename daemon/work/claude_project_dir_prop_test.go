package work

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"pgregory.net/rapid"
)

// propClaudeSanitize is Claude Code's own project folder name for a cwd:
// name.replace(/[^a-zA-Z0-9]/g, "-") over the path's UTF-16 code units.
func propClaudeSanitize(cwd string) string {
	var b strings.Builder
	for _, unit := range utf16.Encode([]rune(filepath.Clean(cwd))) {
		if (unit >= 'a' && unit <= 'z') || (unit >= 'A' && unit <= 'Z') || (unit >= '0' && unit <= '9') {
			b.WriteByte(byte(unit))
			continue
		}
		b.WriteByte('-')
	}
	return b.String()
}

// Bug e09ef2ba0: Mewla named a cwd's Claude project folder by replacing only
// separators and dots, so a cwd with a space, an underscore or any other
// non-alphanumeric character pointed at a folder Claude never writes and its
// transcript was not found. Property: for any cwd, the encoded folder name is
// exactly what Claude Code's sanitizer makes of it.
func TestPropClaudeProjectDirMatchesClaudeSanitizer(t *testing.T) {
	part := rapid.OneOf(
		rapid.StringMatching(`[a-zA-Z0-9]{1,6}`),
		rapid.SampledFrom([]string{"/", ".", " ", "_", "-", "..", "~", "é", "中", "😀", "@", "+"}),
		rapid.String(),
	)
	rapid.Check(t, func(t *rapid.T) {
		cwd := "/" + strings.Join(rapid.SliceOfN(part, 0, 8).Draw(t, "parts"), "")
		got := encodeClaudeProjectDir(cwd)
		if want := propClaudeSanitize(cwd); got != want {
			t.Fatalf("encodeClaudeProjectDir(%q) = %q, Claude writes %q", cwd, got, want)
		}
	})
}

// Bug 02f1c4c37: Mewla replaced only path separators, so a cwd with a dot
// ("/home/a/.mewla") named a folder Claude never writes. Property: for any
// cwd of letters, digits, separators and dots, the encoded folder name is
// exactly what Claude Code's sanitizer makes of it.
func TestPropClaudeProjectDirEncodesDots(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cwd := "/" + rapid.StringMatching(`[a-zA-Z0-9/.]{0,24}`).Draw(t, "path")
		got := encodeClaudeProjectDir(cwd)
		if want := propClaudeSanitize(cwd); got != want {
			t.Fatalf("encodeClaudeProjectDir(%q) = %q, Claude writes %q", cwd, got, want)
		}
	})
}
