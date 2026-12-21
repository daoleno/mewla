//go:build !windows

package modelprofiles

import (
	"bytes"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// The real installed Codex TUI, launched with the Session's own command on a
// routed connection and a CODEX_HOME with no login file (a person who reaches
// Codex only through Mewla), goes straight into the Session: its first message
// reaches the upstream and Codex's own sign-in screen never shows. Run with
//
//	MEWLA_CODEX_ROUTE_INTEGRATION=1 go test ./modelprofiles -run 'RealCodexTUI' -count=1

// codexSignInScreen is what Codex's own sign-in screen says.
var codexSignInScreen = []string{"Sign in with ChatGPT", "Provide your own API key"}

func runRoutedCodexTUI(t *testing.T, r *realRoute) {
	t.Helper()
	runCodexTUIToFirstTurn(t, r.plan.Command, r.env(), r.work, func() bool { return len(r.upstream()) > 0 })
}

var ansiEscape = regexp.MustCompile(`\x1b(\[[0-9;?]*[ -/]*[@-~]|\][^\x07]*\x07|[()][A-Z0-9]|[=>])`)

// codexComposer is the empty composer's placeholder: Codex is in a Session.
const codexComposer = "Ask Codex to do anything"

// runCodexTUIToFirstTurn runs a Codex TUI command in a terminal, types the
// first message into its composer the way Mewla sends input, and waits until
// reached reports the turn upstream, failing on Codex's sign-in screen.
func runCodexTUIToFirstTurn(t *testing.T, command string, env []string, dir string, reached func() bool) {
	t.Helper()
	script := command + quietCodexFlags
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(env, "TERM=xterm-256color")
	cmd.Dir = dir
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Process.Kill()
		}
		_ = tty.Close()
		_ = cmd.Wait()
	}()
	var (
		mu     sync.Mutex
		screen bytes.Buffer
	)
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := tty.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				// The TUI asks where the cursor is before it draws; a terminal answers.
				for i := bytes.Count(chunk, []byte("\x1b[6n")); i > 0; i-- {
					_, _ = tty.Write([]byte("\x1b[1;1R"))
				}
				mu.Lock()
				screen.Write(chunk)
				mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	seen := func() string {
		mu.Lock()
		defer mu.Unlock()
		return screen.String()
	}
	deadline := time.Now().Add(60 * time.Second)
	var typed time.Time
	for time.Now().Before(deadline) {
		screen := seen()
		for _, words := range codexSignInScreen {
			if strings.Contains(screen, words) {
				t.Fatalf("Codex stopped on its own sign-in screen (%q) for a routed Session with no login file", words)
			}
		}
		if reached() {
			return
		}
		// A --remote TUI shows its composer while it still attaches to the
		// app-server: a message typed then can be dropped, so it is typed again.
		if strings.Contains(screen, codexComposer) && time.Since(typed) > 10*time.Second {
			_, _ = tty.Write([]byte("say hello"))
			time.Sleep(300 * time.Millisecond)
			_, _ = tty.Write([]byte("\r"))
			typed = time.Now()
		}
		time.Sleep(200 * time.Millisecond)
	}
	tail := ansiEscape.ReplaceAllString(seen(), " ")
	tail = strings.Join(strings.Fields(tail), " ")
	if len(tail) > 1500 {
		tail = tail[len(tail)-1500:]
	}
	t.Fatalf("the first message never reached the upstream; screen tail: %s", tail)
}

func TestRealCodexTUIRoutedSessionNeedsNoSignIn(t *testing.T) {
	runRoutedCodexTUI(t, startRealRoute(t, "openrouter", openRouterListing, realRouteOptions{}))
}

func TestRealCodexTUIRoutedLiveSessionNeedsNoSignIn(t *testing.T) {
	r := startRealRoute(t, "openrouter", openRouterListing, realRouteOptions{ControlDir: t.TempDir()})
	runRoutedCodexTUI(t, r)
}

// A person whose Codex is on the machine gateway (the takeover's config.toml)
// starts a Session on a connection: the Session's own provider wins.
func TestRealCodexTUIRoutedSessionOverGatewayConfigNeedsNoSignIn(t *testing.T) {
	takeover := NewTakeover("", t.TempDir(), nil)
	config := projectedProviderLine() + "\n" + takeover.Projection("127.0.0.1:9")
	runRoutedCodexTUI(t, startRealRoute(t, "openrouter", openRouterListing, realRouteOptions{UserConfig: config}))
}

// The machine gateway's takeover: Codex as the person runs it, with the
// projected config.toml and no login file, also starts straight into a Session.
func TestRealCodexTUIOnTheGatewayNeedsNoSignIn(t *testing.T) {
	requireRealCodexRoute(t)
	if _, err := exec.LookPath("codex"); err != nil {
		t.Fatalf("codex not on PATH: %v", err)
	}
	var turns atomic.Int32
	upstream := newFakeUpstream(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && strings.HasSuffix(strings.TrimRight(req.URL.Path, "/"), "/responses") {
			turns.Add(1)
			writeProbeResponse(w, "probe answer")
			return
		}
		http.NotFound(w, req)
	})
	g := newTestGateway("127.0.0.1:0", NewMemoryCredentialStore())
	if err := g.Listen(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.Close() })
	g.SetUpstream(gatewayUpstreamFor(upstream.URL))
	home := t.TempDir()
	codexHome := filepath.Join(home, "codex-home")
	work := filepath.Join(home, "work")
	for _, d := range []string{codexHome, work} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	takeover := NewTakeover(filepath.Join(codexHome, "config.toml"), t.TempDir(), g)
	config := projectedProviderLine() + "\nmodel = \"gpt-5\"\n" + takeover.Projection(g.ActualAddr())
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "CODEX_HOME=" + codexHome}
	runCodexTUIToFirstTurn(t, "codex", env, work, func() bool { return turns.Load() > 0 })
}
