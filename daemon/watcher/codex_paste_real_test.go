//go:build ghosttyvt && cgo && (linux || darwin)

package watcher

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestHostRealCodexPasteSubmitsOnce sends pastes of every size class to the
// installed Codex through the production input path and proves each reaches
// Codex's model provider exactly once, promptly. Codex talks to a local stand-in
// provider in a throwaway HOME: no account, no tokens. Rerun it when Codex
// updates:
//
//	MEWLA_TEST_CODEX_PASTE=1 [MEWLA_TEST_CODEX_PASTE_N=50] ./scripts/test-ghosttyvt.sh -run TestHostRealCodexPaste
func TestHostRealCodexPasteSubmitsOnce(t *testing.T) {
	if os.Getenv("MEWLA_TEST_CODEX_PASTE") != "1" {
		t.Skip("set MEWLA_TEST_CODEX_PASTE=1 to drive the installed Codex against a local stand-in provider")
	}
	n := 5
	if value, err := strconv.Atoi(os.Getenv("MEWLA_TEST_CODEX_PASTE_N")); err == nil && value > 0 {
		n = value
	}
	var mu sync.Mutex
	var requests []string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.HasSuffix(strings.TrimRight(r.URL.Path, "/"), "/responses") {
			_, _ = w.Write([]byte(`{"object":"list","data":[],"models":[]}`))
			return
		}
		var req struct {
			Input []struct {
				Role    string `json:"role"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"input"`
		}
		_ = json.Unmarshal(body, &req)
		last := ""
		for _, item := range req.Input {
			for _, content := range item.Content {
				if item.Role == "user" && content.Text != "" {
					last = content.Text
				}
			}
		}
		mu.Lock()
		requests = append(requests, last)
		id := len(requests)
		mu.Unlock()
		reply := fmt.Sprintf("stand-in reply %d", id)
		item := map[string]any{"type": "message", "id": fmt.Sprintf("msg_%d", id), "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": reply, "annotations": []any{}}}}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []map[string]any{
			{"type": "response.created", "response": map[string]any{"id": fmt.Sprintf("resp_%d", id), "status": "in_progress"}},
			{"type": "response.output_item.done", "output_index": 0, "item": item},
			{"type": "response.completed", "response": map[string]any{"id": fmt.Sprintf("resp_%d", id), "status": "completed", "output": []any{item},
				"usage": map[string]any{"input_tokens": 1, "input_tokens_details": map[string]any{"cached_tokens": 0}, "output_tokens": 1, "output_tokens_details": map[string]any{"reasoning_tokens": 0}, "total_tokens": 2}}},
		} {
			raw, _ := json.Marshal(event)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], raw)
		}
	}))
	defer provider.Close()

	home := t.TempDir()
	cwd := filepath.Join(home, "work")
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf("model = \"stand-in\"\nmodel_provider = \"standin\"\ncheck_for_update_on_startup = false\n"+
		"[model_providers.standin]\nname = \"standin\"\nbase_url = \"%s/v1\"\nwire_api = \"responses\"\nenv_key = \"STANDIN_KEY\"\n"+
		"[projects.%q]\ntrust_level = \"trusted\"\n", provider.URL, cwd)
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(home, ".zshrc"), nil, 0o600)
	for _, key := range []string{"MEWLA_AGENT_ID", "MEWLA_WORKER_ID", "MEWLA_WORKER_PROGRESS_CMD", "TMUX", "TMUX_PANE"} {
		t.Setenv(key, "")
	}
	env := map[string]string{"HOME": home, "ZDOTDIR": home, "CODEX_HOME": filepath.Join(home, ".codex"), "STANDIN_KEY": "k"}
	for key, value := range env {
		t.Setenv(key, value)
	}
	// Codex leaves an app-server daemon behind per CODEX_HOME: end everything
	// that runs with this throwaway HOME.
	t.Cleanup(func() { killProcessesWithHome(home) })

	h := newHostHarness(t)
	command := "codex --dangerously-bypass-approvals-and-sandbox"
	target, err := h.w.CreateSession("", CreateSessionOptions{Name: "codex-paste", Cwd: cwd, Command: command, Detached: true, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.w.KillSession(target) })
	waitUntil(t, 90*time.Second, "Codex's composer", func() bool {
		screen := hostScreen(h.w, target)
		if strings.Contains(screen, "Update available") && strings.Contains(screen, "Skip") {
			_ = h.w.sessions().sendKeys(target, "Down", "Down", "Enter")
		}
		return isWorkerInputReady(command, screen)
	})
	// A request carries the message when its text is the message: Codex's
	// own thread-title request quotes the first message inside its prompt.
	seen := func(payload string) int {
		mu.Lock()
		defer mu.Unlock()
		count := 0
		for _, text := range requests {
			if strings.TrimSpace(text) == strings.TrimSpace(payload) {
				count++
			}
		}
		return count
	}
	payloads := map[string]func(marker string) string{
		"one line":  func(m string) string { return "Please reply briefly " + m },
		"1 KB":      func(m string) string { return strings.Repeat("Lorem ipsum dolor sit amet. ", 36) + m },
		"3 KB":      func(m string) string { return strings.Repeat("0123456789 abcdefghi ", 143) + m },
		"100 KB":    func(m string) string { return strings.Repeat("abcdefghij klmnopqrst uvwxyz 0123456789. ", 2440) + m },
		"multiline": func(m string) string { return strings.Repeat("a line of a multi-line message\n", 50) + m },
		"CJK": func(m string) string {
			return strings.Repeat("请简短回答这个问题：延迟降下来了吗？", 30) + m
		},
		// #131's texts: each is drawn like a folder gate's options or matches
		// a gate or Codex's own placeholder ("Ask Codex to do anything"), and
		// each is sent unchanged every time.
		"numbered":  func(string) string { return "1. write tests\n2. run tests" },
		"gate text": func(string) string { return "1. Trust and continue\n2. Back to Agent Command Center" },
		"anything":  func(string) string { return "anything" },
		"Center":    func(string) string { return "Center" },
	}
	io := h.w.sessions().inputIO()
	adapter := sessionInputProviderForCommand(command)
	for _, class := range []string{"one line", "1 KB", "3 KB", "100 KB", "multiline", "CJK", "numbered", "gate text", "anything", "Center"} {
		var slowest time.Duration
		for i := 0; i < n; i++ {
			marker := fmt.Sprintf("MKR-%d-%d-END", len(class)*1000+i, time.Now().UnixNano())
			payload := payloads[class](marker)
			before := seen(payload)
			started := time.Now()
			if _, err := io.submitPaste(target, payload, adapter, nil); err != nil {
				t.Fatalf("%s #%d: %v", class, i, err)
			}
			slowest = max(slowest, time.Since(started))
			waitUntil(t, 5*time.Second, class+" reaching the provider", func() bool { return seen(payload) > before })
			waitUntil(t, 10*time.Second, "Codex's composer after the reply", func() bool {
				return isWorkerInputReady(command, hostScreen(h.w, target))
			})
			time.Sleep(200 * time.Millisecond)
			if got := seen(payload) - before; got != 1 {
				t.Fatalf("%s #%d reached the provider %d times", class, i, got)
			}
		}
		t.Logf("%s: %d sends, each once; slowest paste→Enter %v", class, n, slowest.Round(time.Millisecond))
	}
}

// killProcessesWithHome ends every process of this user whose environment
// has HOME=home.
func killProcessesWithHome(home string) {
	entries, _ := os.ReadDir("/proc")
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		environ, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "environ"))
		if err != nil {
			continue
		}
		for _, value := range strings.Split(string(environ), "\x00") {
			if value == "HOME="+home {
				if process, err := os.FindProcess(pid); err == nil {
					_ = process.Kill()
				}
				break
			}
		}
	}
}
