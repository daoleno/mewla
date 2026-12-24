package modelprofiles

import "time"

// Public Provider-first wire vocabulary. Profile/protocol/auth_mode/client_model/
// envelope/credential_env/generation/history_domain/degradation remain internal.

// ProviderPresetID identifies a curated Provider template.
const (
	ProviderPresetOpenAI     = "openai"
	ProviderPresetOpenRouter = "openrouter"
	ProviderPresetAnthropic  = "anthropic"
	ProviderPresetDeepSeek   = "deepseek"
	ProviderPresetCustom     = "custom"
	ProviderPresetKimi       = "kimi"
	ProviderPresetKimiCN     = "kimi-cn"
	ProviderPresetGLM        = "glm"
	ProviderPresetGLMCN      = "glm-cn"
	ProviderPresetMiniMax    = "minimax"
	ProviderPresetMiniMaxCN  = "minimax-cn"
	ProviderPresetOllama     = "ollama"
	ProviderPresetLMStudio   = "lmstudio"
	ProviderPresetLocal      = "local"
)

// DiscoveryTTL is the bounded live-model refresh window.
const DiscoveryTTL = 5 * time.Minute

// ProviderPreset is the App-facing curated Provider template (secret-free).
// Base URLs, auth, protocol, and internal provider_id stay daemon-internal.
type ProviderPreset struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Clients  []string `json:"clients"`
	Advanced bool     `json:"advanced,omitempty"`
	// Local is a model server on this computer: it takes no key, and its
	// address (BaseURL, prefilled) may be edited.
	Local   bool   `json:"local,omitempty"`
	BaseURL string `json:"base_url,omitempty"`
}

// ProviderConnection is one Settings-managed Provider account connection.
// Curated public shape: {id,name,preset_id,clients?,credential_ready}.
// BaseURL and ManualModelID appear only for Custom/Advanced.
//
// id is the stable internal identity (never derived from name/URL/key); name
// is the primary user-facing identity and is unique case-insensitively across
// the Provider list. Multiple connections may share the same Base URL with
// different API keys; they are distinguished by id and name, never by URL.
//
// CredentialHint is a conservative masked preview of the active stored secret
// (small bounded prefix/suffix, fixed bullet center); the full key never
// leaves the private credential store and no hint is emitted in logs or
// telemetry. The editable API-key input stays logically empty — the hint is
// presentation only and must never be submitted as a credential.
type ProviderConnection struct {
	ID              string   `json:"id"`
	Slug            string   `json:"slug"`
	Name            string   `json:"name"`
	PresetID        string   `json:"preset_id,omitempty"`
	Clients         []string `json:"clients,omitempty"`
	BaseURL         string   `json:"base_url,omitempty"`
	ManualModelID   string   `json:"manual_model_id,omitempty"`
	CredentialReady bool     `json:"credential_ready"`
	CredentialHint  string   `json:"credential_hint,omitempty"`
	// Catalog status is secret-free and describes the last model directory
	// observation for this connection. An empty timestamp means unsynced.
	ModelCatalogFetchedAt string `json:"models_fetched_at,omitempty"`
	ModelCatalogStale     bool   `json:"models_stale,omitempty"`
	ModelCatalogWarning   string `json:"models_warning,omitempty"`
	Advanced              bool   `json:"advanced,omitempty"`
	// ImageModel replaces the model of Codex image_gen requests at the gateway.
	ImageModel string `json:"image_model,omitempty"`
	// FallbackID is the connection this one's requests go to while it fails.
	FallbackID string `json:"fallback_connection_id,omitempty"`
	// UpstreamAPI is the API requests to this connection go out in
	// (anthropic_messages, openai_chat, openai_responses); one that is not
	// its agent's own is translated.
	UpstreamAPI string `json:"upstream_api,omitempty"`
}

// ProviderConnectionSelection is the future-launch connection selection for one product
// client. Agent and Session own model selection.
type ProviderConnectionSelection struct {
	ConnectionID string `json:"connection_id"`
}

