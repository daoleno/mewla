package watcher

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/gc"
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

// newTestPortableResourceManager is the only way a test gets a manager it
// hands to a Watcher: a poll starts releaseGone's goroutines, which read the
// clock and write the gc ledger under the state root, and the test's cleanup
// joins them before TempDir removes that root (TestNoTestBuildsAWatcherManagerByHand).
func newTestPortableResourceManager(t *testing.T, owner string) *portableDelegatedResourceManager {
	t.Helper()
	root := t.TempDir()
	leaseDir := filepath.Join(root, "leases")
	tempRoot := filepath.Join(root, "t")
	for _, dir := range []string{leaseDir, tempRoot} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	m := &portableDelegatedResourceManager{
		owner:    owner,
		leaseDir: leaseDir,
		tempRoot: tempRoot,
		byTarget: make(map[string]string),
		reserved: make(map[string]time.Time),
		now:      time.Now,
	}
	// Registered after the TempDir above, so it runs before the root goes.
	t.Cleanup(func() { waitGoneIdle(t, m) })
	return m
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

func TestPortableResourceTempDirCollisionFailsClosed(t *testing.T) {
	owner := "abc123"
	unit := delegatedResourceUnit(owner, "0123456789abcdef0123456789abcdef")
	root := t.TempDir()
	tempRoot := filepath.Join(root, "t")
	if err := os.MkdirAll(tempRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	manager := &portableDelegatedResourceManager{
		owner:    owner,
		tempRoot: tempRoot,
	}
	collision := filepath.Join(tempRoot, shortDelegatedTempDigest(unit))
	if err := os.Mkdir(collision, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.createOwnedTempDir(unit); err == nil || !strings.Contains(err.Error(), "collision") {
		t.Fatalf("createOwnedTempDir error = %v", err)
	}
}

func TestPortableResourceReleaseLeavesForeignOrCorruptTempUntouched(t *testing.T) {
	owner := "abc123"
	unit := delegatedResourceUnit(owner, "0123456789abcdef0123456789abcdef")
	root := t.TempDir()
	leaseDir := filepath.Join(root, "leases")
	tempRoot := filepath.Join(root, "t")
	for _, dir := range []string{leaseDir, tempRoot} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	manager := &portableDelegatedResourceManager{
		owner:    owner,
		leaseDir: leaseDir,
		tempRoot: tempRoot,
		byTarget: make(map[string]string),
		reserved: make(map[string]time.Time),
		now:      time.Now,
	}
	tempDir := filepath.Join(tempRoot, shortDelegatedTempDigest(unit))
	if err := os.Mkdir(tempDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Corrupt marker: wrong unit content.
	if err := os.WriteFile(filepath.Join(tempDir, delegatedTempMarkerName), []byte("not-the-unit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(tempDir, "cache")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "NOTICE"), []byte("keep\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(nested, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = gc.MakeDirsOwnerAccessible(tempDir)
	})
	if err := manager.Release("", unit); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tempDir); err != nil {
		t.Fatalf("corrupt temp directory was removed: %v", err)
	}
	if info, err := os.Stat(nested); err != nil || info.Mode().Perm()&0o200 != 0 {
		t.Fatalf("foreign/corrupt nested dir was mutated: info=%v err=%v", info, err)
	}
}

func TestPortableResourceReleaseDoesNotFollowSymlinkOrForeignMarkerRoot(t *testing.T) {
	owner := "abc123"
	unit := delegatedResourceUnit(owner, "0123456789abcdef0123456789abcdef")
	root := t.TempDir()
	leaseDir := filepath.Join(root, "leases")
	tempRoot := filepath.Join(root, "t")
	legacyRoot := filepath.Join(root, "tmp", "worker-resources", owner)
	foreign := filepath.Join(root, "foreign")
	for _, dir := range []string{leaseDir, tempRoot, legacyRoot, foreign} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeReadonlyNestedCache(t, foreign)
	foreignNotice := filepath.Join(foreign, "pkg", "mod", "cache", "NOTICE")

	// Short path is a symlink to foreign content; marker check must fail closed.
	shortTemp := filepath.Join(tempRoot, shortDelegatedTempDigest(unit))
	if err := os.Symlink(foreign, shortTemp); err != nil {
		t.Fatal(err)
	}
	// Legacy path is a symlink to the same foreign tree.
	legacyTemp := filepath.Join(legacyRoot, unit)
	if err := os.Symlink(foreign, legacyTemp); err != nil {
		t.Fatal(err)
	}

	manager := &portableDelegatedResourceManager{
		owner:    owner,
		leaseDir: leaseDir,
		tempRoot: tempRoot,
		byTarget: make(map[string]string),
		reserved: make(map[string]time.Time),
		now:      time.Now,
	}
	if err := manager.Release("", unit); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Lstat(shortTemp); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("short symlink root was removed or replaced: info=%v err=%v", info, err)
	}
	if info, err := os.Lstat(legacyTemp); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("legacy symlink root was removed or replaced: info=%v err=%v", info, err)
	}
	if info, err := os.Stat(filepath.Join(foreign, "pkg", "mod", "cache")); err != nil || info.Mode().Perm()&0o200 != 0 {
		t.Fatalf("foreign nested dir was mutated through symlink: info=%v err=%v", info, err)
	}
	if _, err := os.Stat(foreignNotice); err != nil {
		t.Fatalf("foreign NOTICE was removed through symlink: %v", err)
	}
}

func writeReadonlyNestedCache(t *testing.T, root string) {
	t.Helper()
	cacheDir := filepath.Join(root, "pkg", "mod", "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	notice := filepath.Join(cacheDir, "NOTICE")
	if err := os.WriteFile(notice, []byte("go module cache\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cacheDir, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "pkg", "mod"), 0o555); err != nil {
		t.Fatal(err)
	}
	// TempDir teardown uses RemoveAll; restore owner rwx if the tree survives the test.
	t.Cleanup(func() {
		_ = gc.MakeDirsOwnerAccessible(root)
	})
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
