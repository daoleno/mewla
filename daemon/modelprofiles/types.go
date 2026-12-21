// Package modelprofiles owns the daemon Model Profiles catalog, per-Session
// RouteBinding state, the pure launch compiler, the thin same-protocol loopback
// routing runtime, and the durable route-state codec. It never stores or
// returns API-key values.
//
// First-slice executors are Codex (Responses) and Claude Code (Anthropic
// Messages). OpenCode is not part of the public capability/compiler/router
// surface. ClientModelContract (immutable CLI catalog model + envelope) is
// separate from UpstreamModel (mutable route target).
package modelprofiles

import (
	"errors"
	"fmt"
)

// Profile protocols (catalog / capability matrix).
const (
	ProtocolOpenAINative      = "openai_native"
	ProtocolOpenAIResponses   = "openai_responses"
	ProtocolAnthropicMessages = "anthropic_messages"
	// ProtocolOpenAIChat is OpenAI Chat Completions, which neither agent
	// speaks: the route translates (package translate).
	ProtocolOpenAIChat = "openai_chat"
)

// Route protocols spoken by the Mewla-owned loopback (same-protocol pass-through).
const (
	RouteProtocolResponses         = "responses"
	RouteProtocolAnthropicMessages = "anthropic_messages"
)

// Opaque-history domains are provider/model-specific strings from a trusted
// verifier (see DeriveOpaqueHistoryDomain). There is no protocol-wide default
// compatibility domain.
const HistoryDomainNone = "none"

const (
	ExecutorCodex  = "codex"
	ExecutorClaude = "claude"
)

// Upstream auth injection modes (secret-free; values resolved at request time).
const (
	AuthModeNone              = "none"
	AuthModeBearerEnv         = "bearer_env"
	AuthModeXAPIKeyEnv        = "x_api_key_env"
	AuthModeNativePassthrough = "native_passthrough"
)

const (
	ActivationDefaultSelection = "default_selection"
	ActivationLaunch           = "launch"
	ActivationActiveSession    = "active_session"
)

// ActiveSwitchRouteBinding is advertised only for routed profile protocols.
const ActiveSwitchRouteBinding = "route_binding"

const (
	ProjectionNativeArgs = "native_args"
	ProjectionEnvBaseURL = "env_base_url"
)

// EnvAnthropicBaseURL is the Claude Code gateway override.
const EnvAnthropicBaseURL = "ANTHROPIC_BASE_URL"

// MaxModelIDLength caps opaque model identifiers (including org/model forms).
const MaxModelIDLength = 256

// MaxProviderNameLength caps the user-facing Provider display name. Names are
// the primary user-facing identity and are unique case-insensitively across
// the Provider list.
const MaxProviderNameLength = 64

// MaxRouteHistoryEvents bounds in-memory / durable activation history growth.
const MaxRouteHistoryEvents = 64

// ClientModelContract provenance. Strings never prove catalog metadata; an
// explicit verified source is required. Unverified / empty provenance fails closed.
const (
	ContractProvenanceBuiltinCatalog = "builtin_catalog"
	ContractProvenanceVerifiedAlias  = "verified_alias"
	// ContractProvenanceConfiguredCompatibility means UpstreamEnvelope is the
	// daemon-owned ClientModelContract envelope applied as a configured
	// compatibility mapping — not a claim that upstream capabilities were probed.
	ContractProvenanceConfiguredCompatibility = "configured_compatibility"
	// ContractProvenanceOpaquePassthrough admits an exact, syntactically valid
	// model slug without claiming daemon-owned capability metadata for it.
	ContractProvenanceOpaquePassthrough = "opaque_passthrough"
)

// Official upstream hosts for AuthModeNativePassthrough are decided by
// isNativePassthroughHost (immutable). Do not export a mutable allowlist map.

