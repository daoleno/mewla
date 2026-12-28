package watch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// Judgment runs on the executor routing.md names for it (judge_routing.go),
// or else on an agent the person actually has. Without a valid row it tries
// the Brain host's executor first, then the last one that worked, then the rest in a
// fixed order, skipping any that is not installed. Every agent runs the same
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

// askable is order for a run that says who may answer it: a step that needs
// the web is only ever asked of Claude, the one agent that gets the web here,
// and a strict one only of the first agent. The error says why nobody is.
func (j *judge) askable() ([]judgeAgent, error) {
	order := j.order()
	if len(order) == 0 {
		return nil, errors.New("judgment needs Claude Code, Codex or Pi installed")
	}
	if j.web && order[0].name != "claude" {
		if route, _ := j.routed(); route.Executor != "" {
			return nil, fmt.Errorf("%s needs the web, which only claude gets here, and routing.md names %s for it", j.task(), route.Executor)
		}
		for _, agent := range order {
			if agent.name == "claude" {
				return []judgeAgent{agent}, nil
			}
		}
		return nil, fmt.Errorf("%s needs the web, which only Claude Code gets here, and it is not installed", j.task())
	}
	if j.web || j.strict {
		order = order[:1]
	}
	return order, nil
}

// expected names the agent and model the next run would use first.
func (j *judge) expected() (string, string) {
	order := j.order()
	if len(order) == 0 {
		return "", ""
	}
	route, _ := j.routed()
	if route.Model != "" {
		return order[0].name, route.Model
	}
	if order[0].name == "claude" {
		return "claude", judgeClaudeModel
	}
	if order[0].name == "codex" {
		if provider, err := resolveCodexProvider(); err == nil && provider.Model != "" {
			return "codex", provider.Model
		}
	}
	return order[0].name, "default"
}

// runAgents asks each installed agent in turn until one answers.
func (j *judge) runAgents(ctx context.Context, system, prompt, schema string) (json.RawMessage, Usage, error) {
	return j.runAgentsWith(ctx, system, prompt, schema, nil)
}

// runAgentsWith is runAgents with pictures the model looks at. An agent that
// cannot be shown pictures here fails, and the next one is tried.
func (j *judge) runAgentsWith(ctx context.Context, system, prompt, schema string, images []string) (json.RawMessage, Usage, error) {
	order, err := j.askable()
	if err != nil {
		return nil, Usage{}, err
	}
	if err := os.MkdirAll(j.workdir, 0o700); err != nil {
		return nil, Usage{}, err
	}
	route, _ := j.routed()
	var failures []string
	for _, agent := range order {
		path, err := j.lookPath(agent.name)
		if err != nil {
			continue
		}
		output, usage, err := agent.run(ctx, j, path, route, system, prompt, schema, images)
		if err == nil {
			usage.Executor = agent.name
			j.mu.Lock()
			j.lastGood = agent.name
			j.mu.Unlock()
			return output, usage, nil
		}
		if ctx.Err() != nil {
			return nil, usage, ctx.Err()
		}
		failures = append(failures, agent.name+": "+err.Error())
	}
	return nil, Usage{}, errors.New(strings.Join(failures, "; "))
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
	command := exec.CommandContext(ctx, path, args...)
	command.Dir = dir
	command.Stdin = strings.NewReader(stdin)
	// A judgment reaches only the model provider: Claude Code sends no
	// telemetry, error reports or update checks (codex is told so in its
	// arguments, codexQuiet).
	command.Env = append(append(os.Environ(), "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"), env...)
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
		tools = strings.TrimPrefix(tools+",WebSearch,WebFetch", ",")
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
	if j.web {
		// Every step, one JSON object a line, so what it opened is known; the
		// last line is what --output-format json prints.
		args[slices.Index(args, "json")] = "stream-json"
		args = append(args, "--verbose")
	}
	if effort := firstNonEmpty(route.Effort, j.effort); effort != "" {
		args = append(args, "--effort", effort)
	}
	var env []string
	if j.strict {
		// The person's CLAUDE.md names their projects and accounts; a step
		// that writes for strangers or searches the web has no use for it.
		env = append(env, "CLAUDE_CODE_DISABLE_CLAUDE_MDS=1")
	}
	stdout, stderr, runErr := j.commandEnv(ctx, dir, env, path, prompt, args...)
	var opened []string
	var pages map[string]string
	if j.web {
		stdout, opened, pages = claudeSteps(stdout)
	}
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
		CostUSD: result.TotalCostUSD, DurationMS: result.DurationMS, Opened: opened, Pages: pages,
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
		return nil, usage, fmt.Errorf("no structured output (%s): %s", result.TerminalReason, excerpt(result.Result, 300))
	}
	return result.StructuredOutput, usage, nil
}

