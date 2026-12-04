package main

import (
	"log"
	"os"
	"path/filepath"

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
			log.Printf("WARN skills: could not install %s for %s at %s: %v", result.Skill, result.Agent, result.Path, result.Err)
		case result.Action == "installed" || result.Action == "updated":
			log.Printf("skills: %s %s for %s at %s", result.Action, result.Skill, result.Agent, result.Path)
		}
	}
}
