package watcher

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeDelegatedResourceManager struct {
	spec        *delegatedResourceSpec
	prepareErr  error
	boundTarget string
	boundUnit   string
	released    []string
	releaseErr  error
}

func (m *fakeDelegatedResourceManager) Prepare(int) (*delegatedResourceSpec, error) {
	return m.spec, m.prepareErr
}

func (m *fakeDelegatedResourceManager) Bind(target, unit string) {
	m.boundTarget = target
	m.boundUnit = unit
}

func (m *fakeDelegatedResourceManager) UnitForTarget(target string) string {
	if target == m.boundTarget {
		return m.boundUnit
	}
	return ""
}

func (*fakeDelegatedResourceManager) Reconcile([]sessionPane) {}

func (m *fakeDelegatedResourceManager) Release(target, unit string) error {
	m.released = append(m.released, target+"\t"+unit)
	return m.releaseErr
}

func TestDelegatedResourceUnitIsStrictlyNamespaced(t *testing.T) {
	unit := delegatedResourceUnit("Daemon-ID-ABCDEF", "01234567-89ab-cdef-0123-456789abcdef")
	if unit != "mewla-worker-daemonidabcdef-0123456789abcdef0123456789abcdef.scope" {
		t.Fatalf("unit = %q", unit)
	}
	if !validDelegatedResourceUnit("daemon-id-abcdef", unit) {
		t.Fatalf("expected %q to belong to the daemon", unit)
	}
	for _, candidate := range []string{
		"app-spawn-01234567.scope",
		"mewla-worker-otherdaemon-0123456789abcdef0123456789abcdef.scope",
		"mewla-worker-daemonidabcdef-not-a-uuid.scope",
		"mewla-worker-daemonidabcdef-0123456789abcdef0123456789abcdef.service",
	} {
		if validDelegatedResourceUnit("daemon-id-abcdef", candidate) {
			t.Fatalf("accepted unowned or malformed unit %q", candidate)
		}
	}
}

func TestUnavailableResourceManagerFailsClosed(t *testing.T) {
	manager := unavailableDelegatedResourceManager{reason: "no user manager"}
	if _, err := manager.Prepare(0); err == nil || !strings.Contains(err.Error(), "ownership tracking unavailable") {
		t.Fatalf("Prepare error = %v", err)
	}
}

func TestDelegatedWorkspacePathRejectsVolatileRoots(t *testing.T) {
	for _, path := range []string{
		"/tmp/mewla-worktree",
		"/private/tmp/mewla-worktree",
		"/var/tmp/mewla-worktree",
		"/dev/shm/mewla-worktree",
		"/run/user/501/mewla-worktree",
	} {
		if _, err := validateDelegatedWorkspacePath(path); err == nil || !strings.Contains(err.Error(), "volatile or memory-backed temporary storage") {
			t.Fatalf("validateDelegatedWorkspacePath(%q) error = %v", path, err)
		}
	}
}

func TestDelegatedWorkspacePathAcceptsDurableHomePath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".mewla", "worktrees", "mewla", "task")
	resolved, err := validateDelegatedWorkspacePath(path)
	if err != nil {
		t.Fatal(err)
	}
	if resolved == "" {
		t.Fatal("expected resolved durable path")
	}
}

func TestCreateDelegatedSessionPassesOwnedResourceToTheSession(t *testing.T) {
	dir := t.TempDir()
	unit := delegatedResourceUnit("abc123", "0123456789abcdef0123456789abcdef")
	manager := &fakeDelegatedResourceManager{spec: &delegatedResourceSpec{
		Owner:   "abc123",
		Unit:    unit,
		TempDir: filepath.Join(dir, "owned-tmp"),
	}}
	w := New(0)
	backend := useFakeSessionBackend(w, newFakeSessionBackend())
	w.resources = manager
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	callerEnv := map[string]string{"KEEP": "yes"}
	target, err := w.CreateSession("", CreateSessionOptions{
		Cwd:       cwd,
		Command:   "codex",
		Name:      "test",
		Detached:  true,
		Delegated: true,
		Env:       callerEnv,
	})
	if err != nil {
		t.Fatal(err)
	}
	if target != "%1" || manager.boundTarget != target || manager.boundUnit != unit {
		t.Fatalf("target/binding = %q %q %q", target, manager.boundTarget, manager.boundUnit)
	}
	if _, exists := callerEnv[delegatedMarkerEnv]; exists {
		t.Fatal("CreateSession mutated caller Env")
	}
	if len(backend.created) != 1 {
		t.Fatalf("created = %+v", backend.created)
	}
	spec := backend.created[0]
	env := strings.Join(spec.env, "\n")
	for _, want := range []string{
		delegatedMarkerEnv + "=1",
		delegatedResourceUnitEnv + "=" + unit,
		"TMPDIR=" + filepath.Join(dir, "owned-tmp"),
		"MEWLA_BUILD_TMPDIR=" + filepath.Join(dir, "owned-tmp"),
	} {
		if !strings.Contains(env, want) {
			t.Fatalf("Session environment missing %q:\n%s", want, env)
		}
	}
	if !spec.labels.delegated || spec.labels.resourceUnit != unit || !spec.agent {
		t.Fatalf("labels = %+v agent=%v", spec.labels, spec.agent)
	}
}

func TestCreateDelegatedSessionReleasesItsResourceWhenTheSessionCannotStart(t *testing.T) {
	dir := t.TempDir()
	unit := delegatedResourceUnit("abc123", "0123456789abcdef0123456789abcdef")
	manager := &fakeDelegatedResourceManager{spec: &delegatedResourceSpec{
		Owner:   "abc123",
		Unit:    unit,
		TempDir: filepath.Join(dir, "owned-tmp"),
	}}
	w := New(0)
	backend := useFakeSessionBackend(w, newFakeSessionBackend())
	backend.createErr = errors.New("session host refused the Session")
	w.resources = manager
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.CreateSession("", CreateSessionOptions{
		Cwd:       cwd,
		Command:   "codex",
		Name:      "test",
		Detached:  true,
		Delegated: true,
	}); err == nil || !strings.Contains(err.Error(), "refused the Session") {
		t.Fatalf("CreateSession error = %v", err)
	}
	if len(manager.released) != 1 || manager.released[0] != "\t"+unit {
		t.Fatalf("released = %#v", manager.released)
	}
}

// A Watcher's poll starts releaseGone goroutines that write the gc ledger
// under the manager's state root. A manager a test builds by hand and hands to
// a Watcher has nobody joining them, and TempDir removes the root under their
// writes ("gc: directory not empty", main CI 11-25). Managers for a Watcher
// come from newTestPortableResourceManager, which joins them in the cleanup.
func TestNoTestBuildsAWatcherManagerByHand(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("test files: %v, %v", files, err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for n, line := range strings.Split(string(raw), "\n") {
			if strings.Contains(line, "resources = &portable"+"DelegatedResourceManager{") {
				t.Errorf("%s:%d hands a hand-built manager to a Watcher; use newTestPortableResourceManager", file, n+1)
			}
		}
	}
}
