//go:build !windows

package hostdeps

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// A daemon started by a service manager (a systemd user unit, a desktop
// entry, launchd) runs with that manager's PATH, not the one the person's
// shell builds from its startup files. An agent installed by npm with a user
// prefix, nvm, fnm, volta, bun, pnpm or mise is on the shell's PATH only, so
// Mewla said "claude is not installed" for Brain while a Worker spawned on it
// sat silently: its Session's /bin/sh could not find it either. The daemon
// now adds the directories the person's login shell puts on PATH, and the
// usual per-user Node install directories, after its own.

const (
	loginPathTTL     = 10 * time.Minute
	loginPathTimeout = 5 * time.Second
	loginPathMarker  = "__MEWLA_LOGIN_PATH__"
	loginEnvMarker   = "__MEWLA_LOGIN_ENV__"
)

// loginEnvNames are what a person switches an agent's own updates off with, in
// their shell's profile. Nothing else of their environment is read.
var loginEnvNames = []string{
	"GROK_DISABLE_AUTOUPDATER", "OPENCODE_DISABLE_AUTOUPDATE", "PI_SELF_UPDATE_COMMAND",
	"AGY_CLI_DISABLE_AUTO_UPDATE", "DISABLE_AUTOUPDATER", "DISABLE_UPDATES",
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "CLAUDE_CODE_PACKAGE_MANAGER_AUTO_UPDATE",
	"CLAUDE_CONFIG_DIR", "XDG_DATA_HOME", "HOMEBREW_NO_AUTO_UPDATE", "HOMEBREW_NO_INSTALL_FROM_API", "HOMEBREW_CASK_OPTS",
}

var (
	loginPathMu      sync.Mutex
	loginPathAt      time.Time
	loginPathDirs    []string
	loginEnv         map[string]string
	loginPathRunning bool
	// loginShellProbe reads the PATH a login shell sets up; tests replace it
	// (loginProbeSet), and under go test only a replaced one runs.
	loginShellProbe = probeLoginShellPath
	loginProbeSet   bool
)

// SetLoginShellProbe replaces how the login shell's PATH is read and returns
// what puts it back. A nil probe reads nothing.
func SetLoginShellProbe(probe func(shell, home string) ([]string, error)) func() {
	loginPathMu.Lock()
	defer loginPathMu.Unlock()
	previous := loginShellProbe
	if probe == nil {
		probe = func(string, string) ([]string, error) { return nil, nil }
	}
	previousSet := loginProbeSet
	loginShellProbe, loginProbeSet = func(shell, home string) ([]string, map[string]string, error) {
		dirs, err := probe(shell, home)
		return dirs, nil, err
	}, true
	loginPathAt, loginPathDirs, loginEnv = time.Time{}, nil, nil
	return func() {
		loginPathMu.Lock()
		defer loginPathMu.Unlock()
		loginShellProbe, loginProbeSet = previous, previousSet
		loginPathAt, loginPathDirs, loginEnv = time.Time{}, nil, nil
	}
}

// LoginShellEnv is what the person's login shell sets name, one of
// loginEnvNames, to. It is read together with its PATH.
func LoginShellEnv(name string) string {
	LoginShellPathDirs()
	loginPathMu.Lock()
	defer loginPathMu.Unlock()
	return loginEnv[name]
}

// LoginSettingsKnown reports whether all update preferences were read. A
// stale PATH is useful for a launch, but cannot authorize an install.
func LoginSettingsKnown() bool {
	LoginShellPathDirs()
	loginPathMu.Lock()
	defer loginPathMu.Unlock()
	if testing.Testing() && !loginProbeSet {
		return true // tests supply the environment directly
	}
	return !loginPathRunning && loginEnv != nil
}

// LoginShellPathDirs is the PATH the person's login shell sets up, read at
// most every ten minutes: the first call waits for it (bounded), later
// refreshes happen in the background. Under go test nothing is read unless a
// test installed a probe.
func LoginShellPathDirs() []string {
	loginPathMu.Lock()
	probe := loginShellProbe
	if testing.Testing() && !loginProbeSet {
		loginPathMu.Unlock()
		return nil
	}
	fresh := !loginPathAt.IsZero() && time.Since(loginPathAt) < loginPathTTL
	first := loginPathAt.IsZero()
	dirs := append([]string(nil), loginPathDirs...)
	if fresh || loginPathRunning {
		loginPathMu.Unlock()
		return dirs
	}
	loginPathRunning = true
	loginPathMu.Unlock()
	read := func() []string {
		home, _ := os.UserHomeDir()
		found, env, err := probe(userShell(), home)
		loginPathMu.Lock()
		defer loginPathMu.Unlock()
		loginPathRunning = false
		loginPathAt = time.Now()
		loginEnv = nil
		if found != nil && err == nil {
			loginPathDirs = found
			if len(env) == len(loginEnvNames) {
				loginEnv = env
			}
		}
		return append([]string(nil), loginPathDirs...)
	}
	if first {
		return read()
	}
	go read()
	return dirs
}

