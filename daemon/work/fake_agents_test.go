package work

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// fakeAgents puts agents on PATH that state their levels the way the real ones
// do, so a refusal is held against them and not against this machine's.
func fakeAgents(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the agents here are shell scripts")
	}
	dir := t.TempDir()
	for name, help := range map[string]string{
		"claude": "  --effort <level>  Effort level (low, brisk, max)",
		"pi":     "  --thinking <level>  Set thinking level: off, low, high",
		"agy":    "  --effort  Reasoning effort (none|low|high)",
		"grok":   "      --reasoning-effort <EFFORT>\n          Reasoning effort for reasoning models",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nprintf '"+help+"\\n'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	codex := `#!/bin/sh
echo '{"models":[{"slug":"gpt-x","supported_reasoning_levels":[{"effort":"low"},{"effort":"persistent"}]},{"slug":"gpt-y","supported_reasoning_levels":[{"effort":"low"}]}]}'
`
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(codex), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}
