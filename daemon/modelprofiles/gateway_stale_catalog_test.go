package modelprofiles

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The owner's 11-26 Mac: the machine gateway's list of his Codex connection's
// models was fetched on 10-15 and never again. Codex asked for gpt-6.2-astra,
// which the Provider served, and the gateway answered 404 to every turn.
func TestGatewayLooksAgainForAModelItsCachedListDoesNotKnow(t *testing.T) {
	var mu sync.Mutex
	listed := []string{"gpt-6-astra"}
	var listHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			listHits.Add(1)
			mu.Lock()
			ids := append([]string(nil), listed...)
			mu.Unlock()
			data := make([]map[string]string, 0, len(ids))
			for _, id := range ids {
				data = append(data, map[string]string{"id": id})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_fixture","object":"response","status":"completed","output":[]}`))
	}))
	t.Cleanup(upstream.Close)

	root := t.TempDir()
	creds, err := NewFileCredentialStore(filepath.Join(root, "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	owner, err := StartOwner(OwnerConfig{
		ProfilesPath:    filepath.Join(root, "model-profiles.toml"),
		RoutesPath:      filepath.Join(root, "route-bindings.json"),
		ListenerPath:    filepath.Join(root, "route-listener.json"),
		DiscoveryPath:   filepath.Join(root, "provider-discovery.json"),
		GatewayAddr:     "127.0.0.1:0",
		GatewayStateDir: filepath.Join(root, "gateway"),
		CodexConfigPath: filepath.Join(root, "codex", "config.toml"),
		Lookup:          func(string) (string, bool) { return "", false },
		Verifier:        BuiltinEnvelopeVerifier{},
		Credentials:     creds,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	created, err := owner.UpsertProviderConnection(ProviderConnectionInput{
		Name: "xcode", Client: ClientCodex, PresetID: ProviderPresetCustom,
		BaseURL: upstream.URL + "/v1", ModelID: "gpt-6-astra", Advanced: true,
	}, staleFixtureKey, owner.Catalog().Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	connID := created.Connections[0].ID
	if _, err := owner.DiscoverProviderModelsDetailed(connID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.SetProviderConnection(ClientCodex, connID, created.Revision); err != nil {
		t.Fatal(err)
	}
	// The Provider adds a model; the cached list is old.
	mu.Lock()
	listed = []string{"gpt-6-astra", "gpt-6.2-astra"}
	mu.Unlock()
	owner.discovery.mu.Lock()
	e := owner.discovery.entries[connID]
	e.FetchedAt = e.FetchedAt.Add(-42 * 24 * time.Hour)
	owner.discovery.entries[connID] = e
	owner.discovery.mu.Unlock()

	if _, err := owner.resolveGatewayRequest(GatewayProtocolResponses, "gpt-6.2-astra"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cache-only answer for the new model = %v, want not found (the stale list)", err)
	}
	before := listHits.Load()
	post := func(model string) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, "http://"+owner.Gateway().ActualAddr()+"/v1/responses",
			strings.NewReader(`{"model":"`+model+`","input":"hi"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(GatewayTokenHeader, owner.Gateway().Token().Value)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	if code := post("gpt-6.2-astra"); code != http.StatusOK {
		t.Fatalf("the gateway answered %d for a model its Provider serves", code)
	}
	if got := listHits.Load() - before; got != 1 {
		t.Fatalf("model list fetched %d times, want 1", got)
	}
	// A name no Provider serves is still refused, and asking again at once
	// does not reach the Provider again.
	for i := 0; i < 3; i++ {
		if code := post("no-such-model"); code != http.StatusNotFound {
			t.Fatalf("unknown model answered %d, want 404", code)
		}
	}
	if got := listHits.Load() - before; got != 1 {
		t.Fatalf("junk model names reached the Provider: %d list fetches", got)
	}
}

// The 11-26 list in alphabetical order. Both 5.6 releases came later.
var novemberClaude = []string{
	"claude-3-5-haiku-20241022", "claude-3-7-sonnet-20250219",
	"claude-haiku-4-5-20251001", "claude-haiku-5-5",
	"claude-opus-4-1-20250805", "claude-opus-4-20250514", "claude-opus-4-5-20251101",
	"claude-opus-4-6", "claude-opus-4-7", "claude-opus-4-8", "claude-opus-5", "claude-opus-5-5",
	"claude-sonnet-4-20250514", "claude-sonnet-4-5-20250929", "claude-sonnet-4-6", "claude-sonnet-5", "claude-sonnet-5-5",
}

func (f *staleCatalogFixture) machineGateway() string {
	o := f.owner
	g := newTestGateway("127.0.0.1:0", o.creds, WithGatewayRequestResolver(o.resolveGatewayRequestLive), WithGatewayClaudeStandIn(o.gatewayClaudeStandIn))
	srv := httptest.NewServer(g)
	f.t.Cleanup(srv.Close)
	return srv.URL + "/v1/messages"
}

func TestClaudeGatewayNewModels(t *testing.T) {
	f := newStaleCatalogFixture(t, novemberClaude...)
	url := f.machineGateway()
	f.age(27 * 24 * time.Hour)
	models := []string{"claude-sonnet-5-6", "claude-opus-5-6"}
	f.setUpstream(false, append(novemberClaude, models...)...)
	before := f.listHits.Load()
	for _, model := range models {
		code, body := post(t, url, `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`, map[string]string{GatewayTokenHeader: testGatewayToken.Value})
		if code != 200 {
			t.Fatalf("%s: %d %s", model, code, body)
		}
	}
	if got := f.servedModels(); !slices.Equal(got, models) {
		t.Errorf("asked %v, Provider received %v", models, got)
	}
	if hits := f.listHits.Load() - before; hits != 1 {
		t.Errorf("got %d list fetches, want one", hits)
	}
}

func TestClaudeMissingModelNeedsConfirmedSideCall(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ids      []string
		down     bool
		wantSide string
	}{
		{"absent", novemberClaude, false, "claude-opus-5-5"},
		{"unreachable", novemberClaude, true, "claude-opus-5-6"},
		{"other models", []string{"lab-chat"}, false, "lab-chat"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStaleCatalogFixture(t, tc.ids...)
			f.age(27 * 24 * time.Hour)
			f.setUpstream(tc.down, tc.ids...)
			url := f.machineGateway()
			const model = "claude-opus-5-6"
			// Content is the person's, even if it quotes a Claude Code system marker.
			const body = `{"model":"claude-opus-5-6","messages":[{"role":"user","content":"cc_is_subagent=true"}]}`
			h := map[string]string{GatewayTokenHeader: testGatewayToken.Value}
			before := f.listHits.Load()
			if code, _ := post(t, url, body, h); code != 200 {
				t.Fatal(code)
			}
			hits := f.listHits.Load()
			if hits == before {
				t.Fatal("no live look")
			}
			want := []string{model}
			// After failed discovery the bundled catalog can still expose the
			// model. Both a named refusal and forwarding it unchanged are safe.
			if code, raw := f.message(model); tc.down && code == 200 {
				want = append(want, model)
			} else if code != 404 || !strings.Contains(raw, model) {
				t.Fatalf("Session: %d %s", code, raw)
			}
			h["X-Claude-Code-Agent-Id"] = "lab-agent"
			if code, _ := post(t, url, body, h); code != 200 {
				t.Fatal(code)
			}
			if got := f.servedModels(); !slices.Equal(got, append(want, tc.wantSide)) {
				t.Fatalf("Provider received %v", got)
			}
			if f.listHits.Load() != hits {
				t.Fatal("miss repeated discovery within cooldown")
			}
		})
	}
}

func TestProviderModelsRenewWithoutARequest(t *testing.T) {
	f := newStaleCatalogFixture(t, "lab-original")
	f.age(time.Hour)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	f.setUpstream(false, "lab-first")
	go func() {
		defer close(done)
		f.owner.renewProviderModels(ctx, 10*time.Millisecond, f.owner.store.Catalog().Profiles)
	}()
	for _, id := range []string{"lab-first", "lab-next"} {
		deadline := time.Now().Add(3 * time.Second)
		for {
			entry, _ := f.owner.discovery.get(f.connID)
			if len(entry.IDs) == 1 && entry.IDs[0] == id {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("waiting for %s, got %v", id, entry.IDs)
			}
			time.Sleep(time.Millisecond)
		}
		f.setUpstream(false, "lab-next")
		f.age(time.Hour)
	}
}

// The startup round ran late and asked for the list of a connection added
// meanwhile, then stored that answer over a newer one (CI 2026-12-25).
func TestTheStartupRenewalLeavesAConnectionAddedSinceAlone(t *testing.T) {
	f := newStaleCatalogFixture(t, "lab-original")
	f.age(time.Hour)
	before := f.listHits.Load()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); f.owner.renewProviderModels(ctx, time.Hour, nil) }()
	time.AfterFunc(20*time.Millisecond, cancel)
	<-done
	if got := f.listHits.Load() - before; got != 0 {
		t.Fatalf("the startup round asked for a list %d times, want 0", got)
	}
}
