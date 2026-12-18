package modelprofiles

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
)

// ownerOnly says a file is readable by its owner only (Windows has no such
// mode bits: always true there).
func ownerOnly(info os.FileInfo) bool {
	return runtime.GOOS == "windows" || (info != nil && info.Mode().Perm()&0o077 == 0)
}

// testGatewayToken is the token test gateways require (newTestGateway).
var testGatewayToken = GatewayToken{Value: strings.Repeat("ab", gatewayTokenBytes), CreatedAt: time.Unix(1, 0).UTC()}

// newTestGateway is NewGateway with testGatewayToken.
func newTestGateway(addr string, creds CredentialStore, opts ...GatewayOption) *Gateway {
	return NewGateway(addr, creds, append([]GatewayOption{WithGatewayToken(testGatewayToken)}, opts...)...)
}

// withGatewayToken adds g's token to req (what a projected client sends).
func withGatewayToken(req *http.Request, g *Gateway) *http.Request {
	req.Header.Set(GatewayTokenHeader, g.Token().Value)
	return req
}

// gatewayTokenHeaders is the header set a projected client sends.
func gatewayTokenHeaders(g *Gateway) http.Header {
	return http.Header{GatewayTokenHeader: []string{g.Token().Value}}
}

// headerRecorder is an upstream that answers every request and keeps the
// headers it saw.
type headerRecorder struct {
	mu   sync.Mutex
	seen []http.Header
}

func (h *headerRecorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.seen = append(h.seen, r.Header.Clone())
	h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"id":"resp_1","object":"response","status":"completed","output":[]}`))
}

func (h *headerRecorder) all() []http.Header {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]http.Header(nil), h.seen...)
}

func tokenGatewayFixture(t *testing.T) (*Gateway, *headerRecorder) {
	t.Helper()
	rec := &headerRecorder{}
	upstream := httptest.NewServer(rec)
	t.Cleanup(upstream.Close)
	g := newTestGateway("127.0.0.1:0", NewMemoryCredentialStore())
	if err := g.Listen(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.Close() })
	g.SetUpstream(GatewayUpstream{ProfileID: "p1", Name: "Test", ProviderID: "custom", BaseURL: upstream.URL + "/v1", Protocol: ProtocolOpenAIResponses, AuthMode: AuthModeNone})
	return g, rec
}

func postResponses(t *testing.T, g *Gateway, token string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://"+g.ActualAddr()+"/v1/responses", strings.NewReader(`{"model":"gpt-5"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set(GatewayTokenHeader, token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body strings.Builder
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		body.WriteString(scanner.Text())
	}
	return resp, body.String()
}

// The gateway answers only with the machine's token: none or a wrong one is
// a 403 that says what to do, never forwarded; the right one is forwarded
// and the token itself never reaches the Provider.
func TestGatewayRequiresItsToken(t *testing.T) {
	// The test process is not a codex or claude: no grace applies.
	g, rec := tokenGatewayFixture(t)
	for name, token := range map[string]string{"none": "", "wrong": strings.Repeat("cd", gatewayTokenBytes), "prefix": testGatewayToken.Value[:10]} {
		resp, body := postResponses(t, g, token)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s token: status %d, want 403: %s", name, resp.StatusCode, body)
		}
		if !strings.Contains(body, "gateway_token_invalid") || !strings.Contains(body, GatewayTokenHeader) || !strings.Contains(body, "mewla providers gateway-token") {
			t.Fatalf("%s token: 403 body does not say what to do: %s", name, body)
		}
	}
	if seen := rec.all(); len(seen) != 0 {
		t.Fatalf("a refused request reached the Provider: %v", seen)
	}
	resp, body := postResponses(t, g, testGatewayToken.Value)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("right token: status %d: %s", resp.StatusCode, body)
	}
	seen := rec.all()
	if len(seen) != 1 {
		t.Fatalf("upstream saw %d requests, want 1", len(seen))
	}
	if got := seen[0].Get(GatewayTokenHeader); got != "" {
		t.Fatalf("the gateway token reached the Provider: %q", got)
	}
}

// A rotated token takes effect for the next request.
func TestGatewayTokenRotationTakesEffect(t *testing.T) {
	g, _ := tokenGatewayFixture(t)
	next, err := NewGatewayToken()
	if err != nil {
		t.Fatal(err)
	}
	g.SetToken(next)
	if resp, _ := postResponses(t, g, testGatewayToken.Value); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("old token after rotation: status %d, want 403", resp.StatusCode)
	}
	if resp, body := postResponses(t, g, next.Value); resp.StatusCode != http.StatusOK {
		t.Fatalf("new token: status %d: %s", resp.StatusCode, body)
	}
}

