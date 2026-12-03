package modelprofiles

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"pgregory.net/rapid"
)

// Bug c2114608c: the Codex wire catalog gave every model with no context
// window in its metadata a made-up one (the opaque passthrough envelope's,
// 1), which drove Codex into constant compaction and false tool failures.
// Property: for any set of models, each wire entry's context window is the
// installed Codex catalog's for that model when it has one, and otherwise
// (no evidence anywhere) omitted, never invented.
func TestPropCodexWireCatalogNeverInventsContextWindow(t *testing.T) {
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("HOME", t.TempDir())
	rapid.Check(t, func(t *rapid.T) {
		ids := rapid.SliceOfNDistinct(rapid.StringMatching(`propm-[a-z0-9][a-z0-9.-]{0,12}`), 1, 6, rapid.ID[string]).Draw(t, "ids")
		installed := map[string]int64{}
		var cache []map[string]any
		for _, id := range ids {
			if rapid.Bool().Draw(t, "installed "+id) {
				window := rapid.Int64Range(1000, 2_000_000).Draw(t, "window "+id)
				installed[id] = window
				cache = append(cache, map[string]any{"slug": id, "context_window": window, "supported_reasoning_levels": []any{}, "supported_in_api": true})
			}
		}
		raw, err := json.Marshal(map[string]any{"models": cache})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(codexHome, "models_cache.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		var entries []ProviderModelEntry
		for _, id := range ids {
			entries = append(entries, ProviderModelEntry{ID: id, Available: true})
		}
		resp := CodexModelsResponseForEntries(entries)
		if len(resp.Models) != len(ids) {
			t.Fatalf("%d models in, %d wire entries out", len(ids), len(resp.Models))
		}
		for _, wire := range resp.Models {
			if want := installed[wire.Slug]; wire.ContextWindow != want {
				t.Fatalf("model %s: context window %d, want %d (%s)", wire.Slug, wire.ContextWindow, want, fmt.Sprint(installed))
			}
		}
	})
}
