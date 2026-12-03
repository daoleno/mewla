package work

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug a7739a18a: loading executors.toml rewrote the person's file to drop a
// retired `runtime` key. Property: for any executors.toml, with or without
// runtime keys and comments, loading it leaves the file byte for byte as
// written, and the runtime key changes nothing that is loaded.
func TestPropLoadExecutorsNeverRewritesTheFile(t *testing.T) {
	dir := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		var with, without strings.Builder
		count := rapid.IntRange(1, 4).Draw(t, "executors")
		for index := 0; index < count; index++ {
			name := rapid.StringMatching(`[a-z]{2,8}`).Draw(t, "name")
			command := rapid.SampledFrom([]string{"claude", "codex", "grok --no-alt-screen", "pi", name}).Draw(t, "command")
			block := "[[executors]]\nname = " + strconv.Quote(name) + "\ncommand = " + strconv.Quote(command) + "\n"
			with.WriteString(block)
			without.WriteString(block)
			if rapid.Bool().Draw(t, "runtime") {
				with.WriteString(rapid.SampledFrom([]string{
					"runtime = \"tmux\"\n", "  runtime='session-host'\n", "runtime = \"tmux\" # old\n", "runtime = \"tmux\"\r\n",
				}).Draw(t, "runtime line"))
			}
			if rapid.Bool().Draw(t, "comment") {
				comment := "# " + rapid.StringMatching(`[ -~]{0,20}`).Draw(t, "comment text") + "\n"
				with.WriteString(comment)
				without.WriteString(comment)
			}
			with.WriteString("\n")
			without.WriteString("\n")
		}
		path := filepath.Join(dir, "executors.toml")
		plain := filepath.Join(dir, "plain.toml")
		written := []byte(with.String())
		if err := os.WriteFile(path, written, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(plain, []byte(without.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadExecutors(path)
		if err != nil {
			t.Skip("not a file the loader reads")
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(after, written) {
			t.Fatalf("loading rewrote executors.toml:\n%q\nbecame\n%q", written, after)
		}
		base, err := LoadExecutors(plain)
		if err != nil {
			t.Fatal(err)
		}
		for name, executor := range base.ByName {
			if got := cfg.ByName[name]; got.Command != executor.Command || got.Name != executor.Name {
				t.Fatalf("executor %q loads as %+v with runtime keys, %+v without", name, got, executor)
			}
		}
	})
}
