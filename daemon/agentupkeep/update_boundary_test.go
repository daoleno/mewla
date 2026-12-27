//go:build !windows

package agentupkeep

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

func TestServiceChecksItsOwnFilesImmediatelyBeforeUpdate(t *testing.T) {
	for _, mode := range []string{"normal", "prior-disabled", "prior-pin", "late-disabled", "late-pin", "late-cancel", "late-version", "late-unreadable", "late-busy"} {
		t.Run(mode, func(t *testing.T) {
			home := personHome(t)
			s := codexService{home: home + "/.codex"}
			root := s.root()
			bin := home + "/bin/codex"
			put(t, root+"/auto-update-version", "0.174.0-x", 0600)
			mustSucceed(t, os.Symlink("0.174.0-x", root+"/current"))
			put(t, bin, `#!/bin/sh
test "$*" = "app-server daemon update" || exit 42
echo "$*" >> "$CODEX_HOME/calls"
echo 0.180.0-x > "$CODEX_HOME/packages/app-server-daemon/auto-update-version"
ln -sfn 0.180.0-x "$CODEX_HOME/packages/app-server-daemon/current"
echo '{"status":"updated"}'
`, 0755)
			c := &computer{t: t, installed: "0.180.0", latest: "0.180.0"}
			k := c.keeper(t.TempDir())
			k.service = func() backgroundService { return s }
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			change := func() {
				switch {
				case strings.HasSuffix(mode, "disabled"):
					put(t, s.home+"/app-server-daemon/settings.json", `{"updater":{"autoUpdateEnabled":false}}`, 0600)
				case strings.HasSuffix(mode, "pin"):
					put(t, root+"/auto-update-version", "0.170.0-x", 0600)
				case strings.HasSuffix(mode, "cancel"):
					cancel()
				case mode == "late-version":
					mustSucceed(t, relink("0.179.0-x", root+"/current"))
					put(t, root+"/auto-update-version", "0.179.0-x", 0600)
				case mode == "late-unreadable":
					put(t, home+"/.codex/app-server-daemon/settings.json", "{", 0600)
				case mode == "late-busy":
					k.opts.AtWork = func(string) bool { return true }
				}
			}
			if strings.HasPrefix(mode, "prior") {
				change()
			}
			k.check = func(context.Context, trial) (verdict, error) {
				change()
				t.Logf("at-check=%v", s.Left())
				return verdict{Version: c.latest}, nil
			}
			r := record{}
			k.passService(ctx, agentcopy.Copy{Program: bin}, k.path(), &r)
			calls, _ := os.ReadFile(s.home + "/calls")
			t.Logf("policy=%v cancelled=%v calls=%q service=%s", s.Left(), ctx.Err(), calls, s.Version())
			if (len(calls) > 0) != (mode == "normal") {
				t.Error("wrong service write")
			}
		})
	}
}

func TestManagerRechecksAfterTheInstallLock(t *testing.T) {
	for _, s := range []string{"normal", "busy", "disable", "cancel"} {
		t.Run(s, func(t *testing.T) {
			h := newNPMHome(t, "0.177.4", "0.180.0")
			home := personHome(t)
			t.Setenv("CODEX_HOME", home+"/.codex")
			k := h.keeper()
			k.source = codexSource
			k.opts.AtWork = func(string) bool { return exists(home + "/busy") }
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			lock, e := takeInstallLock(ctx, h.state+"/agent-install.lock")
			mustSucceed(t, e)
			done := make(chan struct{})
			go func() { defer close(done); k.Pass(ctx) }()
			h.until("journal", func() bool { return openBook(h.state).records["codex"].Installing != nil })
			switch s {
			case "busy":
				put(t, home+"/busy", "yes", 0600)
			case "disable":
				put(t, home+"/.codex/config.toml", "check_for_update_on_startup = false\n", 0600)
			case "cancel":
				cancel()
			}
			mustSucceed(t, lock.Close())
			select {
			case <-done:
			case <-time.After(6 * time.Second):
				t.Fatal("timeout")
			}
			if s == "cancel" {
				k = h.keeper()
				k.opts.AtWork = func(string) bool { return true }
				k.Pass(context.Background())
			}
			t.Logf("version=%s writes=%q pending=%v", h.says(), h.installs(), k.rec.Installing != nil)
			if s == "normal" {
				if h.says() != "0.180.0" {
					t.Error("update failed")
				}
			} else if h.installs() != "" || h.says() != "0.177.4" {
				t.Error("unexpected write")
			}
		})
	}
}

