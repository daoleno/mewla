package auth

import (
	"crypto/ed25519"
	"encoding/hex"
	"github.com/daoleno/mewla/daemon/actor"
	"os"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug a0cd7b970 (fix 2 of review M1): a fresh computer invite redeemed under
// a paired computer's device id replaced that computer's key, so anyone
// holding an invite could take a paired computer's place. Property: for any
// run of fresh computer invites redeemed under any device ids with any new
// keys, without the paired computer's proof of identity, every paired
// computer keeps its key.
func TestPropFreshInviteNeverTakesAPairedComputersPlace(t *testing.T) {
	// Every pairing is written through (fsync); tmpfs keeps 100 runs quick.
	dir := t.TempDir()
	if shm, err := os.MkdirTemp("/dev/shm", "auth-prop"); err == nil {
		dir = shm
		t.Cleanup(func() { _ = os.RemoveAll(shm) })
	}
	manager, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	rapid.Check(t, func(t *rapid.T) {
		manager.mu.Lock()
		manager.devices = map[string]*TrustedDevice{}
		manager.mu.Unlock()
		// Computers paired earlier.
		ids := []string{"computer-aaaa", "computer-bbbb", "computer-cccc"}
		paired := map[string]string{}
		for _, id := range ids[:rapid.IntRange(1, len(ids)).Draw(t, "paired")] {
			key := propKeyHex(t, "key of "+id)
			paired[id] = key
			now := time.Now().UTC()
			manager.devices[id] = &TrustedDevice{ID: id, Name: id, PublicKeyHex: key, Kind: DeviceKindComputer, AddedAt: now, LastSeenAt: now}
		}

		for range rapid.IntRange(1, 2).Draw(t, "attempts") {
			invite, err := manager.IssuePairingTokenForKind(time.Minute, DeviceKindComputer, actor.Actor{})
			if err != nil {
				t.Fatal(err)
			}
			id := rapid.SampledFrom(ids).Draw(t, "id")
			key := propKeyHex(t, "new key")
			_, _ = manager.EnrollDevice(invite.Value, "", "", id, "intruder", key)
			for pairedID, pairedKey := range paired {
				manager.mu.Lock()
				device := manager.devices[pairedID]
				manager.mu.Unlock()
				if device == nil || device.PublicKeyHex != pairedKey {
					t.Fatalf("a fresh invite redeemed under %s with key %s.. replaced paired %s", id, key[:8], pairedID)
				}
			}
		}
	})
}

func propKeyHex(t *rapid.T, label string) string {
	seed := rapid.SliceOfN(rapid.Byte(), ed25519.SeedSize, ed25519.SeedSize).Draw(t, label)
	return hex.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
}
