//go:build linux || darwin

package watcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/gc"
)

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
