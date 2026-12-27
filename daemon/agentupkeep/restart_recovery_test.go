//go:build !windows

package agentupkeep

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

const waitForTest = `
echo started > "$HOME/writing"
for i in $(seq 1 500); do
  if test -f "$HOME/continue"; then break; fi
  sleep .02
done
test -f "$HOME/continue" || exit 1
if test -f "$HOME/stop"; then kill -KILL $$; fi
`

// The launcher's link goes through another link, current, as in the
// standalone installer. The staged copy lives in a separate HOME.
type offlineCodex struct{ *codexInstaller }

func (*offlineCodex) Latest(context.Context) (string, error) { return "0.180.0", nil }

func interruptedKeeper(t *testing.T, home, kind string) *keeper {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	bin := filepath.Join(home, ".local", "bin")
	if kind == "npm" {
		bin = filepath.Join(home, "node", "bin")
	}
	if kind == "brew" {
		bin = filepath.Join(home, "brew", "bin")
	}
	k := ownKeeper(t, "codex", home, bin)
	k.opts.StateDir = filepath.Join(home, "state")
	mustSucceed(t, os.MkdirAll(k.opts.StateDir, 0700))
	k.book = openBook(k.opts.StateDir)
	k.rec = k.book.records["codex"]
	k.outside, k.service = nil, nil
	k.newest = func(context.Context) (string, error) { return "0.180.0", nil }
	k.check = func(_ context.Context, tr trial) (verdict, error) {
		return verdict{Version: strings.TrimPrefix(saysNow(tr.Program), "codex-cli ")}, nil
	}
	if kind == "standalone" {
		k.source = func(c agentcopy.Copy, path string) (source, *left) {
			src, leave := codexInstall(c, path)
			if install, ok := src.(*codexInstaller); ok {
				install.script = []byte(`set -e
r="$CODEX_HOME/packages/standalone"
if test -L "$r/current"; then
` + waitForTest + `
fi
d="$r/releases/0.180.0-x"
mkdir -p "$d/bin" "$CODEX_INSTALL_DIR"
printf '#!/bin/sh\necho codex-cli 0.180.0\n' >"$d/bin/codex"
chmod +x "$d/bin/codex"
ln -sfn "$d" "$r/current"
echo 0.180.0-x >"$r/auto-update-version"
ln -sfn "$r/current/bin/codex" "$CODEX_INSTALL_DIR/codex"`)
				return &offlineCodex{install}, nil
			}
			return src, leave
		}
	}
	return k
}

func TestInterruptedAgentWriter(t *testing.T) {
	if kind := os.Getenv("MEWLA_TEST_UPDATE_WRITER"); kind != "" {
		interruptedKeeper(t, os.Getenv("HOME"), kind).Pass(context.Background())
	}
}

func interruptWriter(t *testing.T, home, kind string, stop bool) {
	t.Helper()
	if stop {
		put(t, filepath.Join(home, "stop"), "", 0600)
	}
	d := exec.Command(os.Args[0], "-test.run=^TestInterruptedAgentWriter$")
	d.Env = append(os.Environ(), "HOME="+home, "MEWLA_TEST_UPDATE_WRITER="+kind)
	mustSucceed(t, d.Start())
	defer func() {
		if d.ProcessState == nil {
			_ = d.Process.Kill()
			_ = d.Wait()
		}
	}()
	for deadline := time.Now().Add(15 * time.Second); !present(filepath.Join(home, "writing")); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("installer never started")
		}
	}
	mustSucceed(t, d.Process.Kill())
	_ = d.Wait()
	put(t, filepath.Join(home, "continue"), "", 0600)
}

