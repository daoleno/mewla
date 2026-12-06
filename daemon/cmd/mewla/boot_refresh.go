package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"strings"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/downtime"
	"github.com/daoleno/mewla/daemon/selfupdate"
)

// A unit `mewla boot install` wrote keeps what that version wrote until the
// person runs it again, which after an update nobody does: units from before
// 0.4.41 kept systemd's OOMPolicy=stop, so one OOM kill of a Chrome the daemon
// started stopped the daemon with it. The daemon brings its own unit up to
// date when it starts (an update ends in an exec of the new binary, so after
// every update too): it rewrites the file and reloads systemd, and never
// restarts itself, since the new lines take effect on the reload.
//
// Only a unit Mewla wrote is rewritten. It is Mewla's when the file is
// exactly what this version renders from the install's recorded settings
// minus lines a later version added (legacyBootUnits), or exactly the file
// whose hash the last install or refresh recorded. Anything else was edited
// by hand and is left alone; the log says what this version would add.
// systemd's drop-ins (<unit>.d/*.conf) are the person's and never read.

// bootUnitHash is the hash recorded in the unit's metadata.
func bootUnitHash(unit string) string {
	sum := sha256.Sum256([]byte(unit))
	return hex.EncodeToString(sum[:])
}

// legacyBootUnits are the units earlier Mewla versions wrote for config:
// the same rendering without the lines added since.
func legacyBootUnits(current string) []string {
	// 0.4.40 and earlier: no OOMPolicy (systemd's default, stop).
	return []string{strings.Replace(current, "OOMPolicy=continue\n", "", 1)}
}

// bootUnitRefresh is what refreshing a unit decided.
type bootUnitRefresh struct {
	Unit    string
	Path    string
	Outcome string // "current", "rewritten", "edited", or "" when not an installed unit
	Adds    []string
}

// refreshOwnBootUnit runs once at daemon start. Nothing it finds stops the
// daemon: every failure is one log line.
func refreshOwnBootUnit(stateDir string) {
	if runtime.GOOS != "linux" || os.Getenv(selfupdate.ChildEnv) != "" {
		// A trial child of an update is not the daemon yet: the binary it
		// hands over to does this once it runs.
		return
	}
	unit := downtime.OwnUnit()
	if !strings.HasSuffix(unit, ".service") {
		return
	}
	refresh, err := refreshBootUnit(execBootRunner{}, unit, stateDir)
	switch {
	case err != nil:
		bootLogger.Warn("could not refresh the boot unit", applog.Err(err), slog.String("unit", unit))
	case refresh.Outcome == "rewritten":
		bootLogger.Info("rewrote the boot unit with this version's unit and reloaded systemd, the daemon keeps running", slog.String("path", refresh.Path), slog.String("added", strings.Join(refresh.Adds, ", ")))
	case refresh.Outcome == "edited":
		bootLogger.Info("boot unit was edited by hand and is left as it is, mewla boot install writes this version's unit and replaces the edits", slog.String("path", refresh.Path), slog.String("would_add", orNothing(refresh.Adds)))
	}
}

func orNothing(lines []string) string {
	if len(lines) == 0 {
		return "nothing"
	}
	return strings.Join(lines, ", ")
}

// refreshBootUnit brings the file of unit, the service this daemon runs in,
// up to date when it is a unit Mewla wrote for stateDir.
func refreshBootUnit(runner bootRunner, unit, stateDir string) (bootUnitRefresh, error) {
	refresh := bootUnitRefresh{Unit: unit}
	output, err := runner.run("systemctl", "--user", "show", unit, "-p", "FragmentPath", "--value")
	if err != nil {
		return refresh, fmt.Errorf("systemctl --user show %s -p FragmentPath: %v: %s", unit, err, strings.TrimSpace(string(output)))
	}
	path := strings.TrimSpace(string(output))
	if path == "" {
		return refresh, nil // a transient unit has no file to refresh
	}
	refresh.Path = path
	existing, err := os.ReadFile(path)
	if err != nil {
		return refresh, nil
	}
	if !strings.HasPrefix(string(existing), bootManagedMarker+"\n") {
		return refresh, nil // not written by mewla boot install
	}
	metadataPath := bootMetadataPath(path)
	metadata, err := readBootMetadata(metadataPath)
	if err != nil || !bootSameFilePath(metadata.StateDir, stateDir) {
		return refresh, nil // not this daemon's install, or not attributable
	}
	want, err := renderBootUnit(bootConfigFromMetadata(metadata))
	if err != nil {
		return refresh, fmt.Errorf("render from %s: %w", metadataPath, err)
	}
	refresh.Adds = addedLines(string(existing), want)
	if string(existing) == want {
		refresh.Outcome = "current"
		if metadata.UnitSHA256 != bootUnitHash(want) {
			metadata.UnitSHA256 = bootUnitHash(want)
			if err := writeBootMetadata(metadataPath, metadata); err != nil {
				return refresh, fmt.Errorf("record the unit's hash: %w", err)
			}
		}
		return refresh, nil
	}
	ours := metadata.UnitSHA256 != "" && metadata.UnitSHA256 == bootUnitHash(string(existing))
	for _, legacy := range legacyBootUnits(want) {
		ours = ours || string(existing) == legacy
	}
	if !ours {
		refresh.Outcome = "edited"
		return refresh, nil
	}
	if err := bootWriteFileAtomic(path, []byte(want), 0o644); err != nil {
		return refresh, fmt.Errorf("write %s: %w", path, err)
	}
	metadata.UnitSHA256 = bootUnitHash(want)
	if err := writeBootMetadata(metadataPath, metadata); err != nil {
		return refresh, fmt.Errorf("write %s: %w", metadataPath, err)
	}
	refresh.Outcome = "rewritten"
	if output, err := runner.run("systemctl", "--user", "daemon-reload"); err != nil {
		return refresh, fmt.Errorf("rewrote %s but systemctl --user daemon-reload failed: %v: %s; it applies at the next reload or login", path, err, strings.TrimSpace(string(output)))
	}
	return refresh, nil
}

// addedLines are the lines of want that have is missing, in want's order.
func addedLines(have, want string) []string {
	present := map[string]bool{}
	for _, line := range strings.Split(have, "\n") {
		present[line] = true
	}
	var added []string
	for _, line := range strings.Split(want, "\n") {
		if line != "" && !present[line] {
			added = append(added, line)
		}
	}
	return added
}
