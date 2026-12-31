//go:build unix

package gc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/platform"
)

// cargoTarget writes what cargo leaves in a target folder: two profiles, one
// of them for another platform.
func cargoTarget(t *testing.T, dir string) {
	t.Helper()
	for _, profile := range []string{"debug", "aarch64-apple-darwin/release"} {
		for _, name := range []string{".fingerprint/a/lib", "deps/liba.rlib", "incremental/a/x", ".cargo-lock", "app"} {
			put(t, filepath.Join(dir, profile, name), 8192)
		}
	}
	put(t, filepath.Join(dir, ".rustc_info.json"), 1)
	age(t, dir, 3*time.Hour)
}

func put(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAnOvergrownBuildFolderIsClearedAndNothingElse(t *testing.T) {
	root := t.TempDir()
	cache := CacheDir(root)
	target := filepath.Join(cache, "sidecar-target")
	cargoTarget(t, target)
	put(t, filepath.Join(target, "notes.txt"), 10)
	// What a uv that was given the whole cache folder leaves: the folder
	// itself is tagged, and so is every environment in it.
	for _, path := range []string{"CACHEDIR.TAG", "uv/CACHEDIR.TAG", "uv/wheels/a.whl", "tool/venv/CACHEDIR.TAG", "data/filings.zip"} {
		put(t, filepath.Join(cache, path), 1<<20)
	}
	look := Look{Root: root, Holders: func() (Usage, error) { return Usage{}, nil }}

	round, err := buildRoundOver(look, true, 1<<30)
	if err != nil || len(round) != 1 || round[0].Takes || !strings.HasPrefix(round[0].Why, "under its limit") {
		t.Fatalf("under its limit: %+v, %v", round, err)
	}
	if tag, _ := os.ReadFile(filepath.Join(target, "CACHEDIR.TAG")); string(tag) != cacheTagText {
		t.Fatalf("cargo clean needs its tag, got %q", tag)
	}
	if round, err = buildRoundOver(look, false, 1<<10); err != nil || !round[0].Takes {
		t.Fatalf("plan: %+v, %v", round, err)
	}
	if _, err := os.Stat(filepath.Join(target, "debug", "deps", "liba.rlib")); err != nil {
		t.Fatal("a plan deleted something")
	}
	if round, err = buildRoundOver(look, true, 1<<10); err != nil || !round[0].Takes || round[0].Path != resolved(target) {
		t.Fatalf("round: %+v, %v", round, err)
	}
	for _, profile := range []string{"debug", "aarch64-apple-darwin/release"} {
		entries, err := os.ReadDir(filepath.Join(target, profile))
		if err != nil || len(entries) != 1 || entries[0].Name() != ".cargo-lock" {
			t.Fatalf("%s holds %v, %v", profile, entries, err)
		}
	}
	for _, path := range []string{"sidecar-target/notes.txt", "CACHEDIR.TAG", "uv/wheels/a.whl", "tool/venv/CACHEDIR.TAG", "data/filings.zip"} {
		if _, err := os.Stat(filepath.Join(cache, path)); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	if events, _ := Events(root, time.Now().Add(-time.Hour)); len(events) != 1 || events[0].Action != ActionEvicted {
		t.Fatalf("ledger: %+v", events)
	}
}

func TestABuildFolderInUseIsNotCleared(t *testing.T) {
	for name, c := range map[string]struct {
		setup func(t *testing.T, target string, look *Look)
		why   string
	}{
		"cargo holds its lock": {func(t *testing.T, target string, _ *Look) {
			file, err := os.OpenFile(filepath.Join(target, "aarch64-apple-darwin/release/.cargo-lock"), os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = file.Close() })
			if ok, err := platform.TryLock(file); !ok || err != nil {
				t.Fatal(ok, err)
			}
		}, "over its limit, but a build runs in it"},
		"cargo's newer lock": {func(t *testing.T, target string, _ *Look) {
			path := filepath.Join(target, "debug/.cargo-build-lock")
			put(t, path, 0)
			age(t, target, 3*time.Hour)
			file, err := os.OpenFile(path, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = file.Close() })
			if ok, err := platform.TryLock(file); !ok || err != nil {
				t.Fatal(ok, err)
			}
		}, "over its limit, but a build runs in it"},
		"a process runs from it": {func(_ *testing.T, target string, look *Look) {
			look.Holders = func() (Usage, error) {
				return newUsage(map[string]int{filepath.Join(resolved(target), "debug/app"): 5}), nil
			}
		}, "over its limit, but process 5 uses it"},
		"processes cannot be read": {func(_ *testing.T, _ string, look *Look) {
			look.Holders = func() (Usage, error) { return Usage{}, os.ErrPermission }
		}, "cannot read which processes use it"},
		"just built": {func(t *testing.T, target string, _ *Look) {
			put(t, filepath.Join(target, "debug/deps/libb.rlib"), 1)
		}, "over its limit, but built in less than an hour ago"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(CacheDir(root), "target")
			cargoTarget(t, target)
			look := Look{Root: root, Holders: func() (Usage, error) { return Usage{}, nil }}
			c.setup(t, target, &look)
			round, err := buildRoundOver(look, true, 1<<10)
			if err != nil || len(round) != 1 || round[0].Takes || !strings.HasPrefix(round[0].Why, c.why) {
				t.Fatalf("%+v, %v; want %q", round, err, c.why)
			}
			if _, err := os.Stat(filepath.Join(target, "debug", "deps", "liba.rlib")); err != nil {
				t.Fatal("it was cleared")
			}
		})
	}
}
