package modelprofiles

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The installed Codex's own catalog says gpt-6.3-astra has a 111111-token
// window here; the pinned list says 272000 and models_cache.json 99999.
const officialContextCatalog = `{"models":[
 {"slug":"gpt-6.3-astra","display_name":"GPT-6.3-Astra","visibility":"list","default_reasoning_level":"low","context_window":111111,
  "supported_reasoning_levels":[{"effort":"low"},{"effort":"high"}]}]}`

// routedCatalogWindows launches a Codex on a gateway route that serves ids and
// returns the context window each model carries in the Codex model file the
// launch hands Codex, with the launch command.
func routedCatalogWindows(t *testing.T, official string, ids ...string) (map[string]int64, string) {
	t.Helper()
	installTestCodexModelCache(t, []CodexModelCatalogWireEntry{
		{Slug: "gpt-6.3-astra", DisplayName: "Cached", ContextWindow: 99999, Visibility: "list"},
	})
	owner := startBuiltinVerifierOwner(t)
	if official != "" {
		binary, _ := fakeCodex(t, official)
		owner.codexCatalog = NewCodexCatalogReader(func() (string, error) { return binary, nil })
	}
	proj, err := owner.UpsertProviderConnection(ProviderConnectionInput{
		ID: "gw", Name: "Gateway", Client: ClientCodex,
		PresetID: ProviderPresetCustom, BaseURL: "https://gateway.example/v1", Advanced: true,
	}, "", 0, true)
	if err != nil {
		t.Fatal(err)
	}
	owner.mu.Lock()
	owner.discovery = newModelDiscoveryCache()
	owner.discovery.put("gw", ids, nil)
	owner.mu.Unlock()
	if _, err = owner.SetProviderConnection(ClientCodex, "gw", proj.Revision); err != nil {
		t.Fatal(err)
	}
	plan, err := owner.PrepareLaunch(ExecutorCodex, "gw", "codex -c model_context_window=424242 -c model_auto_compact_token_limit=4242")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := owner.CommitLaunch(plan.ProvisionalID, "gw-session"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(owner.CodexModelCatalogPath("gw"))
	if err != nil {
		t.Fatal(err)
	}
	var resp CodexModelsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	windows := map[string]int64{}
	for _, entry := range resp.Models {
		windows[entry.Slug] = entry.ContextWindow
	}
	return windows, plan.Command
}

func TestRoutedCodexContextFollowsTheInstalledCodexCatalog(t *testing.T) {
	windows, command := routedCatalogWindows(t, officialContextCatalog, "gpt-6.3-astra", "openai/gpt-6.3-astra", "vendor/private-alpha")
	if windows["gpt-6.3-astra"] != 111111 {
		t.Fatalf("gpt-6.3-astra window=%d, want the installed Codex's 111111 (not models_cache 99999 or pinned 272000)", windows["gpt-6.3-astra"])
	}
	// OpenRouter's vendor-prefixed name runs the same Codex model.
	if windows["openai/gpt-6.3-astra"] != 111111 {
		t.Fatalf("openai/gpt-6.3-astra window=%d, want 111111", windows["openai/gpt-6.3-astra"])
	}
	if windows["vendor/private-alpha"] != 0 {
		t.Fatalf("an unknown model carries window %d", windows["vendor/private-alpha"])
	}
	// The person's own launch arguments stay as typed, and Mewla adds none of its own.
	for _, want := range []string{"model_context_window=424242", "model_auto_compact_token_limit=4242"} {
		if strings.Count(command, want) != 1 {
			t.Fatalf("launch argument %q lost or duplicated: %s", want, command)
		}
	}
	for _, key := range []string{"model_context_window", "model_auto_compact_token_limit"} {
		if strings.Count(command, key) != 1 {
			t.Fatalf("Mewla added its own %s: %s", key, command)
		}
	}
}

func TestRoutedCodexContextWithoutTheInstalledCatalogStaysOnCacheThenPinned(t *testing.T) {
	windows, _ := routedCatalogWindows(t, "", "gpt-6.3-astra", "openai/gpt-6.3-astra", "vendor/private-alpha")
	if windows["gpt-6.3-astra"] != 99999 {
		t.Fatalf("with no installed catalog the cache answers: window=%d", windows["gpt-6.3-astra"])
	}
	if windows["openai/gpt-6.3-astra"] != 272000 {
		t.Fatalf("the pinned alias answers last: window=%d", windows["openai/gpt-6.3-astra"])
	}
	if windows["vendor/private-alpha"] != 0 {
		t.Fatalf("an unknown model carries window %d", windows["vendor/private-alpha"])
	}
}

func TestPickerShowsTheInstalledCodexWindowOverThePinnedOne(t *testing.T) {
	installTestCodexModelCache(t, nil)
	binary, _ := fakeCodex(t, officialContextCatalog)
	owner := &Owner{codexCatalog: NewCodexCatalogReader(func() (string, error) { return binary, nil })}
	got := codexPickerEntries(t, owner)["gpt-6.3-astra"]
	if got.ContextWindowTokens != 111111 {
		t.Fatalf("picker window=%d, want 111111 (pinned says 272000)", got.ContextWindowTokens)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "codexContext") || strings.Contains(string(raw), "max_context_window") || strings.Contains(string(raw), "codexHidden") || strings.Contains(string(raw), "codexDefault") {
		t.Fatalf("internal field leaked: %s", raw)
	}
}
