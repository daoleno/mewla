package modelprofiles

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The real installed Codex, launched the way a Mewla Session launches it, sends
// its turns through the route to a loopback stand-in for the upstream. Nothing
// leaves the machine and no key is real. Run with
//
//	MEWLA_CODEX_ROUTE_INTEGRATION=1 go test ./modelprofiles -run 'Real' -count=1
//
// (the proof also passes in a network namespace with only loopback:
// `unshare -rn`).

// upstreamTurn is what the upstream received in one POST /responses.
type upstreamTurn struct {
	Model  string
	Effort string // reasoning.effort; "" when the request named none
}

func (u upstreamTurn) String() string { return u.Model + "/" + u.Effort }

// realRoute is one Mewla connection on a preset, its Session launch, and a
// scratch HOME and CODEX_HOME for the real Codex.
type realRoute struct {
	owner     *Owner
	id        string
	session   string
	plan      SessionLaunchPlan
	codex     string
	home      string
	codexHome string
	work      string
	mu        sync.Mutex
	turns     []upstreamTurn
}

// requireRealCodexRoute skips a proof that runs the installed Codex unless
// MEWLA_CODEX_ROUTE_INTEGRATION is set; CI has no Codex.
func requireRealCodexRoute(t *testing.T) {
	t.Helper()
	if os.Getenv("MEWLA_CODEX_ROUTE_INTEGRATION") == "" {
		t.Skip("set MEWLA_CODEX_ROUTE_INTEGRATION=1 to run the real-Codex route proof")
	}
}

type realRouteOptions struct {
	// UserConfig is the person's own config.toml in the scratch CODEX_HOME.
	UserConfig string
	// MewlaModel is the model chosen in Mewla for the Session ("" = none).
	MewlaModel string
	// ControlDir, when set, launches in live control (app-server + --remote).
	ControlDir string
}

