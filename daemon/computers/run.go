package computers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// Run is one command on another computer, without starting a Worker there:
// what ssh gave, under the same pairing. It runs as that computer's user
// (the person both computers belong to) in their home folder unless Dir says
// otherwise, and is stopped at its timeout.
type RunRequest struct {
	Argv    []string      `json:"argv"`
	Dir     string        `json:"dir,omitempty"`
	Stdin   []byte        `json:"stdin,omitempty"`
	Timeout time.Duration `json:"timeout,omitempty"`
}

type RunResult struct {
	ExitCode  int    `json:"exit_code"`
	Stdout    []byte `json:"stdout,omitempty"`
	Stderr    []byte `json:"stderr,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	TimedOut  bool   `json:"timed_out,omitempty"`
	// Ran is how long it ran there.
	Ran time.Duration `json:"ran"`
}

const (
	methodRun      = "command.run"
	defaultRunTime = 2 * time.Minute
	maxRunTime     = 30 * time.Minute
	// maxRunOutput keeps an answer inside one frame.
	maxRunOutput = 640 << 10
	// MaxRunStdin keeps the request inside one frame too.
	MaxRunStdin = 512 << 10
)

// cappedBuffer keeps the first n bytes and counts the rest.
type cappedBuffer struct {
	buf     bytes.Buffer
	n       int
	dropped bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	room := c.n - c.buf.Len()
	if room <= 0 {
		c.dropped = c.dropped || len(p) > 0
		return len(p), nil
	}
	if len(p) > room {
		c.buf.Write(p[:room])
		c.dropped = true
		return len(p), nil
	}
	c.buf.Write(p)
	return len(p), nil
}

func (m *Manager) serveRun(ctx context.Context, peer Peer, raw json.RawMessage) (any, error) {
	var req RunRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	if len(req.Argv) == 0 || strings.TrimSpace(req.Argv[0]) == "" {
		return nil, CodedError("invalid_request", "name a command")
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultRunTime
	}
	if timeout > maxRunTime {
		timeout = maxRunTime
	}
	dir := strings.TrimSpace(req.Dir)
	if dir == "" {
		dir, _ = os.UserHomeDir()
	} else {
		cleaned, err := cleanLocalPath(dir)
		if err != nil {
			return nil, CodedError("invalid_request", "%v", err)
		}
		dir = cleaned
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, req.Argv[0], req.Argv[1:]...)
	cmd.Dir = dir
	// Not this daemon's environment: only what a login shell needs, and the
	// mark that another computer runs it (review M2).
	cmd.Env = peerEnv(os.Environ(), peer)
	cmd.Stdin = bytes.NewReader(req.Stdin)
	stdout := &cappedBuffer{n: maxRunOutput / 2}
	stderr := &cappedBuffer{n: maxRunOutput / 2}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 5 * time.Second
	setRunProcessGroup(cmd)
	started := time.Now()
	// The program's name and the length of what it was given, never its
	// arguments: they can hold a token (review fix 9).
	logger.Info("computer runs a program here", applog.Computer(peer.Name), "program", filepath.Base(req.Argv[0]), "arg_bytes", len(strings.Join(req.Argv[1:], " ")), "dir", dir)
	err := cmd.Run()
	out := RunResult{Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes(), Truncated: stdout.dropped || stderr.dropped, Ran: time.Since(started)}
	var exit *exec.ExitError
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		out.TimedOut, out.ExitCode = true, -1
	case errors.As(err, &exit):
		out.ExitCode = exit.ExitCode()
	case err != nil:
		return nil, CodedError("run_failed", "%s: %v", runtime.GOOS, err)
	}
	return out, nil
}

// RunCommand runs a command on another computer.
func (m *Manager) RunCommand(ctx context.Context, computer string, req RunRequest) (RunResult, error) {
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultRunTime
	}
	ctx, cancel := context.WithTimeout(ctx, timeout+30*time.Second)
	defer cancel()
	var out RunResult
	if err := m.CallComputer(ctx, computer, methodRun, req, &out); err != nil {
		return RunResult{}, err
	}
	return out, nil
}

func clipText(value string, n int) string {
	if len(value) <= n {
		return value
	}
	return value[:n] + "…"
}

// peerEnvKeep are the variables a command another computer runs here keeps.
var peerEnvKeep = map[string]bool{
	"HOME": true, "USER": true, "LOGNAME": true, "SHELL": true, "PATH": true, "LANG": true, "LANGUAGE": true,
	"LC_ALL": true, "LC_CTYPE": true, "TZ": true, "TMPDIR": true, "TERM": true,
	// Windows
	"SYSTEMROOT": true, "SYSTEMDRIVE": true, "WINDIR": true, "COMSPEC": true, "PATHEXT": true, "USERPROFILE": true,
	"USERNAME": true, "HOMEDRIVE": true, "HOMEPATH": true, "APPDATA": true, "LOCALAPPDATA": true, "PROGRAMDATA": true,
	"PROGRAMFILES": true, "PROGRAMFILES(X86)": true, "TEMP": true, "TMP": true,
}

// PeerCallerEnv is the variable that marks what another computer runs here.
const PeerCallerEnv = "MEWLA_CALLER"

// PeerCaller is the mark's value for the computer named name.
func PeerCaller(name string) string { return "computer:" + name }

// peerEnv is env reduced to peerEnvKeep, plus the mark of the calling computer.
func peerEnv(env []string, peer Peer) []string {
	out := make([]string, 0, len(peerEnvKeep)+1)
	for _, entry := range env {
		name, _, ok := strings.Cut(entry, "=")
		if ok && peerEnvKeep[strings.ToUpper(name)] {
			out = append(out, entry)
		}
	}
	return append(out, PeerCallerEnv+"="+PeerCaller(peerNameOr(peer)))
}
