package modelprofiles

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Curated Provider presets. Auth mode / credential env / protocol / client
// contract are compiled internally and never appear on the public preset DTO.

type presetSpec struct {
	Public         ProviderPreset
	ProviderID     string // internal durable provider identity; not public
	DefaultBaseURL string // internal only — not projected on ordinary preset DTO
	Protocol       string
	AuthMode       string
	CredentialEnv  string
	ClientModel    map[string]string // executor -> default client contract id
	BuiltinModels  map[string]string // executor -> bundled catalog model id
	// Variants says, per executor, where the preset differs from the shape
	// above (one provider serving two protocols at two paths).
	Variants map[string]presetVariant
	// CatalogKey is the provider's key in the models.dev catalog, when it is
	// not ProviderID (two regions of one vendor share one catalog).
	CatalogKey string
	// ModelsURL lists the vendor's models when its endpoint has no list of
	// its own (an Anthropic endpoint beside an OpenAI one).
	ModelsURL string
	// Local is a model server on this computer: no key, an address the
	// person may change, and its API found when it is saved.
	Local bool
}

// presetVariant is how a preset differs for one client.
type presetVariant struct {
	Protocol string
	AuthMode string
	// BasePath is appended to the base URL unless it already ends with it.
	BasePath string
	// BaseURL replaces the preset's own base URL for this client.
	BaseURL string
}

