//go:build !windows

package agentupkeep

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

// The third column includes an intact package with a launcher that now
// belongs to someone else. Absence of a launcher is tested separately:
// hiding an intact one from PATH must not change a decision.
func TestRecoveryMatrix(t *testing.T) {
	type outcome string
	const (
		keepFiles outcome = "keep"
		restore   outcome = "restore"
	)
	// Each triple is ordered: resolves, hidden by PATH, redirected.
	type triple [3]outcome
	for _, row := range []struct {
		disk                       string
		legacy, unwritten, written triple
	}{
		{"From", triple{keepFiles, keepFiles, keepFiles}, triple{keepFiles, keepFiles, keepFiles}, triple{keepFiles, keepFiles, keepFiles}},
		{"To", triple{keepFiles, keepFiles, keepFiles}, triple{keepFiles, keepFiles, keepFiles}, triple{keepFiles, keepFiles, keepFiles}},
		{"third", triple{keepFiles, keepFiles, keepFiles}, triple{keepFiles, keepFiles, keepFiles}, triple{keepFiles, keepFiles, keepFiles}},
		{"partial", triple{keepFiles, keepFiles, keepFiles}, triple{keepFiles, keepFiles, keepFiles}, triple{restore, restore, keepFiles}},
		{"unpacking", triple{keepFiles, keepFiles, keepFiles}, triple{restore, restore, keepFiles}, triple{restore, restore, keepFiles}},
		{"unreadable", triple{keepFiles, keepFiles, keepFiles}, triple{keepFiles, keepFiles, keepFiles}, triple{keepFiles, keepFiles, keepFiles}},
		{"missing", triple{keepFiles, keepFiles, keepFiles}, triple{keepFiles, keepFiles, keepFiles}, triple{restore, restore, keepFiles}},
		{"To-does-not-start", triple{keepFiles, keepFiles, keepFiles}, triple{keepFiles, keepFiles, keepFiles}, triple{restore, restore, keepFiles}},
	} {
		for i, format := range []string{"v0.5.20", "no-Written", "Written"} {
			for j, launch := range []string{"resolves", "hidden", "elsewhere"} {
				want := []triple{row.legacy, row.unwritten, row.written}[i][j]
				t.Run(format+"/"+row.disk+"/"+launch+"/"+string(want), func(t *testing.T) {
					const from, to = "0.177.4", "0.180.0"
					h := newNPMHome(t, from, to)
					k := h.keeper()
					copy, err := k.resolve("codex")
					mustSucceed(t, err)
					src, _ := k.source(copy, k.path())
					dir := filepath.Join(h.packages, "codex")
					manifest := filepath.Join(dir, "package.json")
					declare := func(v string) { put(t, manifest, fmt.Sprintf(`{"name":"@openai/codex","version":%q}`, v), 0600) }
					declare(from)
					kept, err := keep(src.Keeps())
					mustSucceed(t, err)
					cut := &installing{Copy: copy, From: from, To: to, Kept: kept}
					if i != 0 {
						cut.Original, err = revisions(cut.paths())
						mustSucceed(t, err)
					}
					switch row.disk {
					case "unpacking":
						mustSucceed(t, os.Remove(copy.Launcher))
						mustSucceed(t, os.Rename(dir, filepath.Join(h.packages, ".codex-aBcDeFgH")))
						put(t, filepath.Join(dir, "partial"), "unpacking", 0600)
					case "missing", "partial":
						mustSucceed(t, os.RemoveAll(dir))
						if row.disk == "partial" {
							mustSucceed(t, os.Mkdir(dir, 0700))
						}
					case "To", "third", "unreadable", "To-does-not-start":
						if row.disk == "To-does-not-start" {
							h.set("mode", "broken")
						}
						h.npm("install", "-g", "@openai/codex@"+to)
						declare(to)
					}
					if i == 2 {
						cut.Succeeded = true
						mustSucceed(t, cut.capture())
					}
					// Changes made by another writer must not be adopted on restart.
					if row.disk == "third" {
						h.npm("install", "-g", "@openai/codex@0.181.0")
						declare("0.181.0")
					}
					if row.disk == "unreadable" {
						put(t, manifest, "{", 0600)
					}
					if j == 2 {
						other := filepath.Join(t.TempDir(), "other")
						put(t, other, says("codex-cli ", "0.190.0"), 0755)
						mustSucceed(t, relink(other, copy.Launcher))
					}
					if i == 0 {
						// Exactly the keys used before the writer recorded revisions.
						b, e := json.Marshal(map[string]any{"codex": map[string]any{"copy": copy, "version": from, "passed": to, "installing": map[string]any{"copy": copy, "from": from, "to": to, "kept": kept}}})
						mustSucceed(t, e)
						mustSucceed(t, os.WriteFile(filepath.Join(h.state, "agent-updates.json"), b, 0600))
					} else {
						mustSucceed(t, k.keepRecord(record{Copy: copy, Version: from, Installing: cut}))
					}
					k = h.keeper()
					if j == 1 {
						k.resolve = func(string) (agentcopy.Copy, error) { return agentcopy.Copy{}, exec.ErrNotFound }
						k.path = func() string { return "/usr/bin:/bin" }
					}
					k.check = func(ctx context.Context, tr trial) (verdict, error) {
						v, err := k.installedVersion(ctx, k.path(), copy)
						return verdict{Version: v}, err
					}
					before, e := revisions(cut.paths())
					mustSucceed(t, e)
					r := k.rec
					k.mend(context.Background(), k.path(), &r)
					after, e := revisions(cut.paths())
					mustSucceed(t, e)
					if want == restore {
						if h.says() != from || r.Installing != nil {
							t.Fatalf("restore: %s %+v", h.says(), r)
						}
						return
					}
					if !slices.Equal(before, after) {
						t.Fatal("changed an installation that should be kept")
					}
					runs := j == 2 || (row.disk != "unpacking" && row.disk != "missing" && row.disk != "partial" && row.disk != "To-does-not-start")
					if (k.Launching() == nil) != runs || (r.Installing == nil) != runs || (r.Reason == ReasonRecovery) == runs || present(kept.Dir) == runs {
						t.Fatalf("wrong launch or backup for running=%v: %+v", runs, r)
					}
					if r.Installing != nil && i != 2 && r.Installing.Written != nil {
						t.Fatal("recovery fabricated a writer observation")
					}
				})
			}
		}
	}
}

