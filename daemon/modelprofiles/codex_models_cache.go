package modelprofiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const maxCodexModelsCacheBytes = 32 << 20

type modelPresentationMetadata struct {
	DisplayName              string                       `json:"display_name,omitempty"`
	DefaultReasoningLevel    string                       `json:"default_reasoning_level,omitempty"`
	SupportedReasoningLevels []CodexReasoningEffortPreset `json:"supported_reasoning_levels,omitempty"`
	ContextWindow            int64                        `json:"context_window,omitempty"`
	// The rest of a Codex catalog's window limits for the model, read with
	// ContextWindow from the same catalog: the largest window a person's
	// model_context_window may set, the auto-compaction limit and the share of
	// the window Codex fills. Zero/nil: the catalog did not say.
	MaxContextWindow              int64    `json:"max_context_window,omitempty"`
	AutoCompactTokenLimit         *int64   `json:"auto_compact_token_limit,omitempty"`
	EffectiveContextWindowPercent *int64   `json:"effective_context_window_percent,omitempty"`
	Modalities                    []string `json:"modalities,omitempty"`
	TemperatureSupported          *bool    `json:"temperature_supported,omitempty"`
	InputPricePerMillion          *float64 `json:"input_price_per_million,omitempty"`
	OutputPricePerMillion         *float64 `json:"output_price_per_million,omitempty"`
	CacheReadPricePerMillion      *float64 `json:"cache_read_price_per_million,omitempty"`
	CacheWritePricePerMillion     *float64 `json:"cache_write_price_per_million,omitempty"`
	ReleaseDate                   string   `json:"release_date,omitempty"`
	// persistent is what the installed Codex's catalog says the model needs to
	// run on by itself; nil when it lists no such thing.
	persistent *codexPersistent
}

// codexPersistent is the part of Codex's own catalog entry its persistent mode
// runs on: the clock tool it sleeps with, and the mode's instructions and time
// budget. An entry without them has the level in name only: the agent could
// not sleep and would not know the mode.
type codexPersistent struct {
	tools    []string
	messages json.RawMessage
}

// codexClockTool is Codex's name for its own clock in a catalog entry.
const codexClockTool = "clock"

func persistentFromWire(entry CodexModelCatalogWireEntry) *codexPersistent {
	if !slices.Contains(entry.ExperimentalSupportedTools, codexClockTool) {
		return nil
	}
	out := &codexPersistent{tools: []string{codexClockTool}}
	var messages map[string]json.RawMessage
	if json.Unmarshal(entry.ModelMessages, &messages) == nil {
		for name := range messages {
			if !strings.HasPrefix(name, "persistent_") {
				delete(messages, name)
			}
		}
		if len(messages) > 0 {
			out.messages, _ = json.Marshal(messages)
		}
	}
	return out
}

func metadataFromWire(entry CodexModelCatalogWireEntry) modelPresentationMetadata {
	return normalizeModelPresentationMetadata(modelPresentationMetadata{
		DisplayName:                   entry.DisplayName,
		DefaultReasoningLevel:         entry.DefaultReasoningLevel,
		SupportedReasoningLevels:      entry.SupportedReasoningLevels,
		ContextWindow:                 entry.ContextWindow,
		MaxContextWindow:              entry.MaxContextWindow,
		AutoCompactTokenLimit:         entry.AutoCompactTokenLimit,
		EffectiveContextWindowPercent: entry.EffectiveContextWindowPercent,
		persistent:                    persistentFromWire(entry),
	})
}