var curatedPresets = []presetSpec{
	{
		Public: ProviderPreset{
			ID: ProviderPresetOpenAI, Label: "OpenAI",
			Clients: []string{ClientCodex},
		},
		ProviderID:     "openai",
		DefaultBaseURL: "https://api.openai.com/v1",
		Protocol:       ProtocolOpenAIResponses,
		AuthMode:       AuthModeBearerEnv,
		CredentialEnv:  "OPENAI_API_KEY",
		ClientModel:    map[string]string{ExecutorCodex: "gpt-6.3-astra"},
		BuiltinModels:  map[string]string{ExecutorCodex: "gpt-6.3-astra"},
	},
	{
		Public: ProviderPreset{
			ID: ProviderPresetOpenRouter, Label: "OpenRouter",
			Clients: []string{ClientCodex, ClientClaude},
		},
		ProviderID:     "openrouter",
		DefaultBaseURL: "https://openrouter.ai/api/v1",
		Protocol:       ProtocolOpenAIResponses,
		AuthMode:       AuthModeBearerEnv,
		CredentialEnv:  "OPENROUTER_API_KEY",
		ClientModel:    map[string]string{ExecutorCodex: "openai/gpt-6.3-astra", ExecutorClaude: "claude-sonnet-4-6"},
		BuiltinModels:  map[string]string{ExecutorCodex: "openai/gpt-6.3-astra"},
		// Claude Code goes to OpenRouter's Anthropic API, one level up
		// (Magpie: internal/provider/presets.go:602-603).
		Variants: map[string]presetVariant{
			ExecutorClaude: {Protocol: ProtocolAnthropicMessages, AuthMode: AuthModeXAPIKeyEnv, BaseURL: "https://openrouter.ai/api"},
		},
	},
	{
		Public: ProviderPreset{
			ID: ProviderPresetAnthropic, Label: "Anthropic",
			Clients: []string{ClientClaude},
		},
		ProviderID:     "anthropic",
		DefaultBaseURL: "https://api.anthropic.com",
		Protocol:       ProtocolAnthropicMessages,
		AuthMode:       AuthModeXAPIKeyEnv,
		CredentialEnv:  "ANTHROPIC_API_KEY",
		ClientModel:    map[string]string{ExecutorClaude: "claude-sonnet-4-6"},
		BuiltinModels:  map[string]string{ExecutorClaude: "claude-sonnet-4-6"},
	},
	{
		Public: ProviderPreset{
			ID: ProviderPresetDeepSeek, Label: "DeepSeek",
			Clients: []string{ClientCodex, ClientClaude},
		},
		ProviderID:     "deepseek",
		DefaultBaseURL: "https://api.deepseek.com",
		Protocol:       ProtocolOpenAIResponses,
		AuthMode:       AuthModeBearerEnv,
		CredentialEnv:  "DEEPSEEK_API_KEY",
		ClientModel: map[string]string{
			ExecutorCodex:  "gpt-5",
			ExecutorClaude: "claude-sonnet-4-6",
		},
		BuiltinModels: map[string]string{
			ExecutorCodex:  "deepseek-v4-flash",
			ExecutorClaude: "deepseek-v4-flash",
		},
		// Claude Code speaks Anthropic Messages, which DeepSeek serves under
		// /anthropic; Codex uses the Responses shape above.
		Variants: map[string]presetVariant{
			ExecutorClaude: {Protocol: ProtocolAnthropicMessages, AuthMode: AuthModeXAPIKeyEnv, BasePath: "/anthropic"},
		},
	},
	anthropicVendor(ProviderPresetKimi, "Kimi", "moonshot", "moonshotai", "https://api.moonshot.ai/anthropic", "https://api.moonshot.ai/v1/models", "MOONSHOT_API_KEY"),
	anthropicVendor(ProviderPresetKimiCN, "Kimi (China)", "moonshot-cn", "moonshotai", "https://api.moonshot.cn/anthropic", "https://api.moonshot.cn/v1/models", "MOONSHOT_API_KEY"),
	anthropicVendor(ProviderPresetGLM, "GLM (Z.ai)", "zai", "zai", "https://api.z.ai/api/anthropic", "https://api.z.ai/api/paas/v4/models", "ZAI_API_KEY"),
	anthropicVendor(ProviderPresetGLMCN, "GLM (China)", "zhipu", "zhipuai", "https://open.bigmodel.cn/api/anthropic", "https://open.bigmodel.cn/api/paas/v4/models", "ZHIPU_API_KEY"),
	anthropicVendor(ProviderPresetMiniMax, "MiniMax", "minimax", "minimax", "https://api.minimax.io/anthropic", "https://api.minimax.io/v1/models", "MINIMAX_API_KEY"),
	anthropicVendor(ProviderPresetMiniMaxCN, "MiniMax (China)", "minimax-cn", "minimax", "https://api.minimaxi.com/anthropic", "https://api.minimaxi.com/v1/models", "MINIMAX_API_KEY"),
	localServer(ProviderPresetOllama, "Ollama", "http://localhost:11434"),
	localServer(ProviderPresetLMStudio, "LM Studio", "http://localhost:1234"),
	localServer(ProviderPresetLocal, "Local server", ""),
	{
		Public: ProviderPreset{
			ID: ProviderPresetCustom, Label: "Custom Gateway",
			Clients:  []string{ClientCodex, ClientClaude},
			Advanced: true,
		},
		ProviderID:     "custom",
		DefaultBaseURL: "",
		Protocol:       "",
		AuthMode:       AuthModeBearerEnv,
		CredentialEnv:  "MEWLA_PROVIDER_API_KEY",
		ClientModel: map[string]string{
			ExecutorCodex:  "gpt-5",
			ExecutorClaude: "claude-sonnet-4-6",
		},
		BuiltinModels: map[string]string{},
	},
}

// anthropicVendor is a vendor serving the Anthropic Messages API beside its
// OpenAI one, for both agents: Claude Code as it is, Codex translated (its
// thinking and prompt cache survive Anthropic, not Chat). The key goes as
// x-api-key, which each of these reads (MiniMax's refusal names it). URLs:
// Magpie internal/provider/presets.go:250-297.
func anthropicVendor(id, label, providerID, catalogKey, baseURL, modelsURL, env string) presetSpec {
	return presetSpec{
		Public:         ProviderPreset{ID: id, Label: label, Clients: []string{ClientCodex, ClientClaude}},
		ProviderID:     providerID,
		DefaultBaseURL: baseURL,
		Protocol:       ProtocolAnthropicMessages,
		AuthMode:       AuthModeXAPIKeyEnv,
		CredentialEnv:  env,
		ClientModel:    map[string]string{ExecutorCodex: "gpt-5", ExecutorClaude: "claude-sonnet-4-6"},
		BuiltinModels:  map[string]string{},
		CatalogKey:     catalogKey,
		ModelsURL:      modelsURL,
	}
}