func mustSucceed(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryReadsThePackageEvenWhenTheLauncherIsGone(t *testing.T) {
	for _, mode := range []string{"hidden", "absent-new", "redirect-broken", "replaced", "manifest-only", "foreign-identical-launcher", "redirected-package", "unreadable-program"} {
		t.Run(mode, func(t *testing.T) {
			h := newNPMHome(t, "0.177.4", "0.180.0")
			k := h.keeper()
			c, err := k.resolve("codex")
			mustSucceed(t, err)
			src, _ := k.source(c, k.path())
			a, e := keep(src.Keeps())
			mustSucceed(t, e)
			cut := &installing{Copy: c, Kept: a, From: "0.177.4", To: "0.180.0"}
			cut.Original, err = revisions(cut.paths())
			mustSucceed(t, err)
			mustSucceed(t, k.keepRecord(record{Copy: c, Version: cut.From, Installing: cut}))
			h.npm("install", "-g", "@openai/codex@0.181.0")
			switch mode {
			case "absent-new":
				mustSucceed(t, os.Remove(c.Program))
			case "redirect-broken":
				mustSucceed(t, relink(filepath.Join(h.root, "unmounted"), c.Program))
			case "replaced":
				put(t, c.Real, "#!/bin/sh\n# PERSONAL\nexit 1\n", 0755)
			case "redirected-package":
				dir := filepath.Join(h.packages, "codex")
				mustSucceed(t, os.Rename(dir, dir+".other"))
				mustSucceed(t, os.Symlink(dir+".other", dir))
				mustSucceed(t, os.Remove(c.Program))
				put(t, filepath.Join(dir, "package.json"), `{"name":"@openai/codex","version":"0.180.0"}`, 0600)
				mustSucceed(t, os.Remove(c.Real))
			case "unreadable-program":
				put(t, filepath.Join(h.packages, "codex", "package.json"), `{"name":"@openai/codex","version":"0.180.0"}`, 0600)
				mustSucceed(t, os.Chmod(c.Real, 0000))
			case "manifest-only":
				mustSucceed(t, os.Remove(c.Program))
				mustSucceed(t, os.Remove(c.Real))
				put(t, filepath.Join(h.packages, "codex", "package.json"), `{"name":"@openai/codex","version":"0.181.0"}`, 0600)
			case "foreign-identical-launcher":
				put(t, filepath.Join(h.packages, "codex", "package.json"), `{"name":"other","version":"0.180.0"}`, 0600)
			}
			before, e := revisions(cut.paths())
			mustSucceed(t, e)
			k = h.keeper()
			k.resolve = func(string) (agentcopy.Copy, error) { return agentcopy.Copy{}, errors.New("not on PATH") }
			k.Pass(context.Background())
			after, e := revisions(cut.paths())
			mustSucceed(t, e)
			got := k.shown(context.Background())
			if !slices.Equal(before, after) || got == nil || got.Reason != ReasonRecovery || k.rec.Installing == nil || k.rec.Installing.Written != nil || !present(a.Dir) {
				t.Fatalf("ambiguous install: %+v", got)
			}
		})
	}
}

func TestRecoveryLeavesAnUnrelatedParkedPackageAlone(t *testing.T) {
	h := newNPMHome(t, "0.177.4", "0.180.0")
	k := h.keeper()
	c, err := k.resolve("codex")
	mustSucceed(t, err)
	src, _ := k.source(c, k.path())
	kept, err := keep(src.Keeps())
	mustSucceed(t, err)
	cut := &installing{Copy: c, Kept: kept, From: "0.177.4", To: "0.180.0"}
	cut.Original, err = revisions(cut.paths())
	mustSucceed(t, err)
	parked := filepath.Join(h.packages, ".codex-aBcDeFgH")
	mustSucceed(t, os.Rename(filepath.Join(h.packages, "codex"), parked))
	put(t, filepath.Join(parked, "external"), "new", 0600)
	r := record{Copy: c, Version: cut.From, Installing: cut}
	mustSucceed(t, k.keepRecord(r))
	k.mend(context.Background(), k.path(), &r)
	if h.says() != "" || !present(filepath.Join(parked, "external")) || !present(kept.Dir) {
		t.Fatal("reused or removed somebody else's directory")
	}
}