var (
	ErrNotFound            = errors.New("model profile not found")
	ErrConflict            = errors.New("model profile revision conflict")
	ErrInvalid             = errors.New("invalid model profile")
	ErrUnsupportedExecutor = errors.New("executor does not support model profiles")
	ErrUnsupportedProtocol = errors.New("protocol is not supported for executor")
	ErrDuplicateID         = errors.New("model profile id already exists")
	// ErrDuplicateName means another Provider already uses the same display
	// name (case-insensitive). Names are the user-facing identity.
	ErrDuplicateName              = errors.New("provider name already exists")
	ErrRouteRequired              = errors.New("mewla loopback route url is required")
	ErrBindingNotFound            = errors.New("session route binding not found")
	ErrBindingConflict            = errors.New("session route binding generation conflict")
	ErrBindingExecutorMismatch    = errors.New("route binding cannot change executor")
	ErrBindingSessionRequired     = errors.New("session id is required for route binding")
	ErrBindingNotRouted           = errors.New("session is not routed; active switch unsupported")
	ErrBindingProtocolChange      = errors.New("route protocol class cannot change on active switch")
	ErrBindingContractChange      = errors.New("client model contract cannot change on active switch")
	ErrBindingHistoryDomain       = errors.New("opaque-history compatibility domain mismatch")
	ErrBindingHistoryState        = errors.New("opaque-history state prevents domain change")
	ErrRequestBodyNotPortable     = errors.New("request history is not portable across providers")
	ErrBindingBusy                = errors.New("route has in-flight requests; cross-domain activate denied")
	ErrContractUnverified         = errors.New("profile contract provenance is unverified")
	ErrEnvelopeIncompatible       = errors.New("upstream capability envelope cannot support client envelope")
	ErrCredentialNotReady         = errors.New("credential environment variable is not ready")
	ErrCredentialStoreUnavailable = errors.New("credential store unavailable")
	ErrCredentialStoreFailed      = errors.New("credential store operation failed")
	ErrDiscoveryCacheInvalid      = errors.New("provider discovery cache invalid")
	ErrDiscoveryPersistFailed     = errors.New("provider discovery cache persist failed")
	// ErrConnectionTestFailed: a connection test reached no answer it could use (refused, unreachable, an HTTP error); the message says why.
	ErrConnectionTestFailed = errors.New("provider connection test failed")
	ErrInternalNotWire      = errors.New("modelprofiles: internal type cannot be JSON-marshaled; use ToWire")
	ErrPersistDirSync       = errors.New("model profile file renamed but directory sync failed")

	ErrRouteNotFound               = errors.New("route not found")
	ErrRouteAdmissionDenied        = errors.New("route admission denied")
	ErrRoutePathMismatch           = errors.New("route path mismatch")
	ErrRouteProtocolMismatch       = errors.New("route protocol mismatch")
	ErrRouteMethodMismatch         = errors.New("route method mismatch")
	ErrRouteWebSocket              = errors.New("websocket upgrade rejected")
	ErrRequestBodyTooLarge         = errors.New("request body too large")
	ErrRequestBodyMalformed        = errors.New("request body malformed")
	ErrResponsesFeatureUnsupported = errors.New("responses feature unsupported by upstream capability envelope")
	ErrUpstreamInvalid             = errors.New("upstream invalid")
	// ErrModelUnsupported is returned when a model is empty or is rejected by a
	// reliable connection catalog during request preflight. A live/LKG catalog
	// or explicit exposed policy may reject an unsupported model; without that
	// reliable evidence, a syntactically valid model remains opaque pass-through
	// and the upstream decides whether it can serve it.
	ErrModelUnsupported = errors.New("model is not supported for managed Codex")
	// ErrReasoningEffortUnsupported means the requested Reasoning Effort is not
	// admitted by the target Codex client model's daemon-owned effort contract.
	// Activation fails inline and the old route is kept — an invalid effort is
	// never sent upstream.
	ErrReasoningEffortUnsupported = errors.New("reasoning effort is not supported by the client model")
	ErrUpstreamSSRF               = errors.New("upstream address blocked")
	ErrUpstreamRedirect           = errors.New("upstream redirect rejected")
	ErrRouteSnapshotInvalid       = errors.New("route snapshot invalid")
	ErrProfileInUse               = errors.New("model profile is in use by a session")
	ErrListenerFailed             = errors.New("route listener failed")
	ErrLaunchCleanupIncomplete    = errors.New("launch cleanup incomplete")
	// ErrSessionStillLive means KillSession failed and the Session is still
	// confirmed present — route ownership must be preserved.
	ErrSessionStillLive = errors.New("session still live after kill failure")
	// ErrSessionLivenessUnknown means a post-kill liveness probe failed or was
	// ambiguous — not proof of absence, so the route must be preserved.
	ErrSessionLivenessUnknown = errors.New("session liveness probe ambiguous")
)

