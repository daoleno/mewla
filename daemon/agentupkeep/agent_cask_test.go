//go:build !windows

package agentupkeep

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHomebrewUpdatesOnlyTheInspectedCask(t *testing.T) {
	for _, scenario := range []string{"stable", "latest", "pinned", "new dependency", "recipe changed", "foreign receipt", "new preference", "bad download", "installed check failed", "lost receipt", "malformed receipt", "cancel-info", "stale receipt", "nonzero exit", "wrong version", "busy during final query", "disabled during final query", "foreign during final query", "external after swap"} {
		t.Run(scenario, func(t *testing.T) {
			home := updateHome(t)
			root := filepath.Join(home, "brew")
			bin := filepath.Join(root, "bin")
			cask := "claude-code"
			if scenario == "latest" {
				cask += "@latest"
			}
			room := filepath.Join(root, "Caskroom", cask)
			program := filepath.Join(bin, "claude")
			old := filepath.Join(room, "2.1.351", "claude")
			from := "2.1.351"
			if scenario == "wrong version" {
				from = "2.1.350"
			}
			put(t, old, selfUpdating("", from, "exit 1"), 0755)
			put(t, filepath.Join(home, "scenario"), scenario, 0600)
			put(t, filepath.Join(room, "unrelated", "preserve"), "other version", 0600)
			if err := os.MkdirAll(bin, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(old, program); err != nil {
				t.Fatal(err)
			}
			tap := "homebrew/cask"
			if scenario == "foreign receipt" {
				tap = "user/my-casks"
			}
			put(t, filepath.Join(room, ".metadata", "INSTALL_RECEIPT.json"), fmt.Sprintf(`{"installed_on_request":true,"source":{"tap":%q,"version":"2.1.351"}}`, tap), 0600)
			next := says("", "2.1.352")
			put(t, filepath.Join(home, "payload"), next, 0755)
			if scenario == "bad download" {
				next = "different"
			}
			info := map[string]any{"token": cask, "installed": "2.1.351", "version": "2.1.352", "tap": "homebrew/cask", "pinned": scenario == "pinned", "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(next))),
				"artifacts": []any{map[string]any{"binary": []string{"claude"}, "target": program}}}
			if scenario == "new dependency" {
				info["depends_on"] = map[string]any{"formula": []string{"node"}}
			}
			writeInfo := func() {
				data, err := json.Marshal(map[string]any{"casks": []any{info}})
				if err != nil {
					t.Fatal(err)
				}
				put(t, filepath.Join(home, "info"), string(data), 0600)
			}
			writeInfo()
			put(t, filepath.Join(bin, "brew"), `#!/bin/sh
set -eu
echo "$*" >> "$HOME/commands"
case "$1" in
info)
  if test -e "$HOME/asked-info"; then
    case "$(cat "$HOME/scenario")" in
      "cancel-info") touch "$HOME/cancel"; sleep 1 ;;
      "busy during final query") touch "$HOME/busy" ;;
      "disabled during final query") mkdir -p "$HOME/.claude"; echo '{"env":{"DISABLE_UPDATES":"true"}}' > "$HOME/.claude/settings.json" ;;
      "foreign during final query") echo '{"source":{"tap":"other/tap","version":"2.1.351"}}' > "$HOME/brew/Caskroom/$4/.metadata/INSTALL_RECEIPT.json" ;;
    esac
  fi
  touch "$HOME/asked-info"; cat "$HOME/info" ;;
fetch) test -f "$HOME/payload" ;;
--cache) echo "$HOME/payload" ;;
upgrade)
  test "$HOMEBREW_NO_AUTO_UPDATE:$HOMEBREW_NO_INSTALL_CLEANUP:$HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK" = 1:1:1
  test "$*" = "upgrade --cask --skip-cask-deps --require-sha `+cask+`"
  room="$HOME/brew/Caskroom/$5"
  mkdir -p "$room/2.1.352"
  cp "$HOME/payload" "$room/2.1.352/claude"
  ln -sf "$room/2.1.352/claude" "$HOME/brew/bin/claude"
  rm "$room/2.1.351/claude"
  echo updated > "$room/unrelated/preserve"
  receipt="$room/.metadata/INSTALL_RECEIPT.json"
  case "$(cat "$HOME/scenario")" in
    "malformed receipt") printf '{' > "$receipt"; exit 1 ;;
    "lost receipt") rm "$receipt"; exit 1 ;;
    "stale receipt") exit 0 ;;
  esac
  echo '{"installed_on_request":true,"source":{"tap":"homebrew/cask","version":"2.1.352"}}' > "$receipt"
  if test "$(cat "$HOME/scenario")" = "nonzero exit"; then exit 1; fi
  ;;
*) exit 1;;
esac
`, 0755)
			k := ownKeeper(t, "claude", home, bin)
			k.newest = func(context.Context) (string, error) { return "2.1.352", nil }
			k.outside = nil
			k.opts.AtWork = func(string) bool { return present(filepath.Join(home, "busy")) }
			k.check = func(ctx context.Context, tr trial) (verdict, error) {
				if scenario == "recipe changed" {
					info["pinned"] = true
					writeInfo()
				}
				if scenario == "new preference" {
					t.Setenv("DISABLE_UPDATES", "1")
				}
				if scenario == "external after swap" && tr.Program == program && saysNow(program) != "2.1.360" {
					other := filepath.Join(room, "2.1.360", "claude")
					put(t, other, says("", "2.1.360"), 0755)
					if err := relink(other, program); err != nil {
						t.Fatal(err)
					}
					put(t, filepath.Join(room, ".metadata", "INSTALL_RECEIPT.json"), `{"source":{"tap":"homebrew/cask","version":"2.1.360"}}`, 0600)
					return verdict{}, fmt.Errorf("protocol failed after external replacement")
				}
				if scenario == "installed check failed" && tr.Program == program {
					return verdict{}, fmt.Errorf("bad installed program")
				}
				return verdict{Version: saysNow(tr.Program), Resumes: true}, nil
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
			calls, _ := os.ReadFile(filepath.Join(home, "commands"))
			upgraded := scenario == "stable" || scenario == "latest"
			got := k.status()
			held := scenario == "cancel-info"
			if upgraded != (got.Version == "2.1.352") || !held && saysNow(program) != got.Version || asked(home) != "" || (k.rec.Installing != nil) != held {
				t.Fatalf("%+v, calls %s, update %s", got, calls, asked(home))
			}
			rejected := scenario == "malformed receipt" || scenario == "lost receipt" || scenario == "stale receipt" || scenario == "nonzero exit" || scenario == "installed check failed"
			ran := upgraded || rejected || scenario == "external after swap"
			if ran != strings.Contains(string(calls), "upgrade ") {
				t.Fatalf("unexpected upgrade: %s", calls)
			}
			receipt, _ := os.ReadFile(filepath.Join(room, ".metadata", "INSTALL_RECEIPT.json"))
			unrelated, _ := os.ReadFile(filepath.Join(room, "unrelated", "preserve"))
			if ran && string(unrelated) != "updated\n" {
				t.Fatal("restored a different version's file")
			}
			if rejected && (got.Version != from || got.Reason == "" || !strings.Contains(string(receipt), "2.1.351") || present(filepath.Join(room, "2.1.352", "claude"))) {
				t.Fatalf("bad rollback: %+v receipt %s", got, receipt)
			}
			if scenario == "busy during final query" && !got.Waiting {
				t.Fatal(got)
			}
			if held && (k.Launching() != nil || !present(k.rec.Installing.Kept.Dir)) {
				t.Fatal("dropped the backup or refused a working launch")
			}
			if scenario == "cancel-info" && (ctx.Err() == nil || saysNow(program) != from || !strings.Contains(string(receipt), from)) {
				t.Fatal("changed install after cancellation")
			}
			if scenario == "external after swap" && (saysNow(program) != "2.1.360" || got.Reason != "" || got.Version != "2.1.360" || k.Launching() != nil || !strings.Contains(string(receipt), "2.1.360") || k.rec.Skipped != "") {
				t.Fatalf("external release changed: %+v", got)
			}
			if scenario == "pinned" && got.Reason != ReasonPinned {
				t.Fatal(got)
			}
			if scenario == "installed check failed" && got.Reason != ReasonSkipped {
				t.Fatal(got)
			}
			if scenario == "foreign receipt" && len(calls) != 0 {
				t.Fatal("called brew for a foreign tap")
			}
			if scenario == "new preference" && got.Reason == "" {
				t.Fatal("ignored a new preference")
			}
		})
	}
}

func TestAGYCaskMustUseItsOwnWrapperAndTarget(t *testing.T) {
	s := agentCask{name: "agy", installed: "1.6.3,1", root: "/brew", launcher: "/brew/bin/agy", cask: "antigravity-cli"}
	pin := false
	info := caskInfo{Token: s.cask, Tap: "homebrew/cask", Version: "1.6.4,2", Installed: s.installed, Pinned: &pin, SHA256: strings.Repeat("a", 64)}
	wrapper := `["agy",{"executable":"/brew/Caskroom/antigravity-cli/1.6.4,2/antigravity","env":{"AGY_CLI_DISABLE_AUTO_UPDATE":"true"}}]`
	for _, change := range []string{"", "false", "other"} {
		body := wrapper
		if change == "false" {
			body = strings.Replace(body, "true", "false", 1)
		}
		if change == "other" {
			body = strings.Replace(body, "/brew", "/other", 1)
		}
		info.Artifacts = []map[string]json.RawMessage{{"command_wrapper": []byte(body), "target": []byte(`"/brew/bin/agy"`)}}
		if s.accepts(info) != (change == "") {
			t.Fatalf("wrapper %s", body)
		}
	}
}

func TestAutoUpdateAlreadyEnabledForClaudeCask(t *testing.T) {
	home := updateHome(t)
	t.Setenv("CLAUDE_CODE_PACKAGE_MANAGER_AUTO_UPDATE", "1")
	root := filepath.Join(home, "brew")
	old := filepath.Join(root, "Caskroom", "claude-code", "2.1.351", "claude")
	put(t, old, says("", "2.1.351"), 0755)
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(old, filepath.Join(bin, "claude")); err != nil {
		t.Fatal(err)
	}
	k := ownKeeper(t, "claude", home, bin)
	k.newest = func(context.Context) (string, error) { t.Fatal("queried a self-updating cask"); return "", nil }
	k.Pass(context.Background())
	if k.status().Reason != "" || k.rec.CheckedAt.Before(time.Now().Add(-time.Minute)) {
		t.Fatal(k.rec)
	}
}