// ProviderModelEntry is a catalog/discovery model id with availability only.
type ProviderModelEntry struct {
	ID                     string   `json:"id"`
	DisplayName            string   `json:"display_name,omitempty"`
	Available              bool     `json:"available"`
	Source                 string   `json:"source"` // codex_catalog | codex_cache | discovered | lkg | bundled | manual
	ReasoningEffortDefault string   `json:"reasoning_effort_default,omitempty"`
	ReasoningEfforts       []string `json:"reasoning_efforts,omitempty"`
	ContextWindowTokens    int64    `json:"context_window_tokens,omitempty"`
	// codexContext is the context window, with its limits, and the levels in
	// Codex's words, of the installed
	// Codex's own catalog for this model, set only when that catalog listed
	// it. It is never serialized; the Codex model file written for a route
	// prefers it.
	codexContext modelPresentationMetadata
	// codexLevels: ReasoningEfforts are the installed Codex's own word for the
	// model, not a provider's or a cache's.
	codexLevels bool
	// codexHidden and codexDefault shape the entry in a route's Codex model
	// file only: an entry Codex must know but not offer, and the entry Codex
	// starts on when nothing names a model.
	codexHidden           bool
	codexDefault          bool
	Modalities            []string `json:"modalities,omitempty"`
	TemperatureSupported  *bool    `json:"temperature_supported,omitempty"`
	InputPricePerMillion  *float64 `json:"input_price_per_million,omitempty"`
	OutputPricePerMillion *float64 `json:"output_price_per_million,omitempty"`
	ReleaseDate           string   `json:"release_date,omitempty"`
	MetadataSource        string   `json:"metadata_source,omitempty"` // live | lkg | models_dev
	MetadataFetchedAt     string   `json:"metadata_fetched_at,omitempty"`
	// Known marks daemon-owned display/effect metadata for managed Codex.
	// Unknown gateway-only models remain valid opaque identities.
	Known bool `json:"known,omitempty"`
}

// ProviderCatalogProjection is the Settings list payload.
type ProviderCatalogProjection struct {
	Revision    int64                                  `json:"revision"`
	Connections []ProviderConnection                   `json:"connections"`
	Defaults    map[string]ProviderConnectionSelection `json:"defaults"`
	Presets     []ProviderPreset                       `json:"presets"`
	Models      map[string][]ProviderModelEntry        `json:"models"`
	Gateway     GatewayStatus                          `json:"gateway"`
}

type GatewayStatus struct {
	Running    bool     `json:"running"`
	Address    string   `json:"address,omitempty"`
	Endpoint   string   `json:"endpoint,omitempty"`
	Protocols  []string `json:"protocols"`
	ModelCount int      `json:"model_count"`
}

// ProviderConnectionInput is the public mutation shape for create/update.
// Every create is scoped to one client. Advanced/Custom may set base_url and
// model_id; protocol and auth details remain internal.
type ProviderConnectionInput struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	PresetID string `json:"preset_id"`
	Client   string `json:"client"`
	BaseURL  string `json:"base_url,omitempty"`
	ModelID  string `json:"model_id,omitempty"`
	Advanced bool   `json:"advanced,omitempty"`
}

// ThreadRuntimeSelection is the Plus-menu current-Session projection.
// Ordinary public wire omits provider_id. Reasoning Effort fields mirror
// WireBinding: the current override plus the client model's daemon-owned
// effort contract (absent for unsupported clients/models).
type ThreadRuntimeSelection struct {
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

// ThreadRuntimeChoice is the complete atomic runtime requested for one
// existing Mewla thread lane. Connection, model, and optional effect are
// validated together; callers cannot mutate any component independently.
type ThreadRuntimeChoice struct {
	ConnectionID     string `json:"connection_id"`
	ModelID          string `json:"model_id"`
	Effect           string `json:"effect,omitempty"`
	UseDefaultEffect bool   `json:"use_default_effect,omitempty"`
}

// ProviderCredentialResult is the write-only credential mutation reply.
type ProviderCredentialResult struct {
	ConnectionID       string `json:"connection_id"`
	CredentialReady    bool   `json:"credential_ready"`
	PersistenceOutcome string `json:"persistence_outcome"`
	PersistenceDurable bool   `json:"persistence_durable"`
	PersistenceWarning string `json:"persistence_warning,omitempty"`
}

// ProviderConnectionTestInput is a transient, write-free connectivity probe.
// Credential is inbound-only and must never be projected or persisted.
type ProviderConnectionTestInput struct {
	Client     string `json:"client"`
	BaseURL    string `json:"base_url"`
	Credential string `json:"credential"`
}

// ProviderConnectionTestResult contains only secret-free probe facts.
type ProviderConnectionTestResult struct {
	Client     string `json:"client"`
	ModelCount int    `json:"model_count"`
	LatencyMS  int64  `json:"latency_ms"`
}

const (
	ModelSourceBundled    = "bundled"
	ModelSourceDiscovered = "discovered"
	ModelSourceLKG        = "lkg"
	ModelSourceManual     = "manual"
	ModelSourceCodexCache = "codex_cache"
)