// SessionLiveness distinguishes present, absent and unobservable sessions.
// Startup may reclaim absent sessions; a failed teardown still requires its
// resource cleanup to succeed before releasing a route.
type SessionLiveness int

const (
	SessionLivenessUnknown SessionLiveness = iota
	SessionLivenessPresent
	SessionLivenessAbsent
)

// Codex Reasoning Effort values (OpenAI Responses API `reasoning.effort`,
// mirrored by Codex `model_reasoning_effort`). `none`/`max`/`ultra` are
// ChatGPT-tier presets and are never Mewla-admitted Session efforts.
const (
	// ReasoningEffortNone is the native Codex wire value for "no explicit
	// effort" (the model's documented default applies). Codex 0.147 models the
	// default as ReasoningEffort::None ("none" on the wire, "default" in the
	// TUI footer) and it is the ONLY native value that resets an explicit
	// thread effort. Mewla's empty-effort (model default) semantic maps to this
	// value at every native boundary and is normalized back to "" at every
	// Mewla boundary.
	ReasoningEffortNone    = "none"
	ReasoningEffortMinimal = "minimal"
	ReasoningEffortLow     = "low"
	ReasoningEffortMedium  = "medium"
	ReasoningEffortHigh    = "high"
	ReasoningEffortXHigh   = "xhigh"
	ReasoningEffortMax     = "max"
)

// Profile is durable catalog upstream metadata (secret-free values only).
// Account-scoped Provider connections (Scope=account) belong to exactly one
// product client and omit executor/protocol/client_model/auth_mode; those are
// compiled for that client at launch/activate.
type Profile struct {
	ID   string `toml:"id" json:"id"`
	Name string `toml:"name" json:"name"`
	// Slug is the stable public Provider identifier used in gateway model ids.
	// ID remains the canonical random connection identity.
	Slug  string `toml:"slug,omitempty" json:"slug,omitempty"`
	Scope string `toml:"scope,omitempty" json:"scope,omitempty"`
	// Client scopes an account connection to exactly one product client.
	Client        string `toml:"client,omitempty" json:"client,omitempty"`
	ExecutorID    string `toml:"executor_id,omitempty" json:"executor_id,omitempty"`
	ProviderID    string `toml:"provider_id" json:"provider_id"`
	ProviderLabel string `toml:"provider_label" json:"provider_label"`
	Protocol      string `toml:"protocol,omitempty" json:"protocol,omitempty"`
	// ClientModel is the CLI-visible model id string from durable catalog input.
	// Establishing a ClientModelContract requires daemon ContractAuth — TOML alone
	// never authorizes this field.
	ClientModel string `toml:"client_model,omitempty" json:"client_model,omitempty"`
	// ClientModelProvenance is optional durable description only (builtin_catalog /
	// verified_alias). User-editable TOML may claim either label; that claim is
	// never treated as authorization by ValidateProfile or contract establishment.
	ClientModelProvenance string `toml:"client_model_provenance,omitempty" json:"client_model_provenance,omitempty"`
	// Model is Advanced/Custom manual upstream model only on durable account
	// connections. Curated account connections leave it empty; defaults and
	// Session activation own model selection. Legacy executor-scoped profiles
	// may still store a catalog model.
	Model string `toml:"model,omitempty" json:"model,omitempty"`
	// ImageModel, on a Codex connection, replaces the model of Codex's built-in
	// image_gen requests (/v1/images/generations and /v1/images/edits) at the
	// machine gateway. Codex always names gpt-image-2; empty keeps that request
	// byte-for-byte.
	ImageModel string `toml:"image_model,omitempty" json:"image_model,omitempty"`
	// Fallback is the connection, of the same agent, a model request goes to
	// when this one fails before the agent heard anything (see failover).
	Fallback string `toml:"fallback,omitempty" json:"fallback,omitempty"`
	// ReasoningEffort is an ephemeral compile-only carrier for Session effort
	// activation (same pattern as ModelPlaceholder). It is never durable and
	// never a connection setting: the Session route owns the override and
	// Settings stays Provider/Model-only. Empty means no override.
	ReasoningEffort string `toml:"-" json:"-"`
	// ModelPlaceholder is an internal compile-only marker set when a connection
	// has no explicit upstream model and compilation falls back to the client
	// contract id for probe validation. It is never durable (toml/json excluded).
	// For managed Codex and Claude it produces request-level model routing: a
	// reliable live/LKG catalog or explicit exposed policy may preflight reject,
	// while an unreliable/empty catalog passes the opaque request model through
	// and lets the upstream decide.
	ModelPlaceholder bool   `toml:"-" json:"-"`
	BaseURL          string `toml:"base_url,omitempty" json:"base_url,omitempty"`
	AuthMode         string `toml:"auth_mode,omitempty" json:"auth_mode,omitempty"`
	CredentialEnv    string `toml:"credential_env,omitempty" json:"credential_env,omitempty"`
	// CredentialRef is the opaque active credential-slot reference (never a
	// secret). Legacy rows leave it empty and resolve the canonical
	// provider:<id> ref; unified edits stage a fresh provider:<id>:<token> ref
	// and flip this field in the same atomic catalog commit that changes
	// Name/Base URL, so routing observes either the complete old version or
	// the complete new version.
	CredentialRef string `toml:"credential_ref,omitempty" json:"credential_ref,omitempty"`
	// HistoryDomain is optional durable description only — never authorization.
	HistoryDomain string `toml:"history_domain,omitempty" json:"history_domain,omitempty"`
	// UpstreamAPI is the API a saved Provider connection's endpoint speaks
	// when it is not its agent's own (openai_chat, anthropic_messages or
	// openai_responses), found by probing the endpoint when it is tested or
	// saved. Empty is the agent's own API. The route translates between the
	// two.
	UpstreamAPI string `toml:"upstream_api,omitempty" json:"upstream_api,omitempty"`
}

