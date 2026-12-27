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
	"github.com/daoleno/mewla/daemon/hostdeps"
	"github.com/daoleno/mewla/daemon/work"
)

// Exercise the production staging command, both protocol readers and the
// actual swap. Only the conversation itself is simulated by the verdict.
func TestNativeUpdaterOnADisposableInstallation(t *testing.T) {
	root := t.TempDir()
	for _, v := range []string{"2.1.351", "2.1.352", "2.1.358", "2.1.360", "1.6.3", "1.6.4"} {
		cmd := exec.Command("go", "build", "-ldflags", "-X main.version="+v, "-o", filepath.Join(root, v), "./testdata/native")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	for _, scenario := range []string{"default", "stable", "latest", "agy", "busy", "launch-in-stage", "disable", "change-channel", "external", "failed-trial", "failed-install", "downgrade", "pinned", "split-PATH", "partial-login", "agy-failed-install", "agy-missing", "agy-external", "agy-after-swap",
		"claude-final-check", "claude-self-update", "claude-link-before-journal", "claude-slow-restore",
	} {
		t.Run(scenario, func(t *testing.T) {
			home := updateHome(t)
			t.Setenv("PRIVATE_TEST_SETTING", "stay out of the trial")
			bin := filepath.Join(home, ".local", "bin")
			mustSucceed(t, os.MkdirAll(bin, 0755))
			id, from, to := "claude", "2.1.351", "2.1.358"
			if scenario == "stable" {
				to = "2.1.352"
			}
			if scenario == "stable" || scenario == "latest" {
				put(t, filepath.Join(home, ".claude", "settings.json"), `{"autoUpdatesChannel":"`+scenario+`"}`, 0600)
			}
			if strings.HasPrefix(scenario, "agy") {
				id, from, to = "agy", "1.6.3", "1.6.4"
				put(t, filepath.Join(home, ".gemini", "antigravity-cli", "updater", "update.lock"), "", 0600)
				site, _ := releases(t, `{"version":"1.6.4"}`, "")
				swap(t, &agyManifestURL, site)
			} else {
				site, _ := releases(t, to, "")
				swap(t, &claudeChannelURL, site+"/%s")
			}
			program := filepath.Join(bin, id)
			original := program
			if id == "claude" {
				original = filepath.Join(home, ".local", "share", "claude", "versions", from)
				mustSucceed(t, os.MkdirAll(filepath.Dir(original), 0755))
				mustSucceed(t, os.Symlink(original, program))
			}
			mustSucceed(t, copyFile(filepath.Join(root, from), original, 0755))
			other := filepath.Join(home, "other", id)
			put(t, other, says("", "2.1.354"), 0755)
			k := ownKeeper(t, id, home, bin, filepath.Dir(other))
			k.trials = filepath.Join(root, "trials")
			k.outside = nil
			now := time.Now()
			k.now = func() time.Time { return now }
			ctx := context.Background()
			k.Pass(ctx)
			if k.rec.BehindSince.IsZero() || saysNow(program) != from {
				t.Fatal("no grace period", k.rec)
			}
			now = now.Add(25 * time.Hour)
			if scenario == "agy-missing" || scenario == "agy-external" || scenario == "agy-after-swap" {
				interruptedNative(t, k, root, program, scenario)
				return
			}
			if strings.HasPrefix(scenario, "claude-") {
				interruptedClaude(t, k, root, program, original, scenario)
				return
			}
			checks := 0
			k.check = func(ctx context.Context, tr trial) (verdict, error) {
				checks++
				v := saysNow(tr.Program)
				if v != to {
					t.Fatalf("trial version %q", v)
				}
				if id == "agy" {
					mustSucceed(t, work.CheckAntigravityACP(ctx, tr.Program, tr.Dir, trialEnv(tr.Dir, tr.PATH, "AGY_CLI_DISABLE_AUTO_UPDATE=true"), v))
				} else {
					list, err := work.ReadClaudeModels(ctx, tr.Program, tr.Dir, trialEnv(tr.Dir, tr.PATH))
					if err != nil || len(list) != 1 || list[0].Value != "model-"+v {
						t.Fatalf("models %v: %v", list, err)
					}
				}
				if tr.Program != program {
					switch scenario {
					case "busy":
						k.opts.AtWork = func(string) bool { return true }
					case "launch-in-stage":
						mustSucceed(t, k.Launching())
					case "disable":
						put(t, filepath.Join(home, ".claude", "settings.json"), `{"env":{"DISABLE_UPDATES":"1"}}`, 0600)
					case "change-channel":
						put(t, filepath.Join(home, ".claude", "settings.json"), `{"autoUpdatesChannel":"stable"}`, 0600)
					case "external":
						next := filepath.Join(filepath.Dir(original), "2.1.360")
						put(t, next, says("", "2.1.360"), 0755)
						mustSucceed(t, relink(next, program))
					case "failed-trial":
						return verdict{}, errors.New("bad trial")
					}
				} else if strings.HasSuffix(scenario, "failed-install") {
					return verdict{}, errors.New("bad installed protocol")
				}
				return verdict{Version: v, Resumes: tr.Old != "" && id == "claude"}, nil
			}
			want := from
			switch scenario {
			case "default", "latest", "stable", "agy":
				want = to
			case "external":
				want = "2.1.360"
			case "downgrade":
				k.rec.Version = "2.1.354"
				k.Retry()
			case "pinned":
				put(t, filepath.Join(home, ".claude", "settings.json"), `{"minimumVersion":"2.1.351"}`, 0600)
				k.Retry()
			case "split-PATH":
				// The login profile chooses another executable with an
				// independent installation policy. Neither copy may move.
				profile := t.TempDir()
				t.Setenv("HOME", profile)
				t.Setenv("ZDOTDIR", profile)
				t.Setenv("SHELL", "/bin/bash")
				t.Setenv("PATH", k.path())
				for _, file := range []string{".bash_profile", ".zprofile", ".profile"} {
					put(t, filepath.Join(profile, file), "export PATH=\""+filepath.Dir(other)+":$PATH\"\n", 0600)
				}
				k.resolve = agentcopy.Resolve
				if c, err := k.resolve(id); err != nil || c.Program != other {
					t.Fatalf("login shell resolved %+v: %v", c, err)
				}
			case "partial-login":
				defer hostdeps.SetLoginShellProbe(func(string, string) ([]string, error) { return []string{"/partial"}, nil })()
				k.Retry()
			}
			k.Pass(ctx)
			if got := saysNow(program); got != want || saysNow(other) != "2.1.354" || k.rec.Installing != nil || want == to && checks != 2 {
				t.Fatalf("got %q, want %q, checks %d, %+v", got, want, checks, k.rec)
			}
			if strings.Contains(scenario, "failed-") {
				before := checks
				k.Pass(ctx)
				if k.rec.Skipped != to || k.rec.Reason != ReasonSkipped || checks != before || k.rec.Proof != nil && k.rec.Proof.Resumes {
					t.Fatal(k.rec)
				}
			}
			if scenario == "partial-login" && (k.rec.Reason != ReasonSettings || checks != 0) {
				t.Fatal(k.rec)
			}
			if (scenario == "busy" || scenario == "launch-in-stage") && !k.status().Waiting {
				t.Fatal(k.rec)
			}
		})
	}
}

func interruptedNative(t *testing.T, k *keeper, root, program, scenario string) {
	t.Helper()
	r := k.rec
	source, leave := k.source(r.Copy, k.path())
	if leave != nil {
		t.Fatal(leave)
	}
	saved, err := keep(source.Keeps())
	mustSucceed(t, err)
	r.Installing = &installing{From: "1.6.3", To: "1.6.4", Copy: r.Copy, Kept: saved}
	mustSucceed(t, k.keepRecord(r))
	mustSucceed(t, os.Remove(program))
	if scenario == "agy-external" {
		put(t, program, says("", "1.6.6"), 0755)
	}
	if scenario == "agy-after-swap" {
		mustSucceed(t, copyFile(filepath.Join(root, "1.6.4"), program, 0755))
	}
	restart := New(k.opts).agent("agy")
	restart.trials, restart.resolve = k.trials, k.resolve
	restart.check = func(context.Context, trial) (verdict, error) {
		if scenario == "agy-after-swap" {
			put(t, program, says("", "1.6.6"), 0755)
		}
		return verdict{}, errors.New("failed check")
	}
	rec := restart.rec
	restart.mend(context.Background(), k.path(), &rec)
	want := "1.6.6"
	if scenario == "agy-missing" {
		// Do not undo an uninstall. The other copy in this test's PATH
		// can start. Only a genuinely missing command should be refused.
		want = ""
		other, err := restart.resolve("agy")
		mustSucceed(t, err)
		if other.Program == program || saysNow(other.Program) != "2.1.354" {
			t.Fatal(other)
		}
		mustSucceed(t, restart.Launching())
		restart.resolve = func(string) (agentcopy.Copy, error) { return agentcopy.Copy{}, exec.ErrNotFound }
		if restart.Launching() == nil {
			t.Fatal("missing program admitted")
		}
	} else {
		mustSucceed(t, restart.Launching())
	}
	if saysNow(program) != want || rec.Skipped != "" || rec.Installing == nil || !present(saved.Dir) {
		t.Fatal(rec)
	}
}

func interruptedClaude(t *testing.T, k *keeper, root, program, original, mode string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	want := "2.1.358"
	check := func(_ context.Context, tr trial) (verdict, error) {
		return verdict{Version: saysNow(tr.Program), Resumes: tr.Old != ""}, nil
	}
	k.check = func(ctx context.Context, tr trial) (verdict, error) {
		if tr.Program != program {
			return check(ctx, tr)
		}
		if mode == "claude-slow-restore" {
			return verdict{}, errors.New("incompatible candidate")
		}
		cancel()
		return verdict{}, ctx.Err()
	}
	real := k.version
	slow := false
	k.version = func(ctx context.Context, p string, env []string) (string, error) {
		if mode == "claude-slow-restore" && !slow && k.rec.Installing != nil && present(k.rec.Installing.Kept.Dir+"/0-broken") && p == program {
			slow = true
			return "", errCheckLate
		}
		return real(ctx, p, env)
	}
	k.Pass(ctx)
	cut := k.rec.Installing
	if cut == nil {
		t.Fatal("expected interrupted install")
	}
	switch mode {
	case "claude-slow-restore":
		if !slow {
			t.Fatal("did not delay the restored version")
		}
		want = "2.1.351"
	case "claude-link-before-journal":
		cut.Written, cut.Succeeded = nil, false
		mustSucceed(t, k.keepRecord(k.rec))
	case "claude-self-update":
		want = "2.1.360"
		next := filepath.Join(filepath.Dir(original), want)
		mustSucceed(t, copyFile(filepath.Join(root, want), next, 0755))
		mustSucceed(t, relink(next, program))
	}
	before, err := fileRevision(program)
	mustSucceed(t, err)
	restart := New(k.opts).agent("claude")
	restart.resolve, restart.path, restart.check, restart.now, restart.trials, restart.outside = k.resolve, k.path, check, k.now, k.trials, nil
	mustSucceed(t, restart.Launching())
	restart.Pass(context.Background())
	mustSucceed(t, restart.Launching())
	after, err := fileRevision(program)
	mustSucceed(t, err)
	if before != after || saysNow(program) != want || restart.status().Version != want || restart.rec.Installing != nil || present(cut.Kept.Dir) {
		t.Fatalf("wanted %s left in place, got %+v", want, restart.rec)
	}
}
