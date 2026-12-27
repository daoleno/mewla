//go:build !windows

package agentupkeep

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeReceipt(t *testing.T, room, version string) {
	t.Helper()
	put(t, filepath.Join(room, ".metadata", "INSTALL_RECEIPT.json"), fmt.Sprintf(`{"source":{"tap":"homebrew/cask","version":%q},"installed_on_request":true}`, version), 0600)
}

func TestRecoverCaskRequiresTheCommandAndItsReceipt(t *testing.T) {
	for _, scenario := range []string{"verified", "unknown exit", "failure", "stale", "lost", "external receipt", "external program", "receipt changes during check"} {
		t.Run(scenario, func(t *testing.T) {
			home := caskHome(t)
			root := filepath.Join(home, "brew")
			room := filepath.Join(root, "Caskroom", "codex")
			bin := filepath.Join(root, "bin")
			launch := filepath.Join(bin, "codex")
			old, target := "2.1.351", "2.1.352"
			previous := filepath.Join(room, old, "bin", "codex")
			next := filepath.Join(room, target, "bin", "codex")
			put(t, previous, says("codex-cli ", old), 0755)
			if err := os.MkdirAll(bin, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(previous, launch); err != nil {
				t.Fatal(err)
			}
			writeReceipt(t, room, old)
			k := ownKeeper(t, "codex", home, bin)
			c, err := k.resolve("codex")
			if err != nil {
				t.Fatal(err)
			}
			src, why := k.source(c, k.path())
			if why != nil {
				t.Fatal(why)
			}
			s := src.(*agentCask)
			s.wanted = target
			kept, err := keep(s.Keeps())
			if err != nil {
				t.Fatal(err)
			}
			put(t, next, says("codex-cli ", target), 0755)
			if err := relink(next, launch); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(previous); err != nil {
				t.Fatal(err)
			}
			receipt := filepath.Join(room, ".metadata", "INSTALL_RECEIPT.json")
			writeReceipt(t, room, target)
			if scenario == "lost" {
				if err := os.Remove(receipt); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "stale" {
				writeReceipt(t, room, old)
			}
			digest, err := binaryDigest(next)
			if err != nil {
				t.Fatal(err)
			}
			cut := &installing{Copy: c, Kept: kept, Cask: &caskChange{From: old, To: target}, From: old, To: target, Digest: digest, Succeeded: scenario != "failure" && scenario != "unknown exit"}
			if scenario != "unknown exit" {
				if err := cut.capture(); err != nil {
					t.Fatal(err)
				}
			}
			if err := k.keepRecord(record{Copy: c, Version: old, Installing: cut}); err != nil {
				t.Fatal(err)
			}
			if scenario == "external receipt" {
				writeReceipt(t, room, "2.1.360")
			}
			if scenario == "external program" {
				put(t, next+".external", says("codex-cli ", "2.1.360"), 0755)
				if err := os.Rename(next+".external", next); err != nil {
					t.Fatal(err)
				}
			}
			r := openBook(k.opts.StateDir).records["codex"]
			checked := false
			k.check = func(context.Context, trial) (verdict, error) {
				checked = true
				if scenario == "receipt changes during check" {
					writeReceipt(t, room, "2.1.360")
					return verdict{}, fmt.Errorf("trial failed")
				}
				return verdict{Version: target}, nil
			}
			k.mend(context.Background(), k.path(), &r)
			hold := scenario == "external program" || scenario == "receipt changes during check"
			if (r.Installing != nil) != hold || r.Skipped != "" || (r.Reason == ReasonRecovery) != hold || hold && !present(kept.Dir) {
				t.Fatal(r)
			}
			var got caskReceipt
			if err := readPreferences(receipt, &got); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "unknown exit":
				if strings.TrimPrefix(saysNow(launch), "codex-cli ") != target || got.Source.Version != target {
					t.Fatal(r)
				}
			case "verified":
				if !checked || strings.TrimPrefix(saysNow(launch), "codex-cli ") != target || got.Source.Version != target || r.Reason != "" {
					t.Fatal(r)
				}
			case "external receipt", "receipt changes during check":
				if got.Source.Version != "2.1.360" || strings.TrimPrefix(saysNow(launch), "codex-cli ") != target {
					t.Fatal(r)
				}
			case "external program":
				if strings.TrimPrefix(saysNow(launch), "codex-cli ") != "2.1.360" || r.Reason != ReasonRecovery {
					t.Fatal(r)
				}
			default:
				if strings.TrimPrefix(saysNow(launch), "codex-cli ") != old || got.Source.Version != old || r.Reason != ReasonFailed || checked {
					t.Fatal(r)
				}
			}
		})
	}
}

// Codex already shipped with a cask path. Use a tar archive with its real
// bin/codex layout and make the fake brew return a realistic info response.
func TestCodexCaskVerifiesTheReceiptEvenWhenTheBinaryWorks(t *testing.T) {
	for _, scenario := range []string{"healthy", "interrupted", "0.5.20 finished", "0.5.20 untouched", "cancel-info", "malformed receipt", "missing receipt", "nonzero exit", "different installed version"} {
		t.Run(scenario, func(t *testing.T) {
			home := caskHome(t)
			root := filepath.Join(home, "brew")
			bin := filepath.Join(root, "bin")
			room := filepath.Join(root, "Caskroom", "codex")
			old := filepath.Join(room, "0.177.4", "bin", "codex")
			from := "0.177.4"
			if scenario == "different installed version" {
				from = "0.176.0"
			}
			put(t, old, says("codex-cli ", from), 0755)
			writeReceipt(t, room, "0.177.4")
			stage := filepath.Join(home, "stage")
			put(t, filepath.Join(stage, "bin", "codex"), says("codex-cli ", "0.180.0"), 0755)
			payload := filepath.Join(home, "payload")
			if err := exec.Command("tar", "-cf", payload, "-C", stage, "bin").Run(); err != nil {
				t.Fatal(err)
			}
			digest, err := binaryDigest(payload)
			if err != nil {
				t.Fatal(err)
			}
			launch := filepath.Join(bin, "codex")
			info := fmt.Sprintf(`{"casks":[{"token":"codex","tap":"homebrew/cask","installed":"0.177.4","version":"0.180.0","pinned":false,"sha256":%q,"artifacts":[{"binary":["bin/codex"],"target":%q},{"generate_completions_from_executable":["bin/codex","completion",{}]}]}]}`, digest, launch)
			put(t, filepath.Join(home, "info"), info, 0600)
			put(t, filepath.Join(home, "case"), scenario, 0600)
			put(t, filepath.Join(bin, "brew"), `#!/bin/sh
set -eu
case "$1" in
 info)
 if test -e "$HOME/first" && test "$(cat "$HOME/case")" = cancel-info; then touch "$HOME/cancel"; sleep 1; fi
 touch "$HOME/first"; cat "$HOME/info";;
 fetch) exit 0;;
 --cache) echo "$HOME/payload";;
 upgrade)
 test "$*" = "upgrade --cask --skip-cask-deps --require-sha codex"
 if test "$(cat "$HOME/case")" = interrupted; then
`+waitForTest+`
 fi
 touch "$HOME/upgraded"
 room="$HOME/brew/Caskroom/codex"
 mkdir -p "$room/0.180.0/bin"
 cp "$HOME/stage/bin/codex" "$room/0.180.0/bin/"
 ln -sf "$room/0.180.0/bin/codex" "$HOME/brew/bin/codex"
 rm "$room/0.177.4/bin/codex"
 receipt="$room/.metadata/INSTALL_RECEIPT.json"
 if test "$(cat "$HOME/case")" = "malformed receipt"; then printf '{' > "$receipt";exit 1;fi
 if test "$(cat "$HOME/case")" = "missing receipt"; then rm "$receipt";exit 1;fi
 echo '{"source":{"tap":"homebrew/cask","version":"0.180.0"},"installed_on_request":true}' > "$receipt"
 if test "$(cat "$HOME/case")" = "nonzero exit"; then exit 1;fi;;
 *) exit 2;;
esac`, 0755)
			if err := os.Symlink(old, launch); err != nil {
				t.Fatal(err)
			}
			k := ownKeeper(t, "codex", home, bin)
			k.outside = nil
			k.service = nil
			k.check = func(_ context.Context, tr trial) (verdict, error) {
				return verdict{Version: strings.TrimPrefix(saysNow(tr.Program), "codex-cli ")}, nil
			}
			if scenario == "interrupted" {
				interruptWriter(t, home, "brew", false)
				k = interruptedKeeper(t, home, "brew")
				if k.rec.Installing == nil || k.rec.Installing.Written != nil {
					t.Fatal(k.rec)
				}
			}
			if strings.HasPrefix(scenario, "0.5.20") {
				// 0.5.20 saved the whole cask and had no result, cask or digest fields.
				c, err := k.resolve("codex")
				mustSucceed(t, err)
				kept, err := keep(filepath.Join(root, "var"), []string{launch, room})
				mustSucceed(t, err)
				original := filepath.Join(root, "var", asideName)
				mustSucceed(t, os.Rename(kept.Dir, original))
				kept.Dir = original
				if scenario == "0.5.20 finished" {
					mustSucceed(t, exec.Command(filepath.Join(bin, "brew"), "upgrade", "--cask", "--skip-cask-deps", "--require-sha", "codex").Run())
				}
				b, err := json.Marshal(map[string]any{"codex": map[string]any{"version": from, "copy": c, "installing": map[string]any{"copy": c, "from": from, "to": "0.180.0", "kept": kept}}})
				mustSucceed(t, err)
				mustSucceed(t, os.WriteFile(filepath.Join(k.opts.StateDir, "agent-updates.json"), b, 0600))
				k.rec = openBook(k.opts.StateDir).records["codex"]
				before, err := fileRevision(room)
				mustSucceed(t, err)
				k.Pass(context.Background())
				after, err := fileRevision(room)
				mustSucceed(t, err)
				if before != after || k.rec.Installing != nil || k.Launching() != nil || present(kept.Dir) || k.rec.Version != strings.TrimPrefix(saysNow(launch), "codex-cli ") {
					t.Fatal(k.rec)
				}
				return
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if scenario == "cancel-info" {
				go func() {
					for !present(filepath.Join(home, "cancel")) {
						select {
						case <-ctx.Done():
							return
						case <-time.After(time.Millisecond):
						}
					}
					cancel()
				}()
			}
			k.Pass(ctx)
			if scenario == "cancel-info" {
				if ctx.Err() == nil || present(filepath.Join(home, "upgraded")) || k.Launching() != nil || saysNow(launch) != "codex-cli "+from {
					t.Fatal("cancellation at final info did not hold the original")
				}
				return
			}
			want, receiptVersion := from, "0.177.4"
			if scenario == "healthy" || scenario == "interrupted" {
				want, receiptVersion = "0.180.0", "0.180.0"
			}
			var receipt caskReceipt
			raw, err := os.ReadFile(filepath.Join(room, ".metadata", "INSTALL_RECEIPT.json"))
			if err != nil || json.Unmarshal(raw, &receipt) != nil || receipt.Source.Version != receiptVersion || k.status().Version != want || saysNow(launch) != "codex-cli "+want {
				t.Fatalf("receipt %s status %+v", raw, k.status())
			}
			if (scenario == "different installed version") == present(filepath.Join(home, "upgraded")) {
				t.Fatal("wrong upgrade decision")
			}
			if scenario != "healthy" && scenario != "interrupted" && k.status().Reason == "" {
				t.Fatal("accepted incomplete install")
			}
		})
	}
}

func caskHome(t *testing.T) string {
	home := personHome(t)
	for _, name := range []string{"HOMEBREW_NO_AUTO_UPDATE", "HOMEBREW_CASK_OPTS", "HOMEBREW_NO_INSTALL_FROM_API"} {
		t.Setenv(name, "")
	}
	return home
}
