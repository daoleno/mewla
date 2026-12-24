package modelprofiles

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/codexctl"
)

type liveAliasRoute struct {
	owner *Owner
	base  string
	calls func() []map[string]any // the JSON bodies the upstream received
	gets  func() int              // GET /models the upstream answered
}

// liveAliasRouteFor is aliasRouteFor on the production launch shape: the
// owner has a Codex control dir, so the Session runs `codex app-server` and the
// router consults the thread's native settings.
func liveAliasRouteFor(t *testing.T, listed []string) liveAliasRoute {
	t.Helper()
	var (
		mu    sync.Mutex
		calls []map[string]any
		gets  int
	)
	upstream := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimRight(r.URL.Path, "/")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/models"):
			mu.Lock()
			gets++
			mu.Unlock()
			data := []map[string]string{}
			for _, id := range listed {
				data = append(data, map[string]string{"id": id})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/responses"):
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			calls = append(calls, body)
			mu.Unlock()
			_, _ = io.WriteString(w, `{"id":"r_1","object":"response","output":[]}`)
		default:
			http.NotFound(w, r)
		}
	})
	root := t.TempDir()
	owner, err := StartOwner(OwnerConfig{
		ProfilesPath:    filepath.Join(root, "model-profiles.toml"),
		RoutesPath:      filepath.Join(root, "route-bindings.json"),
		ListenerPath:    filepath.Join(root, "route-listener.json"),
		CodexControlDir: filepath.Join(root, "codex-ctl"),
		CodexCatalog:    codexCatalogOf(t, officialWindowLimitsCatalog),
		Lookup:          readyLookup("x"),
		Verifier:        BuiltinEnvelopeVerifier{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	const id = "live-openrouter"
	proj, err := owner.UpsertProviderConnection(ProviderConnectionInput{
		ID: id, Name: "OpenRouter", Client: ClientCodex, PresetID: ProviderPresetOpenRouter, BaseURL: upstream.URL + "/v1",
	}, "", 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owner.SetProviderConnection(ClientCodex, id, proj.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = owner.DiscoverProviderModels(id, true); err != nil {
		t.Fatal(err)
	}
	plan, err := owner.PrepareLaunchModel(ExecutorCodex, id, "", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if plan.CodexControlSocket == "" {
		t.Fatal("the launch is not a live-control launch")
	}
	if _, _, _, err := owner.CommitLaunch(plan.ProvisionalID, "live-alias"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(owner.router.Handler())
	t.Cleanup(srv.Close)
	base, err := LoopbackCodexBaseURL(srv.Listener.Addr().String(), plan.State.Binding.RouteID)
	if err != nil {
		t.Fatal(err)
	}
	return liveAliasRoute{
		owner: owner, base: base,
		calls: func() []map[string]any { mu.Lock(); defer mu.Unlock(); return append([]map[string]any(nil), calls...) },
		gets:  func() int { mu.Lock(); defer mu.Unlock(); return gets },
	}
}

func (r liveAliasRoute) followNativeThread(model, effort string) {
	r.owner.SetNativeSettingsLookup(func(string) (codexctl.NativeSettings, bool) {
		return codexctl.NativeSettings{ThreadID: "t", Model: model, Effort: effort}, true
	})
}

func liveTurn(text string) string {
	return `"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"` + text + `"}]}]`
}

// On the production launch shape the thread's own settings (the user's config.toml:
// the bare model and xhigh) are consulted by the router. Every turn still
// reaches OpenRouter as the listed alias with the thread's effort, and the
// route keeps the listed name, so the bare name is never sent upstream and the
// effort is not dropped.
func TestLiveControlBareModelKeepsTheAliasAndEffortOnEveryTurn(t *testing.T) {
	signal := `"input":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"<model_switch>\nThe user was previously using a different model. Please continue.\n</model_switch>"}]},{"type":"message","role":"user","content":[{"type":"input_text","text":"go"}]}]`
	for _, tc := range []struct {
		name  string
		turns []string
	}{
		{"plain turns", []string{liveTurn("one"), liveTurn("two"), liveTurn("three")}},
		{"a model-switch signal, then a plain turn", []string{signal, liveTurn("after")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := liveAliasRouteFor(t, []string{"openai/gpt-6.3-astra", "openai/gpt-5"})
			r.followNativeThread("gpt-6.3-astra", "xhigh")
			for i, input := range tc.turns {
				status, body := convergePost(t, r.base, `{"model":"gpt-6.3-astra","reasoning":{"effort":"xhigh"},`+input+`}`)
				if status != http.StatusOK {
					t.Fatalf("turn %d: status=%d %s", i+1, status, body)
				}
			}
			calls := r.calls()
			if len(calls) != len(tc.turns) {
				t.Fatalf("upstream received %d requests for %d turns", len(calls), len(tc.turns))
			}
			for i, c := range calls {
				effort, _ := c["reasoning"].(map[string]any)["effort"].(string)
				if c["model"] != "openai/gpt-6.3-astra" || effort != "xhigh" {
					t.Fatalf("turn %d reached the upstream as model=%v effort=%q", i+1, c["model"], effort)
				}
			}
			runtime, ok := r.owner.ThreadRuntime("live-alias")
			if !ok || runtime.ModelID != "openai/gpt-6.3-astra" || runtime.ReasoningEffort != "xhigh" {
				t.Fatalf("route runtime=%+v", runtime)
			}
		})
	}
}

// A bare-name request does not cost a refresh of the upstream's model list;
// a name that is neither listed nor an alias still gets the one refresh.
func TestAliasIsTriedBeforeTheUpstreamListIsRefreshed(t *testing.T) {
	r := liveAliasRouteFor(t, []string{"openai/gpt-6.3-astra", "openai/gpt-5"})
	r.owner.mu.Lock()
	r.owner.discovery.now = func() time.Time { return time.Now().Add(time.Hour) } // the list is old enough to refresh
	r.owner.mu.Unlock()
	before := r.gets()
	if status, body := convergePost(t, r.base, `{"model":"gpt-6.3-astra",`+liveTurn("hello")+`}`); status != http.StatusOK {
		t.Fatalf("status=%d %s", status, body)
	}
	if after := r.gets(); after != before {
		t.Fatalf("the bare name refreshed the upstream list (%d -> %d GET /models)", before, after)
	}
	if status, _ := convergePost(t, r.base, `{"model":"gpt-9-imaginary",`+liveTurn("hello")+`}`); status != http.StatusNotFound {
		t.Fatalf("an unlisted name: status=%d, want a refusal", status)
	}
	if after := r.gets(); after != before+1 {
		t.Fatalf("an unlisted name should refresh once (%d -> %d)", before, after)
	}
}

// A Session launched with no model chosen holds the preset's placeholder,
// which is now also the model Codex starts on. The first turn's native
// confirmation pins it, so Mewla's model sheet shows the model the upstream
// receives; without native evidence the route stays as launched.
func TestNaturalStartOnThePlaceholderModelIsPinnedFromTheThread(t *testing.T) {
	r := liveAliasRouteFor(t, []string{"anthropic/claude-sonnet-4.6", "openai/gpt-5", "openai/gpt-6.3-astra"})
	if runtime, ok := r.owner.ThreadRuntime("live-alias"); !ok || runtime.ModelID != "" {
		t.Fatalf("before the first turn: %+v", runtime)
	}
	r.owner.SetNativeSettingsLookup(func(string) (codexctl.NativeSettings, bool) { return codexctl.NativeSettings{}, false })
	if status, body := convergePost(t, r.base, `{"model":"openai/gpt-6.3-astra","reasoning":{"effort":"low"},`+liveTurn("one")+`}`); status != http.StatusOK {
		t.Fatalf("status=%d %s", status, body)
	}
	if runtime, _ := r.owner.ThreadRuntime("live-alias"); runtime.ModelID != "" {
		t.Fatalf("pinned without the thread's word: %+v", runtime)
	}
	r.followNativeThread("openai/gpt-6.3-astra", "")
	if status, body := convergePost(t, r.base, `{"model":"openai/gpt-6.3-astra","reasoning":{"effort":"low"},`+liveTurn("two")+`}`); status != http.StatusOK {
		t.Fatalf("status=%d %s", status, body)
	}
	runtime, _ := r.owner.ThreadRuntime("live-alias")
	if runtime.ModelID != "openai/gpt-6.3-astra" || runtime.ReasoningEffort != "" {
		t.Fatalf("after the thread confirmed its model: %+v", runtime)
	}
	calls := r.calls()
	if len(calls) != 2 || calls[0]["model"] != "openai/gpt-6.3-astra" || calls[1]["model"] != "openai/gpt-6.3-astra" {
		t.Fatalf("upstream received %v", calls)
	}
}

// A thread at the model's default effort: Codex sends that model's own
// default (Astra's "low"), and it reaches the upstream as Codex sent it. Any
// other effort the binding does not hold is still stale and removed.
func TestModelDefaultEffortReachesTheUpstreamAndAStaleOneDoesNot(t *testing.T) {
	r := liveAliasRouteFor(t, []string{"openai/gpt-5", "openai/gpt-6.3-astra"})
	r.followNativeThread("openai/gpt-6.3-astra", "")
	for _, effort := range []string{"low", "xhigh"} {
		if status, body := convergePost(t, r.base, `{"model":"openai/gpt-6.3-astra","reasoning":{"effort":"`+effort+`"},`+liveTurn(effort)+`}`); status != http.StatusOK {
			t.Fatalf("%s: status=%d %s", effort, status, body)
		}
	}
	calls := r.calls()
	if len(calls) != 2 {
		t.Fatalf("upstream received %v", calls)
	}
	got := func(i int) string {
		reasoning, _ := calls[i]["reasoning"].(map[string]any)
		effort, _ := reasoning["effort"].(string)
		return effort
	}
	if got(0) != "low" {
		t.Fatalf("the model's default effort was dropped: %v", calls[0])
	}
	if got(1) != "" {
		t.Fatalf("a stale effort reached the upstream: %v", calls[1])
	}
	if runtime, _ := r.owner.ThreadRuntime("live-alias"); runtime.ModelID != "openai/gpt-6.3-astra" || runtime.ReasoningEffort != "" {
		t.Fatalf("runtime=%+v", runtime)
	}
}
