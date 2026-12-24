package agentupkeep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

// ownWay is an install that Mewla does not know how to change and the agent's
// own update command may: Vite+ and yarn. The release is tried from where the
// agent's own installer gets it.
type ownWay struct {
	source   // how the release is found and tried
	launcher string
	dir      string
	paths    []string
	vars     []string
}

func newOwnWay(c agentcopy.Copy, path, pkg string) *ownWay {
	trial := map[string]source{
		codexPackage:    &codexInstaller{},
		opencodePackage: &opencodeInstaller{path: path},
		piPackage:       &piInstaller{path: path},
	}[pkg]
	if trial == nil {
		return nil // Grok's knows npm and its own alone, and could add a second copy
	}
	s := &ownWay{source: trial, launcher: c.Launcher, vars: personEnv(path, filepath.Dir(c.Program))}
	if home := vitePlusHome(c); home != "" {
		packages := filepath.Join(home, "packages")
		s.dir = home
		s.paths = []string{filepath.Join(packages, pkg+".json"), filepath.Join(packages, pkg)}
		// Older ones keep the install's number in the folder's name.
		numbered, _ := filepath.Glob(filepath.Join(packages, pkg+"#*"))
		s.paths = append(s.paths, numbered...)
	} else if global, _, inside := strings.Cut(c.Real, "/node_modules/"); inside && strings.Contains(global+"/", "/yarn/") || strings.Contains(global+"/", "/.yarn/") {
		s.dir = global
		s.paths = []string{filepath.Join(global, "node_modules"), filepath.Join(global, "package.json"), filepath.Join(global, "yarn.lock")}
	} else {
		return nil
	}
	if !writable(s.dir) {
		return nil
	}
	s.paths = append([]string{c.Launcher}, s.paths...)
	return s
}

// vitePlusHome is the folder Vite+ keeps its global packages in, when it
// installed this copy: its commands are links to `vp`, or lead into it.
func vitePlusHome(c agentcopy.Copy) string {
	for _, path := range []string{c.Real, c.Launcher} {
		for dir := filepath.Dir(path); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if filepath.Base(dir) == ".vite-plus" {
				if info, err := os.Stat(filepath.Join(dir, "packages")); err == nil && info.IsDir() {
					return dir
				}
			}
		}
	}
	return ""
}

func (s *ownWay) env() []string             { return s.vars }
func (s *ownWay) Keeps() (string, []string) { return s.dir, s.paths }
func (s *ownWay) Tidy()                     {}

func (s *ownWay) Install(context.Context, string, string) error {
	return errors.New("its own update command did not update it")
}
