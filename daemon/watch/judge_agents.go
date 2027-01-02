package watch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Judgment runs on the executor routing.md names for it (judge_routing.go),
// or else the current Brain host. Strict and web questions stop if that
// agent cannot run. Every supported agent runs the same
// way: a print-mode call in an empty directory with no tools, hooks, MCP
// servers or saved session, a prompt Redact has already cleaned, and a JSON
// answer checked against the same schema. What differs is only how each CLI
// is asked.
//
//	claude  claude -p, model sonnet, schema enforced by the CLI, cost reported
//	codex   codex exec, the provider and model the person's Codex config
//	        names (nothing else of that config is read; no provider it can
//	        use, no run), low reasoning effort, schema enforced by the CLI,
//	        tokens reported
//	pi      pi -p, the model set in the person's Pi, thinking off, schema in
//	        the prompt and checked here, tokens and cost reported
type judgeAgent struct {
	name string
	run  func(ctx context.Context, j *judge, path string, route judgeRoute, system, prompt, schema string, images []string) (json.RawMessage, Usage, error)
}

var judgeAgents = []judgeAgent{
	{name: "claude", run: runClaude},
	{name: "codex", run: runCodex},
	{name: "pi", run: runPi},
	{name: "grok", run: runGrok},
	{name: "opencode", run: runOpenCode},
	{name: "agy", run: runAntigravity},
}

// order lists the installed agents to try, preferred first.
func (j *judge) order() []judgeAgent {
	if route, _ := j.routed(); route.Executor != "" {
		// A routed executor is the only one asked: falling back to another
		// would judge with a model nobody chose.
		for _, agent := range judgeAgents {
			if agent.name == route.Executor {
				return []judgeAgent{agent}
			}
		}
	}
	j.mu.Lock()
	good := j.lastGood
	j.mu.Unlock()
	wanted := []string{}
	if j.preferred != nil {
		wanted = append(wanted, strings.ToLower(strings.TrimSpace(j.preferred())))
	}
	wanted = append(wanted, good)
	for _, agent := range judgeAgents {
		wanted = append(wanted, agent.name)
	}
	var out []judgeAgent
	seen := map[string]bool{}
	for _, name := range wanted {
		for _, agent := range judgeAgents {
			if agent.name != name || seen[name] {
				continue
			}
			if _, err := j.lookPath(name); err != nil {
				continue
			}
			seen[name] = true
			out = append(out, agent)
		}
	}
	return out
}

// expected names the agent and model the next run would use first.
func (j *judge) expected() (string, string) {
	order, route, _ := j.selectAgents()
	if len(order) == 0 {
		return "", ""
	}
	if route.Model != "" {
		return order[0].name, route.Model
	}
	if order[0].name == "claude" {
		return "claude", judgeClaudeModel
	}
	if order[0].name == "codex" {
		if provider, err := codexProviderAt(route.configDir); err == nil && provider.Model != "" {
			return "codex", provider.Model
		}
	}
	return order[0].name, "default"
}

// runAgents asks each installed agent in turn until one answers.
func (j *judge) runAgents(ctx context.Context, system, prompt, schema string) (json.RawMessage, Usage, error) {
	return j.runAgentsWith(ctx, system, prompt, schema, nil)
}