// Catalog is the secret-free view of the durable profile store (settings CRUD).
type Catalog struct {
	Revision int64             `json:"revision"`
	Profiles []Profile         `json:"profiles"`
	Defaults map[string]string `json:"defaults"`
}

// ProfileView is catalog profile plus readiness for settings (never secret values).
type ProfileView struct {
	Profile
	CredentialReady bool `json:"credential_ready"`
}

// ProtocolCapability is profile/routing-specific capability advertisement.
type ProtocolCapability struct {
	Protocol      string `json:"protocol"`
	Routed        bool   `json:"routed"`
	RouteProtocol string `json:"route_protocol,omitempty"`
	ActiveSwitch  string `json:"active_switch,omitempty"`
}

// ExecutorCapabilities advertises launch projection and per-protocol switch support.
type ExecutorCapabilities struct {
	ExecutorID     string               `json:"executor_id"`
	Supported      bool                 `json:"supported"`
	Protocols      []ProtocolCapability `json:"protocols,omitempty"`
	RouteProtocols []string             `json:"route_protocols,omitempty"`
	Projection     string               `json:"projection,omitempty"`
}

// CompileOptions configures Compile, including required contract authorization.
// Supply Verifier or VerifiedProfileContract; Profile TOML claims are never sufficient.
// Credentials is consulted for readiness only; secret values never enter launch env.
type CompileOptions struct {
	LoopbackRouteURL        string
	CatalogRevision         int64
	CodexModelCatalogPath   string // per-connection Codex ModelsResponse JSON (responses protocol)
	Lookup                  func(string) (string, bool)
	Credentials             CredentialStore
	Verifier                ProfileContractVerifier
	VerifiedProfileContract VerifiedProfileContract
	// ExplicitModelID is a per-session model requested by the Agent UI. An
	// empty value preserves the executor's local model configuration (Claude's
	// /model setting in ~/.claude/settings.json).
	ExplicitModelID string
	// CodexControlSocket, when set, launches the Codex session in app-server
	// live-control mode: a headless `codex app-server` owns the thread and the
	// TUI attaches via `--remote`, exposing the native thread/settings/update
	// mutation surface to the daemon. Only meaningful for ExecutorCodex with
	// the responses route protocol.
	CodexControlSocket string
	// CodexDeveloperNote, given the TUI's command, is the app-server option
	// that adds Mewla's note to the developer instructions (the Codex
	// adapter's DeveloperNote); nil adds nothing.
	CodexDeveloperNote func(command string) string
	// CodexProvider is the Codex model_provider a routed launch runs on (a resume names its Session's,
	// RouteBinding.CodexProvider); empty means CodexProviderFor the profile's auth mode.
	CodexProvider string
	// CodexServerWait is the mewla program: a live-control launch runs its
	// `codex-server-wait` on the control socket before the TUI attaches. Empty
	// leaves the wait out.
	CodexServerWait string
}

