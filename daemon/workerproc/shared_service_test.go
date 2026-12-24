//go:build linux || darwin

package workerproc

import (
	"os"
	"slices"
	"testing"
)

func TestASharedAgentServiceIsNoSessions(t *testing.T) {
	const unit = "mewla-worker-a-b.scope"
	argv := map[int][]string{
		10: {"/bin/codex", "app-server", "--listen", "unix:///state/codex-ctl-1.sock"},
		20: {"/home/u/.codex/packages/app-server-daemon/current/bin/codex", "app-server", "--listen", "unix://", "--managed-daemon"},
		30: {"/home/u/.codex/packages/app-server-daemon/current/bin/codex", "app-server", "daemon", "pid-update-loop"},
		40: {"/tmp/try/.codex/packages/app-server-daemon/current/bin/codex", "app-server", "--listen", "unix://"},
	}
	previous, packages := processArgs, codexPackages
	processArgs = func(pid int) []string { return argv[pid] }
	codexPackages = func() []string { return []string{"/home/u/.codex/packages/"} }
	t.Cleanup(func() { processArgs, codexPackages = previous, packages })
	records := map[int]Process{
		1:  {PID: 1},
		5:  {PID: 5, PPID: 1, Args: "zsh", ResourceID: unit},
		10: {PID: 10, PPID: 5, Args: "codex", ResourceID: unit},
		11: {PID: 11, PPID: 10, Args: "bash", ResourceID: unit},
		// One in a home of its own, which an agent tries out.
		40: {PID: 40, PPID: 1, Args: "codex", ResourceID: unit},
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
	if got := pids(Owned(records, Lease{ResourceID: unit})); !slices.Equal(got, []int{5, 10, 11, 40}) {
		t.Fatalf("a Session owns %v, want its own processes and not the computer's service", got)
	}
	if got := pids(SharedServices(records)); !slices.Equal(got, []int{20, 21, 30}) {
		t.Fatalf("shared services = %v", got)
	}
}

func TestOpenCodesServiceIsTheComputersUnlessItHasAHomeOfItsOwn(t *testing.T) {
	const unit = "mewla-worker-a-b.scope"
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	t.Setenv("XDG_STATE_HOME", "")
	argv := map[int][]string{
		10: {"/bin/opencode", "--session", "ses_x"},
		20: {"/h/.opencode/bin/opencode", "serve", "--service"},
		30: {"opencode", "serve", "--service"},
		40: {"opencode", "serve", "--port", "4096"},
	}
	args, environ := processArgs, processEnviron
	processArgs = func(pid int) []string { return argv[pid] }
	processEnviron = func(pid int) []string {
		if pid == 30 {
			return []string{"HOME=/tmp/trial"}
		}
		if pid == 20 { // a shell that says where the state is by default
			return []string{"HOME=" + home, "XDG_STATE_HOME=" + home + "/.local/state"}
		}
		return []string{"HOME=" + home}
	}
	t.Cleanup(func() { processArgs, processEnviron = args, environ })
	records := map[int]Process{1: {PID: 1}}
	for pid := range argv {
		records[pid] = Process{PID: pid, PPID: 1, Args: "opencode", ResourceID: unit}
	}
	records[21] = Process{PID: 21, PPID: 20, Args: "bash", ResourceID: unit}
	owned := Owned(records, Lease{ResourceID: unit})
	for pid, want := range map[int]bool{10: true, 20: false, 21: false, 30: true, 40: true} {
		if _, got := owned[pid]; got != want {
			t.Errorf("%v: the Session's %v, want %v", argv[pid], got, want)
		}
	}
}