// runAgentsWith is runAgents with pictures the model looks at.
func (j *judge) runAgentsWith(ctx context.Context, system, prompt, schema string, images []string) (json.RawMessage, Usage, error) {
	order, route, err := j.selectAgents()
	if err != nil {
		return nil, Usage{}, err
	}
	if err := os.MkdirAll(j.workdir, 0o700); err != nil {
		return nil, Usage{}, err
	}
	var failures []error
	var spent Usage
	for _, agent := range order {
		path, err := j.lookPath(agent.name)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		chosen := route
		// Claude has a known smaller model. Other agents use the selected
		// model at low effort; Pi already defaults to no thinking.
		if j.small && route.automatic && agent.name != "claude" && agent.name != "pi" {
			chosen.Effort = "low"
		}
		if j.small && agent.name == "claude" && route.automatic && route.Model != "haiku" {
			chosen.Model = "haiku"
		}
		output, usage, err := agent.run(ctx, j, path, chosen, system, prompt, schema, images)
		if chosen.Model != route.Model && errors.Is(err, ErrRefused) && ctx.Err() == nil {
			route.Effort = "low"
			output, usage, err = agent.run(ctx, j, path, route, system, prompt, schema, images)
		}
		if err == nil {
			usage.Executor = agent.name
			j.mu.Lock()
			j.lastGood = agent.name
			j.mu.Unlock()
			return output, usage, nil
		}
		spent = spent.with(usage)
		if ctx.Err() != nil {
			return nil, spent, ctx.Err()
		}
		failures = append(failures, fmt.Errorf("%s: %w", agent.name, err))
	}
	if len(failures) == 1 {
		return nil, spent, failures[0]
	}
	said := make([]string, len(failures))
	for i, failure := range failures {
		said[i] = failure.Error()
	}
	return nil, spent, errors.New(strings.Join(said, "; "))
}

// ErrRefused is in a run's error when the provider turned it away before the
// model did anything because that model is unavailable. Nothing was paid.
var ErrRefused = errors.New("refused before it began")

// with adds up what two runs took.
func (u Usage) with(other Usage) Usage {
	u.InputTokens += other.InputTokens
	u.CacheCreationTokens += other.CacheCreationTokens
	u.CacheReadTokens += other.CacheReadTokens
	u.OutputTokens += other.OutputTokens
	u.WebSearches += other.WebSearches
	u.CostUSD += other.CostUSD
	u.DurationMS += other.DurationMS
	if other.Models != "" {
		u.Models = strings.TrimPrefix(u.Models+","+other.Models, ",")
	}
	if len(other.ByModel) > 0 {
		by := maps.Clone(u.ByModel)
		if by == nil {
			by = map[string]ModelUsage{}
		}
		for model, used := range other.ByModel {
			had := by[model]
			had.Input += used.Input
			had.Output += used.Output
			had.CacheRead += used.CacheRead
			had.CacheWrite += used.CacheWrite
			had.Searches += used.Searches
			had.USD += used.USD
			by[model] = had
		}
		u.ByModel = by
	}
	return u
}

// execute runs a command in the judgment directory, bound to the daemon.
func (j *judge) command(ctx context.Context, path string, stdin string, args ...string) (stdout, stderr string, err error) {
	return j.commandIn(ctx, j.workdir, path, stdin, args...)
}

// commandIn is command in another directory under the judgment directory.
func (j *judge) commandIn(ctx context.Context, dir, path string, stdin string, args ...string) (stdout, stderr string, err error) {
	return j.commandEnv(ctx, dir, nil, path, stdin, args...)
}

// commandEnv is commandIn with extra environment variables.
func (j *judge) commandEnv(ctx context.Context, dir string, env []string, path string, stdin string, args ...string) (stdout, stderr string, err error) {
	env = append(append(os.Environ(), "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"), env...)
	return j.commandOnly(ctx, dir, env, path, stdin, args...)
}

func (j *judge) commandOnly(ctx context.Context, dir string, env []string, path, stdin string, args ...string) (stdout, stderr string, err error) {
	command := exec.CommandContext(ctx, path, args...)
	command.Dir = dir
	command.Stdin = strings.NewReader(stdin)
	command.Env = env
	bindJudgeToDaemon(command)
	var out, errOut bytes.Buffer
	command.Stdout = &limitedWriter{buffer: &out, limit: judgeOutputLimit}
	command.Stderr = &limitedWriter{buffer: &errOut, limit: 64 << 10}
	err = command.Run()
	return out.String(), errOut.String(), err
}

// claudeResult is the part of claude -p --output-format json we read.
type claudeResult struct {
	IsError          bool            `json:"is_error"`
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	TotalCostUSD     float64         `json:"total_cost_usd"`
	DurationMS       int             `json:"duration_ms"`
	TerminalReason   string          `json:"terminal_reason"`
	Usage            struct {
		InputTokens         int `json:"input_tokens"`
		CacheCreationTokens int `json:"cache_creation_input_tokens"`
		CacheReadTokens     int `json:"cache_read_input_tokens"`
		OutputTokens        int `json:"output_tokens"`
	} `json:"usage"`
	ModelUsage map[string]json.RawMessage `json:"modelUsage"`
}