func TestASecondPrefixMustPassItsOwnTrial(t *testing.T) {
	a := newNPMHome(t, "0.177.4", "0.180.0")
	b := newNPMHome(t, "0.177.4", "0.180.0")
	b.state = a.state
	k := a.keeper()
	k.check = func(_ context.Context, tr trial) (verdict, error) {
		k.opts.AtWork = func(string) bool { return true }
		return verdict{Version: "0.180.0", Resumes: true}, exec.Command(tr.Program, "app-server", "--help").Run()
	}
	k.Pass(context.Background())
	if k.rec.Proof == nil || a.installs() != "" {
		t.Fatal("setup")
	}
	k = b.keeper()
	k.source = codexSource
	checks := 0
	k.check = func(_ context.Context, tr trial) (verdict, error) {
		checks++
		return verdict{Version: "0.180.0"}, exec.Command(tr.Program, "app-server", "--help").Run()
	}
	b.write("npm", strings.Replace(fakeNPM, "echo codex-cli", `if [ "$1" = app-server ]; then exit 47; fi
echo codex-cli`, 1), 0755)
	k.Pass(context.Background())
	err := exec.Command(b.bin("codex"), "app-server", "--help").Run()
	t.Logf("checks-on-B=%d version=%s protocol=%v", checks, b.says(), err)
	if b.installs() != "" || checks == 0 {
		t.Error("used A proof on B")
	}
}

func TestBrainProofBelongsToTheCheckedProgram(t *testing.T) {
	for _, mode := range []string{"same", "other", "unconfirmed", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			c := newBrainComputer()
			k := c.keeper(t, t.TempDir())
			ctx := context.Background()
			x := agentcopy.Copy{Launcher: "/a/claude", Program: "/a/claude", Root: "/a"}
			k.resolve = func(string) (agentcopy.Copy, error) { return x, nil }
			k.followBrain(ctx)
			c.version = "2.1.358"
			c.now = c.now.Add(2 * time.Hour)
			k.followBrain(ctx)
			c.movedNow(t, true, "first proof")
			if mode == "other" {
				x = agentcopy.Copy{Launcher: "/b/claude", Program: "/b/claude", Root: "/b"}
			}
			if mode == "unconfirmed" {
				x.Unconfirmed = true
			}
			if mode == "replaced" {
				k.identify = func(program string) (string, error) { return program + " changed", nil }
			}
			c.checked = errors.New("second copy incompatible")
			k.followBrain(ctx)
			t.Logf("checks=%d source=%s cached=%s launcher=%s", c.checks, k.rec.Brain.Version, k.rec.Brain.Goes, x.Program)
			c.movedNow(t, mode == "same", "moved to different installation")
		})
	}
}

func TestCancelledCheckDoesNotBlockAWorkingCandidate(t *testing.T) {
	h, k, _ := codexThatUpdates(t, becomes("codex-cli ", "0.181.0"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	k.check = func(ctx context.Context, tr trial) (verdict, error) {
		if saysNow(tr.Program) == "codex-cli 0.181.0" {
			cancel()
			return verdict{}, ctx.Err()
		}
		return verdict{Version: "0.180.0"}, nil
	}
	k.Pass(ctx)
	if k.Launching() != nil || h.says() != "0.181.0" {
		t.Fatal("working candidate refused")
	}
	k = h.keeper()
	k.opts.AtWork = func(string) bool { return true }
	k.check = func(context.Context, trial) (verdict, error) { return verdict{}, errors.New("protocol failed") }
	k.Pass(context.Background())
	t.Logf("launch=%s skipped=%s pending=%v", h.says(), k.rec.Skipped, k.rec.Installing != nil)
	if k.Launching() != nil || h.says() != "0.177.4" {
		t.Error("wrong recovery")
	}
}

func TestOwnCommandCannotAuthorizeTheFallback(t *testing.T) {
	home := personHome(t)
	t.Setenv("CODEX_HOME", home+"/.codex")
	h, k, _ := codexThatUpdates(t, "mkdir -p '"+home+"/.codex'; echo 'check_for_update_on_startup = false' > '"+home+"/.codex/config.toml'; exit 1")
	k.source = codexSource
	k.Pass(context.Background())
	if !exists(h.state+"/asked") || h.installs() != "" || h.says() != "0.177.4" || k.status().Reason != ReasonTurnedOff || k.rec.Installing != nil {
		t.Fatalf("manager did not honor new policy: %+v", k.status())
	}
}
