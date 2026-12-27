//go:build ghosttyvt && cgo && (linux || darwin)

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

	"github.com/daoleno/mewla/daemon/agentmodels"
)

// Opt-in: copies the supplied old binaries into throwaway homes. Only their
// own release channels are needed. No account and no real model.
// MEWLA_TEST_NATIVE_UPDATE=1 MEWLA_TEST_CLAUDE_OLD=... MEWLA_TEST_AGY_OLD=...
func TestRealNativeUpdate(t *testing.T) {
	if os.Getenv("MEWLA_TEST_NATIVE_UPDATE") != "1" {
		t.Skip("needs old native installers and network")
	}
	for _, id := range []string{"claude", "agy"} {
		for _, fail := range []bool{false, true} {
			name := id
			if fail {
				name += "-rollback"
			}
			t.Run(name, func(t *testing.T) {
				old := os.Getenv("MEWLA_TEST_" + strings.ToUpper(id) + "_OLD")
				if old == "" {
					t.Skip("supply the old binary")
				}
				home := updateHome(t)
				bin := filepath.Join(home, ".local", "bin")
				if err := os.MkdirAll(bin, 0700); err != nil {
					t.Fatal(err)
				}
				path := bin + ":/usr/bin:/bin"
				t.Setenv("PATH", path)
				agentmodels.Forget()
				program := filepath.Join(bin, id)
				dest := program
				if id == "claude" {
					out, err := exec.Command(old, "--version").Output()
					if err != nil {
						t.Fatal(err)
					}
					dest = filepath.Join(home, ".local", "share", "claude", "versions", strings.Fields(string(out))[0])
					if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(dest, program); err != nil {
						t.Fatal(err)
					}
				} else {
					put(t, filepath.Join(home, ".gemini", "antigravity-cli", "updater", "update.lock"), "", 0600)
				}
				if err := copyFile(old, dest, 0755); err != nil {
					t.Fatal(err)
				}
				settings := filepath.Join(home, ".claude", "settings.json")
				if id == "agy" {
					settings = filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
				}
				const config = "{ \"otherSetting\": true }\n"
				put(t, settings, config, 0600)
				var busy, updated bool
				opts := Options{StateDir: t.TempDir(), AtWork: func(string) bool { return busy }, Updated: func() { updated = true; agentmodels.Forget() }}
				k := realKeeper(t, id, New(opts), path)
				when := time.Now()
				k.now = func() time.Time { return when }
				// No process outside this test is consulted or controlled.
				swap(t, &processes, func(func([]string) bool) ([]process, bool) { return nil, true })
				ctx := context.Background()
				_, was, err := agentmodels.Resolve(id)
				if err != nil {
					t.Fatal(err)
				}
				k.Pass(ctx)
				from := k.status().Version
				if from == "" || updated || k.rec.BehindSince.IsZero() || k.rec.Reason != "" {
					t.Fatalf("expected a grace period: %+v", k.rec)
				}
				when = when.Add(25 * time.Hour)
				busy = true
				k.Pass(ctx)
				if !k.status().Waiting || updated {
					t.Fatalf("did not wait: %+v", k.status())
				}
				busy = false
				check := k.check
				if fail {
					k.check = func(ctx context.Context, tr trial) (verdict, error) {
						if tr.Program == program {
							return verdict{}, errors.New("installed protocol failure")
						}
						return check(ctx, tr)
					}
				}
				k.Pass(ctx)
				got := k.status()
				if fail {
					if got.Version != from || updated || got.Reason != ReasonSkipped || k.rec.Installing != nil || k.rec.Proof != nil {
						t.Fatalf("rollback: %+v, %+v", got, k.rec)
					}
				} else if !k.rec.BehindSince.IsZero() || !newer(got.Version, from) || got.Reason != "" || !updated || (k.rec.Proof != nil && k.rec.Proof.Resumes && k.rec.Proof.Version == got.Version) != (id == "claude") {
					t.Fatalf("update: %+v, %+v", got, k.rec)
				}
				_, now, err := agentmodels.Resolve(id)
				if err != nil || !fail && was == now {
					t.Fatalf("model source did not follow the launcher: %s %s %v", was, now, err)
				}
				if raw, err := os.ReadFile(settings); err != nil || string(raw) != config {
					t.Fatal("settings changed")
				}
				if present(filepath.Join(home, ".claude.json")) {
					t.Fatal("updater wrote into the person's home")
				}
				if version, err := k.version(ctx, program, os.Environ()); err != nil || version != got.Version {
					t.Fatalf("launch %s, %v; shown %+v", version, err, got)
				}
				t.Logf("%s -> %s, proof %+v, skipped %s, reason %s", from, got.Version, k.rec.Proof, k.rec.Skipped, got.Reason)
			})
		}
	}
}