// runClaude uses Claude Code in print mode. Only the user's own settings
// load, because they carry how this person signs in.
func runClaude(ctx context.Context, j *judge, path string, route judgeRoute, system, prompt, schema string, images []string) (json.RawMessage, Usage, error) {
	// Pictures are copied into a directory of their own and read with the
	// Read tool, the only tool the run gets, and only in that directory.
	dir, tools := j.workdir, ""
	if len(images) > 0 {
		var names []string
		var err error
		dir, names, err = j.pictureDir(images)
		if err != nil {
			return nil, Usage{}, err
		}
		defer os.RemoveAll(dir)
		tools = "Read"
		prompt += "\n\nLook at each of these picture files with the Read tool before you answer: " + strings.Join(names, ", ")
	}
	if j.web {
		tools = strings.TrimPrefix(tools+",WebSearch", ",")
		if !j.searchOnly {
			tools += ",WebFetch"
		}
	}
	args := []string{"-p",
		"--model", firstNonEmpty(route.Model, j.model, judgeClaudeModel),
		"--tools", tools,
		"--no-session-persistence",
		"--setting-sources", "user",
		// A run that also has the web must not be talked into reading this
		// computer: Read alone would open any path.
		"--settings", `{"disableAllHooks":true,"permissions":{"blockReadsOutsideWorkingDirectories":true}}`,
		"--strict-mcp-config",
		"--output-format", "json",
		"--json-schema", schema,
		"--system-prompt", system,
		"--max-budget-usd", firstNonEmpty(j.budgetUSD, judgeBudgetUSD),
	}
	if tools != "" {
		args = append(args, "--allowedTools", tools)
	}
	if effort := firstNonEmpty(route.Effort, j.effort); effort != "" {
		args = append(args, "--effort", effort)
	}
	var env []string
	if route.configDir != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+route.configDir)
	}
	if j.strict {
		// The person's CLAUDE.md names their projects and accounts; a step
		// that writes for strangers or searches the web has no use for it.
		env = append(env, "CLAUDE_CODE_DISABLE_CLAUDE_MDS=1")
	}
	if j.once {
		env = append(env, "DISABLE_PROMPT_CACHING=1")
	}
	stdout, stderr, runErr := j.commandEnv(ctx, dir, env, path, prompt, args...)
	var result claudeResult
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		if runErr != nil {
			return nil, Usage{}, fmt.Errorf("exited: %v: %s", runErr, excerpt(stderr, 300))
		}
		return nil, Usage{}, fmt.Errorf("output is not JSON: %s", excerpt(stdout, 300))
	}
	usage := Usage{
		InputTokens: result.Usage.InputTokens, CacheCreationTokens: result.Usage.CacheCreationTokens,
		CacheReadTokens: result.Usage.CacheReadTokens, OutputTokens: result.Usage.OutputTokens,
		CostUSD: result.TotalCostUSD, DurationMS: result.DurationMS,
	}
	models := make([]string, 0, len(result.ModelUsage))
	for model, raw := range result.ModelUsage {
		models = append(models, model)
		var used ModelUsage
		if json.Unmarshal(raw, &used) == nil {
			usage.WebSearches += used.Searches
			if usage.ByModel == nil {
				usage.ByModel = map[string]ModelUsage{}
			}
			usage.ByModel[model] = used
		}
	}
	sort.Strings(models)
	usage.Models = strings.Join(models, ",")
	if result.IsError || len(result.StructuredOutput) == 0 || string(result.StructuredOutput) == "null" {
		err := fmt.Errorf("no structured output (%s): %s", result.TerminalReason, excerpt(result.Result, 300))
		// Only an unavailable model can use its own agent's default. Zero
		// usage alone also describes permission, policy and account refusals.
		if result.IsError && usage.CostUSD == 0 && usage.OutputTokens == 0 && usage.InputTokens == 0 && usage.WebSearches == 0 &&
			(result.TerminalReason == "model_not_found" || result.TerminalReason == "" && result.Result == "no access to this model") {
			err = fmt.Errorf("%w: %w", ErrRefused, err)
		}
		return nil, usage, err
	}
	return result.StructuredOutput, usage, nil
}

