package watch

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/providerpaths"
)

// A private server alone does not isolate extensions. OpenCode 2 still
// merges project and managed configuration, and its search provider can
// be chosen interactively or at random. agy's --disable-slash-commands
// and --no-server leave hooks and additional tools in scope.
func otherAgentReady(name string, web bool) error {
	switch name {
	case "grok":
		return grokReady()
	case "opencode":
		if web {
			return errors.New("OpenCode 2 cannot isolate search here while keeping your chosen search provider")
		}
		return errors.New("OpenCode 2 cannot isolate this run from configured plugins here")
	case "agy":
		if web {
			return errors.New("Antigravity cannot limit this run to web search alone")
		}
		return errors.New("Antigravity cannot disable all other tools and hooks for this run")
	}
	return nil
}

func runOpenCode(_ context.Context, j *judge, _ string, _ judgeRoute, _, _, _ string, _ []string) (json.RawMessage, Usage, error) {
	return nil, Usage{}, otherAgentReady("opencode", j.web)
}

func runAntigravity(_ context.Context, j *judge, _ string, _ judgeRoute, _, _, _ string, _ []string) (json.RawMessage, Usage, error) {
	return nil, Usage{}, otherAgentReady("agy", j.web)
}

// With a fresh GROK_HOME, XAI_API_KEY would take over from the person's
// saved login or custom provider. Refuse that change before accepting a
// prompt. Inspect only the existence of these files, never their contents.
func grokReady() error {
	if strings.TrimSpace(os.Getenv("XAI_API_KEY")) == "" {
		return errors.New("isolated Grok runs need XAI_API_KEY and cannot use a saved login")
	}
	for _, key := range []string{"GROK_AGENT", "GROK_MODELS_BASE_URL", "GROK_MODELS_LIST_URL", "GROK_XAI_API_BASE_URL", "XAI_BASE_URL", "XAI_API_BASE_URL"} {
		if os.Getenv(key) != "" {
			return errors.New("isolated Grok cannot keep a custom agent or endpoint")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return errors.New("cannot verify which Grok provider is configured")
	}
	dir := providerpaths.GrokHome(home)
	for _, name := range []string{
		filepath.Join(dir, "auth.json"), filepath.Join(dir, "config.toml"),
		filepath.Join(dir, "managed_config.toml"), filepath.Join(dir, "requirements.toml"),
		"/etc/grok/managed_config.toml", "/etc/grok/requirements.toml",
	} {
		if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			return errors.New("cannot isolate Grok while preserving its saved login, configuration or policies")
		}
	}
	return nil
}

// Grok saves even headless sessions. Give each step its own home, outside
// any project, and pass just its input, instructions and the direct sign-in.
func runGrok(ctx context.Context, j *judge, path string, route judgeRoute, system, prompt, schema string, images []string) (json.RawMessage, Usage, error) {
	if len(images) > 0 {
		return nil, Usage{}, errors.New("Grok is not shown pictures here")
	}
	if err := grokReady(); err != nil {
		return nil, Usage{}, err
	}
	tmp, err := os.MkdirTemp("", "mewla-grok-")
	if err != nil {
		return nil, Usage{}, errors.New("cannot create a private Grok directory")
	}
	defer os.RemoveAll(tmp)
	home, err := filepath.EvalSymlinks(tmp)
	if err != nil || !filepath.IsAbs(home) {
		return nil, Usage{}, errors.New("cannot verify the private Grok directory")
	}
	// Project discovery starts at the repository root. Even TMPDIR may
	// point into a checkout with its own AGENTS.md, hooks, skills and MCP.
	for dir := filepath.Dir(home); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, os.ErrNotExist) {
			return nil, Usage{}, errors.New("Grok needs a temporary directory outside a project")
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	cwd := filepath.Join(home, "work")
	grokHome := filepath.Join(home, ".grok")
	if os.Mkdir(cwd, 0o700) != nil || os.Mkdir(grokHome, 0o700) != nil {
		return nil, Usage{}, errors.New("cannot prepare a private Grok directory")
	}
	input := filepath.Join(home, "input")
	instructions := filepath.Join(home, "instructions")
	if os.WriteFile(input, []byte(prompt), 0o600) != nil ||
		os.WriteFile(instructions, []byte(system), 0o600) != nil ||
		os.WriteFile(filepath.Join(grokHome, "config.toml"), []byte("[features]\ntelemetry = false\n"), 0o600) != nil {
		return nil, Usage{}, errors.New("cannot prepare private Grok input")
	}
	env := []string{
		"HOME=" + home, "GROK_HOME=" + grokHome, "TMPDIR=" + home,
		"XAI_API_KEY=" + os.Getenv("XAI_API_KEY"),
		"GROK_DISABLE_AUTOUPDATER=1", "GROK_WEB_FETCH=0", "GROK_WRITE_FILE=0",
	}
	if model := os.Getenv("GROK_WEB_SEARCH_MODEL"); j.web && model != "" {
		env = append(env, "GROK_WEB_SEARCH_MODEL="+model)
	}
	// Use a nonempty allowlist even without the web, then disable and
	// deny the only listed tool. An empty list can mean the default set.
	args := []string{"--prompt-file", input, "--system-prompt-file", instructions,
		"--verbatim", "--no-plan", "--no-subagents", "--no-memory",
		"--tools", "web_search", "--permission-mode", "dontAsk",
		"--deny", "MCPTool", "--deny", "WebFetch",
		"--json-schema", schema, "--output-format", "plain"}
	if j.web {
		args = append(args, "--allow", "WebSearch")
	} else {
		args = append(args, "--disable-web-search", "--deny", "WebSearch")
	}
	model := firstNonEmpty(route.Model, os.Getenv("GROK_DEFAULT_MODEL"))
	if model != "" {
		args = append(args, "--model", model)
	}
	if route.Effort != "" {
		args = append(args, "--reasoning-effort", route.Effort)
	}
	start := time.Now()
	stdout, _, err := j.commandOnly(ctx, cwd, env, path, "", args...)
	usage := Usage{Models: firstNonEmpty(model, "default"), DurationMS: int(time.Since(start).Milliseconds())}
	if ctx.Err() != nil {
		return nil, usage, ctx.Err()
	}
	if err != nil {
		return nil, usage, errors.New("Grok could not complete the isolated run")
	}
	// Plain mode with --json-schema gives only the answer. Never echo a
	// provider error, the prompt or a partial reply into logs or status.
	raw := json.RawMessage(strings.TrimSpace(stdout))
	if len(raw) == 0 || raw[0] != '{' || !json.Valid(raw) {
		return nil, usage, errors.New("Grok did not return a JSON object")
	}
	return raw, usage, nil
}
