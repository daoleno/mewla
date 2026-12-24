//go:build linux || darwin

package agentupkeep

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"

	"github.com/daoleno/mewla/daemon/agentevents/codex"
	"github.com/daoleno/mewla/daemon/codexctl"
	"github.com/daoleno/mewla/daemon/ghosttyvt"
	"github.com/daoleno/mewla/daemon/shellquote"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/daoleno/mewla/daemon/workerproc"
)

// checkTimeout bounds one whole check. It takes about five seconds; a cold
// disk or a busy computer takes longer, and running out of it is no verdict
// about the version (errCheckLate).
const checkTimeout = 2 * time.Minute

const (
	// readyWait is how long the screen is waited for before the turn, and
	// settleWait how long one that shows the whole turn has to read as ready.
	readyWait  = 45 * time.Second
	settleWait = 10 * time.Second
)

// errCheckLate: the check did not finish in time, or could not run here. The
// version is not condemned; it is tried again another day.
var errCheckLate = errors.New("the check did not finish")

// inputReady is how Mewla reads an agent's screen; tests replace it.
var inputReady = watcher.InputReady

// A codexCheck starts one copy of Codex as Mewla starts a Worker's and has it
// do one turn, in a home of its own: it never sees the person's config,
// sign-in or databases (a newer Codex migrates those, and an older one may
// not read them afterwards), and its model is a stand-in on this computer.
type codexCheck struct {
	// Program is the codex to check; Dir a private folder to do it in.
	Program string
	Dir     string
	// PATH finds what Program needs (Node, for an npm install).
	PATH string
	// Mewla is this mewla's own binary, for the launch's server wait.
	Mewla string
}

// checkWord is what the turn's command prints; the stand-in model passes the
// turn only when it comes back. endWord is the message that ends the turn.
const (
	checkWord = "mewla-check-ok"
	endWord   = "mewla-check-end"
)

// Run returns the version that passed.
func (c codexCheck) Run(ctx context.Context) (string, error) {
	if !ghosttyvt.Available() {
		return "", fmt.Errorf("%w: this Mewla has no terminal engine", errCheckLate)
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	version, err := c.run(ctx)
	if err != nil && ctx.Err() != nil {
		return version, fmt.Errorf("%w: %v", errCheckLate, err)
	}
	return version, err
}

func (c codexCheck) run(ctx context.Context) (string, error) {
	home, cwd := filepath.Join(c.Dir, "home"), filepath.Join(c.Dir, "work")
	codexHome := filepath.Join(home, ".codex")
	for _, dir := range []string{codexHome, cwd, filepath.Join(c.Dir, "ctl"), filepath.Join(c.Dir, "tmp")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", fmt.Errorf("%w: %v", errCheckLate, err)
		}
	}
	model, err := newStandInModel()
	if err != nil {
		return "", fmt.Errorf("%w: %v", errCheckLate, err)
	}
	defer model.Close()
	config := fmt.Sprintf("model = \"stand-in\"\nmodel_provider = \"standin\"\n[model_providers.standin]\nname = \"standin\"\nbase_url = %q\nwire_api = \"responses\"\nenv_key = \"STANDIN_KEY\"\n[analytics]\nenabled = false\n", model.URL)
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(config), 0o600); err != nil {
		return "", fmt.Errorf("%w: %v", errCheckLate, err)
	}
	env := []string{
		"HOME=" + home, "ZDOTDIR=" + home, "CODEX_HOME=" + codexHome, "TMPDIR=" + filepath.Join(c.Dir, "tmp"),
		"PATH=" + c.PATH, "SHELL=/bin/sh", "TERM=xterm-256color", "LANG=C.UTF-8", "STANDIN_KEY=k",
	}
	// An app-server left by a crash would hold the folder.
	defer endProcessesOf(codexHome)

	version, err := codexVersion(ctx, c.Program, env)
	if err != nil {
		return "", err
	}
	if err := codexListsModels(ctx, c.Program, env); err != nil {
		return version, err
	}
	command, err := work.PrepareDelegatedCommand(work.WorkerProviderCodex, shellquote.Word(c.Program))
	if err != nil {
		return version, fmt.Errorf("%w: %v", errCheckLate, err)
	}
	command, err = work.PrepareDelegatedWorkspace(command, cwd, map[string]string{"HOME": home, "CODEX_HOME": codexHome})
	if err != nil {
		return version, fmt.Errorf("%w: %v", errCheckLate, err)
	}
	launch, err := codex.Adapter{ControlDir: filepath.Join(c.Dir, "ctl"), Mewla: c.Mewla}.PrepareLaunch(command)
	if err != nil || launch.Control == "" {
		return version, fmt.Errorf("%w: the launch was not wrapped: %v", errCheckLate, err)
	}
	defer func() {
		// Its socket may be outside Dir (platform.SocketPath).
		for _, path := range []string{launch.Control, codex.ControlLogPath(launch.Control), codex.ControlPidPath(launch.Control)} {
			_ = os.Remove(path)
		}
	}()
	screen, err := startScreen(launch.Command, cwd, env)
	if err != nil {
		return version, fmt.Errorf("%w: %v", errCheckLate, err)
	}
	defer screen.Close()
	started := time.Now()
	ends := func(err error) error {
		// Its launch waits this long for its server, and it ends without. A
		// server that has no such option is a verdict, one that is slow is not.
		if time.Since(started) >= codex.ServerWaitTimeout && c.serves(ctx, env) == nil {
			return fmt.Errorf("%w: its server did not come up in time: %w", errCheckLate, err)
		}
		return fmt.Errorf("%w\n%s", err, tailOf(codex.ControlLogPath(launch.Control)))
	}
	// Time alone is no verdict: a busy computer draws late. A screen that
	// Mewla cannot read is one that shows the whole turn and still does not
	// read as ready.
	ready, err := screen.waitFor(ctx, readyWait, func(text string) bool { return inputReady(command, text) })
	if err != nil {
		return version, ends(err)
	}
	if err := codexTurn(ctx, launch.Control, model); err != nil {
		return version, fmt.Errorf("%w\n%s", err, tailOf(codex.ControlLogPath(launch.Control)))
	}
	if ready {
		return version, nil
	}
	if shown, err := screen.waitFor(ctx, checkTimeout, func(text string) bool { return strings.Contains(text, endWord) }); err != nil {
		return version, err
	} else if !shown {
		return version, fmt.Errorf("%w: its screen does not show the turn", errCheckLate)
	}
	ready, err = screen.waitFor(ctx, settleWait, func(text string) bool { return inputReady(command, text) })
	if err == nil && !ready {
		err = fmt.Errorf("Mewla does not read its screen as ready:\n%s", screen.text())
	}
	return version, err
}

