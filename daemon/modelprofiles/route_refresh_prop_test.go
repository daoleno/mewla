package modelprofiles

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"pgregory.net/rapid"
)

// Bug d10e15f38: a model the provider had added since the connection's model
// list was cached was refused outright ("model not offered") until something
// else refreshed the list. Property: for any cached list and any live list,
// a request is served exactly when the cached list or, failing it, the live
// list offers the model, and the upstream gets that model; a model neither
// offers is refused.
func TestPropRouteRediscoversBeforeRefusing(t *testing.T) {
	var mu sync.Mutex
	var gotModel string
	var cached, live []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		gotModel = body.Model
		mu.Unlock()
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()
	table := NewRouteTable()
	profile := routedClaude(upstream.URL, "claude-opus-5-5", "claude-opus-5-5")
	state, err := table.BindLaunch("route-refresh-prop", profile, 1, verifiedAuth(profile))
	if err != nil {
		t.Fatal(err)
	}
	entries := func(ids []string) []ProviderModelEntry {
		var out []ProviderModelEntry
		for _, id := range ids {
			out = append(out, ProviderModelEntry{ID: id, Available: true})
		}
		return out
	}
	router := NewRouter(table,
		WithRouterReliableModelCatalog(func(string) (RouteModelCatalog, error) {
			mu.Lock()
			defer mu.Unlock()
			return RouteModelCatalog{Entries: entries(cached), Reliable: true}, nil
		}),
		WithRouterModelRefresh(func(string) (RouteModelCatalog, error) {
			mu.Lock()
			defer mu.Unlock()
			return RouteModelCatalog{Entries: entries(live), Reliable: true}, nil
		}))
	srv := httptest.NewServer(router.Handler())
	defer srv.Close()
	root, _ := LoopbackClaudeRootURL(srv.Listener.Addr().String(), state.Binding.RouteID)

	models := []string{"claude-a-1", "claude-b-2", "claude-c-3", "claude-d-4"}
	rapid.Check(t, func(t *rapid.T) {
		c := rapid.SliceOfNDistinct(rapid.SampledFrom(models), 1, 3, rapid.ID[string]).Draw(t, "cached")
		l := rapid.SliceOfNDistinct(rapid.SampledFrom(models), 0, 4, rapid.ID[string]).Draw(t, "live")
		model := rapid.SampledFrom(models).Draw(t, "requested")
		mu.Lock()
		cached, live, gotModel = c, l, ""
		mu.Unlock()

		body, _ := json.Marshal(map[string]any{"model": model, "max_tokens": 1})
		resp, err := http.Post(root+"/v1/messages", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		mu.Lock()
		got := gotModel
		mu.Unlock()

		offered := slices.Contains(c, model) || slices.Contains(l, model)
		switch {
		case offered && (resp.StatusCode != http.StatusOK || got != model):
			t.Fatalf("%s (cached %v, live %v): status %d, upstream got %q", model, c, l, resp.StatusCode, got)
		case !offered && (resp.StatusCode != http.StatusNotFound || got != ""):
			t.Fatalf("%s (cached %v, live %v): status %d, upstream got %q, want a refusal", model, c, l, resp.StatusCode, got)
		}
	})
}
