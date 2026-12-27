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
	t.Run("claude-latest", func(t *testing.T) { testParkedCask(t, "claude", "claude-code@latest", "2.1.351", "2.1.358") })
	t.Run("agy", func(t *testing.T) { testParkedCask(t, "agy", "antigravity-cli", "1.6.3,123", "1.6.4,124") })
}

func testParkedCask(t *testing.T, id, token, from, to string) {
	for _, mode := range []string{"unpacking", "command replaced", "release replaced", "receipt replaced", "broken with result", "broken without result"} {
		t.Run(mode, func(t *testing.T) {
			home := caskHome(t)
			root := filepath.Join(home, "user's brew")
			room := filepath.Join(root, "Caskroom", token)
			meta := filepath.Join(room, ".metadata")
			launcher := filepath.Join(root, "bin", id)
			previous := filepath.Join(room, from)
			oldMeta := filepath.Join(meta, from)
			brew := filepath.Join(root, "bin", "brew")
			put(t, brew, `#!/bin/sh
echo "$*" >> "$HOME/brew-calls"
for arg; do
  case "$arg" in /*) echo "Invalid cask name" >&2; exit 1;; esac
done
exit 2
`, 0755)
			c := agentcopy.Copy{Root: root, Package: token, Manager: agentcopy.Homebrew, Program: launcher, Launcher: launcher}
			change := &caskChange{From: from, To: to}
			c.Real = change.target(c, from)
			prefix := ""
			if id == "codex" {
				prefix = "codex-cli "
			}
			version, _, _ := strings.Cut(from, ",")
			nextVersion, _, _ := strings.Cut(to, ",")
			if id == "agy" {
				// The wrapper names a second file in the same versioned tree.
				payload := filepath.Join(previous, "antigravity")
				put(t, payload, says(prefix, version), 0755)
				put(t, c.Real, "#!/bin/sh\nexec "+shellquote.Quote(payload)+" \"$@\"\n", 0755)
			} else {
				put(t, c.Real, says(prefix, version), 0755)
			}
			mustSucceed(t, os.Symlink(c.Real, launcher))
			writeReceipt(t, room, from)
			recipe := filepath.Join("20261228", "Casks", token+".json")
			put(t, filepath.Join(oldMeta, recipe), `{"token":"`+token+`","version":"`+from+`"}`, 0600)
			src := &agentCask{root: root, cask: token, launcher: launcher, installed: from, wanted: to}
			kept, err := keep(src.Keeps())
			mustSucceed(t, err)
			cut := &installing{From: version, To: nextVersion, Kept: kept, Copy: c, Cask: change}
			cut.Original, err = revisions(cut.paths())
			mustSucceed(t, err)
			k := ownKeeper(t, id, home, filepath.Dir(launcher))
			mustSucceed(t, k.keepRecord(record{Copy: c, Version: version, Installing: cut}))
			mustSucceed(t, os.Remove(launcher))
			for _, p := range []string{previous, oldMeta} {
				mustSucceed(t, os.Rename(p, p+".upgrading"))
			}
			put(t, filepath.Join(room, to, "partial"), "unpacking", 0600)
			switch mode {
			case "broken with result", "broken without result":
				// A completed brew upgrade no longer leaves a parked original.
				for _, p := range []string{previous, oldMeta} {
					mustSucceed(t, os.RemoveAll(p+".upgrading"))
				}
				next := change.target(c, to)
				put(t, next, "#!/bin/sh\nexit 1\n", 0755)
				mustSucceed(t, os.Symlink(next, launcher))
				writeReceipt(t, room, to)
				if mode == "broken with result" {
					cut.Succeeded = true
					mustSucceed(t, cut.capture())
					mustSucceed(t, k.keepRecord(k.rec))
				}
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
			if mode == "broken with result" {
				if saysNow(launcher) != prefix+version || k.Launching() != nil || k.rec.Installing != nil || present(kept.Dir) || change.verify(c, from) != nil {
					t.Fatalf("verified failed write did not roll back: %+v", k.rec)
				}
				return
			}
			if mode == "unpacking" {
				if saysNow(launcher) != prefix+version || present(filepath.Join(room, to)) || present(kept.Dir) || k.rec.Installing != nil || k.Launching() != nil {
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
			if row == nil || row.LastWorkingVersion != version || row.Version != "" {
				t.Fatal(row)
			}
			receipt := filepath.Join(meta, "INSTALL_RECEIPT.json")
			beforeReceipt, err := fileRevision(receipt)
			mustSucceed(t, err)
			// Execute exactly what Copy command returns, with no download
			// tools available and a brew that refuses paths.
			tools := filepath.Dir(brew)
			for _, name := range []string{"cmp", "ln", "mkdir", "mv", "rm"} {
				path, err := exec.LookPath(name)
				mustSucceed(t, err)
				mustSucceed(t, os.Symlink(path, filepath.Join(tools, name)))
			}
			repair := func() ([]byte, error) {
				cmd := exec.Command("/bin/sh", "-c", row.Command)
				cmd.Dir, cmd.Env = home, []string{"HOME=" + home, "PATH=" + tools}
				return cmd.CombinedOutput()
			}
			// The first copy is cut short, as on a full disk. The same
			// command must still work afterwards.
			copier := filepath.Join(tools, "cp")
			put(t, copier, "#!/bin/sh\nmkdir \"$3\" && echo half > \"$3/half\"\nexit 1\n", 0755)
			if _, err := repair(); err == nil || present(previous) || k.Launching() == nil {
				t.Fatalf("a half copy became the release: %v", err)
			}
			k.Retry()
			k.Pass(context.Background())
			if again := k.shown(context.Background()); again == nil || again.Command != row.Command {
				t.Fatalf("the command changed after a half copy: %+v", again)
			}
			mustSucceed(t, os.Remove(copier))
			whole, err := exec.LookPath("cp")
			mustSucceed(t, err)
			mustSucceed(t, os.Symlink(whole, copier))
			if out, err := repair(); err != nil {
				t.Fatalf("repair: %v: %s", err, out)
			}
			if present(filepath.Join(previous, "half")) {
				t.Fatal("the half copy was kept")
			}
			afterReceipt, err := fileRevision(receipt)
			mustSucceed(t, err)
			if saysNow(launcher) != prefix+version || k.Launching() != nil || beforeReceipt != afterReceipt || !present(kept.Dir) || present(filepath.Join(home, "brew-calls")) {
				t.Fatalf("offline repair failed: %s", row.Command)
			}
			k.Retry()
			k.Pass(context.Background())
			if got := k.status(); got.Version != version || got.Reason != "" || k.Launching() != nil || present(kept.Dir) || k.rec.Installing != nil {
				t.Fatalf("restored executable did not pass its check: %+v", got)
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