// serves asks for the option of Codex's server that Mewla's launch needs.
func (c codexCheck) serves(ctx context.Context, env []string) error {
	cmd := exec.CommandContext(ctx, c.Program, "app-server", "--listen", "stdio://", "--help")
	cmd.Env, cmd.WaitDelay = env, 2*time.Second
	err := cmd.Run()
	if noVerdict(err) {
		return nil
	}
	return err
}

func tailOf(path string) string {
	raw, _ := os.ReadFile(path)
	if len(raw) > 600 {
		raw = raw[len(raw)-600:]
	}
	return strings.TrimSpace(string(raw))
}

// codexListsModels: the list behind Mewla's pickers is there and not empty.
func codexListsModels(ctx context.Context, program string, env []string) error {
	cmd := exec.CommandContext(ctx, program, "debug", "models", "--bundled")
	cmd.Env, cmd.WaitDelay = env, 2*time.Second
	out, err := cmd.Output()
	if err != nil {
		if noVerdict(err) {
			err = fmt.Errorf("%w: %w", errCheckLate, err)
		}
		return fmt.Errorf("it does not list its models: %w", err)
	}
	var list struct {
		Models []struct {
			Slug string `json:"slug"`
		} `json:"models"`
	}
	if err := json.Unmarshal(out, &list); err != nil || len(list.Models) == 0 || list.Models[0].Slug == "" {
		return errors.New("its model list does not read as before")
	}
	return nil
}

