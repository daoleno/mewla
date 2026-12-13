package modelprofiles

import (
	_ "embed"
	"sort"
	"strings"
	"sync"
)

// codexCatalogBaseInstructions supplies Mewla's compact coding defaults for
// managed catalogs, whose entries require nonempty base_instructions.
//
//go:embed codex_catalog_instructions.md
var codexCatalogBaseInstructions string

// ContractProvenanceCodexCatalog marks model metadata pinned from the Codex
// CLI / OpenAI model catalog contract (versioned, evidence-based).
const ContractProvenanceCodexCatalog = "codex_catalog"

// CodexModelMetadata is the daemon-owned, versioned, evidence-based metadata
// for one known Codex model identity. Entries are pinned from the Codex CLI
// model catalog / OpenAI Responses model contract. Unknown identities have no
// daemon-owned metadata, but remain opaque pass-through candidates when the
// connection has no reliable catalog; they are never masqueraded as another
// model. A reliable live/LKG catalog or explicit exposed policy may reject
// them during request preflight.
type CodexModelMetadata struct {
	// Slug is the exact model identity — the Codex session model, the routed
	// upstream model, and the UI-visible model are this one slug.
	Slug string
	// DisplayName is the catalog display label (evidence-based when known).
	DisplayName string
	Envelope    CapabilityEnvelope
	// Effort contract (nil = no configurable Reasoning Effort).
	Effort *codexEffortContract
	// Provenance is the daemon-owned evidence label for this entry.
	Provenance string
}

// Codex Reasoning Effort wire vocabulary — the OpenAI Responses API
// `reasoning.effort` values (model-dependent) that Mewla admits for Session
// selection. `none` disables reasoning entirely and `ultra` is an
// undocumented ChatGPT-tier preset; neither is offered as a Session effort.
var codexReasoningEffortVocabulary = []string{
	ReasoningEffortMinimal,
	ReasoningEffortLow,
	ReasoningEffortMedium,
	ReasoningEffortHigh,
	ReasoningEffortXHigh,
	ReasoningEffortMax,
}

// codexEffortContract is the daemon-owned per-model effort contract. Values
// mirror the Codex model catalog (`supported_reasoning_levels` /
// `default_reasoning_level`) for each known model. Conservative pinning: a
// value is listed only when the Codex contract for that model documents it;
// the daemon never guesses unsupported choices.
type codexEffortContract struct {
	defaultEffort string
	supported     []string
}

// codexModelCatalog is the pinned Codex model catalog, and the single place
// that declares it a last resort: the model picker takes the Codex model list
// from the installed Codex's app-server (codex_app_server_models.go), then from
// Codex's models_cache.json, and reaches this table only when neither answered.
// Entries are shown with Source "bundled". The table also remains the source of
// the capability envelopes and effort contracts of the models it lists (launch
// admission and session bindings), which Codex does not report. Entries were
// pinned from the Codex CLI 0.147 model catalog, the OpenAI Responses reasoning
// contract, and Codex openai_model_info context windows. The exact slug is the
// single model identity; there is no hidden compatibility model.
// It is built on first use: every mewla process would otherwise build it at
// start, hooks included.
var codexModelCatalog = sync.OnceValue(func() []CodexModelMetadata {
	return []CodexModelMetadata{
		{
			// Mirrors Codex 0.177.4's own catalog (codex debug models --bundled):
			// 272000 context, default low, text and image input. Its ultra and
			// persistent efforts, and its audio input, are outside what Mewla
			// admits for a Session, so they are not listed.
			Slug: "gpt-6.3-astra", DisplayName: "GPT-6.3-Astra",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortLow, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh, ReasoningEffortMax}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5.6-sol", DisplayName: "GPT-5.6-Sol",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh, ReasoningEffortMax}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5.6-terra", DisplayName: "GPT-5.6-Terra",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh, ReasoningEffortMax}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5.6-luna", DisplayName: "GPT-5.6-Luna",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh, ReasoningEffortMax}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5.5", DisplayName: "GPT-5.5",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5.4", DisplayName: "gpt-5.4",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5.4-mini", DisplayName: "GPT-5.4-Mini",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5.3-codex", DisplayName: "gpt-5.3-codex",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5.3-codex-spark", DisplayName: "GPT-5.3-Codex-Spark",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 128000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortHigh, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5.2-codex", DisplayName: "gpt-5.2-codex",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5.2", DisplayName: "gpt-5.2",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5.1-codex", DisplayName: "gpt-5.1-codex",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5.1-codex-max", DisplayName: "gpt-5.1-codex-max",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 400000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5.1", DisplayName: "gpt-5.1",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5-codex", DisplayName: "gpt-5-codex",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "gpt-5", DisplayName: "gpt-5",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "o3", DisplayName: "o3",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 200000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortMinimal, ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			Slug: "o4-mini", DisplayName: "o4-mini",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 200000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortMinimal, ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh}},
			Provenance: ContractProvenanceCodexCatalog,
		},
		{
			// OpenRouter canonical aliases for known OpenAI models. Same capabilities
			// as the base model; configured-compatibility provenance.
			Slug: "openai/gpt-5", DisplayName: "openai/gpt-5",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh}},
			Provenance: ContractProvenanceConfiguredCompatibility,
		},
		{
			// OpenRouter lists openai/gpt-6.3-astra with tools and reasoning_effort
			// (checked against its public model list, 2026-12-13). Its own 1.05M
			// figure is the API limit; the window is Codex's, as for the aliases
			// above.
			Slug: "openai/gpt-6.3-astra", DisplayName: "openai/gpt-6.3-astra",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortLow, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh, ReasoningEffortMax}},
			Provenance: ContractProvenanceConfiguredCompatibility,
		},
		{
			Slug: "openai/gpt-5.1", DisplayName: "openai/gpt-5.1",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 272000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText, ModalityImage},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh}},
			Provenance: ContractProvenanceConfiguredCompatibility,
		},
		{
			Slug: "openai/o3", DisplayName: "openai/o3",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 200000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortMinimal, ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh}},
			Provenance: ContractProvenanceConfiguredCompatibility,
		},
		{
			Slug: "openai/o4-mini", DisplayName: "openai/o4-mini",
			Envelope: CapabilityEnvelope{
				ContextWindowTokens: 200000, ReasoningClass: ReasoningClassExtended,
				ThinkingClass: ThinkingClassNone, ToolClass: ToolClassFunction,
				Modalities: []string{ModalityText},
			},
			Effort:     &codexEffortContract{ReasoningEffortMedium, []string{ReasoningEffortMinimal, ReasoningEffortLow, ReasoningEffortMedium, ReasoningEffortHigh}},
			Provenance: ContractProvenanceConfiguredCompatibility,
		},
		{
			// DeepSeek gateway model: daemon-pinned configured-compatibility
			// envelope (not a Codex catalog model; no Reasoning Effort contract —
			// effort is never speculated for it). Identity is the exact slug.
			Slug: "deepseek-v4-flash", DisplayName: "deepseek-v4-flash",
			Envelope:   envelopeDeepSeekV4Flash(),
			Provenance: ContractProvenanceConfiguredCompatibility,
		},
	}
})

