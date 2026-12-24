//go:build linux || darwin

package workerproc

import (
	"path/filepath"
	"slices"
	"strings"
)

// Codex keeps one background service per computer: an app-server every plain
// `codex` attaches to, and the updater that keeps it current. The first plain
// `codex` starts both, so they carry the environment (and on Linux the unit)
// of whichever Session that ran in, and were ended with it: other terminals
// lost their Codex, and without its updater the service stayed on its version
// for weeks (12-05 to 12-24: 0.174.0, whose model list ends before GPT-6.3).
// They belong to the computer, never to a Session.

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

// processArgs reads a process's argument vector; tests replace it.
var processArgs = Args

func isSharedService(p Process) bool {
	name, _, _ := strings.Cut(p.Args, " ")
	return filepath.Base(name) == "codex" && sharedServiceArgs(processArgs(p.PID))
}

// SharedServices returns the computer's shared agent services in records and
// everything they run.
func SharedServices(records map[int]Process) map[int]Process {
	found := map[int]Process{}
	for pid, p := range records {
		if isSharedService(p) {
			found[pid] = p
		}
	}
	return withDescendants(records, found)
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
