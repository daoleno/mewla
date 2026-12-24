package modelprofiles

import "testing"

func TestProjectConnectionModelsClaudeUsesBundledCatalogAfterDiscoveryFailure(t *testing.T) {
	owner := &Owner{modelsDev: &modelsDevCatalog{Models: map[string]map[string]modelPresentationMetadata{
		"anthropic": {"models-dev-claude": {DisplayName: "Cached catalog model"}},
	}}}
	profile := Profile{
		ID:               "claude-provider",
		Client:           ClientClaude,
		ExecutorID:       ExecutorClaude,
		ProviderID:       "anthropic",
		ProviderLabel:    "Anthropic",
		Model:            "configured-claude",
		ModelPlaceholder: false,
	}
	entries := owner.projectConnectionModels(profile, discoveryEntry{
		Err:      "model discovery status 401",
		LastGood: []string{"last-good-claude"},
	})
	if len(entries) == 0 {
		t.Fatal("Claude fallback catalog is empty")
	}
	byID := make(map[string]ProviderModelEntry, len(entries))
	for _, entry := range entries {
		byID[entry.ID] = entry
	}
	for _, id := range []string{"last-good-claude", "models-dev-claude", "configured-claude"} {
		entry, ok := byID[id]
		if !ok || !entry.Available {
			t.Fatalf("fallback id %q missing or unavailable: %#v", id, entry)
		}
	}
	if byID["last-good-claude"].Source != ModelSourceLKG {
		t.Fatalf("last good source=%q", byID["last-good-claude"].Source)
	}
	if byID["models-dev-claude"].Source != ModelSourceBundled {
		t.Fatalf("Claude bundled source=%q", byID["models-dev-claude"].Source)
	}
	if len(entries) != 3 {
		t.Fatalf("Mewla added models of its own: %#v", entries)
	}
	if byID["configured-claude"].Source != ModelSourceManual {
		t.Fatalf("configured source=%q", byID["configured-claude"].Source)
	}
}
