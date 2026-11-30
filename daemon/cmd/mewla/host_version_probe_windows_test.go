package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/doctor"
	"github.com/daoleno/mewla/daemon/work"
)

// The disposable Windows runner executes real PowerShell launchers. Cursor's
// script stands in for an installed cursor-agent wrapper. A launch is counted
// when doctor asks to run an agent, not when its script gets to run a line: a
// cold powershell.exe on a fresh runner can outlast doctor's probe budget and
// be killed first, which hid a launch (CI flaked on exactly that).
func TestBrainRefreshDoesNotLaunchUnusedWindowsAgents(t *testing.T) {
	t.Run("ready launchers", func(t *testing.T) {
		checkWindowsAgentLaunches(t, 0, "")
	})
	// A launcher slower than the budget, like a real agent's first start after
	// boot or install: Codex is found and usable, its version late, and asked
	// again at the next use instead of being settled or called unsupported.
	t.Run("launchers slower than the probe budget", func(t *testing.T) {
		checkWindowsAgentLaunches(t, 500*time.Millisecond, "Start-Sleep -Seconds 5\n")
	})
}

func checkWindowsAgentLaunches(t *testing.T, budget time.Duration, slowStart string) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "executors.toml")
	config := "[[executors]]\nname = 'cursor-alias'\ncommand = 'cursor-agent'\nkind = 'cursor'\n"
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	script := "$ErrorActionPreference = 'Stop'\n" + slowStart + `if ($args[0] -eq '--version') { '2.1.0'; exit 0 }
exit 1
`
	paths := map[string]string{}
	for name, file := range map[string]string{"codex": "codex.ps1", "cursor-agent": "cursor-agent.ps1"} {
		path := filepath.Join(dir, file)
		if err := os.WriteFile(path, []byte(script), 0600); err != nil {
			t.Fatal(err)
		}
		paths[name] = path
	}
	look := func(name string) (string, error) {
		if path := paths[name]; path != "" {
			return path, nil
		}
		return "", exec.ErrNotFound
	}
	var mu sync.Mutex
	launches := map[string]int{}
	counts := func() map[string]int {
		mu.Lock()
		defer mu.Unlock()
		out := make(map[string]int, len(launches))
		for agent, n := range launches {
			out[agent] = n
		}
		return out
	}
	run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		agent := "cursor"
		if name == paths["codex"] {
			agent = "codex"
		}
		mu.Lock()
		launches[agent]++
		mu.Unlock()
		cmd := exec.CommandContext(ctx, "powershell.exe", append([]string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", name}, args...)...)
		return cmd.CombinedOutput()
	}
	now := time.Unix(1000, 0)
	options := doctor.Options{ExecutorsPath: configPath, LookPath: look, RunCommand: run, ProbeTimeout: budget}
	var last doctor.ExecutorCheck
	probe, unsupported := newHostProbes(func(id string) doctor.ExecutorsCheck {
		options.ExecutorID = id
		check := doctor.CheckExecutors(options)
		for _, item := range check.Items {
			if item.ID == id {
				last = item
			}
		}
		return check
	}, func() time.Time { return now })
	brain.SetHostActiveProbe(probe)
	brain.SetHostUnsupportedProbe(unsupported)
	t.Cleanup(func() {
		brain.SetHostActiveProbe(nil)
		brain.SetHostUnsupportedProbe(nil)
	})
	restoreLook := brain.SetHostLookPath(look)
	t.Cleanup(restoreLook)
	store, err := brain.NewStore(filepath.Join(dir, "brain"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	execs, err := work.LoadExecutors(configPath)
	if err != nil {
		t.Fatal(err)
	}
	service := brain.NewService(store, nil, execs)
	refresh := func() {
		t.Helper()
		if _, err := service.ProjectionSnapshot(); err != nil {
			t.Fatal(err)
		}
	}
	for _, advance := range []time.Duration{0, 31 * time.Second, 31 * time.Second, 16 * time.Minute} {
		now = now.Add(advance)
		refresh()
	}
	if got := counts(); len(got) != 0 {
		t.Fatalf("Brain refresh launched agents: %v", got)
	}
	// Codex is the deliberate host. Its scoped probe must not launch Cursor.
	probe("codex")
	refresh()
	if got := counts(); got["codex"] == 0 || got["cursor"] != 0 {
		t.Fatalf("selected host probe = %v", got)
	}
	if !last.Usable || unsupported("codex") != "" {
		t.Fatalf("an installed Codex is not usable: %+v, unsupported %q", last, unsupported("codex"))
	}
	if slowStart != "" && !last.VersionLate {
		t.Fatalf("a launcher slower than the budget was not late: %+v", last)
	}
	late := last.VersionLate
	before := counts()["codex"]
	now = now.Add(hostVersionProbeTTL + time.Second)
	probe("codex")
	refresh()
	// A version that answered settles; a late one (a cold launcher, also on a
	// fresh runner) is asked again.
	if got := counts(); (got["codex"] != before) != late || got["cursor"] != 0 {
		t.Fatalf("after the short TTL (late %v, %d Codex launches before): %v", late, before, got)
	}
	// Past the settled TTL the probe asks again, still only for Codex (doctor
	// keeps a build's version, so Codex itself need not start again).
	now = now.Add(hostVersionSettledTTL)
	probe("codex")
	if got := counts(); got["cursor"] != 0 {
		t.Fatalf("selected host settled refresh launched Cursor: %v", got)
	}
	t.Logf("Windows PowerShell launches: Brain refresh 0; after selected Codex %v", counts())
}