func TestCodexStartsAfterTheUpdatingProcessDies(t *testing.T) {
	for _, kind := range []string{"npm", "standalone"} {
		for _, mode := range []string{"installer finishes", "installer stops before writing"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				home := personHome(t)
				if kind == "npm" {
					h := newNPMHome(t, "0.177.4", "0.180.0")
					h.write("npm", strings.Replace(fakeNPM, `echo "$version" >>`, waitForTest+`echo "$version" >>`, 1), 0755)
					mustSucceed(t, os.Rename(h.root, filepath.Join(home, "node")))
				} else {
					root := filepath.Join(home, ".codex", "packages", "standalone")
					old := filepath.Join(root, "releases", "0.177.4-x")
					launcher := filepath.Join(home, ".local", "bin", "codex")
					put(t, filepath.Join(old, "bin", "codex"), says("codex-cli ", "0.177.4"), 0755)
					put(t, filepath.Join(root, "auto-update-version"), "0.177.4-x", 0600)
					mustSucceed(t, os.Symlink(old, filepath.Join(root, "current")))
					mustSucceed(t, os.MkdirAll(filepath.Dir(launcher), 0755))
					mustSucceed(t, os.Symlink(filepath.Join(root, "current", "bin", "codex"), launcher))
				}
				stop := mode != "installer finishes"
				interruptWriter(t, home, kind, stop)
				k := interruptedKeeper(t, home, kind)
				cut := k.rec.Installing
				if cut == nil || cut.Written != nil {
					t.Fatal("writer was not interrupted")
				}
				// A launch can precede the first recovery pass.
				mustSucceed(t, k.Launching())
				want := "0.180.0"
				if stop {
					want = "0.177.4"
				}
				before, err := fileRevision(cut.Copy.Program)
				mustSucceed(t, err)
				k.Pass(context.Background())
				after, err := fileRevision(cut.Copy.Program)
				mustSucceed(t, err)
				if before != after || k.rec.Installing != nil || present(cut.Kept.Dir) || k.status().Version != want {
					t.Fatalf("recovery changed or held %s: %+v", want, k.rec)
				}
				mustSucceed(t, interruptedKeeper(t, home, kind).Launching())
			})
		}
	}
}

func TestWorkingCodexCanStartEvenWhenTheProtocolFails(t *testing.T) {
	h := newNPMHome(t, "0.177.4", "0.180.0")
	k := h.keeper()
	c, err := k.resolve("codex")
	mustSucceed(t, err)
	src, _ := k.source(c, k.path())
	backup, err := keep(src.Keeps())
	mustSucceed(t, err)
	mustSucceed(t, k.keepRecord(record{Copy: c, Version: "0.177.4", Installing: &installing{From: "0.177.4", To: "0.180.0", Copy: c, Kept: backup}}))
	h.npm("install", "-g", "@openai/codex@0.180.0")
	h.set("latest", "0.190.0")
	k.check = func(ctx context.Context, tr trial) (verdict, error) {
		// The read-only check itself cannot keep a working agent from starting.
		mustSucceed(t, k.Launching())
		return verdict{}, errors.New("protocol failed")
	}
	for range 2 {
		k.Pass(context.Background())
		mustSucceed(t, k.Launching())
	}
	if got := k.status(); got.Reason != ReasonRecovery || got.Version != "0.180.0" || !present(backup.Dir) || h.installs() != "0.180.0" {
		t.Fatal(got, h.installs())
	}
	h.npm("install", "-g", "@openai/codex@0.181.0")
	k.check = func(context.Context, trial) (verdict, error) { return verdict{Version: "0.181.0"}, nil }
	k.Retry()
	k.Pass(context.Background())
	if k.rec.Installing != nil || k.status().Version != "0.181.0" || k.status().Reason != "" || present(backup.Dir) || h.installs() != "0.180.0 0.181.0" {
		t.Fatal(k.rec)
	}
}

func TestRestoredProgramCanAnswerOnTheNextPass(t *testing.T) {
	for _, mode := range []string{"slow once", "busy for three looks", "stopped after rollback"} {
		t.Run(mode, func(t *testing.T) {
			h := newNPMHome(t, "0.177.4", "0.180.0")
			h.set("mode", "broken")
			k := h.keeper()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			real := k.version
			slow := true
			k.version = func(ctx context.Context, program string, env []string) (string, error) {
				if slow && h.installs() != "" {
					if h.says() == "0.177.4" {
						if mode == "stopped after rollback" {
							cancel()
							return "", ctx.Err()
						}
						return "", errCheckLate
					}
					if mode == "busy for three looks" {
						return "", errCheckLate
					}
				}
				return real(ctx, program, env)
			}
			k.Pass(ctx)
			if mode == "busy for three looks" {
				k.Pass(ctx)
				k.Pass(ctx)
			}
			slow = false
			if k.rec.Installing == nil || h.says() != "0.177.4" {
				t.Fatal(k.rec)
			}
			k = h.keeper()
			k.check = func(context.Context, trial) (verdict, error) { return verdict{Version: "0.177.4"}, nil }
			k.Pass(context.Background())
			if k.rec.Installing != nil || k.Launching() != nil || h.installs() != "0.180.0" {
				t.Fatal(k.rec)
			}
		})
	}
}