// A gateway that has no token answers nothing.
func TestGatewayWithoutTokenAnswersNothing(t *testing.T) {
	g := NewGateway("127.0.0.1:0", NewMemoryCredentialStore())
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5"}`))
	req.RemoteAddr = "127.0.0.1:5555"
	req.Header.Set(GatewayTokenHeader, "")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "gateway_token_unavailable") {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
}

// The token never leaves through any forwarder: HTTP (gateway and Session
// route) and WebSocket.
func TestGatewayTokenHeaderIsNeverForwarded(t *testing.T) {
	inbound := http.Header{}
	inbound.Set(GatewayTokenHeader, "secret")
	inbound.Set("X-Other", "kept")
	dst := http.Header{}
	copyInboundHeaders(dst, inbound)
	if dst.Get(GatewayTokenHeader) != "" || dst.Get("X-Other") != "kept" {
		t.Fatalf("copyInboundHeaders = %v", dst)
	}
	ws := buildWebSocketUpstreamHeaders(inbound)
	if ws.Get(GatewayTokenHeader) != "" || ws.Get("X-Other") != "kept" {
		t.Fatalf("buildWebSocketUpstreamHeaders = %v", ws)
	}
}

func TestLoadOrCreateGatewayToken(t *testing.T) {
	dir := t.TempDir()
	first, rotated, err := LoadOrCreateGatewayToken(dir)
	if err != nil || rotated != "" || !first.valid() {
		t.Fatalf("create: %+v %q %v", first, rotated, err)
	}
	info, err := os.Stat(GatewayTokenPath(dir))
	if err != nil || !ownerOnly(info) {
		t.Fatalf("token file mode: %v %v", info, err)
	}
	again, rotated, err := LoadOrCreateGatewayToken(dir)
	if err != nil || rotated != "" || again != first {
		t.Fatalf("reload: %+v %q %v, want %+v", again, rotated, err, first)
	}

	// Readable by others: it may have been read, so it is replaced. (Windows
	// has no such mode bits.)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(GatewayTokenPath(dir), 0o644); err != nil {
			t.Fatal(err)
		}
		loose, rotated, err := LoadOrCreateGatewayToken(dir)
		if err != nil || rotated == "" || loose.Value == first.Value {
			t.Fatalf("loose mode: %+v %q %v", loose, rotated, err)
		}
		if info, _ := os.Stat(GatewayTokenPath(dir)); !ownerOnly(info) {
			t.Fatalf("replaced token mode %v", info.Mode())
		}
	}

	// Not a token: replaced, and said so.
	if err := os.WriteFile(GatewayTokenPath(dir), []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if fixed, rotated, err := LoadOrCreateGatewayToken(dir); err != nil || rotated == "" || !fixed.valid() {
		t.Fatalf("corrupt: %+v %q %v", fixed, rotated, err)
	}

	// Removed: a new one.
	if err := os.Remove(GatewayTokenPath(dir)); err != nil {
		t.Fatal(err)
	}
	if made, _, err := LoadOrCreateGatewayToken(dir); err != nil || !made.valid() {
		t.Fatalf("removed: %+v %v", made, err)
	}

	// Something the daemon cannot read as a file is an error, never replaced.
	odd := t.TempDir()
	if err := os.Mkdir(GatewayTokenPath(odd), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOrCreateGatewayToken(odd); err == nil {
		t.Fatal("a directory in the token's place was accepted")
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		unreadable := t.TempDir()
		if _, _, err := LoadOrCreateGatewayToken(unreadable); err != nil {
			t.Fatal(err)
		}
		before, _ := os.ReadFile(GatewayTokenPath(unreadable))
		if err := os.Chmod(GatewayTokenPath(unreadable), 0o000); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadOrCreateGatewayToken(unreadable); err == nil {
			t.Fatal("an unreadable token file was accepted")
		}
		_ = os.Chmod(GatewayTokenPath(unreadable), 0o600)
		if after, _ := os.ReadFile(GatewayTokenPath(unreadable)); string(after) != string(before) {
			t.Fatal("an unreadable token file was overwritten")
		}
	}
}

// The grace lets in only one of the person's agent CLIs, run by the same
// user, that started before the token existed.
func TestLegacyGatewayPeerGrace(t *testing.T) {
	token := GatewayToken{Value: testGatewayToken.Value, CreatedAt: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)}
	before := token.CreatedAt.Add(-time.Hour)
	after := token.CreatedAt.Add(time.Minute)
	cases := []struct {
		name string
		peer gatewayPeer
		want bool
	}{
		{"codex started before", gatewayPeer{Names: []string{"codex"}, Started: before, SameUser: true}, true},
		{"claude by argv0", gatewayPeer{Names: []string{"2.1.352", "claude"}, Started: before, SameUser: true}, true},
		{"codex target binary", gatewayPeer{Names: []string{"codex-x86_64-unknown-linux-musl"}, Started: before, SameUser: true}, true},
		{"windows exe", gatewayPeer{Names: []string{`C:\Users\a\codex.exe`}, Started: before, SameUser: true}, true},
		{"node running claude (titled claude)", gatewayPeer{Names: []string{"claude", "node", "node"}, Started: before, SameUser: true}, true},
		{"node dev proxy", gatewayPeer{Names: []string{"node", "node", "node"}, Started: before, SameUser: true}, false},
		{"bun", gatewayPeer{Names: []string{"bun"}, Started: before, SameUser: true}, false},
		{"started after the token", gatewayPeer{Names: []string{"codex"}, Started: after, SameUser: true}, false},
		{"start unknown", gatewayPeer{Names: []string{"codex"}, SameUser: true}, false},
		{"another user", gatewayPeer{Names: []string{"codex"}, Started: before}, false},
		{"lima forwarder", gatewayPeer{Names: []string{"limactl"}, Started: before, SameUser: true}, false},
		{"ssh forward", gatewayPeer{Names: []string{"ssh"}, Started: before, SameUser: true}, false},
		{"docker proxy", gatewayPeer{Names: []string{"docker-proxy", "com.docker.backend"}, Started: before, SameUser: true}, false},
		{"curl", gatewayPeer{Names: []string{"curl"}, Started: before, SameUser: true}, false},
	}
	for _, c := range cases {
		if _, got := legacyGatewayPeer([]gatewayPeer{c.peer}, token); got != c.want {
			t.Errorf("%s: admitted=%v, want %v", c.name, got, c.want)
		}
	}
	if _, got := legacyGatewayPeer([]gatewayPeer{{Names: []string{"codex"}, Started: before, SameUser: true}}, GatewayToken{Value: "x"}); got {
		t.Error("a token with no creation time gave a grace")
	}
}

