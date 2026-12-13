package modelprofiles

import "testing"

// The OpenAI preset's placeholder model, and the model it suggests, is
// gpt-6.3-astra; a model the person names still wins.
func TestOpenAIPresetDefaultsToGPT63Astra(t *testing.T) {
	spec, ok := lookupPreset(ProviderPresetOpenAI)
	if !ok {
		t.Fatal("no OpenAI preset")
	}
	if got := spec.ClientModel[ExecutorCodex]; got != "gpt-6.3-astra" {
		t.Fatalf("client model=%q", got)
	}
	if got := spec.BuiltinModels[ExecutorCodex]; got != "gpt-6.3-astra" {
		t.Fatalf("builtin model=%q", got)
	}
	if _, ok := lookupCodexModelMetadata("gpt-6.3-astra"); !ok {
		t.Fatal("pinned catalog lacks gpt-6.3-astra")
	}
	profile, err := CompileProviderConnection(ProviderConnectionInput{
		Name: "OpenAI", PresetID: ProviderPresetOpenAI, Client: ClientCodex,
	})
	if err != nil {
		t.Fatal(err)
	}
	target, err := CompileConnectionTarget(profile, ClientCodex, "gpt-5.5", "")
	if err != nil {
		t.Fatal(err)
	}
	if target.ClientModel != "gpt-5.5" {
		t.Fatalf("a chosen model was replaced: %#v", target)
	}
}
