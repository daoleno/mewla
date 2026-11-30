//go:build !windows

package doctor

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An agent whose launcher is slower than the probe budget (its first start
// after boot or install, as on a fresh Windows machine) is found and usable
// with its version late, never "not installed" or "unsupported"; the next
// check, with the launcher warm, has the version.
func TestALateVersionIsNotAnUnsupportedOne(t *testing.T) {
	home := t.TempDir()
	binDir := t.TempDir()
	marks := t.TempDir()
	for name, version := range map[string]string{"codex": "codex-cli 0.99.0", "opencode": "2.0.1"} {
		writeExec(t, filepath.Join(binDir, name), fmt.Sprintf(`#!/bin/sh
if [ ! -e %[1]q ]; then : > %[1]q; exec /bin/sleep 30; fi
case "$1" in
  --version) echo %[2]q ;;
  models) echo "opencode/model-a" ;;
  service) echo "not running" ;;
  *) exit 1 ;;
esac
`, filepath.Join(marks, name), version))
	}
	writeExecutorsTOML(t, home, `
[[executors]]
name = "codex"
command = "codex"

[[executors]]
name = "opencode"
command = "opencode"
`)
	options := Options{
		ExecutorsPath: filepath.Join(home, ".mewla", "executors.toml"),
		PathEnv:       binDir,
		ProbeTimeout:  300 * time.Millisecond,
	}
	cold := CheckExecutors(options)
	for _, id := range []string{"codex", "opencode"} {
		item := findItem(cold, id)
		if item == nil || !item.BinaryFound || !item.Runnable || !item.Usable || !item.VersionLate || item.Version != "" || item.Status != StatusWarn {
			t.Fatalf("cold %s = %+v", id, item)
		}
		if strings.Contains(item.Summary, "OpenCode 2 only") || strings.Contains(item.Summary, "not found") {
			t.Fatalf("cold %s concluded from silence: %q", id, item.Summary)
		}
	}
	if cold.UsableCount != 2 {
		t.Fatalf("cold usable = %d", cold.UsableCount)
	}
	// The warm check has the default budget: only the cold one is meant to
	// run out of time.
	options.ProbeTimeout = 0
	warm := CheckExecutors(options)
	for id, version := range map[string]string{"codex": "0.99.0", "opencode": "2.0.1"} {
		item := findItem(warm, id)
		if item == nil || !item.Usable || item.VersionLate || item.Version != version || item.Status != StatusOK {
			t.Fatalf("warm %s = %+v", id, item)
		}
	}
}

func findItem(check ExecutorsCheck, id string) *ExecutorCheck {
	for i := range check.Items {
		if check.Items[i].ID == id {
			return &check.Items[i]
		}
	}
	return nil
}
