//go:build linux || darwin

package workerproc

import (
	"slices"
	"testing"
)

func TestASharedAgentServiceIsNoSessions(t *testing.T) {
	const unit = "mewla-worker-a-b.scope"
	argv := map[int][]string{
		10: {"/bin/codex", "app-server", "--listen", "unix:///state/codex-ctl-1.sock"},
		20: {"/home/u/.codex/packages/app-server-daemon/current/bin/codex", "app-server", "--listen", "unix://", "--managed-daemon"},
		30: {"/home/u/.codex/packages/app-server-daemon/current/bin/codex", "app-server", "daemon", "pid-update-loop"},
	}
	previous := processArgs
	processArgs = func(pid int) []string { return argv[pid] }
	t.Cleanup(func() { processArgs = previous })
	records := map[int]Process{
		1:  {PID: 1},
		5:  {PID: 5, PPID: 1, Args: "zsh", ResourceID: unit},
		10: {PID: 10, PPID: 5, Args: "codex", ResourceID: unit},
		11: {PID: 11, PPID: 10, Args: "bash", ResourceID: unit},
		// The service and its updater, detached, with the marker of the
		// Session that started them, and a tool the service runs.
		20: {PID: 20, PPID: 30, Args: "codex", ResourceID: unit},
		21: {PID: 21, PPID: 20, Args: "bash", ResourceID: unit},
		30: {PID: 30, PPID: 1, Args: "/home/u/.codex/packages/app-server-daemon/current/bin/codex app-server", ResourceID: unit},
	}
	pids := func(found map[int]Process) []int {
		var out []int
		for pid := range found {
			out = append(out, pid)
		}
		slices.Sort(out)
		return out
	}
	if got := pids(Owned(records, Lease{ResourceID: unit})); !slices.Equal(got, []int{5, 10, 11}) {
		t.Fatalf("a Session owns %v, want its own processes and not the computer's service", got)
	}
	if got := pids(SharedServices(records)); !slices.Equal(got, []int{20, 21, 30}) {
		t.Fatalf("shared services = %v", got)
	}
}
