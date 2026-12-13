package modelprofiles

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A preset's model is a suggestion and a compile-only placeholder: a Session
// launched with no model chosen carries no --model and fixes no upstream model,
// so Codex's own default decides, as before the default moved.
func TestPresetPlaceholderNeverFixesTheLaunchModel(t *testing.T) {
	for _, preset := range []string{ProviderPresetOpenRouter, ProviderPresetOpenAI} {
		owner := startTestOwner(t, readyLookup("x"))
		proj, err := owner.UpsertProviderConnection(ProviderConnectionInput{ID: "p-" + preset, Name: preset, Client: ClientCodex, PresetID: preset}, "", 0, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = owner.SetProviderConnection(ClientCodex, "p-"+preset, proj.Revision); err != nil {
			t.Fatal(err)
		}
		plan, err := owner.PrepareLaunchModel(ExecutorCodex, "p-"+preset, "", "codex")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(plan.Command, "--model") || strings.Contains(plan.Command, `model="`) {
			t.Fatalf("%s: a launch with no model chosen names one: %s", preset, plan.Command)
		}
		if plan.State.Binding.UpstreamModel != "" {
			t.Fatalf("%s: the placeholder became the upstream model: %q", preset, plan.State.Binding.UpstreamModel)
		}
	}
}

// Selecting OpenRouter's gpt-6.3-astra runs that exact id: the Codex session
// model on the command line and the model the upstream receives.
func TestSelectedVendorPrefixedGPT63AstraReachesTheUpstreamUnchanged(t *testing.T) {
	const model = "openai/gpt-6.3-astra"
	var upstreamBody string
	upstream := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		upstreamBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"r_1","object":"response"}`)
	})
	defer upstream.Close()

	owner := startTestOwner(t, readyLookup("x"))
	// A Custom gateway stands in for OpenRouter's Responses endpoint (the
	// preset's own URL is fixed); the route code is the same.
	proj, err := owner.UpsertProviderConnection(ProviderConnectionInput{
		ID: "or-like", Name: "gateway.example", Client: ClientCodex,
		PresetID: ProviderPresetCustom, BaseURL: upstream.URL + "/v1", Advanced: true,
	}, "", 0, true)
	if err != nil {
		t.Fatal(err)
	}
	owner.mu.Lock()
	owner.discovery = newModelDiscoveryCache()
	owner.discovery.put("or-like", []string{model, "openai/gpt-5"}, nil)
	owner.mu.Unlock()
	if _, err = owner.SetProviderConnection(ClientCodex, "or-like", proj.Revision); err != nil {
		t.Fatal(err)
	}
	plan, err := owner.PrepareLaunchModel(ExecutorCodex, "or-like", model, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if plan.State.Binding.ClientModel != model || plan.State.Binding.UpstreamModel != model {
		t.Fatalf("binding=%q/%q", plan.State.Binding.ClientModel, plan.State.Binding.UpstreamModel)
	}
	if !strings.Contains(plan.Command, "--model "+model) {
		t.Fatalf("command does not run %s: %s", model, plan.Command)
	}
	if _, _, _, err := owner.CommitLaunch(plan.ProvisionalID, "s1"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(owner.router.Handler())
	defer srv.Close()
	base, err := LoopbackCodexBaseURL(srv.Listener.Addr().String(), plan.State.Binding.RouteID)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, base+"/responses", bytes.NewReader([]byte(`{"model":"`+model+`","input":"hello"}`)))
	req.Header.Set("Authorization", "Bearer "+LoopbackAuthPlaceholder)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	if !strings.Contains(upstreamBody, `"model":"`+model+`"`) {
		t.Fatalf("upstream body does not name %s: %s", model, upstreamBody)
	}
}

// Connections and Sessions saved before the default moved come back from a
// restart exactly as they were: the load-time migrations rewrite neither.
func TestRestartKeepsSavedConnectionsAndSessionModels(t *testing.T) {
	root := t.TempDir()
	cfg := OwnerConfig{
		ProfilesPath: filepath.Join(root, "model-profiles.toml"),
		RoutesPath:   filepath.Join(root, "route-bindings.json"),
		ListenerPath: filepath.Join(root, "route-listener.json"),
		Lookup:       readyLookup("x"),
		Verifier:     BuiltinEnvelopeVerifier{},
	}
	owner, err := StartOwner(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var proj ProviderCatalogProjection
	for _, preset := range []string{ProviderPresetOpenRouter, ProviderPresetOpenAI} {
		if proj, err = owner.UpsertProviderConnection(ProviderConnectionInput{ID: "saved-" + preset, Name: preset, Client: ClientCodex, PresetID: preset}, "", proj.Revision, true); err != nil {
			t.Fatal(err)
		}
	}
	proj, err = owner.UpsertProviderConnection(ProviderConnectionInput{
		ID: "saved-custom", Name: "Custom", Client: ClientCodex,
		PresetID: ProviderPresetCustom, BaseURL: "https://gateway.example/v1", Advanced: true,
	}, "", proj.Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owner.SetProviderConnection(ClientCodex, "saved-custom", proj.Revision); err != nil {
		t.Fatal(err)
	}
	plan, err := owner.PrepareLaunchModel(ExecutorCodex, "saved-custom", "gpt-5", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := owner.CommitLaunch(plan.ProvisionalID, "old-session"); err != nil {
		t.Fatal(err)
	}
	before := map[string]Profile{}
	for _, id := range []string{"saved-openrouter", "saved-openai", "saved-custom"} {
		if before[id], err = owner.GetProfile(id); err != nil {
			t.Fatal(err)
		}
	}
	bound := plan.State.Binding
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := StartOwner(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	for id, want := range before {
		got, err := again.GetProfile(id)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s changed across a restart:\n got %#v\nwant %#v", id, got, want)
		}
	}
	found := false
	for _, state := range again.table.Snapshot() {
		if state.Binding.RouteID == bound.RouteID {
			found = true
			if state.Binding.ClientModel != "gpt-5" || state.Binding.UpstreamModel != "gpt-5" {
				t.Fatalf("a saved Session's model changed: %q/%q", state.Binding.ClientModel, state.Binding.UpstreamModel)
			}
		}
	}
	if !found {
		t.Fatal("the saved Session did not come back")
	}
}