// runCodex uses codex exec with the person's own sign-in but not their
// config, so no hooks, MCP servers or custom instructions load; only the
// provider and model the config names are passed back (judge_codex_provider.go).
// It runs read-only in an empty directory and keeps no session.
func runCodex(ctx context.Context, j *judge, path string, route judgeRoute, system, prompt, schema string, images []string) (json.RawMessage, Usage, error) {
	provider, err := codexProviderAt(route.configDir)
	if err != nil {
		return nil, Usage{}, fmt.Errorf("not run: %w", err)
	}
	dir, err := os.MkdirTemp(j.workdir, "codex-")
	if err != nil {
		return nil, Usage{}, err
	}
	defer os.RemoveAll(dir)
	schemaPath := filepath.Join(dir, "schema.json")
	if err := os.WriteFile(schemaPath, []byte(schema), 0o600); err != nil {
		return nil, Usage{}, err
	}
	lastPath := filepath.Join(dir, "last.txt")
	// Codex has no system prompt flag: the playbook leads the prompt.
	args := []string{"exec", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check",
		"-s", "read-only", "-c", fmt.Sprintf("model_reasoning_effort=%q", firstNonEmpty(route.Effort, "low")),
		"--output-schema", schemaPath, "--json", "-o", lastPath}
	args = append(append(args, codexQuiet...), provider.Args...)
	model := firstNonEmpty(route.Model, provider.Model)
	if j.strict || j.web || j.host != nil {
		tools, err := j.codexTools(ctx, path, dir, model)
		if err != nil {
			return nil, Usage{}, err
		}
		args = append(args, tools...)
		// Use a fresh CLI home with no global AGENTS.md, skills, plugins or
		// memories. Only the CLI can read its own existing file sign-in.
		home := route.configDir
		if home == "" {
			home, err = codexHome()
			if err != nil {
				return nil, Usage{}, err
			}
		}
		auth := filepath.Join(home, "auth.json")
		if _, statErr := os.Stat(auth); statErr == nil {
			if err := os.Symlink(auth, filepath.Join(dir, "auth.json")); err != nil {
				return nil, Usage{}, errors.New("Codex cannot use its sign-in in an isolated directory")
			}
		} else if !os.IsNotExist(statErr) {
			return nil, Usage{}, statErr
		}
		provider.Env = append(provider.Env, "CODEX_HOME="+dir, "HOME="+dir, "USERPROFILE="+dir)
	}
	if model != "" {
		args = append(args, "-m", model)
	}
	for _, image := range images {
		args = append(args, "-i", image)
	}
	stdout, stderr, runErr := j.commandEnv(ctx, dir, provider.Env, path, "# Instructions\n\n"+system+"\n\n# Input\n\n"+prompt, append(args, "-")...)
	var usage Usage
	for _, line := range strings.Split(stdout, "\n") {
		var event struct {
			Type string `json:"type"`
			Item struct {
				Type string `json:"type"`
			} `json:"item"`
			Usage struct {
				Input       int `json:"input_tokens"`
				Cached      int `json:"cached_input_tokens"`
				CacheWrite  int `json:"cache_write_input_tokens"`
				Output      int `json:"output_tokens"`
				ReasonedOut int `json:"reasoning_output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		if event.Type == "item.completed" && event.Item.Type == "web_search" {
			usage.WebSearches++
		}
		if event.Type == "turn.completed" {
			usage.InputTokens += event.Usage.Input - event.Usage.Cached
			usage.CacheReadTokens += event.Usage.Cached
			usage.CacheCreationTokens += event.Usage.CacheWrite
			usage.OutputTokens += event.Usage.Output
		}
	}
	usage.Models = firstNonEmpty(model, "default")
	last, readErr := os.ReadFile(lastPath)
	if runErr != nil || readErr != nil || len(bytes.TrimSpace(last)) == 0 {
		if runErr == nil {
			runErr = errors.New("no final message")
		}
		return nil, usage, fmt.Errorf("exited: %v: %s", runErr, excerpt(stderr+" "+stdout, 300))
	}
	output, err := jsonObject(string(last))
	return output, usage, err
}

// runPi uses pi in print mode with every extension, MCP server, skill and
// context file turned off. Pi has no schema flag, so the schema rides in the
// system prompt and the answer is checked when it is applied.
func runPi(ctx context.Context, j *judge, path string, route judgeRoute, system, prompt, schema string, images []string) (json.RawMessage, Usage, error) {
	if len(images) > 0 {
		return nil, Usage{}, errors.New("pi is not shown pictures here")
	}
	system += "\n\nReply with only one JSON object that matches this JSON Schema, with no prose and no code fence:\n" + schema
	args := []string{"-p", "--mode", "json",
		"--no-tools", "--no-session", "--no-extensions", "--no-mcp", "--no-skills",
		"--no-context-files", "--no-prompt-templates", "--thinking", firstNonEmpty(route.Effort, "off"),
		"--system-prompt", system}
	if route.Model != "" {
		args = append(args, "--model", route.Model)
	}
	var env []string
	if route.configDir != "" {
		env = append(env, "PI_CODING_AGENT_DIR="+route.configDir)
	}
	stdout, stderr, runErr := j.commandEnv(ctx, j.workdir, env, path, prompt, args...)
	var text string
	var usage Usage
	for _, line := range strings.Split(stdout, "\n") {
		var event struct {
			Type    string `json:"type"`
			Message struct {
				Role    string `json:"role"`
				Model   string `json:"model"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
				Usage struct {
					Input      int `json:"input"`
					Output     int `json:"output"`
					CacheRead  int `json:"cacheRead"`
					CacheWrite int `json:"cacheWrite"`
					Cost       struct {
						Total float64 `json:"total"`
					} `json:"cost"`
				} `json:"usage"`
				Duration int `json:"durationMs"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &event) != nil || event.Type != "turn_end" || event.Message.Role != "assistant" {
			continue
		}
		text = ""
		for _, part := range event.Message.Content {
			if part.Type == "text" {
				text += part.Text
			}
		}
		u := event.Message.Usage
		usage.InputTokens += u.Input
		usage.OutputTokens += u.Output
		usage.CacheReadTokens += u.CacheRead
		usage.CacheCreationTokens += u.CacheWrite
		usage.CostUSD += u.Cost.Total
		usage.DurationMS += event.Message.Duration
		usage.Models = event.Message.Model
	}
	if strings.TrimSpace(text) == "" {
		if runErr == nil {
			runErr = errors.New("no final message")
		}
		return nil, usage, fmt.Errorf("exited: %v: %s", runErr, excerpt(stderr+" "+stdout, 300))
	}
	output, err := jsonObject(text)
	return output, usage, err
}

// pictureDir copies images into a new directory under the judgment
// directory and returns it with the copies' names.
func (j *judge) pictureDir(images []string) (string, []string, error) {
	dir, err := os.MkdirTemp(j.workdir, "pictures-")
	if err != nil {
		return "", nil, err
	}
	names := make([]string, 0, len(images))
	for i, image := range images {
		raw, err := os.ReadFile(image)
		if err != nil {
			os.RemoveAll(dir)
			return "", nil, err
		}
		name := fmt.Sprintf("picture-%d%s", i+1, strings.ToLower(filepath.Ext(image)))
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
			os.RemoveAll(dir)
			return "", nil, err
		}
		names = append(names, name)
	}
	return dir, names, nil
}

// jsonObject extracts the one JSON object from an agent's final message,
// which may arrive in a code fence.
func jsonObject(text string) (json.RawMessage, error) {
	text = strings.TrimSpace(text)
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("the answer is not a JSON object: %s", excerpt(text, 200))
	}
	raw := json.RawMessage(text[start : end+1])
	if !json.Valid(raw) {
		return nil, fmt.Errorf("the answer is not valid JSON: %s", excerpt(text, 200))
	}
	return raw, nil
}
