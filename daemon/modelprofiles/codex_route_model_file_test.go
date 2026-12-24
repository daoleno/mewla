package modelprofiles

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

// The installed Codex's own catalog: gpt-6.3-astra with its full window
// limits (no auto-compaction limit, as Codex 0.177.4 ships it), and gpt-5
// with a window only.
const officialWindowLimitsCatalog = `{"models":[
 {"slug":"gpt-6.3-astra","display_name":"GPT-6.3-Astra","visibility":"list","priority":1,"default_reasoning_level":"low",
  "supported_reasoning_levels":[{"effort":"low"},{"effort":"xhigh"}],
  "context_window":272000,"max_context_window":872000,"auto_compact_token_limit":null,"effective_context_window_percent":95},
 {"slug":"gpt-5","display_name":"GPT-5","visibility":"list","priority":20,"context_window":200000}]}`

// routeModelFile launches a Codex Session with no model chosen on a preset
// connection whose upstream lists listed, the installed Codex answering with
// official (none when ""), and returns the route's Codex model file by slug
// with the slugs in file order.
func routeModelFile(t *testing.T, preset string, listed []string, official string) (map[string]CodexModelCatalogWireEntry, []string) {
	t.Helper()
	raw, err := os.ReadFile(writeRouteModelFile(t, preset, listed, official))
	if err != nil {
		t.Fatal(err)
	}
	var resp CodexModelsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	bySlug := map[string]CodexModelCatalogWireEntry{}
	order := []string{}
	for _, m := range resp.Models {
		bySlug[m.Slug] = m
		order = append(order, m.Slug)
	}
	return bySlug, order
}