func normalizeModelPresentationMetadata(metadata modelPresentationMetadata) modelPresentationMetadata {
	metadata.DisplayName = normalizeSpace(metadata.DisplayName)
	metadata.DefaultReasoningLevel = normalizeID(metadata.DefaultReasoningLevel)
	metadata.ReleaseDate = normalizeSpace(metadata.ReleaseDate)
	seen := map[string]struct{}{}
	efforts := make([]CodexReasoningEffortPreset, 0, len(metadata.SupportedReasoningLevels))
	for _, preset := range metadata.SupportedReasoningLevels {
		effort := normalizeID(preset.Effort)
		if !validEffort(effort) {
			continue
		}
		if _, ok := seen[effort]; ok {
			continue
		}
		seen[effort] = struct{}{}
		efforts = append(efforts, CodexReasoningEffortPreset{
			Effort:      effort,
			Description: normalizeSpace(preset.Description),
		})
	}
	metadata.SupportedReasoningLevels = efforts
	if metadata.DefaultReasoningLevel != "" {
		if _, ok := seen[metadata.DefaultReasoningLevel]; !ok {
			metadata.DefaultReasoningLevel = ""
		}
	}
	if metadata.ContextWindow < 0 {
		metadata.ContextWindow = 0
	}
	if metadata.MaxContextWindow < 0 {
		metadata.MaxContextWindow = 0
	}
	if metadata.AutoCompactTokenLimit != nil && *metadata.AutoCompactTokenLimit <= 0 {
		metadata.AutoCompactTokenLimit = nil
	}
	if metadata.EffectiveContextWindowPercent != nil && (*metadata.EffectiveContextWindowPercent <= 0 || *metadata.EffectiveContextWindowPercent > 100) {
		metadata.EffectiveContextWindowPercent = nil
	}
	seenModalities := map[string]struct{}{}
	modalities := make([]string, 0, len(metadata.Modalities))
	for _, modality := range metadata.Modalities {
		modality = normalizeID(modality)
		if modality == "" {
			continue
		}
		if _, ok := seenModalities[modality]; ok {
			continue
		}
		seenModalities[modality] = struct{}{}
		modalities = append(modalities, modality)
	}
	metadata.Modalities = modalities
	if metadata.InputPricePerMillion != nil && *metadata.InputPricePerMillion < 0 {
		metadata.InputPricePerMillion = nil
	}
	if metadata.OutputPricePerMillion != nil && *metadata.OutputPricePerMillion < 0 {
		metadata.OutputPricePerMillion = nil
	}
	if metadata.CacheReadPricePerMillion != nil && *metadata.CacheReadPricePerMillion < 0 {
		metadata.CacheReadPricePerMillion = nil
	}
	if metadata.CacheWritePricePerMillion != nil && *metadata.CacheWritePricePerMillion < 0 {
		metadata.CacheWritePricePerMillion = nil
	}
	return metadata
}

func mergeModelPresentationMetadata(primary, fallback modelPresentationMetadata) modelPresentationMetadata {
	primary = normalizeModelPresentationMetadata(primary)
	fallback = normalizeModelPresentationMetadata(fallback)
	if primary.DisplayName == "" {
		primary.DisplayName = fallback.DisplayName
	}
	if primary.DefaultReasoningLevel == "" {
		primary.DefaultReasoningLevel = fallback.DefaultReasoningLevel
	}
	if len(primary.SupportedReasoningLevels) == 0 {
		primary.SupportedReasoningLevels = append([]CodexReasoningEffortPreset(nil), fallback.SupportedReasoningLevels...)
	}
	if primary.ContextWindow == 0 {
		// The window's limits come from the catalog that gave the window.
		primary.ContextWindow = fallback.ContextWindow
		primary.MaxContextWindow = fallback.MaxContextWindow
		primary.AutoCompactTokenLimit = fallback.AutoCompactTokenLimit
		primary.EffectiveContextWindowPercent = fallback.EffectiveContextWindowPercent
	}
	if len(primary.Modalities) == 0 {
		primary.Modalities = append([]string(nil), fallback.Modalities...)
	}
	if primary.TemperatureSupported == nil {
		primary.TemperatureSupported = fallback.TemperatureSupported
	}
	if primary.InputPricePerMillion == nil {
		primary.InputPricePerMillion = fallback.InputPricePerMillion
	}
	if primary.OutputPricePerMillion == nil {
		primary.OutputPricePerMillion = fallback.OutputPricePerMillion
	}
	if primary.persistent == nil {
		primary.persistent = fallback.persistent
	}
	if primary.ReleaseDate == "" {
		primary.ReleaseDate = fallback.ReleaseDate
	}
	return normalizeModelPresentationMetadata(primary)
}

func isEmptyModelPresentationMetadata(m modelPresentationMetadata) bool {
	return m.DisplayName == "" && m.DefaultReasoningLevel == "" && len(m.SupportedReasoningLevels) == 0 && m.ContextWindow == 0 && m.MaxContextWindow == 0 && m.AutoCompactTokenLimit == nil && m.EffectiveContextWindowPercent == nil && len(m.Modalities) == 0 && m.TemperatureSupported == nil && m.InputPricePerMillion == nil && m.OutputPricePerMillion == nil && m.ReleaseDate == ""
}

func codexModelsCacheCandidates() []string {
	seen := map[string]struct{}{}
	out := []string{}
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		if _, ok := seen[path]; ok {
			return
		}
		seen[path] = struct{}{}
		out = append(out, path)
	}
	if home := strings.TrimSpace(os.Getenv("CODEX_HOME")); home != "" {
		add(filepath.Join(home, "models_cache.json"))
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add(filepath.Join(home, ".codex", "models_cache.json"))
	}
	return out
}

