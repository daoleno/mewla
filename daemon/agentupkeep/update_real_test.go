//go:build ghosttyvt && cgo && (linux || darwin)

package agentupkeep

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/diag"
	"github.com/daoleno/mewla/daemon/workerproc"
)

const oldCodex = "0.177.4"

// TestRealCodexIsUpdatedItsOwnWay installs an old Codex in a throwaway home
// and has the keeper look after it: the real installers, the real releases,
// Codex's real background service. No account, no tokens. One way per run:
//
//	MEWLA_TEST_AGENT_UPDATE=npm|installer|bun|pnpm|homebrew go test -tags ghosttyvt ./agentupkeep -run TestRealCodexIsUpdated
//
// homebrew also needs MEWLA_TEST_BREW, a Homebrew prefix of its own that this
// test may change.
func TestRealCodexIsUpdatedItsOwnWay(t *testing.T) {
	way := os.Getenv("MEWLA_TEST_AGENT_UPDATE")
	if way == "" {
		t.Skip("set MEWLA_TEST_AGENT_UPDATE to a way of installing Codex")
	}
	// Short: Codex's control socket under it must fit a Unix socket's name.
	home, err := os.MkdirTemp("", "u-")
	if err == nil {
		home, err = filepath.EvalSymlinks(home)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	codexHome := filepath.Join(home, ".codex")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	var tools []string
	for _, name := range []string{"node", way} {
		if path, err := exec.LookPath(name); err == nil {
			tools = append(tools, filepath.Dir(path))
		}
	}
	setPath := func(dirs ...string) {
		t.Setenv("PATH", joinPath(append(append(dirs, bin), append(tools, "/usr/bin", "/bin", "/usr/sbin", "/sbin")...)...))
	}
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", codexHome)
	for _, name := range []string{"OPENAI_API_KEY", "OPENAI_BASE_URL", "CODEX_RELEASE", "BUN_INSTALL", "PNPM_HOME", "ZDOTDIR"} {
		t.Setenv(name, "")
		_ = os.Unsetenv(name)
	}
	t.Cleanup(func() { (&bench{home: home, model: &standInModel{server: &http.Server{}}}).Close() })
	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = home
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	spec := codexPackage + "@" + oldCodex
	manager := agentcopy.Manager(way)
	switch way {
	case "npm":
		prefix := filepath.Join(home, "node")
		setPath(filepath.Join(prefix, "bin"))
		// npm under mise ends with an error here, its install done.
		_, _ = exec.Command("npm", "install", "-g", "--prefix", prefix, spec).CombinedOutput()
	case "installer":
		setPath()
		script := filepath.Join(home, "install.sh")
		run("curl", "-fsSL", "-o", script, codexInstallerURL)
		run("env", "CODEX_NON_INTERACTIVE=1", "CODEX_RELEASE="+oldCodex, "sh", script)
		// As if it had been the newest when it was installed.
		root := filepath.Join(codexHome, "packages", "standalone")
		current, err := os.Readlink(filepath.Join(root, "current"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "auto-update-version"), []byte(filepath.Base(current)), 0o600); err != nil {
			t.Fatal(err)
		}
	case "bun":
		t.Setenv("BUN_INSTALL", filepath.Join(home, ".bun"))
		setPath(filepath.Join(home, ".bun", "bin"))
		run("bun", "install", "-g", spec)
	case "pnpm":
		root := filepath.Join(home, "pnpm")
		t.Setenv("PNPM_HOME", root)
		setPath(root, filepath.Join(root, "bin"))
		run("pnpm", "add", "-g", spec)
	case "homebrew":
		brew := os.Getenv("MEWLA_TEST_BREW")
		if brew == "" {
			t.Skip("set MEWLA_TEST_BREW")
		}
		setPath(filepath.Join(brew, "bin"))
		if !strings.Contains(run("codex", "--version"), oldCodex) {
			t.Fatalf("put Codex %s in %s first", oldCodex, brew)
		}
	default:
		t.Fatalf("no way called %q", way)
	}
	before, err := agentcopy.Resolve("codex")
	if err != nil || before.Manager != manager {
		t.Fatalf("resolved %+v, %v; want %s", before, err, manager)
	}
	if out := run("codex", "--version"); !strings.Contains(out, oldCodex) {
		t.Fatalf("installed %s", out)
	}
	// The service starts as Codex starts it, from the old command.
	if out, err := exec.Command("codex", "app-server", "daemon", "start").CombinedOutput(); err != nil {
		t.Fatalf("start the background service: %v\n%s", err, out)
	}
	service := codexService{home: codexHome}
	if service.Version() != oldCodex || service.running() == 0 {
		t.Fatalf("background service %q, pid %d", service.Version(), service.running())
	}
	oldPID := service.running()

	state, wait := t.TempDir(), waitScript(t)
	cutOffRealInstall(t, state, wait)
	after, err := agentcopy.Resolve("codex")
	t.Logf("cut off: a Session would find %q (%v), noted %v", after.Launcher, err, noted(state))
	seen := diag.Last()
	k := New(Options{StateDir: state, Mewla: wait}).agent("codex")
	started := time.Now()
	k.Pass(context.Background())
	took := time.Since(started)

	if events, _ := diag.After(seen); len(events) != 0 {
		t.Fatalf("Watch heard %+v", events)
	}
	after, err = agentcopy.Resolve("codex")
	if err != nil || after.Launcher != before.Launcher || after.Manager != before.Manager || after.Root != before.Root {
		t.Fatalf("the install moved from %+v to %+v, %v", before, after, err)
	}
	status := k.status()
	if out := run("codex", "--version"); !strings.Contains(out, status.Version) || !newer(status.Version, oldCodex) || status.Reason != "" {
		t.Fatalf("now %s, shown as %+v", out, status)
	}
	if got := service.Version(); got != k.rec.Proof.Version {
		t.Fatalf("background service %s, checked %s", got, k.rec.Proof.Version)
	}
	if pid := service.running(); pid == 0 || pid == oldPID {
		t.Fatalf("background service pid %d, was %d", pid, oldPID)
	}
	if pinnedRelease(service.root()) || (way == "installer" && pinnedRelease(after.Root)) {
		t.Fatal("the update pinned a release")
	}
	if dir, _ := codexInstallFor(t, after).Keeps(); exists(filepath.Join(dir, asideName)) {
		t.Fatalf("the old copy is still in %s", dir)
	}
	// And back: a release that does not start gives way to the one before.
	src := codexInstallFor(t, after)
	kept, err := keep(src.Keeps())
	if err != nil {
		t.Fatal(err)
	}
	if manager != agentcopy.Homebrew && manager != agentcopy.Installer {
		if err := src.Install(context.Background(), t.TempDir(), oldCodex); err != nil {
			t.Log(err)
		}
		if out := run("codex", "--version"); !strings.Contains(out, oldCodex) {
			t.Fatalf("the test did not change the install: %s", out)
		}
	} else {
		_ = os.RemoveAll(after.Real)
	}
	if err := kept.restore(nil, nil); err != nil {
		t.Fatal(err)
	}
	if out := run("codex", "--version"); !strings.Contains(out, status.Version) {
		t.Fatalf("put back %s", out)
	}
	t.Logf("%s: %s to %s with its service, in %s", way, oldCodex, status.Version, took.Round(100*time.Millisecond))
}

func codexInstallFor(t *testing.T, c agentcopy.Copy) source {
	t.Helper()
	src, leave := codexInstall(c, os.Getenv("PATH"))
	if leave != nil {
		t.Fatalf("left alone: %+v", leave)
	}
	return src
}

func noted(state string) bool {
	raw, _ := os.ReadFile(filepath.Join(state, "agent-updates.json"))
	return strings.Contains(string(raw), `"installing"`)
}

// TestRealDaemonThatIsCutOff is the daemon cutOffRealInstall ends.
func TestRealDaemonThatIsCutOff(t *testing.T) {
	state := os.Getenv("MEWLA_TEST_CUT_STATE")
	if state == "" || os.Getenv("MEWLA_TEST_AGENT_UPDATE") == "" {
		t.Skip("run by another test")
	}
	New(Options{StateDir: state, Mewla: os.Getenv("MEWLA_TEST_CUT_WAIT")}).agent("codex").Pass(context.Background())
}

// cutOffRealInstall runs a daemon's pass in a process of its own and ends it
// and its updater in the middle of the real install.
func cutOffRealInstall(t *testing.T, state, wait string) {
	t.Helper()
	daemon := exec.Command(os.Args[0], "-test.run", "^TestRealDaemonThatIsCutOff$")
	daemon.Env = append(os.Environ(), "MEWLA_TEST_CUT_STATE="+state, "MEWLA_TEST_CUT_WAIT="+wait)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { defer close(ended); _ = daemon.Wait() }()
	for !noted(state) {
		select {
		case <-ended:
			t.Fatal("the pass ended before its install")
		case <-time.After(2 * time.Millisecond):
		}
	}
	// npm takes the old one away; the others swap.
	for deadline := time.Now().Add(1500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if _, err := lookIn(os.Getenv("PATH"), "codex"); err != nil {
			break
		}
	}
	records, err := workerproc.Processes(true)
	if err != nil {
		t.Fatal(err)
	}
	_ = daemon.Process.Kill()
	for pid, p := range records {
		for up := p.PPID; up > 1; up = records[up].PPID {
			if up == daemon.Process.Pid {
				_ = syscall.Kill(pid, syscall.SIGKILL)
				break
			}
		}
	}
	<-ended
}
