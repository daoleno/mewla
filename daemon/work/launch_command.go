package work

import (
	"fmt"
	"slices"
	"strings"

	"github.com/daoleno/mewla/daemon/agentmodels"
	"github.com/daoleno/mewla/daemon/shellquote"
)

// launchModelFlags is one client's verified per-launch selection surface.
// Empty reasoning means the CLI has no reasoning flag. Which levels a flag
// takes is never written here: the installed agent is asked (agentmodels).
type launchModelFlags struct {
	model     []string // accepted spellings; the first is emitted
	reasoning []string
}

// Checked against each CLI's --help: claude --model/--effort, pi
// --model/--thinking, grok --model/--reasoning-effort. OpenCode 2's
// interactive client has no model flag; it uses the model saved in OpenCode.
// Codex has its own parser in codex_worker_command.go.
var launchModelFlagsByProvider = map[string]launchModelFlags{
	WorkerProviderClaude: {model: []string{"--model"}, reasoning: []string{"--effort"}},
	WorkerProviderPi:     {model: []string{"--model"}, reasoning: []string{"--thinking"}},
	WorkerProviderGrok:   {model: []string{"--model", "-m"}, reasoning: []string{"--reasoning-effort", "--effort"}},
	// agy --model takes a model id from `agy models` (gemini-4-neon-high) or
	// its family (gemini-4-neon); --effort is the thinking level. An id that
	// already names a level takes no -reasoning (withLaunchModel).
	WorkerProviderAntigravity: {model: []string{"--model"}, reasoning: []string{"--effort"}},
}

// ResolveWorkerCommand resolves one launch command from the catalog or an
// explicit command. Delegated launches apply the provider's autonomy contract
// and the per-launch model and reasoning Brain chose; an option the client
// cannot honor is an error, never silently dropped.
func (c *ExecutorConfig) ResolveWorkerCommand(executor, explicitCommand, model, reasoning string, delegated bool) (string, error) {
	executor = strings.TrimSpace(executor)
	command := strings.TrimSpace(explicitCommand)
	model, reasoning = strings.TrimSpace(model), strings.TrimSpace(reasoning)
	var provider string
	if command != "" {
		provider = InferWorkerProvider(command)
	} else {
		if executor == "" {
			return "", fmt.Errorf("%w: executor is required", ErrUnknownExecutor)
		}
		var e Executor
		ok := false
		if c != nil {
			e, ok = c.ByName[executor]
		}
		if !ok {
			return "", fmt.Errorf("%w: %s", ErrUnknownExecutor, executor)
		}
		worker := NewWorkerExecutor(executor, e)
		command, provider = worker.Command, worker.Provider
	}
	if !delegated {
		return command, nil
	}
	if provider == WorkerProviderCodex {
		return codexWorkerCommand(command, model, reasoning, true)
	}
	command, err := withLaunchModel(provider, command, model, reasoning)
	if err != nil {
		return "", err
	}
	return PrepareDelegatedCommand(provider, command)
}

// ResolveScheduledActionCommand is ResolveWorkerCommand for Calendar's
// unattended launch: the same catalog lookup and the same per-launch model and
// reasoning rules (and errors) as a Worker spawn, then Calendar's unattended
// contract. Without a model or reasoning it is exactly ScheduledActionCommand.
func (c *ExecutorConfig) ResolveScheduledActionCommand(executor, model, reasoning string) (string, error) {
	executor = strings.TrimSpace(executor)
	model, reasoning = strings.TrimSpace(model), strings.TrimSpace(reasoning)
	var e Executor
	ok := false
	if c != nil && executor != "" {
		e, ok = c.ByName[executor]
	}
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrUnknownExecutor, executor)
	}
	if model != "" || reasoning != "" {
		worker := NewWorkerExecutor(executor, e)
		var command string
		var err error
		if worker.Provider == WorkerProviderCodex {
			command, err = codexWorkerCommand(worker.Command, model, reasoning, false)
		} else {
			command, err = withLaunchModel(worker.Provider, worker.Command, model, reasoning)
		}
		if err != nil {
			return "", err
		}
		e.Command = command
	}
	return ScheduledActionCommand(executor, e)
}

// withLaunchModel replaces any model/reasoning options already in command with
// the requested ones, so a catalog command never carries two values.
func withLaunchModel(provider, command, model, reasoning string) (string, error) {
	if model == "" && reasoning == "" {
		return command, nil
	}
	if strings.ContainsAny(model+reasoning, "\x00\r\n") {
		return "", fmt.Errorf("invalid model or reasoning value")
	}
	flags, ok := launchModelFlagsByProvider[provider]
	if !ok {
		return "", fmt.Errorf("client %q has no per-launch model/reasoning option; omit -model and -reasoning to use its native selection", firstNonEmpty(provider, WorkerProviderCustom))
	}
	if reasoning != "" {
		if len(flags.reasoning) == 0 {
			return "", fmt.Errorf("client %q has no per-launch reasoning option; omit -reasoning", provider)
		}
		if err := agentmodels.CheckLevel(provider, LaunchProgram(command), model, reasoning); err != nil {
			return "", err
		}
	}
	// The levels are asked only where the model's own name may carry one.
	levels := []string{reasoning}
	if named := provider == WorkerProviderPi && strings.Contains(model, ":") || provider == WorkerProviderAntigravity && strings.Contains(model, "-"); named && reasoning != "" {
		if known, err := agentmodels.Levels(provider, LaunchProgram(command), ""); err == nil {
			levels = known
		}
	}
	if provider == WorkerProviderPi && reasoning != "" {
		if _, level, found := strings.Cut(model, ":"); found && slices.Contains(levels, level) {
			return "", fmt.Errorf("pi model %q already carries a thinking level; pass the level only with -reasoning", model)
		}
	}
	if provider == WorkerProviderAntigravity && reasoning != "" {
		for _, level := range levels {
			if strings.HasSuffix(model, "-"+level) {
				return "", fmt.Errorf("agy model %q already names a thinking level; pass its family (%s) with -reasoning, or omit -reasoning", model, strings.TrimSuffix(model, "-"+level))
			}
		}
	}
	fields, ok := shellquote.Fields(command)
	options, inspectable := inspectLaunchCommandOptions(command)
	if !ok || !inspectable || options.terminated {
		return "", fmt.Errorf("per-launch model/reasoning requires a direct %s command without shell composition or -- terminator", provider)
	}
	args := fields[:len(fields)-len(options.argv)]
	args = append([]string{}, args...)
	var drop []string
	if model != "" {
		drop = append(drop, flags.model...)
	}
	if reasoning != "" {
		drop = append(drop, flags.reasoning...)
	}
	for i := 0; i < len(options.argv); i++ {
		arg := options.argv[i]
		key, _, equals := strings.Cut(arg, "=")
		if slices.Contains(drop, key) {
			if !equals {
				i++
			}
			continue
		}
		args = append(args, arg)
	}
	if model != "" {
		args = append(args, flags.model[0], model)
	}
	if reasoning != "" {
		args = append(args, flags.reasoning[0], reasoning)
	}
	return joinLaunchTokens(args), nil
}