// RouteBinding is daemon-internal per-Session route state.
type RouteBinding struct {
	RouteID               string
	SessionID             string
	ExecutorID            string
	ProfileID             string
	ProfileName           string
	RouteProtocol         string
	ProviderID            string
	ProviderLabel         string
	Protocol              string
	ClientModel           string
	ClientModelProvenance string
	UpstreamBaseURL       string
	UpstreamModel         string
	// RequestModelRouting marks a route whose Provider connection has no fixed
	// upstream model. The first request supplies the model; UpstreamModel
	// deliberately remains empty and is never a fabricated target.
	RequestModelRouting bool
	HistoryDomain       string
	HistoryState        string // empty | may_contain_opaque
	// HistoryPortability is sticky once set (CLI may resent old opaque blocks).
	HistoryPortability string
	ClientEnvelope     CapabilityEnvelope
	UpstreamEnvelope   CapabilityEnvelope
	AuthMode           string
	CredentialEnv      string
	// CredentialRef is an opaque private-store reference (never a secret).
	CredentialRef   string
	CredentialReady bool
	// ReasoningEffort is the Session's daemon-owned Codex effort override
	// (empty = no override; the CLI/model default applies). Set only by Session
	// activation against the client model's daemon-owned effort contract; it is
	// snapshotted per request flight (in-flight immutability) and persisted with
	// the route state (restart restoration). Never a connection setting.
	ReasoningEffort string
	// CodexControlSocket is the daemon-owned Codex app-server control socket
	// for this Session's live native thread (empty when the Session runs in
	// embedded mode or is not Codex). Durable so live control survives daemon
	// restarts; the native thread id is re-resolved from the app server.
	CodexControlSocket string
	// CodexProvider is the Codex model_provider this Session's thread was made on (CodexProviderFor at launch;
	// Session-scoped, kept across route activations: Codex resumes a thread only on its own provider). Empty in a
	// binding from before it was recorded: that Session ran on "openai".
	CodexProvider   string
	Generation      int64
	CatalogRevision int64
	Activation      string
}

// RouteActivationEvent is daemon-internal append-only history (bounded).
type RouteActivationEvent struct {
	Generation         int64
	Activation         string
	HistoryDegradation string
	From               RouteBinding
	To                 RouteBinding
}

// SessionRouteState is daemon-internal Session route ownership.
// Launched is the immutable original launch binding and is never trimmed with
// activation history (MaxRouteHistoryEvents only bounds History).
type SessionRouteState struct {
	Binding    RouteBinding
	Launched   RouteBinding
	Generation int64
	History    []RouteActivationEvent
}

// WireBinding is the App/control-safe Provider-first projection of a RouteBinding.
// Protocol, client_model, envelopes, auth_mode, credential_env, generation,
// history portability/degradation, provider_id, and route internals are never
// exposed here.
//
// Reasoning Effort projection: reasoning_effort is the Session's current
// daemon-owned override (empty = no override, the CLI/model default applies).
// reasoning_effort_default and reasoning_efforts are the client model's
// daemon-owned effort contract (absent for unsupported clients/models).
type WireBinding struct {
	SessionID              string   `json:"session_id"`
	Client                 string   `json:"client"`
	ConnectionID           string   `json:"connection_id"`
	ConnectionName         string   `json:"connection_name"`
	ProviderLabel          string   `json:"provider_label,omitempty"`
	ModelID                string   `json:"model_id"`
	ReasoningEffort        string   `json:"reasoning_effort,omitempty"`
	ReasoningEffortDefault string   `json:"reasoning_effort_default,omitempty"`
	ReasoningEfforts       []string `json:"reasoning_efforts,omitempty"`
	CredentialReady        bool     `json:"credential_ready"`
	HotSwitchable          bool     `json:"hot_switchable"`
}

