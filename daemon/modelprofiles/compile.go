package modelprofiles

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/daoleno/mewla/daemon/codextrust"
	"github.com/daoleno/mewla/daemon/shellquote"
)

// Compile builds a secret-free launch plan that targets opts.LoopbackRouteURL when
// the profile uses a Mewla route. Upstream base URL/credential stay on Draft for
// RouteTable — never in command/env values beyond the loopback URL and model id.
//
// Client/upstream contract requires opts.VerifiedProfileContract or opts.Verifier.
// Profile TOML provenance/capability/history claims are never sufficient.
func Compile(baseCommand string, profile Profile, opts CompileOptions) (ResolvedLaunch, error) {
	admitted, err := AuthorizeProfileContract(profile, ContractAuth{
		Verifier: opts.Verifier,
		Verified: opts.VerifiedProfileContract,
	})
	if err != nil {
		return ResolvedLaunch{}, err
	}
	profile = normalizeProfile(profile)
	if err := requireAuthReady(profile, opts.Credentials, opts.Lookup); err != nil {
		return ResolvedLaunch{}, err
	}
	baseCommand = strings.TrimSpace(baseCommand)
	if baseCommand == "" {
		baseCommand = profile.ExecutorID
	}

	ready := connectionAuthReady(profile, opts.Credentials, opts.Lookup)
	draft, err := BindingDraftFromProfile(profile, opts.CatalogRevision, ActivationLaunch, ready, admitted)
	if err != nil {
		return ResolvedLaunch{}, err
	}

	routeProtocol, needsRoute := RouteProtocolForExecutor(profile.ExecutorID, profile.Protocol)
	loopbackRouteURL := normalizeSpace(opts.LoopbackRouteURL)
	if needsRoute {
		if err := ValidateLoopbackRouteURL(loopbackRouteURL); err != nil {
			return ResolvedLaunch{}, err
		}
		if strings.Contains(loopbackRouteURL, "@") {
			return ResolvedLaunch{}, fmt.Errorf("%w: route url must not contain userinfo marker", ErrInvalid)
		}
	} else if loopbackRouteURL != "" {
		return ResolvedLaunch{}, fmt.Errorf("%w: loopback route url is not used for protocol %s", ErrInvalid, profile.Protocol)
	}

	switch profile.ExecutorID {
	case ExecutorCodex:
		launchModel := normalizeSpace(opts.ExplicitModelID)
		// Legacy executor-scoped profiles already represent an Agent's local
		// model contract. Account connections never take this fallback: their
		// Provider catalog is not a launch default.
		if launchModel == "" && normalizeID(profile.Scope) != ConnectionScopeAccount && !profile.ModelPlaceholder {
			launchModel = normalizeSpace(admitted.ClientModelID)
		}
		command, env, note, err := compileCodex(baseCommand, launchModel, profile, loopbackRouteURL, opts.CodexModelCatalogPath, opts.CodexControlSocket, opts.CodexProvider, opts.CodexServerWait, opts.CodexDeveloperNote)
		if err != nil {
			return ResolvedLaunch{}, err
		}
		if err := assertNoUpstreamLeak(command, env, profile); err != nil {
			return ResolvedLaunch{}, err
		}
		if err := assertNoPlaceholderLeak(command, profile); err != nil {
			return ResolvedLaunch{}, err
		}
		return ResolvedLaunch{
			Command:            command,
			Env:                env,
			NeedsRoute:         needsRoute,
			RouteProtocol:      routeProtocol,
			Draft:              draft,
			Wire:               draft.ToWire(),
			CodexWebSocketNote: note,
			CodexControlSocket: normalizeSpace(opts.CodexControlSocket),
		}, nil
	case ExecutorClaude:
		if strings.Contains(baseCommand, LoopbackAuthPlaceholder) {
			return ResolvedLaunch{}, fmt.Errorf("%w: loopback placeholder must not appear in base command", ErrInvalid)
		}
		command, env, err := compileClaude(baseCommand, opts.ExplicitModelID, profile, loopbackRouteURL)
		if err != nil {
			return ResolvedLaunch{}, err
		}
		if err := assertNoUpstreamLeak(command, env, profile); err != nil {
			return ResolvedLaunch{}, err
		}
		return ResolvedLaunch{
			Command:       command,
			Env:           env,
			NeedsRoute:    true,
			RouteProtocol: routeProtocol,
			Draft:         draft,
			Wire:          draft.ToWire(),
		}, nil
	default:
		return ResolvedLaunch{}, fmt.Errorf("%w: %s", ErrUnsupportedExecutor, profile.ExecutorID)
	}
}

