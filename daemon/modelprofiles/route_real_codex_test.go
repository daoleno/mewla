package modelprofiles

import (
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

// routeProbe is what one first message, sent by the real installed Codex
// through a Mewla launch and route, did at a loopback stand-in for the upstream.
type routeProbe struct {
	Models   []string // the model of every POST /responses the upstream received
	Exit     error
	Output   string // Codex's own words, trimmed
	Command  string
	Catalog  []string // the models of the route's Codex model file
	Bindings [2]string
	// Fallback is true when Codex said it had no metadata for its model.
	Fallback bool
}

// probeRealCodexFirstMessage launches a Codex Session from a Mewla connection
// without choosing a model and sends one synthetic message through the real
// installed Codex. The upstream lists only upstreamModels; userConfig, if not
// empty, is the content of a user's own config.toml in the scratch CODEX_HOME.
func probeRealCodexFirstMessage(t *testing.T, preset string, upstreamModels []string, userConfig string) routeProbe {
	t.Helper()
	if os.Getenv("MEWLA_CODEX_ROUTE_INTEGRATION") == "" {
		t.Skip("set MEWLA_CODEX_ROUTE_INTEGRATION=1 to run the real-Codex first-message proof")
	}
	codex, err := exec.LookPath("codex")
	if err != nil {
		t.Fatalf("codex not on PATH: %v", err)
	}
	var (
		mu     sync.Mutex
		probe  routeProbe
		counts int
	)
	upstream := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(strings.TrimRight(r.URL.Path, "/"), "/models"):
			data := []map[string]string{}
			for _, id := range upstreamModels {
				data = append(data, map[string]string{"id": id})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case r.Method == http.MethodPost && strings.HasSuffix(strings.TrimRight(r.URL.Path, "/"), "/responses"):
			raw, _ := io.ReadAll(r.Body)
			var body struct {
				Model string `json:"model"`
			}
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			probe.Models = append(probe.Models, body.Model)
			counts++
			n := counts
			mu.Unlock()
			writeProbeResponse(w, fmt.Sprintf("probe answer %d", n))
		default:
			http.NotFound(w, r)
		}
	})

	owner := startBuiltinVerifierOwner(t)
	owner.codexCatalog = InstalledCodexCatalog()
	id := "probe-" + preset
	proj, err := owner.UpsertProviderConnection(ProviderConnectionInput{
		ID: id, Name: preset, Client: ClientCodex, PresetID: preset, BaseURL: upstream.URL + "/v1",
	}, "", 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = owner.SetProviderConnection(ClientCodex, id, proj.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = owner.DiscoverProviderModels(id, true); err != nil {
		t.Fatalf("discovery against the stand-in: %v", err)
	}
	plan, err := owner.PrepareLaunchModel(ExecutorCodex, id, "", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := owner.CommitLaunch(plan.ProvisionalID, "probe-session"); err != nil {
		t.Fatal(err)
	}
	probe.Command = plan.Command
	probe.Bindings = [2]string{plan.State.Binding.ClientModel, plan.State.Binding.UpstreamModel}
	if raw, err := os.ReadFile(owner.CodexModelCatalogPath(id)); err == nil {
		var resp CodexModelsResponse
		if json.Unmarshal(raw, &resp) == nil {
			for _, m := range resp.Models {
				probe.Catalog = append(probe.Catalog, m.Slug)
			}
		}
	}

	home := t.TempDir()
	codexHome := filepath.Join(home, "codex-home")
	work := filepath.Join(home, "work")
	for _, d := range []string{codexHome, work} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if userConfig != "" {
		if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(userConfig), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.HasPrefix(plan.Command, "codex ") {
		t.Fatalf("unexpected launch command: %s", plan.Command)
	}
	// The same quiet flags the daemon's own Codex judgments use: no analytics,
	// no update check, no plugin sync; only the loopback route is contacted.
	quiet := ` -c analytics.enabled=false -c 'otel.metrics_exporter="none"' -c check_for_update_on_startup=false -c features.plugins=false`
	script := "exec " + codex + " exec --skip-git-repo-check --ephemeral -C " + work + quiet + strings.TrimPrefix(plan.Command, "codex") + " 'say hello'"
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "CODEX_HOME=" + codexHome}
	for k, v := range plan.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, runErr := cmd.CombinedOutput()
	probe.Exit = runErr
	probe.Fallback = strings.Contains(string(out), "fallback metadata")
	text := strings.Join(strings.Fields(string(out)), " ")
	if len(text) > 700 {
		text = text[len(text)-700:]
	}
	probe.Output = text
	mu.Lock()
	defer mu.Unlock()
	return probe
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

// A Session started from a connection with no model chosen sends its first
// message through the real installed Codex. Both Codex's own default (nothing
// configured) and a person's config.toml naming the bare "gpt-6.3-astra" reach
// the upstream as a model it lists, on the OpenRouter and OpenAI presets.
func TestFirstMessageWithNoModelChosenReachesTheUpstreamAsAListedModel(t *testing.T) {
	for _, tc := range []struct {
		name, preset string
		upstream     []string
		config       string
		want         string // "" = whichever listed model Codex defaults to
	}{
		{"openrouter natural", ProviderPresetOpenRouter, []string{"openai/gpt-6.3-astra", "openai/gpt-5"}, "", ""},
		{"openrouter config.toml", ProviderPresetOpenRouter, []string{"openai/gpt-6.3-astra", "openai/gpt-5"}, userLikeCodexConfig, "openai/gpt-6.3-astra"},
		{"openai natural", ProviderPresetOpenAI, []string{"gpt-6.3-astra", "gpt-5.5"}, "", ""},
		{"openai config.toml", ProviderPresetOpenAI, []string{"gpt-6.3-astra", "gpt-5.5"}, userLikeCodexConfig, "gpt-6.3-astra"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := probeRealCodexFirstMessage(t, tc.preset, tc.upstream, tc.config)
			if p.Exit != nil || len(p.Models) != 1 {
				t.Fatalf("first message: exit=%v upstream models=%v codex: %s", p.Exit, p.Models, p.Output)
			}
			if p.Fallback {
				t.Fatalf("Codex fell back to metadata for its model: %s", p.Output)
			}
			if tc.want != "" && p.Models[0] != tc.want {
				t.Fatalf("upstream received %q, want %q", p.Models[0], tc.want)
			}
			listed := false
			for _, id := range tc.upstream {
				listed = listed || id == p.Models[0]
			}
			if !listed {
				t.Fatalf("upstream received %q, which it does not list (%v)", p.Models[0], tc.upstream)
			}
		})
	}
}
