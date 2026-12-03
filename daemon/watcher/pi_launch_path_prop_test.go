package watcher

import (
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug 98e4acbdd: Mewla quotes a Pi session path that holds shell
// metacharacters when it launches Pi, and the watcher read the quotes as part
// of the path, so the Session lost its owned --session binding. Property: for
// any absolute path without an apostrophe (one with an apostrophe fails
// closed by design), written either way the launcher writes it, behind
// optional env assignments, the watcher reads back the flag and exactly that
// path.
func TestPropPiOwnedLaunchFlagReadsTheLaunchersQuotedPath(t *testing.T) {
	// The launcher's quoting (shellquote.Word): a word sh would split or
	// expand goes in single quotes.
	word := func(value string) string {
		if !strings.ContainsAny(value, " \t\n\r\"'\\$`|&;()<>*?[]{}!#") {
			return value
		}
		return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
	}
	rapid.Check(t, func(t *rapid.T) {
		segments := rapid.SliceOfN(rapid.StringMatching(`[a-zA-Z0-9 ._$"\\|&;()<>*?{}!#-]{1,8}`), 1, 4).Draw(t, "segments")
		path := "/" + strings.Join(segments, "/")
		if strings.TrimSpace(path) != path {
			t.Skip("the launcher trims a path")
		}
		flag := rapid.SampledFrom([]string{"--session", "--session-dir"}).Draw(t, "flag")
		arg := flag + " " + word(path)
		if rapid.Bool().Draw(t, "as flag=value") {
			arg = flag + "=" + word(path)
		}
		command := "pi " + arg
		if rapid.Bool().Draw(t, "behind env") {
			command = "env PI_HOME=/tmp/pi " + command
		}
		gotFlag, gotPath := piOwnedLaunchFlag(command)
		if gotFlag != flag || gotPath != path {
			t.Fatalf("piOwnedLaunchFlag(%q) = %q %q, want %q %q", command, gotFlag, gotPath, flag, path)
		}
	})
}