// userShell is the person's login shell: $SHELL, else their /etc/passwd entry.
func userShell() string {
	if shell := strings.TrimSpace(os.Getenv("SHELL")); shell != "" {
		return shell
	}
	raw, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return ""
	}
	uid := strconv.Itoa(os.Getuid())
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), ":")
		if len(fields) >= 7 && fields[2] == uid {
			return fields[6]
		}
	}
	return ""
}

// probeLoginShellPath runs the shell as an interactive login shell (that is
// where nvm and friends add themselves) with no terminal and no input (a
// session of its own, so not even the daemon's), and
// reads the PATH it ends up with, and loginEnvNames. A shell that hangs or fails reads nothing.
func probeLoginShellPath(shell, home string) ([]string, map[string]string, error) {
	shell = strings.TrimSpace(shell)
	if shell == "" || !filepath.IsAbs(shell) {
		return nil, nil, nil
	}
	base := filepath.Base(shell)
	script := `printf '\n` + loginPathMarker + `%s\n' "$PATH"`
	// Asked of a plain sh that it starts, which has what the shell exports.
	names := `; /bin/sh -c '`
	for _, name := range loginEnvNames {
		names += `printf "\n` + loginEnvMarker + name + `=%s\n" "$` + name + `"; `
	}
	names += `'`
	script += names
	args := []string{"-l", "-i", "-c", script}
	switch base {
	case "fish":
		script = `printf '\n` + loginPathMarker + `%s\n' (string join : $PATH)` + names
		args = []string{"-l", "-i", "-c", script}
	case "sh", "dash", "ash", "busybox":
		// Not interactive: sh -i -c still reads only $ENV.
		args = []string{"-l", "-c", script}
	case "nu", "elvish", "xonsh", "pwsh":
		return nil, nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), loginPathTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, args...)
	cmd.Dir = home
	cmd.Stdin = nil
	cmd.Env = append(os.Environ(), "TERM=dumb", "MEWLA_LOGIN_PATH_PROBE=1")
	// A session of its own: no controlling terminal. A daemon started in a
	// terminal (mewla-dev in tmux) made the probe a background job there, and
	// an interactive zsh stopped on it (SIGTTOU) until loginPathTimeout killed
	// it, on every start (5.0 s of each restart, 12-11). The kill below still
	// reaches the whole group: a session leader's group is its own pid.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	var dirs []string
	env := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if set, found := strings.CutPrefix(line, loginEnvMarker); found {
			name, value, ok := strings.Cut(set, "=")
			if ok && slices.Contains(loginEnvNames, name) {
				env[name] = strings.TrimSpace(value)
			}
		}
		if index := strings.Index(line, loginPathMarker); index >= 0 {
			dirs = nil
			for _, dir := range filepath.SplitList(strings.TrimSpace(line[index+len(loginPathMarker):])) {
				if filepath.IsAbs(dir) {
					dirs = append(dirs, filepath.Clean(dir))
				}
			}
		}
	}
	if dirs == nil || err != nil {
		return nil, nil, err
	}
	return dirs, env, nil
}

// nodeInstallDirs are the per-user directories Node version managers and
// package managers install agent CLIs into, newest Node version first, for a
// computer whose shell startup files Mewla cannot read.
func nodeInstallDirs(home string) []string {
	if home == "" {
		return nil
	}
	dirs := []string{
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".npm-packages", "bin"),
		filepath.Join(home, ".bun", "bin"),
		filepath.Join(home, ".volta", "bin"),
		filepath.Join(home, ".local", "share", "pnpm"),
		filepath.Join(home, ".yarn", "bin"),
		filepath.Join(home, ".local", "share", "mise", "shims"),
		filepath.Join(home, ".asdf", "shims"),
	}
	for _, pattern := range []string{
		filepath.Join(home, ".nvm", "versions", "node", "*", "bin"),
		filepath.Join(home, ".local", "share", "fnm", "node-versions", "*", "installation", "bin"),
		filepath.Join(home, ".fnm", "node-versions", "*", "installation", "bin"),
		filepath.Join(home, ".local", "share", "mise", "installs", "node", "*", "bin"),
	} {
		matches, _ := filepath.Glob(pattern)
		sort.Sort(sort.Reverse(sort.StringSlice(matches)))
		dirs = append(dirs, matches...)
	}
	return dirs
}
