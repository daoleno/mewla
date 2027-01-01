package brain

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/work"
)

// TestMain keeps a Claude Brain Host launched by any test from trusting its
// workspace in the real ~/.claude.json of whoever runs the suite. It also
// makes every executor command "installed" by default, so a test's outcome
// does not depend on which agent CLIs the machine running it has (CI has
// none). A test about a missing agent replaces hostLookPath itself.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "mewla-brain-test-home-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	// Claude's home on Windows.
	os.Setenv("USERPROFILE", home)
	os.Unsetenv("CLAUDE_CONFIG_DIR")
	hostLookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	// Every test write proves it changed nothing the committed image shares;
	// benchmarks time the write without that deep copy.
	flag.Parse()
	presentationAliasCheck = flag.Lookup("test.bench").Value.String() == ""
	// And every closed Work rests as soon as it may, so the tests read and write
	// Works that are not in memory; BRAIN_TEST_KEEP=1 runs them as they are in a
	// Work's first week.
	restAtOnce = presentationAliasCheck && os.Getenv("BRAIN_TEST_KEEP") == ""
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

func trustedProjects(t *testing.T, path string) map[string]map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Projects map[string]map[string]any `json:"projects"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	return config.Projects
}

func claudeHostService(t *testing.T) (*Service, *fakeWatcher, *Store) {
	t.Helper()
	t.Setenv("MEWLA_BRAIN_HOST_EXECUTOR", "claude")
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fw := &fakeWatcher{}
	service := newTestService(t, store, fw, work.NewExecutorConfig(map[string]work.Executor{
		"claude": {Name: "claude", Command: "claude"},
		"codex":  {Name: "codex", Command: "codex"},
	}))
	return service, fw, store
}

func TestClaudeHostTrustsItsWorkspaceBeforeLaunch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	config := filepath.Join(home, ".claude.json")
	if err := os.WriteFile(config, []byte(`{"hasCompletedOnboarding":true,"theme":"dark","projects":{"/other":{"allowedTools":["x"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	service, fw, store := claudeHostService(t)

	if _, err := service.EnsureHostSnapshot(); err != nil {
		t.Fatal(err)
	}
	if len(fw.created) != 1 || !strings.HasPrefix(fw.created[0].opts.Command, "claude") {
		t.Fatalf("created host = %#v", fw.created)
	}
	projects := trustedProjects(t, config)
	workspace, err := filepath.EvalSymlinks(store.WorkspacePath())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{store.WorkspacePath(), workspace} {
		if projects[dir]["hasTrustDialogAccepted"] != true {
			t.Fatalf("workspace %q not trusted: %#v", dir, projects)
		}
	}
	if projects["/other"]["allowedTools"] == nil {
		t.Fatalf("unrelated project lost: %#v", projects)
	}
	raw, _ := os.ReadFile(config)
	if !strings.Contains(string(raw), `"hasCompletedOnboarding": true`) || !strings.Contains(string(raw), `"theme": "dark"`) {
		t.Fatalf("unrelated keys lost: %s", raw)
	}
}

func TestClaudeHostTrustHonorsConfigDirAndWrappedCommand(t *testing.T) {
	home := t.TempDir()
	configDir := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", configDir)
	service, fw, store := claudeHostService(t)

	// The real Host command carries an env PATH wrapper and a quoted JSON
	// --settings; the trust step must parse it rather than fail the launch.
	service.trustHostWorkspace(`env PATH=/opt/mewla:$PATH claude --permission-mode bypassPermissions --settings '{"skipDangerousModePermissionPrompt":true}' --add-dir '/w'`, nil)
	if projects := trustedProjects(t, filepath.Join(configDir, ".claude.json")); projects[store.WorkspacePath()]["hasTrustDialogAccepted"] != true {
		t.Fatalf("CLAUDE_CONFIG_DIR not trusted: %#v", projects)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("HOME config written despite CLAUDE_CONFIG_DIR: %v", err)
	}
	if _, err := service.EnsureHostSnapshot(); err != nil || len(fw.created) != 1 {
		t.Fatalf("host launch err=%v created=%#v", err, fw.created)
	}
}

func TestClaudeHostTrustFailureStillLaunchesHost(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	service, fw, _ := claudeHostService(t)
	if _, err := service.EnsureHostSnapshot(); err != nil || len(fw.created) != 1 {
		t.Fatalf("host launch err=%v created=%#v", err, fw.created)
	}
}

func TestNonClaudeHostLeavesClaudeConfigAlone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("MEWLA_BRAIN_HOST_EXECUTOR", "codex")
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fw := &fakeWatcher{}
	service := newTestService(t, store, fw, work.NewExecutorConfig(map[string]work.Executor{"codex": {Name: "codex", Command: "codex"}}))
	if _, err := service.EnsureHostSnapshot(); err != nil || len(fw.created) != 1 {
		t.Fatalf("host launch err=%v created=%#v", err, fw.created)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("Codex host touched Claude config: %v", err)
	}
	// Codex's startup self-update takes the first Enter and exits: the host starts with it off, as delegated Workers do.
	if got := fw.created[0].opts.Command; strings.Count(got, "-c check_for_update_on_startup=false") != 1 {
		t.Fatalf("Codex host command = %q, want the update check off once", got)
	}
}

func TestCodexHostLaunchesTurnTheUpdateCheckOff(t *testing.T) {
	service := newTestService(t, nil, &fakeWatcher{}, work.NewExecutorConfig(nil))
	for _, tc := range []struct{ name, command, resume string }{
		{"new", "codex", ""},
		{"resumed", "codex", "019a0000-0000-7000-8000-000000000001"},
		{"already off", "codex -c check_for_update_on_startup=false", ""},
		{"executors.toml model", "codex --model gpt-6", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := service.hostLaunchCommand(work.NewWorkerExecutor("codex", work.Executor{Name: "codex", Command: tc.command, Kind: "codex"}), tc.resume)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(got, "check_for_update_on_startup") != 1 || !strings.Contains(got, "-c check_for_update_on_startup=false") {
				t.Fatalf("command = %q, want the update check off once", got)
			}
			if tc.resume != "" && !strings.Contains(got, "resume "+tc.resume) {
				t.Fatalf("command = %q, want it to resume %s", got, tc.resume)
			}
		})
	}
}
