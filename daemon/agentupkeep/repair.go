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

// Restore only the saved release and its launcher. Homebrew owns the
// receipt. Keep the backup until the next pass checks the restored program.
func (cut *installing) reinstallCask() string {
	room := filepath.Join(cut.Copy.Root, "Caskroom", cut.Copy.Package)
	from := cut.From
	if cut.Cask != nil {
		from = cut.Cask.From
		if v, _, _ := strings.Cut(from, ","); v != cut.From || filepath.Base(from) != from || strings.ContainsAny(from, "\n\r") {
			return ""
		}
	}
	old := filepath.Join(room, from)
	for i, p := range cut.Kept.Paths {
		saved := cut.Kept.twin(i)
		if p.Path == room { // 0.5.20 backed up the entire cask
			saved = filepath.Join(saved, from)
		} else if p.Path != old {
			continue
		}
		target := (caskChange{}).target(cut.Copy, from)
		source := filepath.Join(saved, strings.TrimPrefix(target, old+"/"))
		if f, err := os.Stat(source); p.Absent || err != nil || !f.Mode().IsRegular() || f.Mode().Perm()&0111 == 0 {
			return ""
		}
		// Never point the launcher at a missing or different executable, and
		// let a copy cut short (a full disk, Ctrl-C) start again: it becomes
		// the release only once it is whole.
		q, whole := shellquote.Word, filepath.Join(cut.Kept.Dir, "again")
		return "{ test -d " + q(old) + " || { rm -rf " + q(whole) + " && cp -Rp " + q(saved) + " " + q(whole) + " && mv " + q(whole) + " " + q(old) + "; }; }" +
			" && test -x " + q(target) + " && cmp -s " + q(source) + " " + q(target) +
			" && ln -sfn " + q(target) + " " + q(cut.Copy.Launcher)
	}
	return ""
}
