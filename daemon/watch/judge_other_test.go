package watch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func grokFixture(t *testing.T, script string) string {
	t.Helper()
	bin, home, tmp := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("HOME", home)
	t.Setenv("GROK_HOME", home)
	t.Setenv("XAI_API_KEY", "mock-key")
	for _, key := range []string{"GROK_AGENT", "GROK_MODELS_BASE_URL", "GROK_MODELS_LIST_URL", "GROK_XAI_API_BASE_URL", "XAI_BASE_URL", "XAI_API_BASE_URL", "GROK_DEFAULT_MODEL", "GROK_WEB_SEARCH_MODEL"} {
		t.Setenv(key, "")
	}
	fakeCLI(t, bin, "grok", script)
	return filepath.Join(bin, "grok")
}

func TestGrokJudgmentIsolatesEachStep(t *testing.T) {
	path := grokFixture(t, `set -e
test "$PWD" = "$HOME/work"
test "$GROK_HOME" = "$HOME/.grok"
test "$TMPDIR" = "$HOME"
test "$XAI_API_KEY" = mock-key
test "$GROK_DISABLE_AUTOUPDATER" = 1
test "$GROK_WEB_FETCH" = 0
test "$GROK_WRITE_FILE" = 0
test -z "$UNRELATED$CLAUDE_CONFIG_DIR$GROK_MEMORY$GROK_SUBAGENTS"
test ! -f "$GROK_HOME/session"
test ! -f "$GROK_HOME/AGENTS.md"
test ! -f "$PWD/AGENTS.md"
echo saved > "$GROK_HOME/session"
test "$(cat "$HOME/input")" = private-input
test "$(cat "$HOME/instructions")" = private-system
echo "$@" > "$0.args"
echo "$HOME" > "$0.home"
echo '{"from":"grok"}'`)
	for _, key := range []string{"UNRELATED", "CLAUDE_CONFIG_DIR", "GROK_MEMORY", "GROK_SUBAGENTS", "GROK_WEB_FETCH", "GROK_WRITE_FILE"} {
		t.Setenv(key, "1")
	}
	t.Setenv("GROK_DEFAULT_MODEL", "other")
	if err := os.WriteFile(filepath.Join(os.Getenv("GROK_HOME"), "AGENTS.md"), []byte("private rule"), 0o600); err != nil {
		t.Fatal(err)
	}
	route := judgeRoute{Model: "chosen", Effort: "low"}
	for _, web := range []bool{false, true} {
		if err := otherAgentReady("grok", web); err != nil {
			t.Fatal(err)
		}
		j := &judge{web: web, searchOnly: true}
		out, usage, err := runGrok(t.Context(), j, path, route, "private-system", "private-input", "{}", nil)
		if err != nil || string(out) != `{"from":"grok"}` || usage.Models != "chosen" {
			t.Fatalf("web=%v output=%s usage=%+v err=%v", web, out, usage, err)
		}
		raw, err := os.ReadFile(path + ".args")
		if err != nil {
			t.Fatal(err)
		}
		args := string(raw)
		for _, required := range []string{"--tools web_search ", "--deny MCPTool", "--deny WebFetch", "--permission-mode dontAsk", "--no-memory", "--no-subagents", "--no-plan", "--verbatim", "--json-schema {}", "--output-format plain", "--model chosen", "--reasoning-effort low", "--prompt-file ", "--system-prompt-file "} {
			if !strings.Contains(args, required) {
				t.Errorf("missing %q in %q", required, args)
			}
		}
		if strings.Contains(args, "private-") || strings.Contains(args, "mock-key") ||
			strings.Contains(args, "--allow WebSearch") != web ||
			strings.Contains(args, "--disable-web-search") == web ||
			strings.Contains(args, "--deny WebSearch") == web {
			t.Fatalf("web=%v unexpected arguments %q", web, args)
		}
		home, err := os.ReadFile(path + ".home")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(strings.TrimSpace(string(home))); !os.IsNotExist(err) {
			t.Fatalf("private Grok session survived: %v", err)
		}
	}
}

func TestGrokJudgmentRejectsProviderChanges(t *testing.T) {
	for _, key := range []string{"XAI_API_KEY", "GROK_XAI_API_BASE_URL", "GROK_MODELS_BASE_URL", "GROK_AGENT", "config.toml", "managed_config.toml", "requirements.toml", "auth.json", ".git", "images"} {
		t.Run(key, func(t *testing.T) {
			path := grokFixture(t, `echo started > "$0.started"`)
			var images []string
			switch key {
			case "XAI_API_KEY":
				t.Setenv(key, "")
			case "images":
				images = []string{"private-image"}
			case ".git":
				if err := os.Mkdir(filepath.Join(os.TempDir(), key), 0o700); err != nil {
					t.Fatal(err)
				}
			case "config.toml", "managed_config.toml", "requirements.toml", "auth.json":
				if err := os.WriteFile(filepath.Join(os.Getenv("GROK_HOME"), key), []byte("private"), 0o600); err != nil {
					t.Fatal(err)
				}
			default:
				t.Setenv(key, "private")
			}
			if images == nil && key != ".git" && otherAgentReady("grok", true) == nil {
				t.Fatal("reported ready")
			}
			_, _, err := runGrok(t.Context(), &judge{web: true}, path, judgeRoute{}, "private", "private", "{}", images)
			if err == nil || strings.Contains(err.Error(), "private") {
				t.Fatalf("unexpected error %v", err)
			}
			if _, err := os.Stat(path + ".started"); !os.IsNotExist(err) {
				t.Fatalf("CLI launched: %v", err)
			}
		})
	}
}

func TestGrokJudgmentRejectsPartialOrFailedAnswers(t *testing.T) {
	for _, script := range []string{`echo 'private {"looks":"valid"}'`, `echo '["private"]'`, `echo '{"from":"grok"}'; echo private >&2; exit 1`} {
		path := grokFixture(t, script)
		out, _, err := runGrok(t.Context(), &judge{}, path, judgeRoute{}, "system", "prompt", "{}", nil)
		if out != nil || err == nil || strings.Contains(err.Error(), "private") {
			t.Fatalf("output=%s err=%v", out, err)
		}
	}
}

func TestJudgmentRejectsUnisolatedAgentsBeforeLaunch(t *testing.T) {
	for _, agent := range []judgeAgent{{name: "opencode", run: runOpenCode}, {name: "agy", run: runAntigravity}} {
		bin := t.TempDir()
		fakeCLI(t, bin, agent.name, `echo started > "$0.started"`)
		path := filepath.Join(bin, agent.name)
		for _, web := range []bool{false, true} {
			ready := otherAgentReady(agent.name, web)
			out, _, err := agent.run(t.Context(), &judge{web: web}, path, judgeRoute{}, "system", "prompt", "{}", nil)
			if ready == nil || err == nil || err.Error() != ready.Error() || out != nil || web && !strings.Contains(err.Error(), "search") {
				t.Fatalf("%s web=%v ready=%v out=%s err=%v", agent.name, web, ready, out, err)
			}
			if _, err := os.Stat(path + ".started"); !os.IsNotExist(err) {
				t.Fatalf("%s launched: %v", agent.name, err)
			}
		}
	}
}
