package modelprofiles

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

type aliasRoute struct {
	owner    *Owner
	id       string
	post     func(model string) (status int, body string)
	upstream func() []string // the models the upstream received
}

// aliasRouteFor starts a connection on preset whose upstream lists only listed,
// launches a Session on it with no model chosen, and returns a way to send
// Responses requests through its route.
func aliasRouteFor(t *testing.T, preset string, listed []string) aliasRoute {
	t.Helper()
	var (
		mu       sync.Mutex
		received []string
	)
	upstream := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimRight(r.URL.Path, "/")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/models"):
			data := []map[string]string{}
			for _, id := range listed {
				data = append(data, map[string]string{"id": id})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/responses"):
			raw, _ := io.ReadAll(r.Body)
			var body struct {
				Model string `json:"model"`
			}
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			received = append(received, body.Model)
			mu.Unlock()
			_, _ = io.WriteString(w, `{"id":"r_1","object":"response"}`)
		default:
			http.NotFound(w, r)
		}
	})
	owner := startBuiltinVerifierOwner(t)
	owner.codexCatalog = codexCatalogOf(t, officialWindowLimitsCatalog)
	in := ProviderConnectionInput{ID: "alias-" + preset, Name: preset, Client: ClientCodex, PresetID: preset, BaseURL: upstream.URL + "/v1"}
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
	if _, _, _, err := owner.CommitLaunch(plan.ProvisionalID, "alias-session"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(owner.router.Handler())
	t.Cleanup(srv.Close)
	base, err := LoopbackCodexBaseURL(srv.Listener.Addr().String(), plan.State.Binding.RouteID)
	if err != nil {
		t.Fatal(err)
	}
	return aliasRoute{
		owner: owner, id: in.ID,
		post: func(model string) (int, string) {
			req, _ := http.NewRequest(http.MethodPost, base+"/responses", bytes.NewReader([]byte(`{"model":"`+model+`","input":"hello"}`)))
			req.Header.Set("Authorization", "Bearer "+LoopbackAuthPlaceholder)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(raw)
		},
		upstream: func() []string {
			mu.Lock()
			defer mu.Unlock()
			return append([]string(nil), received...)
		},
	}
}

func TestOpenRouterPresetAnswersTheBareModelWithItsSameNamedAlias(t *testing.T) {
	r := aliasRouteFor(t, ProviderPresetOpenRouter, []string{"openai/gpt-6.3-astra", "openai/gpt-5", "anthropic/claude-sonnet-4.6"})
	// Codex's own configured model is bare; OpenRouter lists it with the vendor prefix.
	if status, body := r.post("gpt-6.3-astra"); status != http.StatusOK {
		t.Fatalf("bare model: status=%d %s", status, body)
	}
	// A model the person chose in Mewla is the listed id and goes as it is.
	if status, body := r.post("openai/gpt-5"); status != http.StatusOK {
		t.Fatalf("explicit model: status=%d %s", status, body)
	}
	if got := r.upstream(); len(got) != 2 || got[0] != "openai/gpt-6.3-astra" || got[1] != "openai/gpt-5" {
		t.Fatalf("upstream received %v", got)
	}
	// Nothing else is guessed: no alias for an unlisted name, none for another
	// vendor's model by its bare name, none for a name that already has a slash.
	for _, model := range []string{"gpt-9-imaginary", "claude-sonnet-4.6", "vendor/gpt-6.3-astra"} {
		if status, _ := r.post(model); status != http.StatusNotFound {
			t.Fatalf("%s: status=%d, want a refusal", model, status)
		}
	}
	if got := r.upstream(); len(got) != 2 {
		t.Fatalf("a refused request reached the upstream: %v", got)
	}
}

func TestAnUpstreamListingTheBareModelIsNotRewritten(t *testing.T) {
	r := aliasRouteFor(t, ProviderPresetOpenRouter, []string{"gpt-6.3-astra", "openai/gpt-6.3-astra"})
	if status, body := r.post("gpt-6.3-astra"); status != http.StatusOK {
		t.Fatalf("status=%d %s", status, body)
	}
	if got := r.upstream(); len(got) != 1 || got[0] != "gpt-6.3-astra" {
		t.Fatalf("a listed model was rewritten: %v", got)
	}
}

func TestOnlyTheOpenRouterPresetGetsTheAlias(t *testing.T) {
	// A Custom gateway lists only the prefixed id: the bare name is refused.
	custom := aliasRouteFor(t, ProviderPresetCustom, []string{"openai/gpt-6.3-astra"})
	if status, _ := custom.post("gpt-6.3-astra"); status != http.StatusNotFound {
		t.Fatalf("custom: status=%d, want a refusal: no vendor guessing off OpenRouter", status)
	}
	if got := custom.upstream(); len(got) != 0 {
		t.Fatalf("custom: the upstream received %v", got)
	}
	// The OpenAI preset serves Codex's own model names: the bare name goes as
	// it is and is never prefixed.
	direct := aliasRouteFor(t, ProviderPresetOpenAI, []string{"gpt-6.3-astra", "openai/gpt-6.3-astra"})
	if status, body := direct.post("gpt-6.3-astra"); status != http.StatusOK {
		t.Fatalf("openai: status=%d %s", status, body)
	}
	if got := direct.upstream(); len(got) != 1 || got[0] != "gpt-6.3-astra" {
		t.Fatalf("openai: the upstream received %v, want the bare name unchanged", got)
	}
}

// The OpenRouter route's Codex model file also names the bare models Codex
// knows, so Codex keeps their native metadata; no other connection gets them.
func TestOpenRouterCodexModelFileCarriesBareNamesOfKnownModelsOnly(t *testing.T) {
	listed := []string{"openai/gpt-6.3-astra", "openai/brand-new-model", "anthropic/claude-sonnet-4.6"}
	slugs := func(preset string) map[string]bool {
		r := aliasRouteFor(t, preset, listed)
		raw, err := os.ReadFile(r.owner.CodexModelCatalogPath(r.id))
		if err != nil {
			t.Fatal(err)
		}
		var resp CodexModelsResponse
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, m := range resp.Models {
			out[m.Slug] = true
		}
		return out
	}
	or := slugs(ProviderPresetOpenRouter)
	if !or["gpt-6.3-astra"] || !or["openai/gpt-6.3-astra"] {
		t.Fatalf("OpenRouter file lacks the bare or prefixed gpt-6.3-astra: %v", or)
	}
	if or["brand-new-model"] || or["claude-sonnet-4.6"] {
		t.Fatalf("OpenRouter file invented bare names: %v", or)
	}
	if custom := slugs(ProviderPresetCustom); custom["gpt-6.3-astra"] {
		t.Fatalf("a Custom gateway's file got an alias: %v", custom)
	}
}