// WireActivationEvent is retained for internal audit helpers only. Ordinary
// Session projections omit activation history (no generation/degradation).
type WireActivationEvent struct {
	Activation string       `json:"activation"`
	From       *WireBinding `json:"from,omitempty"`
	To         WireBinding  `json:"to"`
}

// WireSessionState is the App-safe Session route projection.
type WireSessionState struct {
	Binding WireBinding `json:"binding"`
}

// ResolvedLaunch is a secret-free compiled launch plan for daemon use.
type ResolvedLaunch struct {
	Command       string
	Env           map[string]string
	NeedsRoute    bool
	RouteProtocol string
	Draft         RouteBinding
	Wire          WireBinding
	// CodexWebSocketNote records empirical WS→POST fallback behavior for the
	// installed Codex under test (not a permanent product version lock).
	CodexWebSocketNote string
	// CodexControlSocket is the app-server control socket when the launch runs
	// in live-control mode (see CompileOptions.CodexControlSocket).
	CodexControlSocket string
}

// SupportsExecutor reports whether the executor participates in Model Profiles.
func SupportsExecutor(executorID string) bool {
	return len(SupportedProtocols(executorID)) > 0
}

// SupportedProtocols returns profile protocols valid for an executor.
func SupportedProtocols(executorID string) []string {
	switch normalizeID(executorID) {
	case ExecutorCodex:
		return []string{ProtocolOpenAINative, ProtocolOpenAIResponses, ProtocolAnthropicMessages, ProtocolOpenAIChat}
	case ExecutorClaude:
		return []string{ProtocolAnthropicMessages, ProtocolOpenAIChat}
	default:
		return nil
	}
}

// RouteProtocolFor returns the Mewla loopback protocol for a profile protocol.
func RouteProtocolFor(profileProtocol string) (routeProtocol string, ok bool) {
	switch normalizeID(profileProtocol) {
	case ProtocolOpenAIResponses:
		return RouteProtocolResponses, true
	case ProtocolAnthropicMessages:
		return RouteProtocolAnthropicMessages, true
	case ProtocolOpenAIChat:
		// Routed, for whichever executor speaks to it (see
		// RouteProtocolForExecutor).
		return RouteProtocolResponses, true
	default:
		return "", false
	}
}

// RouteProtocolForExecutor is the protocol an executor speaks on its route
// to a profile of the given protocol: always its own (Codex speaks Responses,
// Claude Code Anthropic Messages), whatever the upstream speaks; the route
// translates when the two differ. ok is false for a protocol that needs no
// route (openai_native) or that the executor cannot use.
func RouteProtocolForExecutor(executorID, profileProtocol string) (routeProtocol string, ok bool) {
	protocol := normalizeID(profileProtocol)
	switch normalizeID(executorID) {
	case ExecutorCodex:
		switch protocol {
		case ProtocolOpenAIResponses, ProtocolAnthropicMessages, ProtocolOpenAIChat:
			return RouteProtocolResponses, true
		}
		return "", false
	case ExecutorClaude:
		switch protocol {
		case ProtocolAnthropicMessages, ProtocolOpenAIChat:
			return RouteProtocolAnthropicMessages, true
		}
		return "", false
	}
	return RouteProtocolFor(profileProtocol)
}

// ProfileHotSwitchable reports whether a profile class supports route activation.
func ProfileHotSwitchable(profileProtocol string) bool {
	_, ok := RouteProtocolFor(profileProtocol)
	return ok
}

// bindingHotSwitchable requires an owned native control path, not just a
// mutable gateway route. Claude's interactive process has no such owner.
func bindingHotSwitchable(b RouteBinding) bool {
	if normalizeID(b.ExecutorID) != ExecutorCodex {
		return false
	}
	return normalizeSpace(b.CodexControlSocket) != ""
}

