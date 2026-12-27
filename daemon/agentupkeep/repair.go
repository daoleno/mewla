package agentupkeep

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/shellquote"
)

// A command for the person to copy, never run by the keeper. Use the
// recorded prefix even if a different Node or brew is now first on PATH.
func (cut *installing) repairCommand(id string) string {
	c := cut.Copy
	if !stable(cut.From) || !filepath.IsAbs(c.Root) || strings.ContainsAny(c.Root+c.Launcher+cut.Kept.Dir, "\r\n\x00") {
		return ""
	}
	v := strings.TrimPrefix(cut.From, "v")
	switch c.Manager {
	case agentcopy.NPM:
		switch c.Package {
		case codexPackage, grokPackage, opencodePackage, piPackage:
			flags := (&nodePackage{manager: c.Manager, name: c.Package}).flags()
			args := append([]string{"npm install -g --prefix", shellquote.Word(c.Root)}, flags...)
			return strings.Join(append(args, c.Package+"@"+v), " ")
		}
	case agentcopy.Installer:
		if id == "claude" {
			// The installed command itself may no longer run.
			return "curl -fsSL https://claude.ai/install.sh | bash -s -- " + v
		}
		if id == "codex" && filepath.IsAbs(c.Launcher) {
			home := filepath.Dir(filepath.Dir(c.Root))
			return "curl -fsSL " + codexInstallerURL + " | env CODEX_HOME=" + shellquote.Word(home) + " CODEX_INSTALL_DIR=" + shellquote.Word(filepath.Dir(c.Launcher)) + " sh -s -- --release " + v
		}
	case agentcopy.Homebrew:
		if !c.Formula {
			switch c.Package {
			case "codex", "claude-code", "claude-code@latest", "antigravity-cli":
				return cut.reinstallCask()
			}
		}
	}
	return ""
}

// Homebrew reinstalls the current release by token. Use the exact caskfile
// saved before the upgrade instead. Never substitute today's recipe.
func (cut *installing) reinstallCask() string {
	c := cut.Copy
	room := filepath.Join(c.Root, "Caskroom", c.Package)
	version := cut.From
	if cut.Cask != nil {
		version = cut.Cask.From
		if display, _, _ := strings.Cut(version, ","); display != cut.From || filepath.Base(version) != version {
			return ""
		}
	}
	for i, p := range cut.Kept.Paths {
		if p.Absent {
			continue
		}
		dir := cut.Kept.twin(i)
		switch p.Path {
		case room: // 0.5.20 backed up the entire cask
			dir = filepath.Join(dir, ".metadata", version)
		case filepath.Join(room, ".metadata", version):
		default:
			continue
		}
		times, _ := os.ReadDir(dir)
		for j := len(times) - 1; j >= 0; j-- {
			if !times[j].IsDir() {
				continue
			}
			for _, ext := range []string{".json", ".rb"} {
				recipe := filepath.Join(dir, times[j].Name(), "Casks", c.Package+ext)
				if f, err := os.Lstat(recipe); err != nil || !f.Mode().IsRegular() || strings.ContainsAny(recipe, "\n\r") {
					continue
				}
				if ext == ".json" {
					var saved struct{ Token, Version string }
					if readPreferences(recipe, &saved) != nil || saved.Token != c.Package || saved.Version != version {
						continue
					}
				}
				return "HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK=1 " + shellquote.Word(filepath.Join(c.Root, "bin", "brew")) + " reinstall --cask --skip-cask-deps --require-sha " + shellquote.Word(recipe)
			}
		}
	}
	return ""
}