func loadInstalledCodexModelCatalog() ([]string, map[string]modelPresentationMetadata, error) {
	var errs []error
	for _, path := range codexModelsCacheCandidates() {
		ids, metadata, err := loadCodexModelCatalogFile(path)
		if err == nil {
			return ids, metadata, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return nil, nil, errors.Join(errs...)
	}
	return nil, map[string]modelPresentationMetadata{}, nil
}

func loadCodexModelCatalogFile(path string) ([]string, map[string]modelPresentationMetadata, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxCodexModelsCacheBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > maxCodexModelsCacheBytes {
		return nil, nil, fmt.Errorf("codex models cache exceeds %d bytes", maxCodexModelsCacheBytes)
	}
	var response CodexModelsResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, nil, fmt.Errorf("decode codex models cache %s: %w", path, err)
	}
	ids := make([]string, 0, len(response.Models))
	metadata := make(map[string]modelPresentationMetadata, len(response.Models))
	seen := map[string]struct{}{}
	for _, entry := range response.Models {
		slug := normalizeSpace(entry.Slug)
		if err := ValidateModelID(slug); err != nil {
			continue
		}
		if _, ok := seen[slug]; !ok {
			seen[slug] = struct{}{}
			ids = append(ids, slug)
		}
		metadata[slug] = mergeModelPresentationMetadata(metadata[slug], metadataFromWire(entry))
	}
	return ids, metadata, nil
}

// resolveCodexContext returns the evidence-based context window of a wire
// catalog entry, with that source's own window limits, in resolution order:
// explicit projection metadata (the installed Codex's own catalog), then the
// installed Codex CLI catalog cache. Unknown models resolve to zero, which omits the fields so
// the native CLI applies its own fallback — the daemon never fabricates a
// context window (a bogus value such as 1 drives constant Context compacted /
// skill-budget warnings / false tool failures) or its limits. Without the
// catalog's max_context_window a person's larger model_context_window would
// not be held to the model's limit as Codex holds it natively.
func resolveCodexContext(model string, metadata modelPresentationMetadata, installed map[string]modelPresentationMetadata) modelPresentationMetadata {
	limits := func(m modelPresentationMetadata) modelPresentationMetadata {
		return modelPresentationMetadata{ContextWindow: m.ContextWindow, MaxContextWindow: m.MaxContextWindow,
			AutoCompactTokenLimit: m.AutoCompactTokenLimit, EffectiveContextWindowPercent: m.EffectiveContextWindowPercent}
	}
	if metadata.ContextWindow > 0 {
		return limits(metadata)
	}
	if entry, ok := installed[normalizeSpace(model)]; ok && entry.ContextWindow > 0 {
		return limits(entry)
	}
	return modelPresentationMetadata{}
}

func codexWireEntryForModelMetadata(model string, metadata modelPresentationMetadata, installed map[string]modelPresentationMetadata) (CodexModelCatalogWireEntry, bool) {
	model = normalizeSpace(model)
	if err := ValidateModelID(model); err != nil {
		return CodexModelCatalogWireEntry{}, false
	}
	metadata = normalizeModelPresentationMetadata(metadata)
	displayName := metadata.DisplayName
	if displayName == "" {
		displayName = model
	}
	window := resolveCodexContext(model, metadata, installed)
	tools, messages := []string{}, json.RawMessage(nil)
	if metadata.persistent != nil {
		tools, messages = metadata.persistent.tools, metadata.persistent.messages
	} else {
		metadata.SupportedReasoningLevels = slices.DeleteFunc(metadata.SupportedReasoningLevels, func(level CodexReasoningEffortPreset) bool {
			return level.Effort == codexEffortPersistent
		})
	}
	return CodexModelCatalogWireEntry{
		Slug:                          model,
		DisplayName:                   displayName,
		DefaultReasoningLevel:         metadata.DefaultReasoningLevel,
		SupportedReasoningLevels:      append([]CodexReasoningEffortPreset{}, metadata.SupportedReasoningLevels...),
		ContextWindow:                 window.ContextWindow,
		MaxContextWindow:              window.MaxContextWindow,
		AutoCompactTokenLimit:         window.AutoCompactTokenLimit,
		EffectiveContextWindowPercent: window.EffectiveContextWindowPercent,
		ShellType:                     "shell_command",
		Visibility:                    codexVisibilityList,
		SupportedInAPI:                true,
		Priority:                      codexListedPriority,
		BaseInstructions:              codexCatalogBaseInstructions,
		SupportVerbosity:              false,
		TruncationPolicy:              CodexTruncationPolicyConfig{Mode: "tokens", Limit: 10_000},
		SupportsParallelToolCalls:     true,
		ExperimentalSupportedTools:    tools,
		ModelMessages:                 messages,
	}, true
}