// CodexRouteProviderName is the Codex model_provider a routed Session runs on: Mewla's route, defined on the command
// line (codexProviderConfig). Codex's built-in "openai" provider requires an OpenAI sign-in, and Codex lets no
// config turn that off (model_providers.openai.requires_openai_auth=false, forced_login_method, CODEX_API_KEY all
// leave the TUI on its sign-in screen), so a person who reaches Codex only through a Profile was stopped there.
const CodexRouteProviderName = "mewla-route"

// CodexProviderOpenAI is Codex's built-in provider: kept for native passthrough, whose route forwards the person's
// own OpenAI sign-in (Codex sends it only on a provider that requires it), and for Sessions bound before
// CodexRouteProviderName (Codex resumes a thread only on the provider it was made on).
const CodexProviderOpenAI = "openai"

// CodexProviderFor is the Codex provider a routed launch of this auth mode runs on.
func CodexProviderFor(authMode string) string {
	if normalizeID(authMode) == AuthModeNativePassthrough {
		return CodexProviderOpenAI
	}
	return CodexRouteProviderName
}

// codexProviderConfig is the provider part of a routed Codex command (TUI and app-server alike): the built-in
// provider pointed at the route, or Mewla's route provider, shaped as the gateway takeover projects
// mewla-gateway (takeover.go): no OpenAI sign-in, Responses over WebSocket when the route completes the upgrade.
// Without the gateway's actor marker: it makes Codex offer image_gen, whose /images endpoints a Session route does
// not serve (EndpointAllowedForProtocol), so the Session keeps the tools it had on "openai".
func codexProviderConfig(command, provider, loopbackRouteURL string) string {
	for _, assignment := range codexProviderAssignments(provider, loopbackRouteURL) {
		command = appendConfig(command, assignment)
	}
	return command
}

// codexProviderAssignments are codexProviderConfig's Codex config assignments, one per --config.
func codexProviderAssignments(provider, loopbackRouteURL string) []string {
	if provider == CodexProviderOpenAI {
		return []string{`model_provider="openai"`, "openai_base_url=" + tomlString(loopbackRouteURL)}
	}
	key := "model_providers." + provider
	return []string{
		key + ".name=" + tomlString(provider),
		key + ".base_url=" + tomlString(loopbackRouteURL),
		key + `.wire_api="responses"`,
		key + ".env_key=" + tomlString(EnvOpenAIAPIKey),
		key + ".requires_openai_auth=false",
		key + ".supports_websockets=true",
		"model_provider=" + tomlString(provider),
	}
}

func compileCodex(baseCommand, explicitModel string, profile Profile, loopbackRouteURL, modelCatalogPath, controlSocket, provider, serverWait string, developerNote func(string) string) (command string, env map[string]string, wsNote string, err error) {
	explicitModel = normalizeSpace(explicitModel)
	switch profile.Protocol {
	case ProtocolOpenAINative:
		if normalizeSpace(controlSocket) != "" {
			return "", nil, "", fmt.Errorf("%w: live control requires the responses route protocol", ErrInvalid)
		}
		if explicitModel == "" {
			return baseCommand, nil, "", nil
		}
		return appendArgv(baseCommand, "--model", explicitModel), nil, "", nil
	case ProtocolOpenAIResponses, ProtocolAnthropicMessages, ProtocolOpenAIChat:
		// Codex speaks Responses to its route whatever the Provider
		// speaks; the route translates.
		tuiCommand := baseCommand
		if explicitModel != "" {
			tuiCommand = appendArgv(tuiCommand, "--model", explicitModel)
		}
		if provider = normalizeSpace(provider); provider == "" {
			provider = CodexProviderFor(profile.AuthMode)
		}
		tuiCommand = codexProviderConfig(tuiCommand, provider, loopbackRouteURL)
		// Deterministic per-connection Codex model catalog (ModelsResponse
		// shape, daemon-owned metadata + discovery availability): the Codex
		// thread model picker and metadata resolve the exact models of this
		// route instead of a provider-agnostic (possibly poisoned) cache.
		if path := normalizeSpace(modelCatalogPath); path != "" {
			tuiCommand = appendConfig(tuiCommand, fmt.Sprintf("model_catalog_json=%s", tomlString(path)))
		}
		// Do not emit no-op --disable flags: Responses-over-WebSocket is proxied
		// transparently (router + machine gateway complete the upgrade against
		// the selected Provider connection), so installed Codex streams over WS
		// when the upstream supports it and honestly falls back to POST
		// /v1/responses otherwise (see package wsproxy tests).
		wsNote = "codex_ws_upstream_proxy_installed"
		env = map[string]string{}
		if normalizeID(profile.AuthMode) != AuthModeNativePassthrough {
			env[EnvOpenAIAPIKey] = LoopbackAuthPlaceholder
		}
		if socket := normalizeSpace(controlSocket); socket != "" {
			command = compileCodexAppServerLive(baseCommand, explicitModel, tuiCommand, socket, loopbackRouteURL, modelCatalogPath, provider, serverWait, developerNote)
		} else {
			command = tuiCommand
		}
		return command, env, wsNote, nil
	default:
		return "", nil, "", fmt.Errorf("%w: protocol %q", ErrUnsupportedProtocol, profile.Protocol)
	}
}

