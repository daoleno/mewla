//go:build !windows

package agentupkeep

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/shellquote"
)

func TestCaskInterruptedDuringUnpack(t *testing.T) {
	t.Run("codex", func(t *testing.T) { testParkedCask(t, "codex", "codex", "0.177.4", "0.180.0") })
	t.Run("claude", func(t *testing.T) { testParkedCask(t, "claude", "claude-code", "2.1.351", "2.1.352") })
}

func testParkedCask(t *testing.T, id, token, from, to string) {
	for _, mode := range []string{"unpacking", "command replaced", "release replaced", "receipt replaced"} {
		t.Run(mode, func(t *testing.T) {
			home := caskHome(t)
			root := filepath.Join(home, "my brew")
			room := filepath.Join(root, "Caskroom", token)
			meta := filepath.Join(room, ".metadata")
			launcher := filepath.Join(root, "bin", id)
			previous := filepath.Join(room, from)
			oldMeta := filepath.Join(meta, from)
			brew := filepath.Join(root, "bin", "brew")
			put(t, brew, "#!/bin/sh\nexit 1", 0755)
			c := agentcopy.Copy{Root: root, Package: token, Manager: agentcopy.Homebrew, Program: launcher, Launcher: launcher}
			change := &caskChange{From: from, To: to}
			c.Real = change.target(c, from)
			prefix := ""
			if id == "codex" {
				prefix = "codex-cli "
			}
			put(t, c.Real, says(prefix, from), 0755)
			mustSucceed(t, os.Symlink(c.Real, launcher))
			writeReceipt(t, room, from)
			recipe := filepath.Join("20261228", "Casks", token+".json")
			put(t, filepath.Join(oldMeta, recipe), `{"token":"`+token+`","version":"`+from+`"}`, 0600)
			src := &agentCask{root: root, cask: token, launcher: launcher, installed: from, wanted: to}
			kept, err := keep(src.Keeps())
			mustSucceed(t, err)
			cut := &installing{From: from, To: to, Kept: kept, Copy: c, Cask: change}
			cut.Original, err = revisions(cut.paths())
			mustSucceed(t, err)
			k := ownKeeper(t, id, home, filepath.Dir(launcher))
			mustSucceed(t, k.keepRecord(record{Copy: c, Version: from, Installing: cut}))
			mustSucceed(t, os.Remove(launcher))
			for _, p := range []string{previous, oldMeta} {
				mustSucceed(t, os.Rename(p, p+".upgrading"))
			}
			put(t, filepath.Join(room, to, "partial"), "unpacking", 0600)
			switch mode {
			case "command replaced":
				put(t, launcher, "#!/bin/sh\nexit 1\n", 0755)
			case "release replaced":
				put(t, filepath.Join(previous+".upgrading", "other"), "changed", 0600)
			case "receipt replaced":
				writeReceipt(t, room, "9.9.9")
			}
			all := []string{room, launcher}
			before, err := revisions(all)
			mustSucceed(t, err)
			k.Pass(context.Background())
			if mode == "unpacking" {
				if saysNow(launcher) != prefix+from || present(filepath.Join(room, to)) || present(kept.Dir) || k.rec.Installing != nil || k.Launching() != nil {
					t.Fatal(k.rec)
				}
				for _, i := range []int{1, 3, 5} {
					path := kept.Paths[i].Path
					rev, err := fileRevision(path)
					if err != nil || rev != cut.Original[i] || present(path+".upgrading") {
						t.Fatalf("original not restored at %s", path)
					}
				}
				return
			}
			after, err := revisions(all)
			mustSucceed(t, err)
			if !slices.Equal(before, after) || !present(kept.Dir) {
				t.Fatal("overwrote a different installation")
			}
			row := k.shown(context.Background())
			if row == nil || row.LastWorkingVersion != from || row.Version != "" {
				t.Fatal(row)
			}
			args, ok := shellquote.Fields(row.Command)
			if !ok || len(args) < 2 || !slices.Equal(args[2:], []string{brew, "reinstall", "--cask", "--skip-cask-deps", "--require-sha", filepath.Join(kept.twin(3), recipe)}) {
				t.Fatal(row.Command)
			}
			put(t, filepath.Join(kept.twin(3), recipe), `{"token":"other","version":"9.9.9"}`, 0600)
			if k.shown(context.Background()).Command != "" {
				t.Fatal("offered a different cask recipe")
			}
		})
	}
}

