package enrollment

import (
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug bea1751b4: a second decision on an enrollment request already approved
// or denied (a repeated tap, a second approver) rewrote it as expired, so the
// audit state and what the requester read changed after the fact. Property:
// over any run of requests, decisions (repeated, late, with a wrong number)
// and time passing, a request once approved or denied reads that way for as
// long as it is kept.
func TestPropEnrollmentDecisionIsFinal(t *testing.T) {
	// Every decision is written through (fsync); tmpfs keeps 100 runs quick.
	root := t.TempDir()
	if shm, err := os.MkdirTemp("/dev/shm", "enroll-prop"); err == nil {
		root = shm
		t.Cleanup(func() { _ = os.RemoveAll(shm) })
	}
	run := 0
	rapid.Check(t, func(t *rapid.T) {
		run++
		m, err := New(filepath.Join(root, fmt.Sprint(run)))
		if err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
		m.now = func() time.Time { return now }

		type created struct {
			request Request
			secret  string
		}
		var requests []created
		decided := map[string]Status{}
		actions := map[string]func(*rapid.T){
			"create": func(t *rapid.T) {
				seed := make([]byte, ed25519.SeedSize)
				seed[0] = byte(len(requests))
				key := hex.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
				request, secret, err := m.Create(fmt.Sprint("device-", len(requests)), "phone", "android", "app", key)
				if err != nil {
					return
				}
				requests = append(requests, created{request, secret})
			},
			"decide": func(t *rapid.T) {
				if len(requests) == 0 {
					return
				}
				r := rapid.SampledFrom(requests).Draw(t, "request")
				number := r.request.Number
				if rapid.Bool().Draw(t, "wrong number") {
					number += "9"
				}
				approve := rapid.Bool().Draw(t, "approve")
				if got, err := m.Decide(r.request.ID, number, "owner", approve); err == nil {
					if _, again := decided[r.request.ID]; again {
						t.Fatalf("request %s decided twice", r.request.ID)
					}
					decided[r.request.ID] = got.Status
				}
			},
			"wait": func(t *rapid.T) {
				now = now.Add(time.Duration(rapid.Int64Range(0, int64(2*time.Hour)).Draw(t, "wait")))
			},
		}
		check := func(t *rapid.T) {
			for _, r := range requests {
				want, ok := decided[r.request.ID]
				if !ok {
					continue
				}
				if got, kept := m.Status(r.request.ID, r.secret); kept && got.Status != want {
					t.Fatalf("request %s was %s, now reads %s", r.request.ID, want, got.Status)
				}
			}
		}
		for range rapid.IntRange(1, 12).Draw(t, "steps") {
			actions[rapid.SampledFrom([]string{"create", "decide", "wait"}).Draw(t, "action")](t)
			check(t)
		}
	})
}
