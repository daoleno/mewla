package modelprofiles

import (
	"path/filepath"
	"testing"
)

// A new connection names no model of Mewla's choice, whatever the preset and
// the agent: the agent or the provider has its own default, and a name written
// here would be last year's.
func TestANewConnectionNamesNoModel(t *testing.T) {
	for _, preset := range ListProviderPresets() {
		for _, client := range preset.Clients {
			in := ProviderConnectionInput{Name: preset.ID, PresetID: preset.ID, Client: client}
			if preset.Advanced || preset.Local {
				in.BaseURL, in.Advanced = "http://127.0.0.1:9", true
			}
			profile, err := CompileProviderConnection(in)
			if err != nil {
				t.Fatal(err)
			}
			if profile.Model != "" {
				t.Fatalf("%s: a new connection owns a model: %#v", preset.ID, profile)
			}
			target, err := CompileConnectionTarget(profile, client, "", "")
			if err != nil {
				t.Fatal(err)
			}
			if target.ClientModel != AgentDefaultModel || target.Model != AgentDefaultModel || !target.ModelPlaceholder {
				t.Fatalf("%s/%s with no model chosen: client=%q model=%q placeholder=%v", preset.ID, client, target.ClientModel, target.Model, target.ModelPlaceholder)
			}
			if _, err := (BuiltinEnvelopeVerifier{}).VerifyProfileContract(target); err != nil {
				t.Fatalf("%s/%s: %v", preset.ID, client, err)
			}
		}
	}
}

// A Claude model nobody here has heard of is admitted, and a route stored for
// a known one still equals what is admitted for it now.
func TestClaudeEnvelopeNeedsNoList(t *testing.T) {
	for model, want := range map[string][2]string{
		"claude-opus-5-6":    {ReasoningClassExtended, ThinkingClassExtended},
		"claude-opus-4-1":    {ReasoningClassExtended, ThinkingClassExtended},
		"claude-sonnet-4-6":  {ReasoningClassStandard, ThinkingClassExtended},
		"claude-haiku-4-5":   {ReasoningClassStandard, ThinkingClassNone},
		"claude-next-year-9": {ReasoningClassStandard, ThinkingClassExtended},
	} {
		got := claudeEnvelope(model)
		if got.ReasoningClass != want[0] || got.ThinkingClass != want[1] || got.ContextWindowTokens != 200000 || len(got.Modalities) != 2 {
			t.Errorf("%s = %#v", model, got)
		}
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
