package main

import (
	"log/slog"
	"os"
	"path/filepath"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/skills"
	"github.com/daoleno/mewla/daemon/statedir"
)

// installBundledSkills puts the Skills Mewla ships (repo-map) into every
// agent this home has. Only the home's own Mewla does: a test daemon with
// another state directory shares the agents' homes and must not rewrite them
// to name itself.
func installBundledSkills(stateDir string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	if statedir.Canonical(stateDir) != statedir.Canonical(filepath.Join(home, statedir.DirName)) {
		return
	}
	executable, err := os.Executable()
	if err != nil {
		return
	}
	for _, result := range skills.InstallBundled(skills.BundledOptions{Home: home, StateDir: stateDir, Mewla: skills.MewlaCommand(executable)}) {
		switch {
		case result.Err != nil:
			skillsLogger.Warn("could not install bundled skill", applog.Err(result.Err), slog.String("skill", result.Skill), slog.String("agent", string(result.Agent)), slog.String("path", result.Path))
		case result.Action == "installed" || result.Action == "updated":
			skillsLogger.Info("bundled skill "+result.Action, slog.String("skill", result.Skill), slog.String("agent", string(result.Agent)), slog.String("path", result.Path))
		}
	}
}
