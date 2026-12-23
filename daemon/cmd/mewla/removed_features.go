package main

import (
	"log/slog"
	"os"
	"path/filepath"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/skills"
	"github.com/daoleno/mewla/daemon/statedir"
)

// removeRetiredFiles clears what removed features left on this computer: the
// repository maps, and the Skill Mewla wrote into the agents' homes. Only the
// home's own Mewla touches those homes, which other state directories share.
func removeRetiredFiles(stateDir string) {
	for _, path := range []string{
		filepath.Join(stateDir, "repo-maps"),
		filepath.Join(stateDir, "skills", "bundled.json"),
	} {
		if err := os.RemoveAll(path); err != nil {
			skillsLogger.Warn("could not remove a retired file", applog.Err(err), slog.String("path", path))
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || statedir.Canonical(stateDir) != statedir.Canonical(filepath.Join(home, statedir.DirName)) {
		return
	}
	removed, err := skills.RemoveShipped(home, nil)
	for _, path := range removed {
		skillsLogger.Info("removed a Skill Mewla no longer ships", slog.String("path", path))
	}
	if err != nil {
		skillsLogger.Warn("could not remove a Skill Mewla no longer ships", applog.Err(err))
	}
}
