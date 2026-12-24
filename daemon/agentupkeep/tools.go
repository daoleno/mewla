package agentupkeep

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// personEnv is the environment an agent's own updater runs with: the
// person's, with their PATH and dirs first on it, and nothing of Mewla's (a
// Codex background service started from it keeps this environment).
func personEnv(path string, dirs ...string) []string {
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if name == "PATH" || strings.HasPrefix(name, "MEWLA_") || strings.HasPrefix(name, "TMUX") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "PATH="+joinPath(append(dirs, filepath.SplitList(path)...)...))
}

func joinPath(dirs ...string) string {
	var list []string
	for _, dir := range dirs {
		if dir != "" && !slices.Contains(list, dir) {
			list = append(list, dir)
		}
	}
	return strings.Join(list, string(os.PathListSeparator))
}

func lookIn(path, name string) (string, error) {
	for _, dir := range filepath.SplitList(path) {
		if found, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return found, nil
		}
	}
	return "", fmt.Errorf("%s: %w", name, exec.ErrNotFound)
}

// tool runs one command of an updater, away from any project folder (package
// managers read a project's own config), and returns what it printed.
func tool(ctx context.Context, timeout time.Duration, env []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = "/", env, 5*time.Second
	ownGroup(cmd)
	// To files, not pipes: an install goes on when this daemon ends under it
	// (outliving), and a pipe nobody reads would end it at its next word.
	var stdout, stderr output
	defer stdout.close()
	defer stderr.close()
	err := errors.Join(stdout.open(), stderr.open())
	if err != nil {
		return "", err
	}
	cmd.Stdout, cmd.Stderr = stdout.file, stderr.file
	if lock, ok := ctx.Value(installLockKey{}).(*os.File); ok {
		cmd.ExtraFiles = []*os.File{lock}
	}
	err = cmd.Run()
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		words := strings.TrimSpace(stderr.String())
		if words == "" {
			words = strings.TrimSpace(stdout.String())
		}
		return stdout.String(), &toolError{command: filepath.Base(name) + " " + strings.Join(args, " "), err: err, words: lastWords(words)}
	}
	return stdout.String(), nil
}

type installLockKey struct{}

// outliving is the context an install runs under: the end of this daemon does
// not end it, and it holds lock until it ends, so that the next daemon knows.
func outliving(ctx context.Context, lock *os.File) context.Context {
	ctx = context.WithoutCancel(ctx)
	if lock != nil {
		ctx = context.WithValue(ctx, installLockKey{}, lock)
	}
	return ctx
}

// output is what a command prints, in a file without a name.
type output struct{ file *os.File }

func (o *output) open() (err error) {
	if o.file, err = os.CreateTemp("", "mewla-agent-out-"); err == nil {
		removeOpen(o.file)
	}
	return err
}

func (o *output) String() string {
	const limit = 1 << 20
	if o.file == nil {
		return ""
	}
	info, err := o.file.Stat()
	if err != nil {
		return ""
	}
	raw, _ := io.ReadAll(io.NewSectionReader(o.file, max(0, info.Size()-limit), limit))
	return string(raw)
}

func (o *output) close() {
	if o.file != nil {
		_ = o.file.Close()
		_ = os.Remove(o.file.Name())
	}
}

func lastWords(text string) string {
	if len(text) > 400 {
		text = "…" + text[len(text)-400:]
	}
	return strings.ToValidUTF8(text, "")
}

var httpClient = &http.Client{Timeout: 60 * time.Second}

func fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err == nil && int64(len(body)) > limit {
		err = errors.New(url + ": too large")
	}
	return body, err
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
