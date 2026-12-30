package agentuse

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentstep"
)

// 12-07: a Worker's Apple account page vanished from Chrome while the Worker
// went on. Claude restarts a Session's MCP servers (a reconnect, a resume):
// the old browser tools see their stdin end, as when the agent is done, and
// the agent's tabs were closed (the supervisor's closeTabs, then the
// extension's window with its relay); the new tools started in a new, empty
// window. While the Worker is still open, its window is kept and the new tools
// take it back, with every tab in it.
//
//	DISPLAY=:98 MEWLA_E2E_CHROME=<chrome for testing> MEWLA_E2E_MCP=<@playwright/mcp/cli.js> \
//	  MEWLA_E2E_BIN=<mewla binary> go test ./agentuse -run MCPRestartE2E -v -count=1
func TestMCPRestartE2E(t *testing.T) {
	chromeBin, mcpCLI, mewla := os.Getenv("MEWLA_E2E_CHROME"), os.Getenv("MEWLA_E2E_MCP"), os.Getenv("MEWLA_E2E_BIN")
	if chromeBin == "" || mcpCLI == "" || mewla == "" || (runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "") {
		t.Skip("set MEWLA_E2E_CHROME, MEWLA_E2E_MCP and MEWLA_E2E_BIN (and DISPLAY on Linux)")
	}
	root, err := os.MkdirTemp("", "e2e-restart")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	state, profile := filepath.Join(root, "state"), filepath.Join(root, "chrome")
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/person":
			io.WriteString(w, `<title>person</title><body>the person's page`)
		case "/account":
			io.WriteString(w, `<title>account</title><body>Apple Account: <input id="code" aria-label="Code">`)
		default:
			io.WriteString(w, `<title>other</title><body>another page`)
		}
	}))
	defer site.Close()

	svc, err := New(state, true)
	if err != nil {
		t.Fatal(err)
	}
	svc.lookChrome = func(string) (chromeInstall, bool) { return chromeInstall{chromeBin, profile}, true }
	svc.lookDesktop = func() ([]string, bool) {
		if runtime.GOOS == "linux" {
			return []string{"DISPLAY=" + os.Getenv("DISPLAY")}, true
		}
		return nil, true
	}
	svc.executable = func() (string, error) { return mewla, nil }
	extDir, err := svc.ExtensionDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.InstallNativeHost(profile, mewla, []string{MewlaExtensionID}); err != nil {
		t.Fatal(err)
	}
	pkg := svc.packageDir()
	if err := os.MkdirAll(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(filepath.Dir(filepath.Dir(mcpCLI))), filepath.Join(pkg, "node_modules")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(pkg, ".mewla-installed"), []byte(lockStamp()+"\n"), 0o600)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bridge := svc.Bridge()
	go func() {
		if err := bridge.Serve(ctx); err != nil {
			t.Errorf("the bridge can't listen: %v", err)
		}
	}()
	chrome := exec.Command(chromeBin, "--user-data-dir="+profile, "--no-first-run", "--no-default-browser-check",
		"--remote-debugging-port=9334", "--load-extension="+extDir, "--window-size=900,700", site.URL+"/person")
	if runtime.GOOS == "linux" {
		chrome.Args = append(chrome.Args, "--no-sandbox")
		chrome.Env = append(os.Environ(), "HOME="+root)
	}
	if err := chrome.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = chrome.Process.Kill(); _ = chrome.Wait() }()
	for i := 0; i < 100 && !bridge.HasHost(); i++ {
		time.Sleep(200 * time.Millisecond)
	}
	if !bridge.HasHost() {
		t.Fatal("Mewla's extension never connected through its native host")
	}
	if status := svc.Refresh(); status.Browser.State != BrowserReady {
		t.Fatalf("browser status %+v", status.Browser)
	}
	argv, env, err := svc.MCPServer()
	if err != nil {
		t.Fatal(err)
	}
	argv[1] = mcpCLI
	const worker = "mh-restart"
	env = append(env, "MEWLA_WORKER_ID="+worker)
	tabs := func() string {
		return extensionEval(t, `chrome.tabs.query({}).then(ts => JSON.stringify(ts.map(x => ({id: x.id, win: x.windowId, url: x.url}))))`)
	}
	// The daemon's say as the tools go: the Worker is still open, so its window is kept for the tools that come next.
	open := &workerOpenGate{bridge: bridge, worker: worker}

	first := startSupervisedGated(t, argv, env, open)
	if out := first.call(t, "browser_navigate", map[string]any{"url": site.URL + "/account"}); !strings.Contains(out, "account") {
		t.Fatalf("navigate: %s", out)
	}
	// A second tab of the agent's, which the new tools must see as well.
	if out := first.call(t, "browser_tabs", map[string]any{"action": "new"}); !strings.Contains(out, "about:blank") {
		t.Fatalf("new tab: %s", out)
	}
	if out := first.call(t, "browser_navigate", map[string]any{"url": site.URL + "/other"}); !strings.Contains(out, "other") {
		t.Fatalf("navigate the second tab: %s", out)
	}
	t.Logf("before the restart: %s", tabs())
	// Claude restarts the MCP server: the old tools' stdin ends and new ones start at once.
	first.in.Close()
	second := startSupervisedGated(t, argv, env, open)
	defer second.end()
	select {
	case <-first.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the old tools never ended")
	}
	after := tabs()
	t.Logf("after the restart: %s", after)
	if !strings.Contains(after, "/account") || !strings.Contains(after, "/other") {
		t.Fatalf("the agent's tabs were closed by the restart: %s", after)
	}
	listed := second.call(t, "browser_tabs", map[string]any{"action": "list"})
	if !strings.Contains(listed, "/account") || !strings.Contains(listed, "/other") {
		t.Fatalf("the new tools don't see the agent's tabs: %s", listed)
	}
	if out := second.call(t, "browser_tabs", map[string]any{"action": "select", "index": tabIndex(listed, "/account")}); !strings.Contains(out, "account") {
		t.Fatalf("select the account tab: %s", out)
	}
	if got := second.call(t, "browser_evaluate", map[string]any{"function": "() => (document.getElementById('code').value = '424242', document.title + ' ' + document.getElementById('code').value)"}); !strings.Contains(got, "account 424242") {
		t.Fatalf("the new tools can't work the old page: %s", got)
	}
	if n := extensionEval(t, `chrome.windows.getAll({}).then(ws => String(ws.length))`); n != "2" {
		t.Errorf("the new tools opened a window of their own: %s windows (%s)", n, tabs())
	}
	t.Logf("the new tools took the window back with both tabs and typed into the account page")

	// The Worker ends: the daemon no longer keeps its window, and its tools close it as before.
	open.ended = true
	second.end()
	for i := 0; i < 50 && countWindows(t) != 1; i++ {
		time.Sleep(200 * time.Millisecond)
	}
	if n := countWindows(t); n != 1 {
		t.Errorf("an ended Worker's tabs should close: %d pages (%s)", n, tabs())
	}
}

// workerOpenGate is the daemon's say for a Worker that is still open: its tools may go (a restart) and its window
// stays for the next ones, unless the Worker ended.
type workerOpenGate struct {
	bridge *Bridge
	worker string
	ended  bool
}

func (g *workerOpenGate) Begin(*agentstep.Step) error { return nil }
func (g *workerOpenGate) End() []string               { return nil }
func (g *workerOpenGate) Leave(string) (string, error) {
	return "", nil
}

func (g *workerOpenGate) Kept() bool {
	if g.ended {
		return false
	}
	for _, id := range g.bridge.WindowsOf(g.worker) {
		g.bridge.KeepWindow(id, true)
	}
	return true
}

// tabIndex is the index of the first tab in Playwright's list ("- 0: (current) [title](url)") whose line has want.
func tabIndex(list, want string) int {
	for _, m := range regexp.MustCompile(`- (\d+): [^\n\\]*`).FindAllStringSubmatch(list, -1) {
		if strings.Contains(m[0], want) {
			i, _ := strconv.Atoi(m[1])
			return i
		}
	}
	return -1
}
