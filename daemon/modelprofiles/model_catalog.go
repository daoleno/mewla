package modelprofiles

import (
	_ "embed"
	"encoding/json"
	"strings"

	"github.com/daoleno/mewla/daemon/agentmodels"
)

// codexCatalogBaseInstructions supplies Mewla's compact coding defaults for
// managed catalogs, whose entries require nonempty base_instructions.
//
//go:embed codex_catalog_instructions.md
var codexCatalogBaseInstructions string

// ContractProvenanceCodexCatalog marks a route bound by an older Mewla, whose
// metadata came from a pinned model table.
const ContractProvenanceCodexCatalog = "codex_catalog"

// validEffort checks the form of a reasoning level only. Which levels a model
// takes is the installed Codex's and the provider's to say.
func validEffort(value string) bool { return agentmodels.ValidLevel(normalizeID(value)) }

// Codex keeps two of its levels to itself and sends another word for them
// (codex-rs protocol/src/openai_models/reasoning_effort.rs): "persistent" is
// "disabled" on the wire, "ultra" the effort of its helpers. A route never
// writes such a level into a request: Codex already wrote what it stands for.
const (
	codexEffortPersistent     = "persistent"
	codexEffortUltra          = "ultra"
	codexWireEffortPersistent = "disabled"
)

func codexTranslatesEffort(effort string) bool {
	effort = normalizeID(effort)
	return effort == codexEffortPersistent || effort == codexEffortUltra
}

// codexEffortOfWire is the level a request's effort stands for in Codex.
func codexEffortOfWire(effort string) string {
	if normalizeID(effort) == codexWireEffortPersistent {
		return codexEffortPersistent
	}
	return effort
}

// opaqueCodexPassthroughEnvelope is deliberately conservative metadata for an
// unknown model identity. It authorizes transport of the exact slug without
// claiming model-specific context, reasoning, image, or tool capabilities.
func opaqueCodexPassthroughEnvelope() CapabilityEnvelope {
	return CapabilityEnvelope{
		ContextWindowTokens: 1,
		ReasoningClass:      ReasoningClassNone,
		ThinkingClass:       ThinkingClassNone,
		ToolClass:           ToolClassNone,
		Modalities:          []string{ModalityText},
	}
}

// CodexReasoningEffortPreset mirrors the Codex model catalog entry shape
// (`supported_reasoning_levels` items: effort + description).
type CodexReasoningEffortPreset struct {
	Effort      string `json:"effort"`
	Description string `json:"description,omitempty"`
}

// CodexTruncationPolicyConfig is the Codex ModelInfo truncation_policy wire
// shape: the tool-output truncation contract of the running model (mode is
// "bytes" or "tokens"). Required by the Codex CLI >= 0.147 deserializer.
type CodexTruncationPolicyConfig struct {
	Mode  string `json:"mode"`
	Limit int64  `json:"limit"`
}

// CodexModelCatalogWireEntry is the Codex ModelsResponse model entry shape
// (codex model_catalog_json / GET /v1/models contract). Unknown models are
// never projected here.
//
// The Codex CLI >= 0.147 ModelInfo serde contract requires every field below
// that has no serde default: supported_in_api, priority, base_instructions,
// support_verbosity, truncation_policy, supports_parallel_tool_calls,
// experimental_supported_tools, and supported_reasoning_levels. Omitting any
// of them makes codex exit at config load ("missing field ..."), which ends
// the Brain's Session and drives the brain host replacement loop.
// context_window is the one capability claim resolved evidence-based
// (the installed Codex's own catalog, then its cache) and
// omitted for unknown models so the native CLI applies its own fallback — it
// is never fabricated.
type CodexModelCatalogWireEntry struct {
	Slug                     string                       `json:"slug"`
	DisplayName              string                       `json:"display_name,omitempty"`
	DefaultReasoningLevel    string                       `json:"default_reasoning_level,omitempty"`
	SupportedReasoningLevels []CodexReasoningEffortPreset `json:"supported_reasoning_levels"`
	ContextWindow            int64                        `json:"context_window,omitempty"` // 0 = unknown, omitted (native fallback)
	// The source catalog's own window limits; omitted when it did not say.
	MaxContextWindow              int64                       `json:"max_context_window,omitempty"`
	AutoCompactTokenLimit         *int64                      `json:"auto_compact_token_limit,omitempty"`
	EffectiveContextWindowPercent *int64                      `json:"effective_context_window_percent,omitempty"`
	ShellType                     string                      `json:"shell_type,omitempty"`
	Visibility                    string                      `json:"visibility,omitempty"`
	SupportedInAPI                bool                        `json:"supported_in_api"`
	Priority                      int                         `json:"priority"`
	BaseInstructions              string                      `json:"base_instructions"`
	SupportVerbosity              bool                        `json:"support_verbosity"`
	TruncationPolicy              CodexTruncationPolicyConfig `json:"truncation_policy"`
	SupportsParallelToolCalls     bool                        `json:"supports_parallel_tool_calls"`
	ExperimentalSupportedTools    []string                    `json:"experimental_supported_tools"`
	ModelMessages                 json.RawMessage             `json:"model_messages,omitempty"`
}

