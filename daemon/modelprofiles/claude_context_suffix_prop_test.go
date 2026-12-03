package modelprofiles

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"pgregory.net/rapid"
)

// Bug 7a990c3e5: Claude Code names a model chosen with its one-million-token
// context as "<model>[1m]"; the route looked that name up as it was, found it
// in no catalog and refused every request. Property: for any Claude model a
// connection's catalog lists, a request for it with the "[1m]" suffix reaches
// the upstream as the model itself, the model without the suffix passes as it
// is, and no other suffix or non-Claude name is rewritten.
func TestPropClaudeContextSuffixRoutesToTheModel(t *testing.T) {
	var mu sync.Mutex
	var gotModel, listed string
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
	state, err := table.BindLaunch("claude-context-prop", profile, 1, verifiedAuth(profile))
	if err != nil {
		t.Fatal(err)
	}
	router := NewRouter(table, WithRouterModelCatalog(func(string) ([]ProviderModelEntry, error) {
		mu.Lock()
		defer mu.Unlock()
		return []ProviderModelEntry{{ID: listed, Available: true}}, nil
	}))
	srv := httptest.NewServer(router.Handler())
	defer srv.Close()
	root, _ := LoopbackClaudeRootURL(srv.Listener.Addr().String(), state.Binding.RouteID)

	send := func(t *rapid.T, model string) (int, string) {
		mu.Lock()
		gotModel = ""
		mu.Unlock()
		body, _ := json.Marshal(map[string]any{"model": model, "max_tokens": 1})
		resp, err := http.Post(root+"/v1/messages", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		mu.Lock()
		defer mu.Unlock()
		return resp.StatusCode, gotModel
	}

	rapid.Check(t, func(t *rapid.T) {
		model := "claude-" + rapid.StringMatching(`[a-z0-9][a-z0-9.-]{0,20}`).Draw(t, "model")
		mu.Lock()
		listed = model
		mu.Unlock()

		if status, got := send(t, model+"[1m]"); status != http.StatusOK || got != model {
			t.Fatalf("%s[1m]: status %d, upstream got %q, want 200 and %q", model, status, got, model)
		}
		if status, got := send(t, model); status != http.StatusOK || got != model {
			t.Fatalf("%s: status %d, upstream got %q", model, status, got)
		}
		other := rapid.SampledFrom([]string{"[2m]", "[1M]", "[1m][1m]", " [1m]", "[1k]"}).Draw(t, "otherSuffix")
		if _, got := send(t, model+other); got == model {
			t.Fatalf("%s%s reached the upstream as %q", model, other, got)
		}
		name := strings.TrimPrefix(model, "claude-")
		if _, got := send(t, "gpt-"+name+"[1m]"); got == "gpt-"+name {
			t.Fatalf("a non-Claude name lost its suffix: %q", got)
		}
	})
}
