package computers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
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
	cmd.Stdin = bytes.NewReader(req.Stdin)
	stdout := &cappedBuffer{n: maxRunOutput / 2}
	stderr := &cappedBuffer{n: maxRunOutput / 2}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 5 * time.Second
	setRunProcessGroup(cmd)
	started := time.Now()
	log.Printf("computers: %s runs %s in %s", peer.Name, clipText(strings.Join(req.Argv, " "), 200), dir)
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