// localServer is a model server on this computer (Magpie presets.go:794-800).
// It takes no key; which API it speaks is found when it is saved, as for a
// Custom Gateway.
func localServer(id, label, baseURL string) presetSpec {
	return presetSpec{
		Public:         ProviderPreset{ID: id, Label: label, Clients: []string{ClientCodex, ClientClaude}, Local: true, BaseURL: baseURL},
		ProviderID:     id,
		DefaultBaseURL: baseURL,
		AuthMode:       AuthModeNone,
		ClientModel:    map[string]string{ExecutorCodex: "gpt-5", ExecutorClaude: "claude-sonnet-4-6"},
		BuiltinModels:  map[string]string{},
		Local:          true,
	}
}

// catalogKeyOf is a connection's provider key in the models.dev catalog.
func catalogKeyOf(profile Profile) string {
	if spec, ok := lookupPreset(inferPresetID(profile)); ok && spec.CatalogKey != "" {
		return spec.CatalogKey
	}
	return strings.ToLower(normalizeSpace(profile.ProviderID))
}

// presetModelsURL is where a curated connection's models are listed, when its
// preset names a list of its own and the connection keeps the preset's URL.
func presetModelsURL(profile Profile) string {
	spec, ok := lookupPreset(inferPresetID(profile))
	if !ok || spec.ModelsURL == "" || strings.TrimRight(profile.BaseURL, "/") != strings.TrimRight(spec.DefaultBaseURL, "/") {
		return ""
	}
	return spec.ModelsURL
}

// ListProviderPresets returns curated public presets (no Base URL / auth / protocol).
func ListProviderPresets() []ProviderPreset {
	out := make([]ProviderPreset, 0, len(curatedPresets))
	for _, p := range curatedPresets {
		out = append(out, p.Public)
	}
	return out
}

func lookupPreset(id string) (presetSpec, bool) {
	id = normalizeID(id)
	for _, p := range curatedPresets {
		if normalizeID(p.Public.ID) == id {
			return p, true
		}
	}
	return presetSpec{}, false
}

func presetSupportsClient(spec presetSpec, client string) bool {
	client = clientFromExecutor(client)
	for _, c := range spec.Public.Clients {
		if normalizeID(c) == client || executorFromClient(c) == executorFromClient(client) {
			return true
		}
	}
	return false
}