var codexModelCatalogIndex = sync.OnceValue(func() map[string]CodexModelMetadata {
	index := make(map[string]CodexModelMetadata, len(codexModelCatalog()))
	for _, entry := range codexModelCatalog() {
		index[normalizeSpace(entry.Slug)] = entry
	}
	return index
})

// lookupCodexModelMetadata resolves the daemon-owned metadata for one exact
// Codex model identity. Unknown models have no daemon-owned metadata, but are
// still valid opaque identities for launch and routing.
func lookupCodexModelMetadata(model string) (CodexModelMetadata, bool) {
	entry, ok := codexModelCatalogIndex()[normalizeSpace(model)]
	return entry, ok
}

// CodexModelCatalogEntries returns a clone of the daemon-owned catalog
// (secret-free; deterministic order).
func CodexModelCatalogEntries() []CodexModelMetadata {
	out := make([]CodexModelMetadata, 0, len(codexModelCatalog()))
	for _, entry := range codexModelCatalog() {
		copyEntry := entry
		if entry.Effort != nil {
			effort := *entry.Effort
			effort.supported = append([]string(nil), entry.Effort.supported...)
			copyEntry.Effort = &effort
		}
		copyEntry.Envelope.Modalities = append([]string(nil), entry.Envelope.Modalities...)
		out = append(out, copyEntry)
	}
	return out
}

// CodexEffortContractSnapshot is the secret-free App-facing projection of one
// model's Reasoning Effort contract.
type CodexEffortContractSnapshot struct {
	ClientModel string   `json:"client_model"`
	Default     string   `json:"default"`
	Supported   []string `json:"supported"`
}

// CodexEffortContractSnapshots returns the daemon-owned effort vocabulary for
// every known Codex model with an effort contract (secret-free).
func CodexEffortContractSnapshots() []CodexEffortContractSnapshot {
	entries := CodexModelCatalogEntries()
	sort.Slice(entries, func(i, j int) bool { return entries[i].Slug < entries[j].Slug })
	out := make([]CodexEffortContractSnapshot, 0, len(entries))
	for _, entry := range entries {
		if entry.Effort == nil {
			continue
		}
		out = append(out, CodexEffortContractSnapshot{
			ClientModel: entry.Slug,
			Default:     entry.Effort.defaultEffort,
			Supported:   append([]string(nil), entry.Effort.supported...),
		})
	}
	return out
}

// isCodexReasoningEffortValue reports whether value is in the daemon-owned
// Codex effort vocabulary (fail closed for everything else).
func isCodexReasoningEffortValue(value string) bool {
	value = normalizeID(value)
	for _, candidate := range codexReasoningEffortVocabulary {
		if candidate == value {
			return true
		}
	}
	return false
}

// codexEffortSupported reports whether the model's daemon-owned contract
// admits the effort value. Unknown models admit nothing (fail closed).
func codexEffortSupported(model, effort string) bool {
	entry, ok := lookupCodexModelMetadata(model)
	if !ok || entry.Effort == nil {
		return false
	}
	effort = normalizeID(effort)
	for _, candidate := range entry.Effort.supported {
		if candidate == effort {
			return true
		}
	}
	return false
}

// codexEffortAdmitted validates only the Codex wire vocabulary. Catalog
// metadata drives suggestions, never local admission; upstream decides whether
// an exact model supports the selected value.
func codexEffortAdmitted(model, effort string) bool {
	return isCodexReasoningEffortValue(effort)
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
// (installed Codex catalog cache, then daemon-owned pinned catalog) and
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
			// the model; else zero, and the cache then the pinned list answer
			// (below it).
			ContextWindow:                 entry.codexContext.ContextWindow,
			MaxContextWindow:              entry.codexContext.MaxContextWindow,
			AutoCompactTokenLimit:         entry.codexContext.AutoCompactTokenLimit,
			EffectiveContextWindowPercent: entry.codexContext.EffectiveContextWindowPercent,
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
