package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/actor"
)

func enrollFor(t *testing.T, manager *Manager, id string, by actor.Actor) {
	t.Helper()
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pairing, err := manager.IssuePairingTokenBy(time.Minute, by)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.EnrollDevice(pairing.Value, manager.DaemonID(), manager.PublicKeyHex(), id, id, hex.EncodeToString(publicKey)); err != nil {
		t.Fatal(err)
	}
}

// A device paired with a Session's link says which Session, through a restart;
// one the person paired says nothing.
func TestADevicePairedByASessionKeepsWho(t *testing.T) {
	dir := t.TempDir()
	manager, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	by := actor.Actor{Session: "mh-1", Name: "claude"}
	enrollFor(t, manager, "phone-a", by)
	enrollFor(t, manager, "phone-p", actor.Actor{})
	reloaded, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]actor.Actor{}
	for _, device := range reloaded.ListDevices() {
		got[device.ID] = device.PairedBy
	}
	if got["phone-a"] != by || !got["phone-p"].IsZero() {
		t.Fatalf("paired by = %+v", got)
	}
}

// A Session's removal is kept with who and when, past a restart; the person's
// is not; pairing the device again clears it.
func TestASessionsRemovalIsKept(t *testing.T) {
	dir := t.TempDir()
	manager, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	by := actor.Actor{Session: "mh-2", Name: "codex"}
	enrollFor(t, manager, "phone-a", actor.Actor{})
	enrollFor(t, manager, "phone-b", actor.Actor{})
	enrollFor(t, manager, "phone-c", actor.Actor{})
	before := time.Now().Add(-time.Second)
	if _, err := manager.RevokeDeviceBy("phone-a", by); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.RevokeDevice("phone-b"); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	removed := reloaded.RemovedDevices()
	if len(removed) != 1 || removed[0].ID != "phone-a" || removed[0].RemovedBy != by || removed[0].RemovedAt.Before(before) {
		t.Fatalf("removed = %+v", removed)
	}
	if reloaded.IsDeviceTrusted("phone-a") {
		t.Fatal("a removed device is trusted")
	}
	enrollFor(t, reloaded, "phone-a", actor.Actor{})
	if got := reloaded.RemovedDevices(); len(got) != 0 {
		t.Fatalf("paired again, still listed removed: %+v", got)
	}
}

func TestRemovedDevicesKeepTheNewest(t *testing.T) {
	manager, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	by := actor.Actor{Session: "mh-3"}
	for i := 0; i < removedKeep+5; i++ {
		id := "d" + string(rune('a'+i))
		enrollFor(t, manager, id, actor.Actor{})
		if _, err := manager.RevokeDeviceBy(id, by); err != nil {
			t.Fatal(err)
		}
	}
	removed := manager.RemovedDevices()
	if len(removed) != removedKeep || removed[0].ID != "d"+string(rune('a'+removedKeep+4)) {
		t.Fatalf("kept %d, newest %s", len(removed), removed[0].ID)
	}
}
