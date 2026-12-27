//go:build !windows

package agentupkeep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

func TestRecoveryCannotOverwriteAnotherWriter(t *testing.T) {
	for _, scenario := range []string{"missing", "retargeted launcher", "before recovery", "during failure", "during success", "same version different file", "replaced while unreadable"} {
		t.Run(scenario, func(t *testing.T) {
			h := newNPMHome(t, "0.177.4", "0.180.0")
			k := h.keeper()
			copy, err := k.resolve("codex")
			if err != nil {
				t.Fatal(err)
			}
			src, _ := k.source(copy, k.path())
			kept, err := keep(src.Keeps())
			if err != nil {
				t.Fatal(err)
			}
			cut := &installing{From: "0.177.4", To: "0.180.0", Copy: copy, Kept: kept}
			h.npm("install", "-g", "@openai/codex@0.180.0")
			if scenario == "missing" {
				if err := os.Remove(h.bin("codex")); err != nil {
					t.Fatal(err)
				}
			} else if scenario == "retargeted launcher" {
				external := filepath.Join(t.TempDir(), "external")
				put(t, external, says("codex-cli ", "0.181.0"), 0755)
				if err := relink(external, h.bin("codex")); err != nil {
					t.Fatal(err)
				}
			} else if scenario == "before recovery" {
				h.npm("install", "-g", "@openai/codex@0.181.0")
			} else {
				// The updater fetched a newer version than the release tried.
				// The keeper must check it in place, with the launcher held.
				cut.To = "0.179.0"
				if err := cut.capture(); err != nil {
					t.Fatal(err)
				}
				cut.Succeeded = true
			}
			if err := k.keepRecord(record{Version: cut.From, Copy: copy, Installing: cut}); err != nil {
				t.Fatal(err)
			}
			if scenario == "replaced while unreadable" {
				if err := os.Remove(h.bin("codex")); err != nil {
					t.Fatal(err)
				}
				put(t, h.bin("codex"), "#!/bin/sh\nexit 7\n", 0755)
			}
			k = h.keeper()
			k.opts.AtWork = func(string) bool { return true }
			checked := false
			k.check = func(context.Context, trial) (verdict, error) {
				checked = true
				switch scenario {
				case "retargeted launcher", "before recovery":
					return verdict{Version: "0.181.0"}, nil
				case "replaced while unreadable":
					t.Fatal("program did not start")
				case "same version different file":
					target := filepath.Join(h.packages, "codex", "bin", "codex.js")
					put(t, target+".external", says("codex-cli ", "0.180.0")+"# external\n", 0755)
					if err := os.Rename(target+".external", target); err != nil {
						t.Fatal(err)
					}
				default:
					h.npm("install", "-g", "@openai/codex@0.181.0")
				}
				if scenario == "during success" {
					return verdict{Version: "0.180.0"}, nil
				}
				return verdict{}, errors.New("protocol failed")
			}
			k.Pass(context.Background())
			if len(cut.Written) > 0 && scenario != "replaced while unreadable" && !checked {
				t.Fatal("missing final check")
			}
			want := "0.181.0"
			switch scenario {
			case "missing":
				want = ""
				if got := saysNow(copy.Real); got != "codex-cli 0.180.0" {
					t.Fatal("unowned package replaced", got)
				}
			case "same version different file":
				want = "0.180.0"
			case "replaced while unreadable":
				want = ""
			}
			held := scenario != "retargeted launcher" && scenario != "before recovery"
			if (k.Launching() == nil) != (want != "") || present(kept.Dir) != held {
				t.Fatalf("wrong backup or launch decision: %+v", k.rec)
			}
			if got := h.says(); got != want || k.rec.Skipped != "" || (k.rec.Installing != nil) != held || (k.status().Reason == ReasonRecovery) != held {
				t.Fatalf("wanted %s, got %q, record %+v", want, got, k.rec)
			}
		})
	}
}

func TestBackupsInTheSamePrefixAreIndependent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "first")
	put(t, path, "first", 0600)
	a, err := keep(dir, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	b, err := keep(dir, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.drop(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.twin(0)); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateRechecksWhichProgramTheProfileLaunches(t *testing.T) {
	home := personHome(t)
	h := newNPMHome(t, "0.177.4", "0.180.0")
	other := filepath.Join(home, "other", "codex")
	put(t, other, says("codex-cli ", "0.179.0"), 0755)
	t.Setenv("PATH", h.bin("")+":/usr/bin:/bin")
	t.Setenv("ZDOTDIR", home)
	t.Setenv("SHELL", "/bin/bash")
	k := New(Options{StateDir: h.state}).agent("codex")
	k.outside, k.service = nil, nil
	tried := false
	k.check = func(context.Context, trial) (verdict, error) {
		tried = true
		for _, name := range []string{".bash_profile", ".zprofile", ".profile"} {
			put(t, filepath.Join(home, name), "export PATH=\"$HOME/other:$PATH\"\n", 0600)
		}
		return verdict{Version: "0.180.0"}, nil
	}
	k.Pass(context.Background())
	resolved, err := agentcopy.Resolve("codex")
	if err != nil || !tried || h.says() != "0.177.4" || h.installs() != "" || resolved.Program != other || saysNow(other) != "codex-cli 0.179.0" {
		t.Fatalf("wrong launch %v %+v, installs %s", err, resolved, h.installs())
	}
}