// CapabilitiesFor returns honest launch/route/switch capabilities.
func CapabilitiesFor(executorID string) ExecutorCapabilities {
	executorID = normalizeID(executorID)
	protocols := SupportedProtocols(executorID)
	out := ExecutorCapabilities{
		ExecutorID: executorID,
		Supported:  len(protocols) > 0,
	}
	if !out.Supported {
		return out
	}
	for _, protocol := range protocols {
		cap := ProtocolCapability{Protocol: protocol}
		if routeProtocol, ok := RouteProtocolForExecutor(executorID, protocol); ok {
			cap.Routed = true
			cap.RouteProtocol = routeProtocol
			if executorID == ExecutorCodex {
				cap.ActiveSwitch = ActiveSwitchRouteBinding
			}
			out.RouteProtocols = appendUnique(out.RouteProtocols, routeProtocol)
		}
		out.Protocols = append(out.Protocols, cap)
	}
	switch executorID {
	case ExecutorCodex:
		out.Projection = ProjectionNativeArgs
	case ExecutorClaude:
		out.Projection = ProjectionEnvBaseURL
	}
	return out
}

func appendUnique(values []string, next string) []string {
	for _, value := range values {
		if value == next {
			return values
		}
	}
	return append(values, next)
}

// ContractFromProfile builds the authorized contract view. Self-declared TOML
// provenance/history/capabilities are not authorization.
func ContractFromProfile(profile Profile, auth ContractAuth) (VerifiedProfileContract, error) {
	return AuthorizeProfileContract(profile, auth)
}

// RequireContractProvenance fails closed unless provenance is an allowed authorized source label.
// This checks vocabulary for daemon-admitted identities; it does not trust TOML self-claims.
func RequireContractProvenance(provenance string) error {
	switch normalizeID(provenance) {
	case ContractProvenanceBuiltinCatalog, ContractProvenanceVerifiedAlias, ContractProvenanceConfiguredCompatibility, ContractProvenanceCodexCatalog, ContractProvenanceOpaquePassthrough:
		return nil
	case "":
		return fmt.Errorf("%w: client_model_provenance is required", ErrContractUnverified)
	default:
		return fmt.Errorf("%w: unknown client_model_provenance %q", ErrContractUnverified, provenance)
	}
}

// BindingDraftFromProfile builds internal RouteBinding fields from a profile using
// a daemon-admitted VerifiedProfileContract (never raw TOML claims alone).
func BindingDraftFromProfile(profile Profile, catalogRevision int64, activation string, ready bool, admitted VerifiedProfileContract) (RouteBinding, error) {
	profile = normalizeProfile(profile)
	if err := ValidateProfile(profile); err != nil {
		return RouteBinding{}, err
	}
	requestModelRouting := profile.ModelPlaceholder &&
		((normalizeID(profile.ExecutorID) == ExecutorClaude && normalizeID(profile.Protocol) == ProtocolAnthropicMessages) ||
			normalizeID(profile.ExecutorID) == ExecutorCodex)
	// A placeholder is always request-level for a supported managed Agent. It
	// never becomes a fixed route target; unsupported protocols are rejected by
	// contract admission below.
	if err := validateVerifiedProfileContract(admitted); err != nil {
		return RouteBinding{}, err
	}
	routeProtocol, needsRoute := RouteProtocolForExecutor(profile.ExecutorID, profile.Protocol)
	if needsRoute && normalizeSpace(profile.BaseURL) == "" {
		return RouteBinding{}, fmt.Errorf("%w: upstream base_url required for routed protocol", ErrInvalid)
	}
	upstreamModel := admitted.UpstreamModelID
	if requestModelRouting {
		upstreamModel = ""
	}
	return RouteBinding{
		ExecutorID:            profile.ExecutorID,
		ProfileID:             profile.ID,
		ProfileName:           profile.Name,
		RouteProtocol:         routeProtocol,
		ProviderID:            profile.ProviderID,
		ProviderLabel:         profile.ProviderLabel,
		Protocol:              profile.Protocol,
		ClientModel:           admitted.ClientModelID,
		ClientModelProvenance: admitted.Provenance,
		UpstreamBaseURL:       profile.BaseURL,
		UpstreamModel:         upstreamModel,
		RequestModelRouting:   requestModelRouting,
		ReasoningEffort:       normalizeID(profile.ReasoningEffort),
		CodexProvider:         codexProviderForBinding(profile),
		HistoryDomain:         admitted.HistoryDomain,
		HistoryState:          HistoryStateEmpty,
		ClientEnvelope:        admitted.ClientEnvelope,
		UpstreamEnvelope:      admitted.UpstreamEnvelope,
		AuthMode:              profile.AuthMode,
		CredentialEnv:         profile.CredentialEnv,
		CredentialRef:         activeCredentialRef(profile),
		CredentialReady:       ready,
		CatalogRevision:       catalogRevision,
		Activation:            activation,
	}, nil
}