// claudeSteps reads claude -p --output-format stream-json: its result line, and
// the pages WebFetch came back with and what it told of them.
func claudeSteps(stdout string) (result string, opened []string, pages map[string]string) {
	asked := map[string]string{}
	pages = map[string]string{}
	for _, line := range strings.Split(stdout, "\n") {
		var step struct {
			Type    string `json:"type"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &step) != nil {
			continue
		}
		if step.Type == "result" {
			result = line
			continue
		}
		// A user's content may be plain text; only blocks matter here.
		var blocks []struct {
			Type  string `json:"type"`
			ID    string `json:"id"`
			Name  string `json:"name"`
			Input struct {
				URL string `json:"url"`
			} `json:"input"`
			ToolUseID string          `json:"tool_use_id"`
			IsError   bool            `json:"is_error"`
			Content   json.RawMessage `json:"content"`
		}
		if json.Unmarshal(step.Message.Content, &blocks) != nil {
			continue
		}
		for _, block := range blocks {
			switch {
			case block.Type == "tool_use" && block.Name == "WebFetch":
				asked[block.ID] = block.Input.URL
			case block.Type == "tool_result" && !block.IsError && asked[block.ToolUseID] != "" &&
				// WebFetch does not follow a page to another site: it says where it went.
				!bytes.Contains(block.Content, []byte("REDIRECT DETECTED")):
				at := asked[block.ToolUseID]
				opened = append(opened, at)
				pages[at] += blockText(block.Content) + "\n"
			}
		}
	}
	if result == "" {
		// No result line: what it printed says why.
		return stdout, opened, pages
	}
	return result, opened, pages
}

// blockText is a tool result's text, which is a string or a list of blocks.
func blockText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(content, &blocks)
	var out []string
	for _, block := range blocks {
		out = append(out, block.Text)
	}
	return strings.Join(out, "\n")
}

// runCodex uses codex exec with the person's own sign-in but not their
// config, so no hooks, MCP servers or custom instructions load; only the
// provider and model the config names are passed back (judge_codex_provider.go).
// It runs read-only in an empty directory and keeps no session.
func runCodex(ctx context.Context, j *judge, path string, route judgeRoute, system, prompt, schema string, images []string) (json.RawMessage, Usage, error) {
	provider, err := resolveCodexProvider()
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
	if model != "" {
		args = append(args, "-m", model)
	}
	for _, image := range images {
		args = append(args, "-i", image)
	}
	stdout, stderr, runErr := j.commandEnv(ctx, j.workdir, provider.Env, path, "# Instructions\n\n"+system+"\n\n# Input\n\n"+prompt, append(args, "-")...)
	var usage Usage
	for _, line := range strings.Split(stdout, "\n") {
		var event struct {
			Type  string `json:"type"`
			Usage struct {
				Input       int `json:"input_tokens"`
				Cached      int `json:"cached_input_tokens"`
				CacheWrite  int `json:"cache_write_input_tokens"`
				Output      int `json:"output_tokens"`
				ReasonedOut int `json:"reasoning_output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(line), &event) == nil && event.Type == "turn.completed" {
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
	stdout, stderr, runErr := j.command(ctx, path, prompt, args...)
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
