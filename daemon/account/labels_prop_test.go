package account

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug 7a2fbf947: a label freed by a sign-out or a rename went back to the
// next machine that drew it, and a label is a browser origin, so the new
// holder could read what an earlier browser stored there. Property: over any
// run of sign-ins, renames and sign-outs drawing labels from a small pool,
// every label the store hands out was never handed out before.
func TestPropAccountLabelNeverHandedOutTwice(t *testing.T) {
	// Each step commits (fsync); tmpfs keeps 100 runs quick.
	dir := t.TempDir()
	if shm, err := os.MkdirTemp("/dev/shm", "account-prop"); err == nil {
		dir = shm
		t.Cleanup(func() { _ = os.RemoveAll(shm) })
	}
	run := 0
	rapid.Check(t, func(t *rapid.T) {
		run++
		ctx := context.Background()
		store, err := OpenStore(filepath.Join(dir, fmt.Sprintf("account-%d.db", run)))
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()

		pool := rapid.SliceOfNDistinct(rapid.StringMatching(`[a-z]{1,3}`), 1, 6, rapid.ID[string]).Draw(t, "pool")
		newLabel := func(string) (string, error) {
			return rapid.SampledFrom(pool).Draw(t, "label"), nil
		}
		ids := 0
		newID := func() (string, error) { ids++; return fmt.Sprintf("id-%d", ids), nil }

		handedOut := map[string]bool{}
		var keys []string // keys of machines signed in now
		next := 0
		hand := func(label string) {
			if handedOut[label] {
				t.Fatalf("label %q handed out again (pool %q)", label, pool)
			}
			handedOut[label] = true
		}
		t.Repeat(map[string]func(*rapid.T){
			"signIn": func(t *rapid.T) {
				next++
				key := fmt.Sprintf("key-%d", next)
				machine, _, created, err := store.completeLogin(ctx, completeLoginParams{
					Login:       loginRecord{ID: fmt.Sprintf("login-%d", next), DaemonPublicKey: key, MachineName: "m", RouteID: fmt.Sprintf("route-%d", next)},
					Provider:    "github",
					Subject:     Subject{ID: "1", Login: "someone"},
					MaxMachines: 1000,
					NowMS:       1,
					NewID:       newID,
					NewLabel:    newLabel,
				})
				if err != nil {
					noLabel(t, err)
				}
				if created {
					hand(machine.Label)
					keys = append(keys, key)
				}
			},
			"rename": func(t *rapid.T) {
				if len(keys) == 0 {
					t.Skip("no machine")
				}
				key := rapid.SampledFrom(keys).Draw(t, "key")
				machine, err := store.renameMachine(ctx, key, "n", newLabel)
				if err != nil {
					noLabel(t, err)
				}
				hand(machine.Label)
			},
			"signOut": func(t *rapid.T) {
				if len(keys) == 0 {
					t.Skip("no machine")
				}
				i := rapid.IntRange(0, len(keys)-1).Draw(t, "i")
				if _, err := store.deleteMachine(ctx, keys[i]); err != nil {
					t.Fatal(err)
				}
				keys = append(keys[:i], keys[i+1:]...)
			},
		})
	})
}

// noLabel skips an action whose eight draws found no free label; any other
// error fails.
func noLabel(t *rapid.T, err error) {
	if strings.Contains(err.Error(), "unique hostname label") {
		t.Skip("no free label left in the pool")
	}
	t.Fatal(err)
}