// ToWire projects an internal binding to the App/control Provider-first DTO.
// Reasoning Effort projects the daemon-owned override plus the client model's
// effort contract (absent for unsupported clients/models).
func (b RouteBinding) ToWire() WireBinding {
	entry, known := lookupCodexModelMetadata(b.ClientModel)
	wire := WireBinding{
		SessionID:       b.SessionID,
		Client:          clientFromExecutor(b.ExecutorID),
		ConnectionID:    b.ProfileID,
		ConnectionName:  b.ProfileName,
		ProviderLabel:   b.ProviderLabel,
		ModelID:         b.UpstreamModel,
		ReasoningEffort: normalizeID(b.ReasoningEffort),
		CredentialReady: b.CredentialReady,
		HotSwitchable:   b.RouteID != "" && b.RouteProtocol != "" && bindingHotSwitchable(b),
	}
	if known && entry.Effort != nil {
		wire.ReasoningEffortDefault = entry.Effort.defaultEffort
		wire.ReasoningEfforts = append([]string(nil), entry.Effort.supported...)
	}
	return wire
}

// ToWire projects SessionRouteState to App/control DTO.
func (s SessionRouteState) ToWire() WireSessionState {
	return WireSessionState{
		Binding: s.Binding.ToWire(),
	}
}

// contractsCompatible enforces route/protocol/history invariants across an
// activation. The unified model identity (ClientModel == UpstreamModel == the
// selected model) and its envelope MAY change on a model switch; the route
// protocol, executor protocol, and history-domain rules are immutable.
func contractsCompatible(current, next RouteBinding) error {
	if normalizeID(current.ExecutorID) != normalizeID(next.ExecutorID) {
		return fmt.Errorf("%w: %s -> %s", ErrBindingExecutorMismatch, current.ExecutorID, next.ExecutorID)
	}
	if current.RouteProtocol != next.RouteProtocol {
		return fmt.Errorf("%w: %s -> %s", ErrBindingProtocolChange, current.RouteProtocol, next.RouteProtocol)
	}
	if current.Protocol != next.Protocol {
		return fmt.Errorf("%w: profile protocol %s -> %s", ErrBindingProtocolChange, current.Protocol, next.Protocol)
	}
	switch normalizeID(current.HistoryState) {
	case "", HistoryStateEmpty:
		// Domain may change while history is still empty.
	case HistoryStateMayContainOpaque:
		if current.HistoryDomain != next.HistoryDomain {
			// Same protocol only: Anthropic drops foreign-signed thinking;
			// Responses goes through the portable strip boundary.
			if !portableHistoryProtocolsAllowed(current, next) {
				return fmt.Errorf("%w: opaque history present; domain %q -> %q", ErrBindingHistoryState, current.HistoryDomain, next.HistoryDomain)
			}
		}
	default:
		return fmt.Errorf("%w: unknown history_state %q", ErrInvalid, current.HistoryState)
	}
	return nil
}

// codexProviderForBinding is the provider a new Codex route binding records (none for other executors).
func codexProviderForBinding(profile Profile) string {
	if normalizeID(profile.ExecutorID) != ExecutorCodex {
		return ""
	}
	return CodexProviderFor(profile.AuthMode)
}
