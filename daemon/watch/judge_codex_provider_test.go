package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// codexHomeWith points CODEX_HOME at a new directory holding config and, when
// signedIn, an auth.json; no OpenAI key reaches codex from the environment.
func codexHomeWith(t *testing.T, config string, signedIn bool) string {
	t.Helper()
	home := t.TempDir()
	if config != "" {
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if signedIn {
		if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(`{"OPENAI_API_KEY":"sk-test"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CODEX_HOME", home)
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("CODEX_API_KEY", "")
	t.Setenv("OPENAI_BASE_URL", "")
	return home
}

const gatewayConfig = `model = "gw-model"
model_provider = "mewla-gateway"
notify = ["/bin/false"]

[model_providers.mewla-gateway]
name = "mewla-gateway"
base_url = "http://127.0.0.1:3427/v1"
wire_api = "responses"
requires_openai_auth = false
http_headers = { "x-openai-actor-authorization" = "mewla-gateway", "X-Mewla-Gateway-Token" = "secret-gateway-token" }

[model_providers.other]
base_url = "https://elsewhere.example/v1"

[mcp_servers.heavy]
command = "/bin/false"
`

func TestCodexJudgmentGoesThroughThePersonsProvider(t *testing.T) {
	record := filepath.Join(t.TempDir(), "args")
	t.Setenv("RECORD", record)
	j := agentFixture(t, map[string]string{"codex": `printf '%s\n' "$@" > "$RECORD"; env | grep '^MEWLA_JUDGE_CODEX_HEADER_' | sort > "$RECORD.env"; ` + codexOK}, "codex")
	codexHomeWith(t, gatewayConfig, false)
	out, usage, err := j.runAgents(context.Background(), "s", "p", "{}")
	if err != nil || !strings.Contains(string(out), "codex") {
		t.Fatalf("out=%s err=%v", out, err)
	}
	raw, _ := os.ReadFile(record)
	args := strings.Split(strings.TrimSpace(string(raw)), "\n")
	has := func(pair ...string) bool {
		for i := 0; i+len(pair) <= len(args); i++ {
			if strings.Join(args[i:i+len(pair)], "\x00") == strings.Join(pair, "\x00") {
				return true
			}
		}
		return false
	}
	// The provider the config names, its whole table, and its model; only that table.
	for _, want := range [][]string{
		{"-c", `model_provider="mewla-gateway"`},
		{"-c", `model_providers={"mewla-gateway"={"base_url"="http://127.0.0.1:3427/v1","env_http_headers"={"X-Mewla-Gateway-Token"="MEWLA_JUDGE_CODEX_HEADER_0","x-openai-actor-authorization"="MEWLA_JUDGE_CODEX_HEADER_1"},"name"="mewla-gateway","requires_openai_auth"=false,"wire_api"="responses"}}`},
		{"-m", "gw-model"},
		{"--ignore-user-config"},
		{"-c", "analytics.enabled=false"},
		{"-c", `otel.metrics_exporter="none"`},
		{"-c", "check_for_update_on_startup=false"},
	} {
		if !has(want...) {
			t.Errorf("args lack %q:\n%s", want, raw)
		}
	}
	if strings.Contains(string(raw), "elsewhere") || strings.Contains(string(raw), "mcp") || strings.Contains(string(raw), "notify") {
		t.Errorf("more of the config than the provider reached codex:\n%s", raw)
	}
	// Header values (the gateway token) reach codex through its environment,
	// never its command line, which every user of the machine can read.
	if strings.Contains(string(raw), "secret-gateway-token") {
		t.Errorf("a header value is on the command line:\n%s", raw)
	}
	if env, _ := os.ReadFile(record + ".env"); string(env) != "MEWLA_JUDGE_CODEX_HEADER_0=secret-gateway-token\nMEWLA_JUDGE_CODEX_HEADER_1=mewla-gateway\n" {
		t.Errorf("header environment = %q", env)
	}
	if usage.Models != "gw-model" {
		t.Errorf("usage.Models = %q", usage.Models)
	}
	if name, model := j.expected(); name != "codex" || model != "gw-model" {
		t.Errorf("expected = %s %s", name, model)
	}

	// A routed model wins; the provider stays the person's.
	j.routingPath = filepath.Join(t.TempDir(), "routing.md")
	os.WriteFile(j.routingPath, []byte(routingTable+"| Watch judgment | codex | gpt-x | high |\n"), 0o600)
	if _, _, err := j.runAgents(context.Background(), "s", "p", "{}"); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(record)
	args = strings.Split(strings.TrimSpace(string(raw)), "\n")
	if !has("-m", "gpt-x") || has("-m", "gw-model") || !has("-c", `model_provider="mewla-gateway"`) {
		t.Errorf("routed args:\n%s", raw)
	}
}

func TestCodexJudgmentUsesAProfilesProvider(t *testing.T) {
	codexHomeWith(t, `model_provider = "openai"
profile = "work"
[profiles.work]
model_provider = "corp"
model = "corp-model"
[model_providers.corp]
base_url = "https://gateway.corp.example/v1"
env_key = "CORP_KEY"
`, false)
	provider, err := resolveCodexProvider()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-c", `model_provider="corp"`, "-c", `model_providers={"corp"={"base_url"="https://gateway.corp.example/v1","env_key"="CORP_KEY"}}`}
	if fmt.Sprint(provider.Args) != fmt.Sprint(want) || provider.Model != "corp-model" {
		t.Fatalf("provider = %#v", provider)
	}
}

func TestCodexJudgmentDoesNotRunWithoutAProviderItCanUse(t *testing.T) {
	for name, c := range map[string]struct {
		config   string
		signedIn bool
		cause    string
	}{
		"provider without a table": {`model_provider = "gone"`, true, `names model_provider "gone" but has no [model_providers.gone] table`},
		"OpenAI, not signed in":    {`model = "gpt-x"`, false, "is not signed in"},
		"no config, not signed in": {"", false, "is not signed in"},
		"unreadable config":        {`model_provider = `, true, "cannot be read"},
		"missing profile":          {`profile = "nope"`, true, `selects profile "nope"`},
	} {
		t.Run(name, func(t *testing.T) {
			ran := filepath.Join(t.TempDir(), "ran")
			t.Setenv("RAN", ran)
			j := agentFixture(t, map[string]string{"codex": `touch "$RAN"; ` + codexOK}, "codex")
			codexHomeWith(t, c.config, c.signedIn)
			_, _, err := j.runAgents(context.Background(), "s", "p", "{}")
			if err == nil || !strings.Contains(err.Error(), "codex: not run: ") || !strings.Contains(err.Error(), c.cause) {
				t.Fatalf("err = %v", err)
			}
			if _, statErr := os.Stat(ran); statErr == nil {
				t.Fatal("codex ran")
			}
		})
	}
	// Signed in to OpenAI, with no other provider named: that is the person's provider.
	codexHomeWith(t, `model = "gpt-x"`, true)
	provider, err := resolveCodexProvider()
	if err != nil || fmt.Sprint(provider.Args) != `[-c model_provider="openai"]` || provider.Model != "gpt-x" {
		t.Fatalf("provider = %#v err = %v", provider, err)
	}
}

func TestCodexJudgmentKeepsOpenAIsEndpointWhereThePersonMovedIt(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "")
	codexHomeWith(t, `openai_base_url = "http://127.0.0.1:9/v1"`, false)
	provider, err := resolveCodexProvider()
	if err != nil || fmt.Sprint(provider.Args) != `[-c model_provider="openai" -c openai_base_url="http://127.0.0.1:9/v1"]` {
		t.Fatalf("config: provider = %#v err = %v", provider, err)
	}
	// A table wins over OPENAI_BASE_URL, as in codex.
	codexHomeWith(t, gatewayConfig, false)
	t.Setenv("OPENAI_BASE_URL", "https://stale.example/v1")
	if provider, err = resolveCodexProvider(); err != nil || provider.Name != "mewla-gateway" || strings.Contains(fmt.Sprint(provider.Args), "stale") {
		t.Fatalf("table: provider = %#v err = %v", provider, err)
	}
	// codex no longer reads OPENAI_BASE_URL and would go to OpenAI, even signed in: not run.
	codexHomeWith(t, "", true)
	t.Setenv("OPENAI_BASE_URL", "https://stale.example/v1")
	if _, err = resolveCodexProvider(); err == nil || !strings.Contains(err.Error(), "OPENAI_BASE_URL is https://stale.example/v1, but codex does not read it") {
		t.Fatalf("env: err = %v", err)
	}
}

// TestRealCodexJudgmentReachesOnlyTheConfiguredGateway runs the installed
// codex against a fake gateway, with every proxy variable pointing at a trap
// that refuses and records whatever else codex tries to reach. Before the
// provider was passed back, codex went to api.openai.com through the trap.
func TestRealCodexJudgmentReachesOnlyTheConfiguredGateway(t *testing.T) {
	codex, err := exec.LookPath("codex")
	if err != nil || testing.Short() {
		t.Skip("codex is not installed")
	}
	for name, config := range map[string]string{
		"provider table": `model = "gw-model"
model_provider = "gw"
[model_providers.gw]
name = "gw"
base_url = "%s/v1"
wire_api = "responses"
requires_openai_auth = false
`,
		"openai_base_url": `model = "gw-model"
openai_base_url = "%s/v1"
`,
	} {
		t.Run(name, func(t *testing.T) { realCodexReachesOnlyTheGateway(t, codex, config) })
	}
}

func realCodexReachesOnlyTheGateway(t *testing.T, codex, config string) {
	var mu sync.Mutex
	var trapped []string
	var bodies []string
	trap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		trapped = append(trapped, r.Method+" "+r.Host)
		mu.Unlock()
		http.Error(w, "trapped", http.StatusForbidden)
	}))
	defer trap.Close()
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(strings.TrimSuffix(r.URL.Path, "/"), "/responses") {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"object":"list","data":[],"models":[]}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(body))
		mu.Unlock()
		writeResponsesStream(w, `{"from":"gateway"}`)
	}))
	defer gateway.Close()

	home := codexHomeWith(t, fmt.Sprintf(config, gateway.URL), false)
	t.Setenv("HOME", filepath.Dir(home))
	t.Setenv("OPENAI_BASE_URL", "")
	for _, key := range []string{"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "https_proxy", "http_proxy", "all_proxy"} {
		t.Setenv(key, trap.URL)
	}
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	j := newJudge(store, t.TempDir())
	j.lookPath = func(name string) (string, error) {
		if name == "codex" {
			return codex, nil
		}
		return "", exec.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	schema := `{"type":"object","properties":{"from":{"type":"string"}},"required":["from"],"additionalProperties":false}`
	out, _, err := j.runAgents(ctx, "Answer with JSON.", "WORK-TEXT-MARKER", schema)
	mu.Lock()
	defer mu.Unlock()
	if len(trapped) > 0 {
		t.Errorf("codex reached hosts besides the gateway: %v", trapped)
	}
	if err != nil || !strings.Contains(string(out), "gateway") {
		t.Fatalf("out=%s err=%v", out, err)
	}
	if len(bodies) == 0 || !strings.Contains(strings.Join(bodies, ""), "WORK-TEXT-MARKER") {
		t.Fatalf("the gateway did not get the prompt: %d requests", len(bodies))
	}
}

// writeResponsesStream answers a Responses API request with one assistant
// message, streamed the way codex reads it.
func writeResponsesStream(w http.ResponseWriter, text string) {
	item := map[string]any{"type": "message", "id": "msg_1", "role": "assistant", "status": "completed",
		"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}}}
	started := map[string]any{"type": "message", "id": "msg_1", "role": "assistant", "status": "in_progress", "content": []any{}}
	events := []map[string]any{
		{"type": "response.created", "response": map[string]any{"id": "resp_1", "status": "in_progress"}},
		{"type": "response.output_item.added", "output_index": 0, "item": started},
		{"type": "response.output_text.delta", "item_id": "msg_1", "output_index": 0, "content_index": 0, "delta": text},
		{"type": "response.output_item.done", "output_index": 0, "item": item},
		{"type": "response.completed", "response": map[string]any{"id": "resp_1", "status": "completed", "output": []any{item},
			"usage": map[string]any{"input_tokens": 10, "input_tokens_details": map[string]any{"cached_tokens": 0}, "output_tokens": 5,
				"output_tokens_details": map[string]any{"reasoning_tokens": 0}, "total_tokens": 15}}},
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range events {
		data, _ := json.Marshal(event)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], data)
	}
}

func TestClaudeJudgmentSendsNothingButTheModelRequest(t *testing.T) {
	record := filepath.Join(t.TempDir(), "env")
	t.Setenv("RECORD", record)
	j := agentFixture(t, map[string]string{"claude": `echo "$CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC $*" > "$RECORD"; ` + claudeOK}, "claude")
	if _, _, err := j.runAgents(context.Background(), "s", "p", "{}"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(record)
	// The user's own settings carry the gateway (ANTHROPIC_BASE_URL); nothing else is sent.
	if !strings.HasPrefix(string(raw), "1 ") || !strings.Contains(string(raw), "--setting-sources user") {
		t.Fatalf("claude ran with: %s", raw)
	}
}