// End to end on Linux: a process named codex that started before the token
// was made is let in without it; one that started after the token is refused.
func TestGatewayGraceForClientStartedBeforeToken(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the end-to-end peer lookup is exercised on Linux; the lookup per OS is unit-tested")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	g, rec := tokenGatewayFixture(t)
	// A client that started before the token: the token is made now.
	client := exec.Command("bash", "-c", `exec -a codex python3 -I -c '
import sys, socket
s = socket.create_connection(("127.0.0.1", int(sys.argv[1])))
s.sendall(b"POST /v1/responses HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 17\r\nConnection: close\r\n\r\n{\"model\":\"gpt-5\"}")
data = b""
while True:
    chunk = s.recv(65536)
    if not chunk: break
    data += chunk
print(data.split(b"\r\n")[0].decode())
' "$0"`, strings.Split(g.ActualAddr(), ":")[1])
	fresh, err := NewGatewayToken()
	if err != nil {
		t.Fatal(err)
	}
	fresh.CreatedAt = time.Now().Add(time.Hour) // the client predates it
	g.SetToken(fresh)
	out, err := client.Output()
	if err != nil {
		t.Fatalf("client: %v %s", err, out)
	}
	if !strings.Contains(string(out), "200") {
		t.Fatalf("a codex started before the token was refused: %s", out)
	}
	if len(rec.all()) != 1 {
		t.Fatalf("upstream saw %d requests", len(rec.all()))
	}
	// The same kind of client started after the token: refused.
	fresh.CreatedAt = time.Now().Add(-time.Hour)
	g.SetToken(fresh)
	client = exec.Command(client.Args[0], client.Args[1:]...)
	out, err = client.Output()
	if err != nil {
		t.Fatalf("client: %v %s", err, out)
	}
	if !strings.Contains(string(out), "403") {
		t.Fatalf("a codex started after the token got in without it: %s", out)
	}
}