// CompileProviderConnection builds a durable account-scoped connection from a
// public input. Per-client Profile targets are compiled via CompileConnectionTarget.
//
// The mutation contract requires an explicit non-empty trimmed display name:
// a blank Name fails before any catalog or credential write. Only load-time
// migration of legacy persisted records may synthesize names; the App may
// prefill a preset label in the form, but the submitted mutation must carry it.
func CompileProviderConnection(in ProviderConnectionInput) (Profile, error) {
	in.ID = normalizeID(in.ID)
	in.Name = normalizeSpace(in.Name)
	in.Client = normalizeID(in.Client)
	in.PresetID = normalizeID(in.PresetID)
	in.ModelID = normalizeSpace(in.ModelID)
	in.BaseURL = normalizeSpace(in.BaseURL)
	if in.PresetID == "" {
		in.PresetID = ProviderPresetCustom
		in.Advanced = true
	}
	spec, ok := lookupPreset(in.PresetID)
	if !ok {
		return Profile{}, fmt.Errorf("%w: unknown provider preset %q", ErrInvalid, in.PresetID)
	}
	if err := ValidateProviderName(in.Name); err != nil {
		return Profile{}, fmt.Errorf("%w: name: %v", ErrInvalid, err)
	}

	client := clientFromExecutor(in.Client)
	if client != ClientCodex && client != ClientClaude {
		return Profile{}, fmt.Errorf("%w: client must be codex or claude", ErrInvalid)
	}
	hint := executorFromClient(client)
	if !presetSupportsClient(spec, hint) {
		return Profile{}, fmt.Errorf("%w: preset %q does not support client %s", ErrInvalid, in.PresetID, hint)
	}

	baseURL := spec.DefaultBaseURL
	credEnv := spec.CredentialEnv
	advanced := in.Advanced || normalizeID(in.PresetID) == ProviderPresetCustom
	if spec.Local && in.BaseURL == "" {
		in.BaseURL = baseURL
	}
	if spec.Local {
		advanced = true
	}
	if advanced {
		if in.BaseURL == "" {
			return Profile{}, fmt.Errorf("%w: advanced connection requires base_url", ErrInvalid)
		}
		baseURL = in.BaseURL
	} else if in.BaseURL != "" && strings.TrimRight(in.BaseURL, "/") != strings.TrimRight(baseURL, "/") {
		advanced = true
		baseURL = in.BaseURL
	}

	// Curated account identity never owns a model. Advanced/Custom may store a
	// manual model id for catalog identity hints only.
	modelID := ""
	if advanced {
		modelID = in.ModelID
		if modelID != "" {
			if err := ValidateModelID(modelID); err != nil {
				return Profile{}, fmt.Errorf("%w: model: %v", ErrInvalid, err)
			}
		}
	} else if in.ModelID != "" {
		return Profile{}, fmt.Errorf("%w: curated connections do not own model_id; select a model in the Agent Session", ErrInvalid)
	}

	id := in.ID
	if id == "" {
		// Stable random internal identity: never derived from name, Base URL,
		// preset, or model so renames and same-URL connections stay distinct.
		id = newConnectionID("conn")
	}
	label := spec.Public.Label
	providerID := spec.ProviderID
	if advanced {
		if normalizeID(in.PresetID) == ProviderPresetCustom {
			providerID = "custom"
		}
		if label == "" {
			label = "Custom"
		}
	}

	profile := Profile{
		ID:            id,
		Name:          in.Name,
		Scope:         ConnectionScopeAccount,
		Client:        client,
		ProviderID:    providerID,
		ProviderLabel: label,
		Model:         modelID,
		BaseURL:       strings.TrimRight(baseURL, "/"),
		AuthMode:      AuthModeNone,
		CredentialEnv: credEnv,
	}
	if err := ValidateProfile(profile); err != nil {
		return Profile{}, err
	}
	return profile, nil
}

