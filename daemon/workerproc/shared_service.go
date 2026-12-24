//go:build linux || darwin

package workerproc

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/daoleno/mewla/daemon/providerpaths"
)

// Codex keeps one background service per computer: an app-server every plain
// `codex` attaches to, and the updater that keeps it current. The first plain
// `codex` starts both, so they carry the environment (and on Linux the unit)
// of whichever Session that ran in, and were ended with it: other terminals
// lost their Codex, and without its updater the service stayed on its version
// for weeks (12-05 to 12-24: 0.174.0, whose model list ends before GPT-6.3).
// They belong to the computer, never to a Session. A Codex with a home of its
// own (an agent trying one out) is the Session's like anything else it starts.
//
// OpenCode keeps every session in one such service: ended with the Session it
// was started in, it cancelled the command of each turn in the others.

// sharedServiceArgs reports whether an argument vector is Codex's background
// service or its updater. The app-servers Mewla starts for its Sessions listen
// on a socket of their own (unix:///path); the service on Codex's (unix://).
func sharedServiceArgs(args []string) bool {
	if len(args) < 3 || filepath.Base(args[0]) != "codex" || args[1] != "app-server" {
		return false
	}
	if args[2] == "daemon" {
		return slices.Contains(args[3:], "pid-update-loop")
	}
	for i, arg := range args[2:] {
		if arg == "--listen=unix://" || (arg == "--listen" && i+3 < len(args) && args[i+3] == "unix://") {
			return true
		}
	}
	return false
}

// codexPackages is where the person's own Codex keeps the service's program,
// as written and with its symlinks resolved; tests replace it.
var codexPackages = func() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	dir := providerpaths.CodexHome(home)
	dirs := []string{filepath.Join(dir, "packages") + "/"}
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != dir {
		dirs = append(dirs, filepath.Join(real, "packages")+"/")
	}
	return dirs
}

// processArgs reads a process's argument vector; tests replace it.
var processArgs = Args

// processEnviron reads a process's environment; tests replace it.
var processEnviron = Environ

// personsOpenCode reports whether an environment is one that finds the
// person's own OpenCode service, not one of a home made for a trial.
func personsOpenCode(environ []string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	noted := func(home, state string) string {
		if state == "" {
			state = filepath.Join(home, ".local", "state")
		}
		return filepath.Clean(state)
	}
	var theirHome, theirState string
	for _, entry := range environ {
		switch name, value, _ := strings.Cut(entry, "="); name {
		case "HOME":
			theirHome = value
		case "XDG_STATE_HOME":
			theirState = value
		}
	}
	return theirHome != "" && noted(theirHome, theirState) == noted(home, os.Getenv("XDG_STATE_HOME"))
}

func isSharedService(p Process) bool {
	name, _, _ := strings.Cut(p.Args, " ")
	switch filepath.Base(name) {
	case "codex":
	case "opencode":
		args := processArgs(p.PID)
		return len(args) > 2 && args[1] == "serve" && slices.Contains(args[2:], "--service") && personsOpenCode(processEnviron(p.PID))
	default:
		return false
	}
	args := processArgs(p.PID)
	return sharedServiceArgs(args) && slices.ContainsFunc(codexPackages(), func(dir string) bool { return strings.HasPrefix(args[0], dir) })
}

// SharedServices returns the computer's shared agent services in records and
// everything they run.
func SharedServices(records map[int]Process) map[int]Process {
	return withDescendants(records, SharedServiceRoots(records))
}

// SharedServiceRoots returns those services alone.
func SharedServiceRoots(records map[int]Process) map[int]Process {
	found := map[int]Process{}
	for pid, p := range records {
		if isSharedService(p) {
			found[pid] = p
		}
	}
	return found
}

func withDescendants(records, found map[int]Process) map[int]Process {
	if len(found) == 0 {
		return found
	}
	for changed := true; changed; {
		changed = false
		for pid, p := range records {
			if _, ok := found[pid]; ok {
				continue
			}
			if _, ok := found[p.PPID]; ok {
				found[pid] = p
				changed = true
			}
		}
	}
	return found
}

// withoutSharedServices takes the shared services, and what they run, out of
// what a Session owns.
func withoutSharedServices(records, owned map[int]Process) map[int]Process {
	services := map[int]Process{}
	for pid, p := range owned {
		if isSharedService(p) {
			services[pid] = p
		}
	}
	for pid := range withDescendants(records, services) {
		delete(owned, pid)
	}
	return owned
}