// codexTurn sends one message the way Mewla does and waits for the turn to
// end with its command having run.
func codexTurn(ctx context.Context, socket string, model *standInModel) error {
	var client *codexctl.Client
	for client == nil {
		var err error
		client, err = codexctl.Open(ctx, socket, codexctl.DialOptions{})
		// Not there yet: until the whole check is late.
		if errors.Is(err, codexctl.ErrConnect) && pause(ctx, 250*time.Millisecond) == nil {
			continue
		}
		if err != nil {
			return fmt.Errorf("its control connection does not answer: %w", err)
		}
	}
	defer client.Close()
	var thread string
	for thread == "" {
		ids, err := client.LoadedThreadIDs(ctx)
		if err != nil {
			return fmt.Errorf("its thread list does not read: %w", err)
		}
		if len(ids) > 0 {
			thread = ids[0]
			break
		}
		if err := pause(ctx, 100*time.Millisecond); err != nil {
			return errors.New("it started no thread")
		}
	}
	if _, err := client.StartTurn(ctx, thread, "mewla-check", "Check", nil); err != nil {
		return fmt.Errorf("it takes no message: %w", err)
	}
	for {
		answered, ran := model.state()
		if answered {
			if !ran {
				return errors.New("the turn's command did not run")
			}
			// The turn is over for Mewla once the server says so.
			status, err := client.ReadStatus(ctx, thread, "")
			if err == nil && status.Thread != nil && status.Thread.State == "idle" {
				return nil
			}
		}
		if err := pause(ctx, 100*time.Millisecond); err != nil {
			if answered {
				return errors.New("the turn does not end")
			}
			return errors.New("the turn did not reach its model")
		}
	}
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// screenProgram is a program in a terminal of its own, read as a Session's is.
type screenProgram struct {
	cmd  *exec.Cmd
	pty  *os.File
	term *ghosttyvt.Terminal
	done chan struct{}
}

func startScreen(command, dir string, env []string) (*screenProgram, error) {
	const cols, rows = 100, 36
	term, err := ghosttyvt.New(ghosttyvt.Options{Cols: cols, Rows: rows})
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Dir, cmd.Env = dir, env
	file, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		term.Close()
		return nil, err
	}
	s := &screenProgram{cmd: cmd, pty: file, term: term, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		buf := make([]byte, 32<<10)
		for {
			n, err := file.Read(buf)
			if n > 0 {
				if out := term.Write(buf[:n]); len(out.Reply) > 0 {
					_, _ = file.Write(out.Reply)
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return s, nil
}

func (s *screenProgram) text() string {
	text, _ := s.term.Capture(ghosttyvt.CaptureOptions{Scope: ghosttyvt.ScopeScreen, Trim: true})
	return text
}

// waitFor reports whether the screen comes to look like what is wanted within
// limit. It is an error when the program ends.
func (s *screenProgram) waitFor(ctx context.Context, limit time.Duration, wanted func(text string) bool) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		if wanted(s.text()) {
			return true, nil
		}
		select {
		case <-s.done:
			return false, fmt.Errorf("it ends at start:\n%s", s.text())
		default:
		}
		if pause(ctx, 150*time.Millisecond) != nil {
			return false, nil
		}
	}
}

func (s *screenProgram) Close() {
	// pty.Start made it a session leader: its group is its own pid.
	_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
	_ = s.cmd.Wait()
	_ = s.pty.Close()
	<-s.done
	s.term.Close()
}

// endProcessesOf ends what still runs with a check's CODEX_HOME.
func endProcessesOf(codexHome string) {
	records, err := workerproc.Processes(true)
	if err != nil {
		return
	}
	for pid, p := range records {
		if p.UID != 0 && p.UID != os.Getuid() {
			continue
		}
		if pid != os.Getpid() && slices.Contains(workerproc.Environ(pid), "CODEX_HOME="+codexHome) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

// standInModel is a Responses API on this computer that runs one command and
// then ends the turn.
type standInModel struct {
	URL    string
	server *http.Server

	mu       sync.Mutex
	requests int
	answered bool
	ran      bool
}

func newStandInModel() (*standInModel, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	m := &standInModel{URL: "http://" + listener.Addr().String() + "/v1"}
	m.server = &http.Server{Handler: http.HandlerFunc(m.serve), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = m.server.Serve(listener) }()
	return m, nil
}

func (m *standInModel) Close() { _ = m.server.Close() }

func (m *standInModel) state() (answered, ran bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.answered, m.ran
}

func (m *standInModel) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !strings.HasSuffix(strings.TrimRight(r.URL.Path, "/"), "/responses") {
		http.NotFound(w, r)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	var request struct {
		Input []json.RawMessage `json:"input"`
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	_ = json.Unmarshal(body, &request)
	last := ""
	if n := len(request.Input); n > 0 {
		last = string(request.Input[n-1])
	}
	hasTool := false
	for _, tool := range request.Tools {
		hasTool = hasTool || tool.Name == "exec_command"
	}
	m.mu.Lock()
	m.requests++
	id := m.requests
	item := map[string]any{"type": "message", "id": fmt.Sprintf("msg_%d", id), "role": "assistant", "status": "completed",
		"content": []any{map[string]any{"type": "output_text", "text": endWord, "annotations": []any{}}}}
	switch {
	case strings.Contains(last, `"function_call_output"`):
		m.ran, m.answered = strings.Contains(last, checkWord), true
	case hasTool:
		// The word is put together by the shell, so that only a command that
		// ran has it in its output.
		arguments, _ := json.Marshal(map[string]string{"cmd": "printf '%s-%s-%s\\n' mewla check ok"})
		item = map[string]any{"type": "function_call", "id": fmt.Sprintf("fc_%d", id), "call_id": fmt.Sprintf("call_%d", id), "name": "exec_command", "arguments": string(arguments)}
	}
	m.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	response := map[string]any{"id": fmt.Sprintf("resp_%d", id)}
	for _, event := range []map[string]any{
		{"type": "response.created", "response": response},
		{"type": "response.output_item.done", "output_index": 0, "item": item},
		{"type": "response.completed", "response": map[string]any{"id": response["id"], "status": "completed", "output": []any{item},
			"usage": map[string]any{"input_tokens": 1, "input_tokens_details": map[string]any{"cached_tokens": 0}, "output_tokens": 1, "output_tokens_details": map[string]any{"reasoning_tokens": 0}, "total_tokens": 2}}},
	} {
		raw, _ := json.Marshal(event)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], raw)
	}
}