// Takeover writes the token into the Codex provider table, and a daemon
// start rewrites a block from before the token (upgrade) with no user step.
func TestTakeoverProjectsGatewayToken(t *testing.T) {
	takeover, _, configPath := takeoverFixture(t)
	token := takeover.gateway.Token().Value
	if token == "" {
		t.Fatal("fixture gateway has no token")
	}
	if _, err := takeover.Enable(DefaultGatewayListenAddr); err != nil {
		t.Fatal(err)
	}
	headers := projectedCodexHeaders(t, configPath)
	if headers[GatewayTokenHeader] != token || headers[CodexActorMarkerHeader] != GatewayProviderName {
		t.Fatalf("projected headers = %v", headers)
	}
	if info, _ := os.Stat(configPath); !ownerOnly(info) {
		t.Fatalf("config mode %v", info.Mode())
	}

	// The block an older daemon wrote: marker header only.
	legacy := strings.Replace(string(readFileBytes(t, configPath)), `, "`+GatewayTokenHeader+`" = "`+token+`"`, "", 1)
	if legacy == string(readFileBytes(t, configPath)) {
		t.Fatal("could not build the legacy block")
	}
	if err := os.WriteFile(configPath, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	if status := takeover.Status(); status.State != TakeoverStateDrifted {
		t.Fatalf("legacy block status = %+v", status)
	}
	if status, err := takeover.Repair(DefaultGatewayListenAddr); err != nil || status.State != TakeoverStateActive {
		t.Fatalf("repair: %+v %v", status, err)
	}
	if headers := projectedCodexHeaders(t, configPath); headers[GatewayTokenHeader] != token {
		t.Fatalf("after upgrade repair headers = %v", headers)
	}

	// A rotated token is written by Heal (the config watch) while running.
	next, _ := NewGatewayToken()
	takeover.gateway.SetToken(next)
	takeover.Heal()
	if headers := projectedCodexHeaders(t, configPath); headers[GatewayTokenHeader] != next.Value {
		t.Fatalf("after rotation heal headers = %v", headers)
	}
	if status := takeover.Status(); status.State != TakeoverStateActive {
		t.Fatalf("after rotation status = %+v", status)
	}
}

func projectedCodexHeaders(t *testing.T, configPath string) map[string]string {
	t.Helper()
	var doc struct {
		ModelProviders map[string]struct {
			HTTPHeaders map[string]string `toml:"http_headers"`
		} `toml:"model_providers"`
	}
	if _, err := toml.DecodeFile(configPath, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.ModelProviders[GatewayProviderName].HTTPHeaders
}

func readClaudeEnv(t *testing.T, path string) map[string]string {
	t.Helper()
	var settings struct {
		Env map[string]string `json:"env"`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	return settings.Env
}

// Claude Code gets the token in ANTHROPIC_CUSTOM_HEADERS beside the person's
// own headers, its settings become private, and release leaves no token.
func TestClaudeTakeoverProjectsGatewayToken(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settings, []byte(`{"env":{"ANTHROPIC_CUSTOM_HEADERS":"X-Team: blue","KEEP":"1"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	token := testGatewayToken.Value
	takeover := NewClaudeTakeover(settings, filepath.Join(dir, "state"))
	takeover.UseGatewayToken(func() string { return token })
	if err := takeover.Project("http://127.0.0.1:3425", false, false); err != nil {
		t.Fatal(err)
	}
	env := readClaudeEnv(t, settings)
	if env[EnvAnthropicCustomHeaders] != "X-Team: blue\n"+GatewayTokenHeaderLine(token) || env["KEEP"] != "1" {
		t.Fatalf("env = %v", env)
	}
	if info, _ := os.Stat(settings); !ownerOnly(info) {
		t.Fatalf("settings mode %v, want 0600 once it holds the token", info.Mode())
	}

	// Rotation replaces Mewla's line only.
	token = strings.Repeat("ef", gatewayTokenBytes)
	if err := takeover.Project("http://127.0.0.1:3425", false, false); err != nil {
		t.Fatal(err)
	}
	if got := readClaudeEnv(t, settings)[EnvAnthropicCustomHeaders]; got != "X-Team: blue\n"+GatewayTokenHeaderLine(token) {
		t.Fatalf("after rotation = %q", got)
	}

	// Release gives the person's own value back.
	if err := takeover.Release(); err != nil {
		t.Fatal(err)
	}
	if got := readClaudeEnv(t, settings)[EnvAnthropicCustomHeaders]; got != "X-Team: blue" {
		t.Fatalf("after release = %q", got)
	}

	// No headers before: the key goes on release, even after the person
	// added a line of their own meanwhile (Mewla's line still goes).
	if err := os.WriteFile(settings, []byte(`{"env":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fresh := NewClaudeTakeover(settings, filepath.Join(dir, "state2"))
	fresh.UseGatewayToken(func() string { return token })
	if err := fresh.Project("http://127.0.0.1:3425", true, false); err != nil {
		t.Fatal(err)
	}
	env = readClaudeEnv(t, settings)
	if env[EnvAnthropicCustomHeaders] != GatewayTokenHeaderLine(token) || env[EnvAnthropicAuthToken] != LoopbackAuthPlaceholder {
		t.Fatalf("env = %v", env)
	}
	edited := `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:3425","ANTHROPIC_AUTH_TOKEN":"` + LoopbackAuthPlaceholder + `","ANTHROPIC_CUSTOM_HEADERS":"` + GatewayTokenHeaderLine(token) + `\nX-Mine: 1"}}`
	if err := os.WriteFile(settings, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := fresh.Release(); err != nil {
		t.Fatal(err)
	}
	env = readClaudeEnv(t, settings)
	if env[EnvAnthropicCustomHeaders] != "X-Mine: 1" || strings.Contains(strings.Join(mapValues(env), " "), token) {
		t.Fatalf("after release with an edit, env = %v", env)
	}
}

// Another tool restoring Mewla's address (and its token line) after release
// is healed: the token never stays in the settings.
func TestClaudeHealDropsGatewayToken(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settings, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	takeover := NewClaudeTakeover(settings, filepath.Join(dir, "state"))
	takeover.UseGatewayToken(func() string { return testGatewayToken.Value })
	if err := takeover.Project("http://127.0.0.1:3425", true, false); err != nil {
		t.Fatal(err)
	}
	remembered := readFileBytes(t, settings)
	if err := takeover.Release(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, remembered, 0o600); err != nil {
		t.Fatal(err)
	}
	takeover.Heal()
	env := readClaudeEnv(t, settings)
	if _, has := env[EnvAnthropicCustomHeaders]; has || env[EnvAnthropicBaseURL] != "" {
		t.Fatalf("after heal env = %v", env)
	}
}

func mapValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// An installation from before the gateway token: the daemon's first start on
// the new version makes the token and writes it into the Codex config and
// Claude Code's settings it already manages, with no step from the person;
// a rotation of the token file is written into both while it runs.
func TestGatewayTokenUpgradeAndRotation(t *testing.T) {
	interval := clientConfigWatchInterval
	clientConfigWatchInterval = 50 * time.Millisecond
	t.Cleanup(func() { clientConfigWatchInterval = interval })
	root := t.TempDir()
	codexConfig := filepath.Join(root, "codex", "config.toml")
	settings := filepath.Join(root, "claude", "settings.json")
	gatewayDir := filepath.Join(root, "gateway")
	if err := os.MkdirAll(filepath.Dir(codexConfig), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexConfig, []byte("model = \"user-model\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	config := OwnerConfig{
		ProfilesPath:       filepath.Join(root, "profiles.toml"),
		RoutesPath:         filepath.Join(root, "routes.json"),
		ListenerPath:       filepath.Join(root, "listener.json"),
		GatewayAddr:        "127.0.0.1:0",
		GatewayStateDir:    gatewayDir,
		CodexConfigPath:    codexConfig,
		ClaudeSettingsPath: settings,
		Credentials:        NewMemoryCredentialStore(),
		Verifier:           BuiltinEnvelopeVerifier{},
	}
	owner, err := StartOwner(config)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := owner.UpsertProviderConnection(ProviderConnectionInput{
		ID: "codex-conn", Name: "codex", Client: ClientCodex, PresetID: ProviderPresetCustom,
		BaseURL: "http://127.0.0.1:9/v1", ModelID: "gpt-5", Advanced: true,
	}, "codex-key", 0, true)
	if err != nil {
		t.Fatal(err)
	}
	proj, err = owner.UpsertProviderConnection(ProviderConnectionInput{
		ID: "claude-conn", Name: "claude", Client: ClientClaude, PresetID: ProviderPresetCustom,
		BaseURL: "http://127.0.0.1:9", Advanced: true,
	}, "claude-key", proj.Revision, true)
	if err != nil {
		t.Fatal(err)
	}
	if proj, err = owner.SetProviderConnection("codex", "codex-conn", proj.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = owner.SetProviderConnection("claude", "claude-conn", proj.Revision); err != nil {
		t.Fatal(err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}

	// Turn this into what a daemon before the token left behind: no token
	// file, the Codex block with the marker header only, Claude Code's
	// settings without ANTHROPIC_CUSTOM_HEADERS and readable by others.
	old, err := ReadGatewayToken(gatewayDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(GatewayTokenPath(gatewayDir)); err != nil {
		t.Fatal(err)
	}
	legacy := strings.Replace(string(readFileBytes(t, codexConfig)), `, "`+GatewayTokenHeader+`" = "`+old.Value+`"`, "", 1)
	if strings.Contains(legacy, GatewayTokenHeader) {
		t.Fatal("could not build the legacy Codex block")
	}
	if err := os.WriteFile(codexConfig, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(readFileBytes(t, settings), &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc["env"].(map[string]any), EnvAnthropicCustomHeaders)
	raw, _ := json.Marshal(doc)
	if err := os.WriteFile(settings, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(settings, 0o644); err != nil {
		t.Fatal(err)
	}
	var claudeState map[string]any
	statePath := filepath.Join(gatewayDir, claudeTakeoverStateFile)
	if err := json.Unmarshal(readFileBytes(t, statePath), &claudeState); err != nil {
		t.Fatal(err)
	}
	delete(claudeState["written"].(map[string]any), EnvAnthropicCustomHeaders)
	raw, _ = json.Marshal(claudeState)
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	upgraded, err := StartOwner(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = upgraded.Close() })
	token, err := ReadGatewayToken(gatewayDir)
	if err != nil {
		t.Fatal(err)
	}
	if token.Value == old.Value || upgraded.Gateway().Token() != token {
		t.Fatalf("upgrade token = %+v, gateway %+v, old %+v", token, upgraded.Gateway().Token(), old)
	}
	if info, _ := os.Stat(GatewayTokenPath(gatewayDir)); !ownerOnly(info) {
		t.Fatalf("token file mode %v", info.Mode())
	}
	if headers := projectedCodexHeaders(t, codexConfig); headers[GatewayTokenHeader] != token.Value {
		t.Fatalf("upgraded Codex headers = %v", headers)
	}
	if status := upgraded.Takeover().Status(); status.State != TakeoverStateActive {
		t.Fatalf("upgraded Codex takeover = %+v", status)
	}
	if got := readClaudeEnv(t, settings)[EnvAnthropicCustomHeaders]; got != GatewayTokenHeaderLine(token.Value) {
		t.Fatalf("upgraded Claude headers = %q", got)
	}
	if info, _ := os.Stat(settings); !ownerOnly(info) {
		t.Fatalf("upgraded Claude settings mode %v", info.Mode())
	}

	// The upgraded gateway admits the projected header only.
	post := func(header string) int {
		req, err := http.NewRequest(http.MethodPost, "http://"+upgraded.Gateway().ActualAddr()+"/v1/responses", strings.NewReader(`{"model":"gpt-5"}`))
		if err != nil {
			t.Fatal(err)
		}
		if header != "" {
			req.Header.Set(GatewayTokenHeader, header)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(""); code != http.StatusForbidden {
		t.Fatalf("no token after upgrade: %d", code)
	}
	if code := post(old.Value); code != http.StatusForbidden {
		t.Fatalf("old token after upgrade: %d", code)
	}
	if code := post(token.Value); code == http.StatusForbidden {
		t.Fatal("the projected token was refused")
	}

	// Rotation while running: the new token reaches the gateway and both configs.
	next, err := NewGatewayToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteGatewayToken(gatewayDir, next); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		codexOK := projectedCodexHeaders(t, codexConfig)[GatewayTokenHeader] == next.Value
		claudeOK := readClaudeEnv(t, settings)[EnvAnthropicCustomHeaders] == GatewayTokenHeaderLine(next.Value)
		if codexOK && claudeOK && upgraded.Gateway().Token().Value == next.Value {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("rotation not taken up: codex=%v claude=%v gateway=%v", codexOK, claudeOK, upgraded.Gateway().Token().Value == next.Value)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code := post(token.Value); code != http.StatusForbidden {
		t.Fatalf("token before rotation still admitted: %d", code)
	}
	if status := upgraded.Takeover().Status(); status.State != TakeoverStateActive {
		t.Fatalf("Codex takeover after rotation = %+v", status)
	}
}

// macOS: lsof -F pcn lists both ends; only the process whose socket has the
// client as its local end counts, never the daemon itself.
func TestParseLsofGatewayPeers(t *testing.T) {
	out := "p100\ncmewla\nn127.0.0.1:3425->127.0.0.1:54321\np200\nccodex\nn127.0.0.1:54321->127.0.0.1:3425\np300\ncssh\nn127.0.0.1:60000->127.0.0.1:3425\n"
	client := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 54321}
	server := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3425}
	peers := parseLsofGatewayPeers(out, client, server, 100, func(pid int, command string) gatewayPeer {
		return gatewayPeer{PID: pid, Names: []string{command}}
	})
	if len(peers) != 1 || peers[0].PID != 200 || peers[0].Names[0] != "codex" {
		t.Fatalf("peers = %+v", peers)
	}
}

// Windows: MIB_TCPTABLE_OWNER_PID rows, ports in network byte order.
func TestTCPTableOwner(t *testing.T) {
	row := func(state uint32, local, remote *net.TCPAddr, pid uint32) []byte {
		b := make([]byte, 24)
		binary.LittleEndian.PutUint32(b[0:], state)
		copy(b[4:8], local.IP.To4())
		binary.BigEndian.PutUint16(b[8:10], uint16(local.Port))
		copy(b[12:16], remote.IP.To4())
		binary.BigEndian.PutUint16(b[16:18], uint16(remote.Port))
		binary.LittleEndian.PutUint32(b[20:], pid)
		return b
	}
	client := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 54321}
	server := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3425}
	table := []byte{3, 0, 0, 0}
	table = append(table, row(mibTCPStateEstab, server, client, 11)...) // the daemon's end
	table = append(table, row(2, client, server, 22)...)                // not established
	table = append(table, row(mibTCPStateEstab, client, server, 33)...)
	if pid := tcpTableOwner(table, client, server); pid != 33 {
		t.Fatalf("pid = %d, want 33", pid)
	}
}

// While the takeover is on, a token line that went missing (or stale) comes
// back on the next look, beside the person's own headers; a base URL that is
// no longer Mewla's is left alone.
func TestClaudeHealPutsTheTokenLineBack(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settings, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	takeover := NewClaudeTakeover(settings, filepath.Join(dir, "state"))
	takeover.UseGatewayToken(func() string { return testGatewayToken.Value })
	if err := takeover.Project("http://127.0.0.1:3425", true, false); err != nil {
		t.Fatal(err)
	}
	edited := `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:3425","ANTHROPIC_AUTH_TOKEN":"` + LoopbackAuthPlaceholder + `","ANTHROPIC_CUSTOM_HEADERS":"X-Mine: 1"}}`
	if err := os.WriteFile(settings, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	takeover.Heal()
	if got := readClaudeEnv(t, settings)[EnvAnthropicCustomHeaders]; got != "X-Mine: 1\n"+GatewayTokenHeaderLine(testGatewayToken.Value) {
		t.Fatalf("after heal = %q", got)
	}
	if info, _ := os.Stat(settings); !ownerOnly(info) {
		t.Fatalf("settings mode %v", info.Mode())
	}
	// Release still gives back the person's own line only.
	if err := takeover.Release(); err != nil {
		t.Fatal(err)
	}
	if got := readClaudeEnv(t, settings)[EnvAnthropicCustomHeaders]; got != "X-Mine: 1" {
		t.Fatalf("after release = %q", got)
	}

	// Pointed elsewhere by the person: not touched.
	if err := takeover.Project("http://127.0.0.1:3425", true, true); err != nil {
		t.Fatal(err)
	}
	elsewhere := `{"env":{"ANTHROPIC_BASE_URL":"https://other.example"}}`
	if err := os.WriteFile(settings, []byte(elsewhere), 0o600); err != nil {
		t.Fatal(err)
	}
	takeover.Heal()
	if got := string(readFileBytes(t, settings)); got != elsewhere {
		t.Fatalf("heal touched settings pointing elsewhere: %s", got)
	}
}