// writeRouteModelFile is routeModelFile's launch; it returns the file's path.
func writeRouteModelFile(t *testing.T, preset string, listed []string, official string) string {
	t.Helper()
	installTestCodexModelCache(t, nil)
	upstream := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(strings.TrimRight(r.URL.Path, "/"), "/models") {
			data := []map[string]string{}
			for _, id := range listed {
				data = append(data, map[string]string{"id": id})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
			return
		}
		http.NotFound(w, r)
	})
	owner := startBuiltinVerifierOwner(t)
	if official != "" {
		binary, _ := fakeCodex(t, official)
		owner.codexCatalog = NewCodexCatalogReader(func() (string, error) { return binary, nil })
	}
	in := ProviderConnectionInput{ID: "file-" + preset, Name: preset, Client: ClientCodex, PresetID: preset, BaseURL: upstream.URL + "/v1"}
	if preset == ProviderPresetCustom {
		in.Advanced = true
	}
	proj, err := owner.UpsertProviderConnection(in, "", 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owner.SetProviderConnection(ClientCodex, in.ID, proj.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = owner.DiscoverProviderModels(in.ID, true); err != nil {
		t.Fatal(err)
	}
	plan, err := owner.PrepareLaunchModel(ExecutorCodex, in.ID, "", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := owner.CommitLaunch(plan.ProvisionalID, "file-session"); err != nil {
		t.Fatal(err)
	}
	return owner.CodexModelCatalogPath(in.ID)
}

// startingEntries returns the slugs Codex would start on first: the listed
// entries of the lowest priority.
func startingEntries(file map[string]CodexModelCatalogWireEntry) []string {
	best, out := 0, []string(nil)
	for slug, m := range file {
		if m.Visibility == codexVisibilityHide {
			continue
		}
		switch {
		case out == nil || m.Priority < best:
			best, out = m.Priority, []string{slug}
		case m.Priority == best:
			out = append(out, slug)
		}
	}
	return out
}

// With nothing naming a model, Codex starts on the model its own catalog puts
// first of those the connection lists, on the OpenAI and OpenRouter presets.
func TestCodexStartsOnThePresetDefaultWhenTheConnectionListsIt(t *testing.T) {
	for _, tc := range []struct {
		preset string
		listed []string
		want   string
	}{
		{ProviderPresetOpenRouter, []string{"anthropic/claude-sonnet-4.6", "openai/gpt-5", "openai/gpt-6.3-astra"}, "openai/gpt-6.3-astra"},
		{ProviderPresetOpenAI, []string{"gpt-5.5", "gpt-6.3-astra"}, "gpt-6.3-astra"},
		// Without Codex's first choice, the next one it lists.
		{ProviderPresetOpenRouter, []string{"anthropic/claude-sonnet-4.6", "openai/gpt-5"}, "openai/gpt-5"},
	} {
		file, order := routeModelFile(t, tc.preset, tc.listed, officialWindowLimitsCatalog)
		if got := startingEntries(file); len(got) != 1 || got[0] != tc.want {
			t.Fatalf("%s: Codex starts on %v, want %s (file %v)", tc.preset, got, tc.want, order)
		}
		if file[tc.want].Priority != codexDefaultPriority {
			t.Fatalf("%s: default priority=%d", tc.preset, file[tc.want].Priority)
		}
		if order[0] == tc.want {
			t.Fatalf("%s: the default sorted first anyway; the case proves nothing: %v", tc.preset, order)
		}
		for slug, m := range file {
			if slug != tc.want && m.Priority == codexDefaultPriority {
				t.Fatalf("%s: %s also leads", tc.preset, slug)
			}
		}
	}
}

// A connection that does not list the default keeps the file's order and
// gets no stand-in; a Custom gateway or a translated vendor never leads with
// one, whatever it lists.
func TestNoModelLeadsWithoutTheListedPresetDefault(t *testing.T) {
	for _, tc := range []struct {
		preset string
		listed []string
	}{
		{ProviderPresetOpenRouter, []string{"anthropic/claude-sonnet-4.6", "openai/o9"}},
		{ProviderPresetOpenAI, []string{"gpt-5.5", "gpt-6.2-sol"}},
		{ProviderPresetCustom, []string{"gpt-6.3-astra", "gpt-5"}},
		{ProviderPresetDeepSeek, []string{"deepseek-v4-flash", "deepseek-v4-pro"}},
	} {
		file, order := routeModelFile(t, tc.preset, tc.listed, officialWindowLimitsCatalog)
		for slug, m := range file {
			if m.Priority != codexListedPriority {
				t.Fatalf("%s: %s has priority %d (file %v)", tc.preset, slug, m.Priority, order)
			}
			if strings.Contains(slug, "gpt-6.3-astra") && tc.preset != ProviderPresetCustom {
				t.Fatalf("%s: the file invented %s", tc.preset, slug)
			}
		}
	}
}

// OpenRouter's bare alias is in the file for Codex's metadata only: hidden,
// never the starting model; a bare name the upstream really lists is listed.
func TestOnlyTheSynthesizedBareAliasIsHidden(t *testing.T) {
	file, order := routeModelFile(t, ProviderPresetOpenRouter, []string{"openai/gpt-6.3-astra", "openai/gpt-5"}, officialWindowLimitsCatalog)
	for _, bare := range []string{"gpt-6.3-astra", "gpt-5"} {
		m, ok := file[bare]
		if !ok || m.Visibility != codexVisibilityHide || m.Priority == codexDefaultPriority {
			t.Fatalf("bare %s: present=%v visibility=%q priority=%d (file %v)", bare, ok, m.Visibility, m.Priority, order)
		}
	}
	for _, listed := range []string{"openai/gpt-6.3-astra", "openai/gpt-5"} {
		if file[listed].Visibility != codexVisibilityList {
			t.Fatalf("listed %s is %q", listed, file[listed].Visibility)
		}
	}
	// The hidden alias carries the same metadata as the listed name.
	a, b := file["gpt-6.3-astra"], file["openai/gpt-6.3-astra"]
	if a.ContextWindow != b.ContextWindow || a.MaxContextWindow != b.MaxContextWindow || a.DefaultReasoningLevel != b.DefaultReasoningLevel || len(a.SupportedReasoningLevels) != len(b.SupportedReasoningLevels) {
		t.Fatalf("alias metadata differs: %+v vs %+v", a, b)
	}

	really, _ := routeModelFile(t, ProviderPresetOpenRouter, []string{"gpt-6.3-astra", "openai/gpt-6.3-astra"}, officialWindowLimitsCatalog)
	if really["gpt-6.3-astra"].Visibility != codexVisibilityList {
		t.Fatalf("a bare id the upstream lists was hidden: %+v", really["gpt-6.3-astra"])
	}
}

// The route's file carries the installed Codex's own window limits with its
// window, so a person's model_context_window is held to the model's maximum
// as natively; a limit Codex leaves unset stays unset, and a model Codex does
// not know carries none.
func TestRouteModelFileCarriesTheInstalledCodexWindowLimits(t *testing.T) {
	file, _ := routeModelFile(t, ProviderPresetOpenRouter, []string{"openai/gpt-6.3-astra", "openai/gpt-5.1"}, officialWindowLimitsCatalog)
	for _, slug := range []string{"gpt-6.3-astra", "openai/gpt-6.3-astra"} {
		m := file[slug]
		if m.ContextWindow != 272000 || m.MaxContextWindow != 872000 || m.EffectiveContextWindowPercent == nil || *m.EffectiveContextWindowPercent != 95 {
			t.Fatalf("%s: window=%d max=%d percent=%v", slug, m.ContextWindow, m.MaxContextWindow, m.EffectiveContextWindowPercent)
		}
		if m.AutoCompactTokenLimit != nil {
			t.Fatalf("%s: auto-compaction limit %d written; Codex leaves it unset", slug, *m.AutoCompactTokenLimit)
		}
	}
	unknown := file["openai/gpt-5.1"]
	if unknown.ContextWindow != 0 || unknown.MaxContextWindow != 0 || unknown.EffectiveContextWindowPercent != nil || unknown.AutoCompactTokenLimit != nil {
		t.Fatalf("a model Codex does not know: window=%d max=%d percent=%v auto=%v", unknown.ContextWindow, unknown.MaxContextWindow, unknown.EffectiveContextWindowPercent, unknown.AutoCompactTokenLimit)
	}
}

// A limit the catalog does set is carried as it is; limits never mix sources.
func TestWindowLimitsComeFromTheCatalogThatGaveTheWindow(t *testing.T) {
	limit, percent := int64(200000), int64(90)
	cache := map[string]modelPresentationMetadata{"m": {ContextWindow: 250000, MaxContextWindow: 500000, AutoCompactTokenLimit: &limit, EffectiveContextWindowPercent: &percent}}
	got := resolveCodexContext("m", modelPresentationMetadata{}, cache)
	if got.ContextWindow != 250000 || got.MaxContextWindow != 500000 || got.AutoCompactTokenLimit == nil || *got.AutoCompactTokenLimit != 200000 || *got.EffectiveContextWindowPercent != 90 {
		t.Fatalf("cache limits not carried: %+v", got)
	}
	// The entry's own window (the installed catalog) wins whole: none of the
	// cache's limits ride along with it.
	got = resolveCodexContext("m", modelPresentationMetadata{ContextWindow: 300000}, cache)
	if got.ContextWindow != 300000 || got.MaxContextWindow != 0 || got.AutoCompactTokenLimit != nil || got.EffectiveContextWindowPercent != nil {
		t.Fatalf("limits mixed across catalogs: %+v", got)
	}
	merged := mergeModelPresentationMetadata(modelPresentationMetadata{ContextWindow: 300000}, cache["m"])
	if merged.MaxContextWindow != 0 || merged.AutoCompactTokenLimit != nil {
		t.Fatalf("merge mixed limits into another catalog's window: %+v", merged)
	}
}