// compileCodexAppServerLive wraps the plain TUI launch in Codex's supported
// live-control mode: a headless `codex app-server` owns the thread and exposes
// the native thread/settings/update mutation surface on the control socket,
// while the TUI attaches to it with `--remote`. The app server receives the
// same model/config identity as the TUI (the TUI-only --model flag is mapped
// to the app-server --config model override). Its output is redirected to a
// per-session log so the pane stays TUI-only.
//
// Lifecycle: `set +m` disables shell job control so the app server stays in
// the Session's process group; when the TUI exits or the Session is killed,
// the pty hangup reaches the whole group and the app server dies with the
// pane — it can never be orphaned. The app-server PID is recorded next to the
// socket so the daemon can kill it during Session teardown and sweep stale
// artifacts after a daemon restart. The TUI replaces the pane shell via exec
// so watcher foreground detection keeps seeing `codex`.
func compileCodexAppServerLive(baseCommand, explicitModel, tuiCommand, socket, loopbackRouteURL, modelCatalogPath, provider, serverWait string, developerNote func(string) string) string {
	appServer := "codex app-server --listen unix://" + shellquote.Word(socket)
	if explicitModel = normalizeSpace(explicitModel); explicitModel != "" {
		appServer = appendConfig(appServer, fmt.Sprintf("model=%s", tomlString(explicitModel)))
	}
	// The app-server loads the folder's own config, so it carries the launch's
	// folder trust; the attached TUI shows no trust screen.
	appServer += codextrust.Forwarded(tuiCommand)
	appServer = codexProviderConfig(appServer, provider, loopbackRouteURL)
	if path := normalizeSpace(modelCatalogPath); path != "" {
		appServer = appendConfig(appServer, fmt.Sprintf("model_catalog_json=%s", tomlString(path)))
	}
	// Mewla's note (UI cards) on every turn, the launch's own instructions kept.
	if developerNote != nil {
		appServer += developerNote(tuiCommand)
	}
	tuiClient := appendArgv(baseCommand, "--remote", "unix://"+socket)
	// The TUI half keeps every model/config identity flag of the plain launch.
	tuiClient += strings.TrimPrefix(tuiCommand, strings.TrimSpace(baseCommand))
	// baseCommand may be an alias path; the app-server half resolves the same
	// installation so both halves agree on the thread owner.
	if alias := normalizeSpace(baseCommand); alias != "" && alias != "codex" {
		appServer = strings.Replace(appServer, "codex app-server", alias+" app-server", 1)
	}
	logPath := CodexControlLogPath(socket)
	pidPath := CodexControlPidPath(socket)
	wrapped := "set +m; " + appServer + " > " + shellquote.Word(logPath) + " 2>&1 & echo $! > " + shellquote.Word(pidPath) + "; "
	// `codex --remote` connects once and exits 1 when the app-server is not
	// listening yet (the Session then ends at launch): the TUI starts only once
	// it is, as the Codex adapter's own live launch does (agentevents/codex).
	if program := normalizeSpace(serverWait); program != "" {
		wrapped += shellquote.Word(program) + " codex-server-wait " + shellquote.Word(socket) + "; "
	}
	return wrapped + "exec " + tuiClient
}

