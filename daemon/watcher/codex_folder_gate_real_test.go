//go:build ghosttyvt && cgo && (linux || darwin)

package watcher

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestHostRealCodexFolderGateGetsNoInput starts the installed Codex where it
// asks about the folder, in a throwaway HOME against a local stand-in
// provider: `codex --remote` with no decision recorded ("Trust this folder?",
// Brain's 0.4.76 launch without its folder answer) and plain `codex` on a
// folder recorded untrusted ("Open restricted", a person's own Session). A
// message sent through the production input path, as soon as Codex's loading
// frame reads as ready (0.4.76's race) and again with the gate up, never
// answers the gate: nothing reaches the provider, the gate stays for the
// person, and the recorded decision is unchanged.
//
//	MEWLA_TEST_CODEX_PASTE=1 ./scripts/test-ghosttyvt.sh -run TestHostRealCodexFolderGate
func TestHostRealCodexFolderGateGetsNoInput(t *testing.T) {
	if os.Getenv("MEWLA_TEST_CODEX_PASTE") != "1" {
		t.Skip("set MEWLA_TEST_CODEX_PASTE=1 to drive the installed Codex against a local stand-in provider")
	}
	var requests atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		if strings.HasSuffix(strings.TrimRight(r.URL.Path, "/"), "/responses") {
			requests.Add(1)
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[],"models":[]}`))
	}))
	defer provider.Close()
	for _, gate := range []struct{ name, answer string }{
		{name: "trust, --remote", answer: "Trust and continue"},
		{name: "restricted, plain codex", answer: "Open restricted"},
	} {
		t.Run(gate.name, func(t *testing.T) {
			home := t.TempDir()
			cwd := filepath.Join(home, "work")
			if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(cwd, 0o700); err != nil {
				t.Fatal(err)
			}
			config := fmt.Sprintf("model = \"stand-in\"\nmodel_provider = \"standin\"\ncheck_for_update_on_startup = false\n"+
				"[model_providers.standin]\nname = \"standin\"\nbase_url = \"%s/v1\"\nwire_api = \"responses\"\nenv_key = \"STANDIN_KEY\"\n", provider.URL)
			command := "codex --dangerously-bypass-approvals-and-sandbox -c check_for_update_on_startup=false --no-alt-screen -C " + cwd
			if gate.answer == "Open restricted" {
				config += fmt.Sprintf("[projects.%q]\ntrust_level = \"untrusted\"\n", cwd)
			} else {
				sock := filepath.Join(home, "s.sock")
				command = "codex app-server --listen unix://" + sock + " -c check_for_update_on_startup=false >/dev/null 2>&1 & " +
					"while [ ! -S " + sock + " ]; do sleep 0.05; done; exec codex --remote unix://" + sock + " " +
					strings.TrimPrefix(command, "codex ")
			}
			configPath := filepath.Join(home, ".codex", "config.toml")
			if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { killProcessesWithHome(home) })
			h := newHostHarness(t)
			id := createHostSession(t, h.w, backendCreateSpec{name: "codex-gate", cwd: cwd,
				env:     []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "CODEX_HOME=" + filepath.Join(home, ".codex"), "STANDIN_KEY=k", "TERM=xterm-256color"},
				command: "exec /bin/sh -c '" + strings.ReplaceAll(command, "'", `'\''`) + "'"})
			adapter := sessionInputProviderForCommand("codex")
			io := h.w.sessions().inputIO()
			waitUntil(t, 60*time.Second, "Codex's loading frame read as ready", func() bool {
				return isWorkerInputReady("codex", hostScreen(h.w, id))
			})
			// 0.4.76's race: the gate comes up after the loading frame was
			// read as ready.
			started, err := io.submitPaste(id, "Please reply briefly MKR-race-END", adapter, nil)
			t.Logf("at the loading frame: submitPaste = %v, %v", started, err)
			waitUntil(t, 30*time.Second, "the gate", func() bool { return strings.Contains(hostScreen(h.w, id), gate.answer) })
			if started, err := io.submitPaste(id, "Center", adapter, nil); started || !errors.Is(err, ErrWorkerInputNotReady) {
				t.Fatalf("with the gate up: submitPaste = %v, %v; want nothing submitted", started, err)
			}
			time.Sleep(time.Second)
			screen := hostScreen(h.w, id)
			if !strings.Contains(screen, gate.answer) || !codexPickerShown(screen) {
				t.Fatalf("the gate is gone:\n%s", screen)
			}
			if got := requests.Load(); got != 0 {
				t.Fatalf("the provider got %d requests; want none", got)
			}
			// Codex notes its own UI state in the file ([tui]); the folder's
			// decision must stay as it was: none, or untrusted.
			after, _ := os.ReadFile(configPath)
			if !strings.HasPrefix(string(after), config) && !strings.Contains(string(after), strings.TrimPrefix(config, "model = ")) {
				t.Fatalf("the config changed:\n%s", after)
			}
			if strings.Count(string(after), "trust_level") != strings.Count(config, "trust_level") || strings.Contains(string(after), `"trusted"`) {
				t.Fatalf("the folder's decision changed:\n%s", after)
			}
			t.Logf("config after:\n%s", after)
			t.Logf("screen:\n%s", screen)
		})
	}
}