// compileProviderConnectionForClient builds an ephemeral executor-scoped Profile
// for routing/launch from public/account inputs.
func compileProviderConnectionForClient(in ProviderConnectionInput, executor string) (Profile, error) {
	executor = executorFromClient(executor)
	in.PresetID = normalizeID(in.PresetID)
	in.ModelID = normalizeSpace(in.ModelID)
	in.BaseURL = normalizeSpace(in.BaseURL)
	in.Name = normalizeSpace(in.Name)
	in.ID = normalizeID(in.ID)
	if in.PresetID == "" {
		in.PresetID = ProviderPresetCustom
		in.Advanced = true
	}
	spec, ok := lookupPreset(in.PresetID)
	if !ok {
		return Profile{}, fmt.Errorf("%w: unknown provider preset %q", ErrInvalid, in.PresetID)
	}
	if !presetSupportsClient(spec, executor) {
		return Profile{}, fmt.Errorf("%w: preset %q does not support client %s", ErrInvalid, in.PresetID, clientFromExecutor(executor))
	}

	protocol := spec.Protocol
	authMode := spec.AuthMode
	credEnv := spec.CredentialEnv
	baseURL := spec.DefaultBaseURL
	if in.BaseURL != "" {
		baseURL = in.BaseURL
	}
	if variant, ok := spec.Variants[executor]; ok {
		protocol, authMode = variant.Protocol, variant.AuthMode
		if variant.BaseURL != "" && strings.TrimRight(baseURL, "/") == strings.TrimRight(spec.DefaultBaseURL, "/") {
			baseURL = variant.BaseURL
		}
		if root := strings.TrimRight(baseURL, "/"); variant.BasePath != "" && !strings.HasSuffix(root, variant.BasePath) {
			baseURL = root + variant.BasePath
		}
	}
	if normalizeID(in.PresetID) == ProviderPresetCustom || in.Advanced || spec.Local {
		if baseURL == "" {
			return Profile{}, fmt.Errorf("%w: advanced connection requires base_url", ErrInvalid)
		}
		if protocol == "" || normalizeID(in.PresetID) == ProviderPresetCustom {
			switch executor {
			case ExecutorCodex:
				protocol = ProtocolOpenAIResponses
				authMode = AuthModeBearerEnv
			case ExecutorClaude:
				protocol = ProtocolAnthropicMessages
				authMode = AuthModeXAPIKeyEnv
			}
		}
		if spec.Local {
			authMode = AuthModeNone
		}
	}

	clientModel := spec.ClientModel[executor]
	if clientModel == "" {
		return Profile{}, fmt.Errorf("%w: preset missing client contract for %s", ErrInvalid, executor)
	}
	// Unified identity for managed Codex: the selected model slug IS the Codex
	// session model (client_model) and the routed upstream model — no hidden
	// compatibility model. The daemon-owned model catalog supplies suggestions
	// and metadata but never fabricates a route target. An omitted model stays a
	// compile-only placeholder until the Agent selects one explicitly.
	modelID := in.ModelID
	modelPlaceholder := false
	if executor == ExecutorCodex {
		if modelID = normalizeSpace(modelID); modelID != "" {
			clientModel = modelID
		} else {
			modelID = clientModel
			modelPlaceholder = true
		}
	} else if modelID == "" {
		modelID = clientModel
		modelPlaceholder = true
	}
	// Durable account records always carry an explicit non-empty name (migration
	// guarantees it on load; mutations require it), so no preset-label fallback
	// exists here: a blank name fails ValidateProfile below.
	id := in.ID
	if id == "" {
		id = synthesizeConnectionID(executor, in.PresetID, modelID)
	}
	label := spec.Public.Label
	providerID := spec.ProviderID
	if in.Advanced || normalizeID(in.PresetID) == ProviderPresetCustom {
		providerID = "custom"
		if label == "" {
			label = "Custom"
		}
	}
	profile := Profile{
		ID:                    id,
		Name:                  in.Name,
		ExecutorID:            executor,
		ProviderID:            providerID,
		ProviderLabel:         label,
		Protocol:              protocol,
		ClientModel:           clientModel,
		ClientModelProvenance: ContractProvenanceConfiguredCompatibility,
		Model:                 modelID,
		ModelPlaceholder:      modelPlaceholder,
		BaseURL:               strings.TrimRight(baseURL, "/"),
		AuthMode:              authMode,
		CredentialEnv:         credEnv,
	}
	if err := ValidateProfile(profile); err != nil {
		return Profile{}, err
	}
	return profile, nil
}

func synthesizeConnectionID(executor, preset, model string) string {
	base := normalizeID(executor) + "-" + normalizeID(preset)
	safe := make([]rune, 0, len(model))
	for _, r := range model {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			safe = append(safe, r)
		} else if r == '/' || r == '.' {
			safe = append(safe, '-')
		}
	}
	m := string(safe)
	if len(m) > 48 {
		m = m[:48]
	}
	if m == "" {
		return base
	}
	return base + "-" + normalizeID(m)
}

// newConnectionID returns a stable random internal connection id. IDs are
// opaque internal identity and must never be derived from user-facing fields.
func newConnectionID(prefix string) string {
	prefix = normalizeID(prefix)
	if prefix == "" {
		prefix = "conn"
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failure is effectively unreachable; keep a unique id.
		return prefix + "_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

func inferPresetID(profile Profile) string {
	pid := normalizeID(profile.ProviderID)
	for _, spec := range curatedPresets {
		if normalizeID(spec.ProviderID) == pid && normalizeID(spec.Public.ID) != ProviderPresetCustom {
			if isAccountConnection(profile) {
				return spec.Public.ID
			}
			for _, c := range spec.Public.Clients {
				if executorFromClient(c) == normalizeID(profile.ExecutorID) {
					return spec.Public.ID
				}
			}
		}
	}
	return ProviderPresetCustom
}
