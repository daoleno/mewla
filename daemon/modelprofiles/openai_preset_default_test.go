package modelprofiles

import (
	"path/filepath"
	"testing"
)

func presetSpecFor(t *testing.T, id string) presetSpec {
	t.Helper()
	spec, ok := lookupPreset(id)
	if !ok {
		t.Fatalf("no %s preset", id)
	}
	return spec
}

// A new connection on a GPT-serving preset starts on gpt-6.3-astra, under the
// name that preset's upstream answers to.
func TestNewGPTPresetsStartOnGPT63Astra(t *testing.T) {
	for _, tc := range []struct{ preset, client, builtin string }{
		{ProviderPresetOpenAI, "gpt-6.3-astra", "gpt-6.3-astra"},
		// OpenRouter answers to the vendor-prefixed id only, so its client
		// slug is that id too.
		{ProviderPresetOpenRouter, "openai/gpt-6.3-astra", "openai/gpt-6.3-astra"},
	} {
		spec := presetSpecFor(t, tc.preset)
		if got := spec.ClientModel[ExecutorCodex]; got != tc.client {
			t.Fatalf("%s client model=%q want %q", tc.preset, got, tc.client)
		}
		if got := spec.BuiltinModels[ExecutorCodex]; got != tc.builtin {
			t.Fatalf("%s builtin model=%q want %q", tc.preset, got, tc.builtin)
		}
		if _, ok := lookupCodexModelMetadata(tc.builtin); !ok {
			t.Fatalf("%s: the pinned catalog lacks %s", tc.preset, tc.builtin)
		}
		profile, err := CompileProviderConnection(ProviderConnectionInput{Name: tc.preset, PresetID: tc.preset, Client: ClientCodex})
		if err != nil {
			t.Fatal(err)
		}
		if profile.Model != "" {
			t.Fatalf("%s: a new connection owns a model: %#v", tc.preset, profile)
		}
		target, err := CompileConnectionTarget(profile, ClientCodex, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if target.ClientModel != tc.client || !target.ModelPlaceholder {
			t.Fatalf("%s with no model chosen: client=%q placeholder=%v", tc.preset, target.ClientModel, target.ModelPlaceholder)
		}
	}
	// OpenRouter's real upstream id is the vendor-prefixed one; Claude keeps its own model.
	or := presetSpecFor(t, ProviderPresetOpenRouter)
	if or.ClientModel[ExecutorClaude] != "claude-sonnet-5-6" {
		t.Fatalf("Claude default changed: %q", or.ClientModel[ExecutorClaude])
	}
}

// A model the person selects is the Codex session model and the upstream id,
// whatever the preset's placeholder is.
func TestExplicitModelSelectionIgnoresThePresetDefault(t *testing.T) {
	for _, tc := range []struct{ preset, model string }{
		{ProviderPresetOpenAI, "gpt-5.5"},
		{ProviderPresetOpenAI, "gpt-6.3-astra"},
		{ProviderPresetOpenRouter, "openai/gpt-5"},
		{ProviderPresetOpenRouter, "openai/gpt-6.3-astra"},
	} {
		profile, err := CompileProviderConnection(ProviderConnectionInput{Name: tc.preset, PresetID: tc.preset, Client: ClientCodex})
		if err != nil {
			t.Fatal(err)
		}
		target, err := CompileConnectionTarget(profile, ClientCodex, tc.model, "")
		if err != nil {
			t.Fatal(err)
		}
		if target.ClientModel != tc.model || target.Model != tc.model {
			t.Fatalf("%s selected %s: client=%q upstream=%q", tc.preset, tc.model, target.ClientModel, target.Model)
		}
	}
}

// A connection saved before the default moved keeps what it stored: loading it
// rewrites neither its client model nor its upstream model.
func TestSavedConnectionsKeepTheirModelsAcrossTheDefaultChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model-profiles.toml")
	store, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	old := Profile{
		ID: "or-old", Name: "OpenRouter old", ExecutorID: ExecutorCodex,
		ProviderID: "openrouter", ProviderLabel: "OpenRouter",
		Protocol: ProtocolOpenAIResponses, ClientModel: "openai/gpt-5", Model: "openai/gpt-5",
		ClientModelProvenance: ContractProvenanceConfiguredCompatibility,
		BaseURL:               "https://openrouter.ai/api/v1",
		AuthMode:              AuthModeBearerEnv, CredentialEnv: "OPENROUTER_API_KEY",
	}
	if _, err := store.Create(old, 0); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reloaded.Get("or-old")
	if err != nil {
		t.Fatal(err)
	}
	if got.ClientModel != "openai/gpt-5" || got.Model != "openai/gpt-5" {
		t.Fatalf("a saved connection's models changed: client=%q upstream=%q", got.ClientModel, got.Model)
	}
}

// Presets that translate Codex onto a non-GPT upstream keep Codex's own family
// name for the client and their own model upstream: the GPT default does not
// reach them.
func TestNonGPTTranslatedPresetsKeepTheirModels(t *testing.T) {
	ds := presetSpecFor(t, ProviderPresetDeepSeek)
	if ds.ClientModel[ExecutorCodex] != "gpt-5" || ds.BuiltinModels[ExecutorCodex] != "deepseek-v4-flash" {
		t.Fatalf("DeepSeek client=%q upstream=%q", ds.ClientModel[ExecutorCodex], ds.BuiltinModels[ExecutorCodex])
	}
	for _, id := range []string{ProviderPresetKimi, ProviderPresetGLM, ProviderPresetMiniMax, ProviderPresetOllama, ProviderPresetCustom} {
		spec := presetSpecFor(t, id)
		if got := spec.ClientModel[ExecutorCodex]; got != "gpt-5" {
			t.Fatalf("%s client model=%q, want its unchanged gpt-5", id, got)
		}
		if got := spec.BuiltinModels[ExecutorCodex]; got != "" && got != "deepseek-v4-flash" {
			t.Fatalf("%s builtin model=%q", id, got)
		}
	}
	// Anthropic and OpenRouter serve Claude itself, so Claude Code is told the
	// current Sonnet. A vendor that maps the name keeps the 4.6 identity: a 5.6
	// client asks for max_tokens 128000 (4.6: 32000) and sends newer anthropic-beta
	// flags, which those vendors' Anthropic endpoints are not known to take.
	for id, want := range map[string]string{
		ProviderPresetAnthropic: "claude-sonnet-5-6", ProviderPresetOpenRouter: "claude-sonnet-5-6",
		ProviderPresetDeepSeek: "claude-sonnet-4-6", ProviderPresetKimi: "claude-sonnet-4-6", ProviderPresetGLM: "claude-sonnet-4-6",
		ProviderPresetMiniMax: "claude-sonnet-4-6", ProviderPresetCustom: "claude-sonnet-4-6",
	} {
		if got := presetSpecFor(t, id).ClientModel[ExecutorClaude]; got != want {
			t.Fatalf("%s Claude model=%q, want %q", id, got, want)
		}
	}
	if got := presetSpecFor(t, ProviderPresetAnthropic).BuiltinModels[ExecutorClaude]; got != "claude-sonnet-5-6" {
		t.Fatalf("Anthropic builtin Claude model=%q", got)
	}
	for _, id := range []string{"claude-sonnet-5-6", "claude-opus-5-6", "claude-sonnet-4-6"} {
		if _, ok := lookupBuiltinClient(ExecutorClaude, id); !ok {
			t.Fatalf("builtin Claude contracts lack %s", id)
		}
	}
}
