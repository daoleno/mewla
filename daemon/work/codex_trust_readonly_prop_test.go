package work

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"pgregory.net/rapid"
)

// Bug 2fd769ba0: preparing a delegated Codex wrote a trust entry for its
// folder into the person's own Codex config.toml. Property: for any folder
// (any name, nested or not) and any existing config, preparing a delegated
// Codex there leaves CODEX_HOME's config.toml byte for byte as it was, and
// creates none where there was none.
func TestPropDelegatedCodexNeverWritesTheUserConfig(t *testing.T) {
	root := t.TempDir()
	rapid.Check(t, func(t *rapid.T) {
		home, err := os.MkdirTemp(root, "codex-home")
		if err != nil {
			t.Fatal(err)
		}
		work, err := os.MkdirTemp(root, "work")
		if err != nil {
			t.Fatal(err)
		}
		cwd := work
		for _, part := range rapid.SliceOfN(rapid.StringMatching(`[a-zA-Z0-9 ._'"中-]{1,12}`), 0, 3).Draw(t, "folders") {
			if part == "." || part == ".." {
				continue
			}
			cwd = filepath.Join(cwd, part)
		}
		if err := os.MkdirAll(cwd, 0o700); err != nil {
			t.Fatal(err)
		}
		config := filepath.Join(home, "config.toml")
		var before []byte
		if rapid.Bool().Draw(t, "has config") {
			before = []byte(rapid.SampledFrom([]string{
				"model = \"gpt-5\"\n",
				"[projects.\"/elsewhere\"]\ntrust_level = \"trusted\"\n",
				"# mine\n\n[tui]\nnotifications = true\n",
			}).Draw(t, "config"))
			if err := os.WriteFile(config, before, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		command := rapid.SampledFrom([]string{"codex", "codex --dangerously-bypass-approvals-and-sandbox", "codex -m gpt-5"}).Draw(t, "command")
		if _, err := PrepareDelegatedWorkspace(command, cwd, map[string]string{"CODEX_HOME": home}); err != nil {
			t.Skipf("not prepared: %v", err)
		}
		after, err := os.ReadFile(config)
		if before == nil {
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("preparing %q in %q created config.toml: %q", command, cwd, after)
			}
			return
		}
		if err != nil || !bytes.Equal(after, before) {
			t.Fatalf("preparing %q in %q rewrote config.toml:\n%q\nbecame\n%q (%v)", command, cwd, before, after, err)
		}
	})
}