func startRealRoute(t *testing.T, preset string, upstreamModels []string, opts realRouteOptions) *realRoute {
	t.Helper()
	requireRealCodexRoute(t)
	codex, err := exec.LookPath("codex")
	if err != nil {
		t.Fatalf("codex not on PATH: %v", err)
	}
	r := &realRoute{codex: codex}
	upstream := newFakeUpstream(t, func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.Method == http.MethodGet && strings.HasSuffix(strings.TrimRight(req.URL.Path, "/"), "/models"):
			data := []map[string]string{}
			for _, id := range upstreamModels {
				data = append(data, map[string]string{"id": id})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case req.Method == http.MethodPost && strings.HasSuffix(strings.TrimRight(req.URL.Path, "/"), "/responses"):
			raw, _ := io.ReadAll(req.Body)
			var body struct {
				Model     string `json:"model"`
				Reasoning *struct {
					Effort string `json:"effort"`
				} `json:"reasoning"`
			}
			_ = json.Unmarshal(raw, &body)
			turn := upstreamTurn{Model: body.Model}
			if body.Reasoning != nil {
				turn.Effort = body.Reasoning.Effort
			}
			r.mu.Lock()
			r.turns = append(r.turns, turn)
			n := len(r.turns)
			r.mu.Unlock()
			writeProbeResponse(w, fmt.Sprintf("probe answer %d", n))
		default:
			http.NotFound(w, req)
		}
	})

	if opts.ControlDir != "" {
		root := t.TempDir()
		owner, err := StartOwner(OwnerConfig{
			ProfilesPath:    filepath.Join(root, "model-profiles.toml"),
			RoutesPath:      filepath.Join(root, "route-bindings.json"),
			ListenerPath:    filepath.Join(root, "route-listener.json"),
			Lookup:          readyLookup("x"),
			Verifier:        BuiltinEnvelopeVerifier{},
			CodexControlDir: opts.ControlDir,
			CodexServerWait: realCodexServerWait(t),
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = owner.Close() })
		r.owner = owner
	} else {
		r.owner = startBuiltinVerifierOwner(t)
	}
	r.owner.codexCatalog = InstalledCodexCatalog()
	r.id = "probe-" + preset
	r.session = "probe-session-" + preset
	proj, err := r.owner.UpsertProviderConnection(ProviderConnectionInput{
		ID: r.id, Name: preset, Client: ClientCodex, PresetID: preset, BaseURL: upstream.URL + "/v1",
	}, "", 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.owner.SetProviderConnection(ClientCodex, r.id, proj.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = r.owner.DiscoverProviderModels(r.id, true); err != nil {
		t.Fatalf("discovery against the stand-in: %v", err)
	}
	r.plan, err = r.owner.PrepareLaunchModel(ExecutorCodex, r.id, opts.MewlaModel, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := r.owner.CommitLaunch(r.plan.ProvisionalID, r.session); err != nil {
		t.Fatal(err)
	}

	r.home = t.TempDir()
	r.codexHome = filepath.Join(r.home, "codex-home")
	r.work = filepath.Join(r.home, "work")
	for _, d := range []string{r.codexHome, r.work} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if opts.UserConfig != "" {
		if err := os.WriteFile(filepath.Join(r.codexHome, "config.toml"), []byte(opts.UserConfig), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

// realCodexServerWait stands in for `mewla codex-server-wait SOCKET` (no mewla
// binary in a package test): it returns once the socket is there.
func realCodexServerWait(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex-server-wait")
	script := "#!/bin/sh\ni=0\nwhile [ ! -S \"$2\" ] && [ $i -lt 300 ]; do sleep 0.05; i=$((i+1)); done\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func (r *realRoute) upstream() []upstreamTurn {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]upstreamTurn(nil), r.turns...)
}

func (r *realRoute) env() []string {
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + r.home, "CODEX_HOME=" + r.codexHome}
	for k, v := range r.plan.Env {
		env = append(env, k+"="+v)
	}
	return env
}

// quietCodexFlags are the flags the daemon's own Codex judgments use: no
// analytics, no update check, no plugin sync.
const quietCodexFlags = ` -c analytics.enabled=false -c 'otel.metrics_exporter="none"' -c check_for_update_on_startup=false -c features.plugins=false`

// launchFlags are the Session launch's own Codex flags: the plain launch's,
// or in live control those the app-server half carries.
func (r *realRoute) launchFlags(t *testing.T) string {
	t.Helper()
	command := r.plan.Command
	if !strings.HasPrefix(command, "set +m; ") {
		if !strings.HasPrefix(command, "codex ") {
			t.Fatalf("unexpected launch command: %s", command)
		}
		return strings.TrimPrefix(command, "codex")
	}
	half := r.appServerHalf(t)
	fields := strings.SplitN(half, " ", 5) // codex app-server --listen <socket> <flags>
	if len(fields) != 5 || fields[1] != "app-server" || fields[2] != "--listen" {
		t.Fatalf("unexpected app-server half: %s", half)
	}
	return " " + fields[4]
}

// appServerHalf is the live-control launch's `codex app-server` command, as
// compiled, without its log redirection.
func (r *realRoute) appServerHalf(t *testing.T) string {
	t.Helper()
	half := strings.TrimPrefix(r.plan.Command, "set +m; ")
	i := strings.Index(half, " > ")
	if i < 0 {
		t.Fatalf("no app-server half in %s", r.plan.Command)
	}
	return half[:i]
}

// execResult is one `codex exec` run.
type execResult struct {
	Err      error
	Output   string // Codex's words, trimmed to the tail
	Thread   string
	Fallback bool // Codex said it had no metadata for its model
}

// exec runs one real `codex exec` turn with the launch's flags; args go
// before the prompt (e.g. "resume", thread id).
func (r *realRoute) exec(t *testing.T, extra string, prompt string) execResult {
	t.Helper()
	script := "exec " + r.codex + " exec " + extra + " --json --skip-git-repo-check" + quietCodexFlags + r.launchFlags(t) + " '" + prompt + "' < /dev/null"
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	cmd.Env = r.env()
	cmd.Dir = r.work
	out, err := cmd.CombinedOutput()
	res := execResult{Err: err, Fallback: strings.Contains(string(out), "fallback metadata")}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var ev struct {
			Type     string `json:"type"`
			ThreadID string `json:"thread_id"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Type == "thread.started" && ev.ThreadID != "" {
			res.Thread = ev.ThreadID
		}
	}
	text := strings.Join(strings.Fields(string(out)), " ")
	if len(text) > 700 {
		text = text[len(text)-700:]
	}
	res.Output = text
	return res
}

// rolloutWindows returns every model_context_window Codex recorded in the
// rollouts of this CODEX_HOME.
func (r *realRoute) rolloutWindows(t *testing.T) []int64 {
	t.Helper()
	var out []int64
	_ = filepath.WalkDir(filepath.Join(r.codexHome, "sessions"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		raw, _ := os.ReadFile(path)
		for _, line := range strings.Split(string(raw), "\n") {
			var ev struct {
				Payload struct {
					Info *struct {
						Window int64 `json:"model_context_window"`
					} `json:"info"`
				} `json:"payload"`
			}
			if json.Unmarshal([]byte(line), &ev) == nil && ev.Payload.Info != nil && ev.Payload.Info.Window > 0 {
				out = append(out, ev.Payload.Info.Window)
			}
		}
		return nil
	})
	return out
}

func writeProbeResponse(w http.ResponseWriter, text string) {
	item := map[string]any{"type": "message", "id": "msg_probe", "role": "assistant", "status": "completed",
		"content": []map[string]any{{"type": "output_text", "text": text, "annotations": []any{}}}}
	usage := map[string]any{"input_tokens": 10, "input_tokens_details": map[string]any{"cached_tokens": 0}, "output_tokens": 10,
		"output_tokens_details": map[string]any{"reasoning_tokens": 0}, "total_tokens": 20}
	events := []struct {
		name string
		data map[string]any
	}{
		{"response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": "resp_probe", "status": "in_progress"}}},
		{"response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"type": "message", "id": "msg_probe", "role": "assistant", "status": "in_progress", "content": []any{}}}},
		{"response.output_text.delta", map[string]any{"type": "response.output_text.delta", "item_id": "msg_probe", "output_index": 0, "content_index": 0, "delta": text}},
		{"response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item}},
		{"response.completed", map[string]any{"type": "response.completed", "response": map[string]any{"id": "resp_probe", "status": "completed", "output": []any{item}, "usage": usage}}},
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	for _, e := range events {
		raw, _ := json.Marshal(e.data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.name, raw)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
}

const userLikeCodexConfig = "model = \"gpt-6.3-astra\"\nmodel_reasoning_effort = \"xhigh\"\nmodel_verbosity = \"high\"\n"

var (
	openRouterListing = []string{"anthropic/claude-sonnet-4.6", "openai/gpt-5", "openai/gpt-5.5", "openai/gpt-6.2-sol", "openai/gpt-6.3-astra"}
	openAIListing     = []string{"gpt-5.5", "gpt-6.2-sol", "gpt-6.3-astra"}
)

// One first message from a Session launched on a connection, through the real
// installed Codex: the model the upstream receives. The natural cases name no
// model anywhere; Astra sorts after other models in both route files. This
// launch has no live control, where the route holds the effort of its binding
// (the model's default here): the effort a thread runs at is proven on the
// live-control lane (route_real_codex_live_test.go).
func TestRealCodexFirstMessageReachesTheUpstreamAsListed(t *testing.T) {
	for _, tc := range []struct {
		name, preset string
		upstream     []string
		opts         realRouteOptions
		want         upstreamTurn
		notAstra     bool // Astra is not listed: any listed model but no Astra id
	}{
		{name: "openrouter natural", preset: ProviderPresetOpenRouter, upstream: openRouterListing, want: upstreamTurn{Model: "openai/gpt-6.3-astra"}},
		{name: "openai natural", preset: ProviderPresetOpenAI, upstream: openAIListing, want: upstreamTurn{Model: "gpt-6.3-astra"}},
		{name: "openrouter without astra", preset: ProviderPresetOpenRouter, upstream: []string{"anthropic/claude-sonnet-4.6", "openai/gpt-5"}, notAstra: true},
		{name: "openai without astra", preset: ProviderPresetOpenAI, upstream: []string{"gpt-5.5", "gpt-6.2-sol"}, notAstra: true},
		{name: "openrouter config.toml bare astra", preset: ProviderPresetOpenRouter, upstream: openRouterListing,
			opts: realRouteOptions{UserConfig: userLikeCodexConfig}, want: upstreamTurn{Model: "openai/gpt-6.3-astra"}},
		{name: "openai config.toml astra", preset: ProviderPresetOpenAI, upstream: openAIListing,
			opts: realRouteOptions{UserConfig: userLikeCodexConfig}, want: upstreamTurn{Model: "gpt-6.3-astra"}},
		{name: "openrouter config.toml other model", preset: ProviderPresetOpenRouter, upstream: openRouterListing,
			opts: realRouteOptions{UserConfig: "model = \"openai/gpt-5\"\nmodel_reasoning_effort = \"high\"\n"}, want: upstreamTurn{Model: "openai/gpt-5"}},
		{name: "openai config.toml other model", preset: ProviderPresetOpenAI, upstream: openAIListing,
			opts: realRouteOptions{UserConfig: "model = \"gpt-5.5\"\n"}, want: upstreamTurn{Model: "gpt-5.5"}},
		{name: "openrouter chosen in mewla", preset: ProviderPresetOpenRouter, upstream: openRouterListing,
			opts: realRouteOptions{MewlaModel: "openai/gpt-5"}, want: upstreamTurn{Model: "openai/gpt-5"}},
		{name: "openrouter chosen in mewla over config", preset: ProviderPresetOpenRouter, upstream: openRouterListing,
			opts: realRouteOptions{MewlaModel: "anthropic/claude-sonnet-4.6", UserConfig: userLikeCodexConfig}, want: upstreamTurn{Model: "anthropic/claude-sonnet-4.6"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := startRealRoute(t, tc.preset, tc.upstream, tc.opts)
			res := r.exec(t, "--ephemeral", "say hello")
			got := r.upstream()
			t.Logf("upstream received %v", got)
			if res.Err != nil || len(got) != 1 {
				t.Fatalf("first message: exit=%v upstream=%v codex: %s", res.Err, got, res.Output)
			}
			if res.Fallback {
				t.Fatalf("Codex fell back to metadata for its model: %s", res.Output)
			}
			listed := false
			for _, id := range tc.upstream {
				listed = listed || id == got[0].Model
			}
			if !listed {
				t.Fatalf("upstream received %q, which it does not list (%v)", got[0].Model, tc.upstream)
			}
			if tc.notAstra {
				if strings.Contains(got[0].Model, "gpt-6.3-astra") {
					t.Fatalf("an Astra id was sent that the upstream does not list: %v", got)
				}
				return
			}
			if got[0].Model != tc.want.Model {
				t.Fatalf("upstream received %v, want %v", got[0], tc.want)
			}
		})
	}
}

// `codex exec resume` runs the resumed thread on the model Codex would start
// on (the person's config, else the model file's default). On the route that
// is now the preset default, not the first model of the file in id order (on
// OpenRouter: another vendor's). Natively Codex first compacts the history on
// the old model when the two models' comp_hash differ; the route's model file
// carries no comp_hash, so on the route the history moves over uncompacted.
func TestRealCodexResumeRunsOnTheStartingModel(t *testing.T) {
	for _, tc := range []struct {
		name, preset string
		upstream     []string
		start        string   // the model Codex starts on
		threads      []string // models a thread is started on, then resumed
	}{
		{"openrouter", ProviderPresetOpenRouter, openRouterListing, "openai/gpt-6.3-astra", []string{"openai/gpt-5.5", "openai/gpt-6.2-sol", "anthropic/claude-sonnet-4.6"}},
		{"openai", ProviderPresetOpenAI, openAIListing, "gpt-6.3-astra", []string{"gpt-5.5", "gpt-6.2-sol"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := startRealRoute(t, tc.preset, tc.upstream, realRouteOptions{})
			for _, model := range tc.threads {
				first := r.exec(t, "-m "+model, "start")
				if first.Err != nil || first.Thread == "" {
					t.Fatalf("%s: exit=%v: %s", model, first.Err, first.Output)
				}
				again := r.exec(t, "resume "+first.Thread, "go on")
				got := r.upstream()
				if again.Err != nil || len(got) < 2 {
					t.Fatalf("%s resume: exit=%v upstream=%v: %s", model, again.Err, got, again.Output)
				}
				t.Logf("thread on %s resumed on %s", model, got[len(got)-1].Model)
				if got[len(got)-2].Model != model || got[len(got)-1].Model != tc.start {
					t.Fatalf("thread on %s: upstream %v, want it resumed on %s", model, got[len(got)-2:], tc.start)
				}
			}
		})
	}
}

// A person's model_context_window above the model's maximum is held to the
// maximum of the installed Codex's catalog on the route, as natively.
func TestRealCodexRouteHoldsTheWindowToTheModelsMaximum(t *testing.T) {
	requireRealCodexRoute(t)
	bundled, err := InstalledCodexCatalog()()
	if err != nil {
		t.Fatalf("installed catalog: %v", err)
	}
	astra, ok := bundled.Metadata["gpt-6.3-astra"]
	if !ok || astra.MaxContextWindow <= 0 || astra.MaxContextWindow >= 4_000_000 {
		t.Skipf("the installed Codex gives gpt-6.3-astra no max window below 4M: %+v", astra)
	}
	percent := int64(95)
	if astra.EffectiveContextWindowPercent != nil {
		percent = *astra.EffectiveContextWindowPercent
	}
	for _, tc := range []struct {
		name, preset string
		upstream     []string
	}{
		{"openrouter", ProviderPresetOpenRouter, openRouterListing},
		{"openai", ProviderPresetOpenAI, openAIListing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := startRealRoute(t, tc.preset, tc.upstream, realRouteOptions{UserConfig: "model = \"gpt-6.3-astra\"\nmodel_context_window = 4000000\n"})
			res := r.exec(t, "", "say hello")
			if res.Err != nil || res.Fallback {
				t.Fatalf("exit=%v fallback=%v: %s", res.Err, res.Fallback, res.Output)
			}
			windows := r.rolloutWindows(t)
			want := astra.MaxContextWindow * percent / 100
			if len(windows) == 0 || windows[len(windows)-1] != want {
				t.Fatalf("model_context_window=%v, want %d (max %d at %d%%)", windows, want, astra.MaxContextWindow, percent)
			}
			t.Logf("window %d (max %d at %d%%), upstream %v", windows[len(windows)-1], astra.MaxContextWindow, percent, r.upstream())
		})
	}
}