// A route's Codex model file lists its models at one priority, in id order;
// Codex starts a thread with no model configured on the listed model of the
// lowest priority (the first of them), so the connection's own default gets
// a lower one. Hidden entries are not offered and not started on, but a
// model named in a person's config or --model still finds its metadata.
const (
	codexListedPriority  = 10
	codexDefaultPriority = 1
	codexVisibilityList  = "list"
	codexVisibilityHide  = "hide"
)

// CodexModelsResponse is the Codex-expected /v1/models + model_catalog_json
// envelope (`models` array — NOT the OpenAI list `data` shape).
type CodexModelsResponse struct {
	Models []CodexModelCatalogWireEntry `json:"models"`
}

// codexEffortPresetDescription is a concise evidence-based description used in
// the per-route catalog file (mirrors the Codex catalog wording).
func codexEffortPresetDescription(effort string) string {
	switch normalizeID(effort) {
	case ReasoningEffortMinimal:
		return "Fast responses with minimal reasoning"
	case ReasoningEffortLow:
		return "Fast responses with lighter reasoning"
	case ReasoningEffortMedium:
		return "Balances speed and reasoning depth for everyday tasks"
	case ReasoningEffortHigh:
		return "Greater reasoning depth for complex problems"
	case ReasoningEffortXHigh:
		return "Extra high reasoning depth for complex problems"
	case ReasoningEffortMax:
		return "Maximum reasoning depth for the hardest problems"
	default:
		return ""
	}
}

// CodexModelsResponseForModels projects the exact known-model subset.
func CodexModelsResponseForModels(models []string) CodexModelsResponse {
	entries := make([]ProviderModelEntry, 0, len(models))
	for _, model := range models {
		entries = append(entries, ProviderModelEntry{ID: model})
	}
	return CodexModelsResponseForEntries(entries)
}

func CodexModelsResponseForEntries(entries []ProviderModelEntry) CodexModelsResponse {
	// The installed Codex catalog cache is the preferred context-window source
	// (the running CLI's own metadata). Loaded once per projection so the wire
	// loop below never re-reads the file per model.
	_, installed, _ := loadInstalledCodexModelCatalog()
	seen := map[string]struct{}{}
	resp := CodexModelsResponse{Models: []CodexModelCatalogWireEntry{}}
	for _, entry := range entries {
		model := normalizeSpace(entry.ID)
		if model == "" {
			continue
		}
		if _, dup := seen[model]; dup {
			continue
		}
		seen[model] = struct{}{}
		metadata := modelPresentationMetadata{
			DisplayName:           entry.DisplayName,
			DefaultReasoningLevel: entry.ReasoningEffortDefault,
			// The installed Codex's own window and its limits, when it listed
			// the model; else zero, and its cache answers.
			ContextWindow:                 entry.codexContext.ContextWindow,
			MaxContextWindow:              entry.codexContext.MaxContextWindow,
			AutoCompactTokenLimit:         entry.codexContext.AutoCompactTokenLimit,
			EffectiveContextWindowPercent: entry.codexContext.EffectiveContextWindowPercent,
			persistent:                    entry.codexContext.persistent,
		}
		for _, effort := range entry.ReasoningEfforts {
			metadata.SupportedReasoningLevels = append(metadata.SupportedReasoningLevels, CodexReasoningEffortPreset{
				Effort: effort, Description: codexEffortPresetDescription(effort),
			})
		}
		if wire, ok := codexWireEntryForModelMetadata(model, metadata, installed); ok {
			if entry.codexHidden {
				wire.Visibility = codexVisibilityHide
			}
			if entry.codexDefault {
				wire.Priority = codexDefaultPriority
			}
			resp.Models = append(resp.Models, wire)
		}
	}
	return resp
}

// strings.Contains import guard (used by helpers above via normalizeSpace).
var _ = strings.TrimSpace