func TestRepairCommandTargetsTheOriginalInstallation(t *testing.T) {
	for _, kind := range []string{"npm", "standalone"} {
		t.Run(kind, func(t *testing.T) {
			home := personHome(t)
			root := filepath.Join(home, "a 'quoted' prefix")
			bin := filepath.Join(root, "bin")
			cmd := filepath.Join(bin, "codex")
			put(t, cmd, "#!/bin/sh\nexit 1\n", 0755)
			c := agentcopy.Copy{Launcher: cmd, Program: cmd, Root: root, Manager: agentcopy.NPM, Package: codexPackage}
			// Fake commands print their arguments, with no network or install.
			if kind == "npm" {
				put(t, filepath.Join(bin, "npm"), "#!/bin/sh\nprintf '%s\\n' \"$@\"\n", 0755)
			} else {
				c.Root = filepath.Join(root, "packages", "standalone")
				c.Manager, c.Package = agentcopy.Installer, ""
				put(t, filepath.Join(bin, "curl"), `#!/bin/sh
test "$*" = "-fsSL https://chatgpt.com/codex/install.sh" || exit 1
echo 'printf "%s\n" "$CODEX_HOME" "$CODEX_INSTALL_DIR" "$@"'
`, 0755)
			}
			k := ownKeeper(t, "codex", home, bin)
			cut := &installing{Copy: c, From: "0.177.4", To: "0.180.0"}
			mustSucceed(t, k.keepRecord(record{Installing: cut, Copy: c, Reason: ReasonRecovery}))
			row := k.shown(context.Background())
			if row == nil || row.Version != "" || row.LastWorkingVersion != cut.From || row.Command == "" {
				t.Fatal(row)
			}
			command := exec.Command("/bin/sh", "-c", row.Command)
			command.Env = []string{"HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin"}
			out, err := command.CombinedOutput()
			mustSucceed(t, err)
			want := []string{"install", "-g", "--prefix", root, "@openai/codex@0.177.4"}
			if kind == "standalone" {
				want = []string{root, bin, "--release", "0.177.4"}
			}
			if string(out) != strings.Join(want, "\n")+"\n" {
				t.Fatalf("got %q from %s", out, row.Command)
			}
			put(t, cmd, says("codex-cli ", "0.181.0"), 0755)
			if row := k.shown(context.Background()); row.Version != "0.181.0" || row.Command != "" || row.LastWorkingVersion != "" {
				t.Fatal(row)
			}
			if (&installing{Copy: c, From: "0.1.0; echo no"}).repairCommand("codex") != "" {
				t.Fatal("unsafe release accepted")
			}
		})
	}
}

func TestBrokenNativeClaudeOffersItsLastWorkingRelease(t *testing.T) {
	home := updateHome(t)
	bin := filepath.Join(home, ".local", "bin")
	program := filepath.Join(bin, "claude")
	root := filepath.Join(home, ".local", "share", "claude")
	put(t, program, "#!/bin/sh\nexit 1\n", 0755)
	put(t, filepath.Join(bin, "curl"), `#!/bin/sh
test "$*" = "-fsSL https://claude.ai/install.sh" || exit 1
echo 'test "$#" = 1 && echo "$1"'
`, 0755)
	k := ownKeeper(t, "claude", home, bin)
	c := agentcopy.Copy{Launcher: program, Program: program, Root: root, Manager: agentcopy.Installer}
	cut := &installing{Copy: c, From: "2.1.351", To: "2.1.358"}
	mustSucceed(t, k.keepRecord(record{Copy: c, Installing: cut}))
	k.Pass(context.Background())
	row := k.shown(context.Background())
	if row == nil || row.Version != "" || row.LastWorkingVersion != cut.From || row.Command == "" {
		t.Fatal(row)
	}
	repair := exec.Command("/bin/sh", "-c", row.Command)
	repair.Env = []string{"HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin"}
	out, err := repair.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != cut.From {
		t.Fatalf("command: %s, got %q: %v", row.Command, out, err)
	}
}