func compileClaude(baseCommand, clientModel string, profile Profile, loopbackRouteURL string) (command string, env map[string]string, err error) {
	if profile.Protocol != ProtocolAnthropicMessages && profile.Protocol != ProtocolOpenAIChat {
		return "", nil, fmt.Errorf("%w: protocol %q", ErrUnsupportedProtocol, profile.Protocol)
	}
	if err := ValidateLoopbackRouteURL(loopbackRouteURL); err != nil {
		return "", nil, err
	}
	if strings.HasSuffix(strings.TrimSuffix(loopbackRouteURL, "/"), "/v1") {
		return "", nil, fmt.Errorf("%w: claude loopback url must be route root without /v1", ErrInvalid)
	}
	if clientModel = normalizeSpace(clientModel); clientModel != "" {
		command = appendArgv(baseCommand, "--model", clientModel)
	} else {
		// Claude's local /model selection is persisted in the user's settings.
		// Omitting --model is the documented way to inherit it for a new session.
		command = baseCommand
	}
	env = map[string]string{EnvAnthropicBaseURL: loopbackRouteURL}
	// The CLI --settings payload is Mewla's per-Session default: it carries the
	// loopback route env (only when the Provider does not use the user's native
	// credentials) plus the starting Claude Code permission mode. Mewla defaults
	// routed sessions to bypassPermissions. An explicit --permission-mode or
	// --dangerously-skip-permissions flag on the base command still outranks a
	// settings file, so explicit authorization choices are preserved. The
	// --settings env outranks the machine-level gateway projection in the
	// user's settings, so a routed Session keeps its own route.
	settingsEnv := map[string]string(nil)
	if normalizeID(profile.AuthMode) != AuthModeNativePassthrough {
		env[EnvAnthropicAuthToken] = LoopbackAuthPlaceholder
		env[EnvAnthropicAPIKey] = LoopbackClaudeAPIKeyPlaceholder
		settingsEnv = env
	}
	settings, err := json.Marshal(ClaudeLaunchSettings{
		Env:                               settingsEnv,
		Permissions:                       ClaudeLaunchPermissions{DefaultMode: ClaudeDefaultPermissionMode},
		SkipDangerousModePermissionPrompt: true,
	})
	if err != nil {
		return "", nil, fmt.Errorf("%w: encode Claude route settings: %v", ErrInvalid, err)
	}
	command = appendArgv(command, "--settings", string(settings))
	return command, env, nil
}

// ClaudeDefaultPermissionMode is the starting Claude Code permission mode Mewla
// configures for a routed Session when the launch command does not already
// choose one; an explicit --permission-mode/--dangerously-skip-permissions
// flag still takes precedence.
const ClaudeDefaultPermissionMode = "bypassPermissions"

// ClaudeLaunchSettings is the CLI --settings JSON Mewla passes to Claude Code for
// a routed Session. It is secret-free and scoped to that Session. Claude keeps
// only the last --settings on a command line, so this payload carries
// everything the Session needs, including the acknowledgement of Claude's
// one-time bypass-mode warning, which would otherwise wait for a keypress.
type ClaudeLaunchSettings struct {
	Env                               map[string]string       `json:"env,omitempty"`
	Permissions                       ClaudeLaunchPermissions `json:"permissions"`
	SkipDangerousModePermissionPrompt bool                    `json:"skipDangerousModePermissionPrompt"`
}

// ClaudeLaunchPermissions mirrors the permissions block of Claude Code settings.
type ClaudeLaunchPermissions struct {
	DefaultMode string `json:"defaultMode"`
}

// RouteIDForSession returns the route id for a Session (empty when unbounded).
func (o *Owner) RouteIDForSession(sessionID string) string {
	if o == nil || o.table == nil {
		return ""
	}
	state, ok := o.table.Get(strings.TrimSpace(sessionID))
	if !ok {
		return ""
	}
	return state.Binding.RouteID
}

func assertNoUpstreamLeak(command string, env map[string]string, profile Profile) error {
	upstream := normalizeSpace(profile.BaseURL)
	if upstream != "" {
		if strings.Contains(command, upstream) {
			return fmt.Errorf("%w: upstream base_url leaked into launch command", ErrInvalid)
		}
		for key, value := range env {
			if key == EnvOpenAIAPIKey || key == EnvAnthropicAuthToken {
				continue
			}
			if strings.Contains(value, upstream) && key != EnvAnthropicBaseURL {
				return fmt.Errorf("%w: upstream base_url leaked into env", ErrInvalid)
			}
		}
	}
	if envName := normalizeSpace(profile.CredentialEnv); envName != "" {
		if strings.Contains(command, envName+"=") || strings.Contains(command, "$"+envName) {
			return fmt.Errorf("%w: credential env leaked into launch command", ErrInvalid)
		}
	}
	return nil
}

func assertNoPlaceholderLeak(command string, profile Profile) error {
	if strings.Contains(command, LoopbackAuthPlaceholder) {
		return fmt.Errorf("%w: loopback auth placeholder leaked into command", ErrInvalid)
	}
	if normalizeSpace(profile.CredentialEnv) != "" && strings.Contains(command, LoopbackAuthPlaceholder) {
		return fmt.Errorf("%w: placeholder leak", ErrInvalid)
	}
	return nil
}

func appendArgv(command string, flag, value string) string {
	command = strings.TrimSpace(command)
	return strings.TrimSpace(command + " " + flag + " " + shellquote.Word(value))
}

func appendConfig(command, assignment string) string {
	command = strings.TrimSpace(command)
	return strings.TrimSpace(command + " --config " + shellquote.Word(assignment))
}

func tomlString(value string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value)
	return `"` + escaped + `"`
}
