package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// installedUnit writes unit and its metadata where systemd would load it and
// returns the unit's path and a runner that reports it as the FragmentPath.
func installedUnit(t *testing.T, config bootConfig, unit string, metadata bootMetadata) (string, *fakeBootRunner) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mewla.service")
	if err := os.WriteFile(path, []byte(unit), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeBootMetadata(bootMetadataPath(path), metadata); err != nil {
		t.Fatal(err)
	}
	runner := bootTestRunner()
	runner.set("systemctl --user show mewla.service -p FragmentPath --value", path+"\n")
	return path, runner
}

func reloads(runner *fakeBootRunner) int {
	n := 0
	for _, call := range runner.calls {
		if slices.Equal(call, []string{"systemctl", "--user", "daemon-reload"}) {
			n++
		}
	}
	return n
}

// 0.4.40 and earlier wrote no OOMPolicy line: an OOM kill of one Chrome the
// daemon started stopped the daemon. Starting the new version rewrites that
// unit and reloads systemd, once, and never restarts anything.
func TestStartRewritesTheUnitAnOlderVersionWrote(t *testing.T) {
	config, _ := newBootTestEnvironment(t)
	want, err := renderBootUnit(config)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(want, "OOMPolicy=continue\n", "", 1)
	if old == want {
		t.Fatal("the current unit has no OOMPolicy line to drop")
	}
	path, runner := installedUnit(t, config, old, bootMetadataFor(config)) // 0.4.40 recorded no hash
	refresh, err := refreshBootUnit(runner, "mewla.service", config.StateDir)
	if err != nil || refresh.Outcome != "rewritten" || !slices.Equal(refresh.Adds, []string{"OOMPolicy=continue"}) {
		t.Fatalf("refresh = %+v, %v", refresh, err)
	}
	if got, _ := os.ReadFile(path); string(got) != want {
		t.Fatalf("unit on disk:\n%s\nwant:\n%s", got, want)
	}
	if reloads(runner) != 1 {
		t.Fatalf("daemon-reloads = %d, want 1: %v", reloads(runner), runner.calls)
	}
	for _, call := range runner.calls {
		if slices.Contains(call, "restart") || slices.Contains(call, "stop") {
			t.Fatalf("refresh ran %v", call)
		}
	}
	metadata, err := readBootMetadata(bootMetadataPath(path))
	if err != nil || metadata.UnitSHA256 != bootUnitHash(want) {
		t.Fatalf("metadata = %+v, %v", metadata, err)
	}

	// The next start finds it current: no write, no reload. No loop.
	refresh, err = refreshBootUnit(runner, "mewla.service", config.StateDir)
	if err != nil || refresh.Outcome != "current" || reloads(runner) != 1 {
		t.Fatalf("second start: %+v, %v, reloads %d", refresh, err, reloads(runner))
	}
}

// A unit the person changed is theirs: left as it is, and the log can say
// what this version would add.
func TestStartLeavesAUnitEditedByHand(t *testing.T) {
	config, _ := newBootTestEnvironment(t)
	want, err := renderBootUnit(config)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(want, "OOMPolicy=continue\n", "", 1)
	edited := strings.Replace(old, "RestartSec=5\n", "RestartSec=30\nNice=5\n", 1)
	for name, metadata := range map[string]bootMetadata{
		"no hash":       bootMetadataFor(config),
		"older version": withHash(bootMetadataFor(config), old),
	} {
		t.Run(name, func(t *testing.T) {
			path, runner := installedUnit(t, config, edited, metadata)
			refresh, err := refreshBootUnit(runner, "mewla.service", config.StateDir)
			if err != nil || refresh.Outcome != "edited" || !slices.Contains(refresh.Adds, "OOMPolicy=continue") {
				t.Fatalf("refresh = %+v, %v", refresh, err)
			}
			if got, _ := os.ReadFile(path); string(got) != edited {
				t.Fatal("an edited unit was rewritten")
			}
			if reloads(runner) != 0 {
				t.Fatal("an edited unit was reloaded")
			}
		})
	}
}

// A later version knows its own earlier unit by the hash this one records,
// without knowing how that unit was rendered.
func TestStartRewritesAUnitWhoseHashWasRecorded(t *testing.T) {
	config, _ := newBootTestEnvironment(t)
	want, err := renderBootUnit(config)
	if err != nil {
		t.Fatal(err)
	}
	earlier := strings.Replace(want, "RestartSec=5\n", "RestartSec=7\n", 1)
	path, runner := installedUnit(t, config, earlier, withHash(bootMetadataFor(config), earlier))
	refresh, err := refreshBootUnit(runner, "mewla.service", config.StateDir)
	if err != nil || refresh.Outcome != "rewritten" {
		t.Fatalf("refresh = %+v, %v", refresh, err)
	}
	if got, _ := os.ReadFile(path); string(got) != want {
		t.Fatal("the recorded earlier unit was not rewritten")
	}
}

// Not Mewla's install, or not this daemon's: nothing is read further or
// written.
func TestStartLeavesUnitsThatAreNotThisDaemonsInstall(t *testing.T) {
	config, _ := newBootTestEnvironment(t)
	want, err := renderBootUnit(config)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(want, "OOMPolicy=continue\n", "", 1)
	unmarked := strings.TrimPrefix(old, bootManagedMarker+"\n")
	other := bootMetadataFor(config)
	other.StateDir = filepath.Join(t.TempDir(), "other")
	for name, c := range map[string]struct {
		unit     string
		metadata bootMetadata
	}{
		"no marker":         {unmarked, bootMetadataFor(config)},
		"another state dir": {old, other},
	} {
		t.Run(name, func(t *testing.T) {
			path, runner := installedUnit(t, config, c.unit, c.metadata)
			refresh, err := refreshBootUnit(runner, "mewla.service", config.StateDir)
			if err != nil || refresh.Outcome != "" {
				t.Fatalf("refresh = %+v, %v", refresh, err)
			}
			if got, _ := os.ReadFile(path); string(got) != c.unit || reloads(runner) != 0 {
				t.Fatal("a unit that is not this daemon's install was touched")
			}
		})
	}
	// A transient unit (no file) is nothing to refresh.
	runner := bootTestRunner()
	runner.set("systemctl --user show mewla-daemon.service -p FragmentPath --value", "\n")
	if refresh, err := refreshBootUnit(runner, "mewla-daemon.service", config.StateDir); err != nil || refresh.Outcome != "" {
		t.Fatalf("transient: %+v, %v", refresh, err)
	}
}

func withHash(metadata bootMetadata, unit string) bootMetadata {
	metadata.UnitSHA256 = bootUnitHash(unit)
	return metadata
}
