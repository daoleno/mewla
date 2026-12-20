package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/actor"
)

func enrollWithKey(t *testing.T, manager *Manager, id, name string, publicKey ed25519.PublicKey) {
	t.Helper()
	pairing, err := manager.IssuePairingToken(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.EnrollDevice(pairing.Value, manager.DaemonID(), manager.PublicKeyHex(), id, name, hex.EncodeToString(publicKey)); err != nil {
		t.Fatal(err)
	}
}

func nameOf(manager *Manager, id string) string {
	for _, device := range manager.ListDevices() {
		if device.ID == id {
			return device.Name
		}
	}
	return ""
}

// A name the person gave stays when the same device pairs again with its app's
// own name (the Mac app does at every start); a name nobody gave does not.
func TestARenamedDeviceKeepsItsNameWhenPairedAgain(t *testing.T) {
	manager, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	publicKey, _, _ := ed25519.GenerateKey(rand.Reader)
	enrollWithKey(t, manager, "phone", "iPhone", publicKey)
	enrollWithKey(t, manager, "plain", "Pixel", publicKey)
	if _, err := manager.RenameDevice("phone", "Mum's iPhone"); err != nil {
		t.Fatal(err)
	}
	enrollWithKey(t, manager, "phone", "iPhone", publicKey)
	enrollWithKey(t, manager, "plain", "Pixel 9", publicKey)
	if got := nameOf(manager, "phone"); got != "Mum's iPhone" {
		t.Fatalf("renamed device is now %q", got)
	}
	if got := nameOf(manager, "plain"); got != "Pixel 9" {
		t.Fatalf("an unnamed device is now %q", got)
	}
	reloaded, _ := NewManager(manager.StorageDir())
	if got := nameOf(reloaded, "phone"); got != "Mum's iPhone" {
		t.Fatalf("after a restart %q", got)
	}
}

func TestRenameCleansTheNameAndSkipsComputers(t *testing.T) {
	manager, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	publicKey, _, _ := ed25519.GenerateKey(rand.Reader)
	enrollWithKey(t, manager, "phone", "iPhone", publicKey)
	long := ""
	for range 80 {
		long += "é"
	}
	info, err := manager.RenameDevice("phone", "\u202e  "+long)
	if err != nil || len([]rune(info.Name)) != MaxDeviceNameRunes {
		t.Fatalf("name = %q err=%v", info.Name, err)
	}
	if _, err := manager.RenameDevice("phone", "\u200b\t"); !errors.Is(err, ErrInvalidDeviceName) {
		t.Fatalf("empty name err = %v", err)
	}
	if _, err := manager.RenameDevice("nobody", "X"); !errors.Is(err, ErrUnknownDevice) {
		t.Fatalf("unknown device err = %v", err)
	}
	manager.mu.Lock()
	manager.devices["peer"] = &TrustedDevice{ID: "peer", Name: "Studio", Kind: DeviceKindComputer}
	manager.mu.Unlock()
	if _, err := manager.RenameDevice("peer", "Mine"); !errors.Is(err, ErrUnknownDevice) {
		t.Fatalf("a computer was renamed: %v", err)
	}
}

// Undo ends after UndoRevokeWindow, and only the person's revoke has one.
func TestRestoreEndsWithItsWindow(t *testing.T) {
	manager, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	publicKey, _, _ := ed25519.GenerateKey(rand.Reader)
	enrollWithKey(t, manager, "phone", "iPhone", publicKey)
	if _, err := manager.RevokeDeviceFrom("phone", "admin"); err != nil {
		t.Fatal(err)
	}
	manager.mu.Lock()
	held := manager.revoked["phone"]
	held.at = time.Now().Add(-UndoRevokeWindow - time.Second)
	manager.revoked["phone"] = held
	manager.mu.Unlock()
	if _, err := manager.RestoreDevice("phone", "admin"); !errors.Is(err, ErrRestoreExpired) {
		t.Fatalf("restore after the window: %v", err)
	}
	if manager.IsDeviceTrusted("phone") {
		t.Fatal("restored after the window")
	}
	enrollWithKey(t, manager, "tablet", "iPad", publicKey)
	if _, err := manager.RevokeDeviceBy("tablet", actor.Actor{Session: "mh-1", Name: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.RestoreDevice("tablet", "admin"); !errors.Is(err, ErrRestoreExpired) {
		t.Fatalf("a Session's removal was restored: %v", err)
	}
	// The key and history come back as they were.
	enrollWithKey(t, manager, "watch", "Watch", publicKey)
	before := manager.devices["watch"].AddedAt
	if _, err := manager.RevokeDeviceFrom("watch", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.RestoreDevice("watch", "admin"); err != nil {
		t.Fatal(err)
	}
	if got := manager.devices["watch"]; got == nil || !got.AddedAt.Equal(before) || got.PublicKeyHex != hex.EncodeToString(publicKey) {
		t.Fatalf("restored device = %+v", got)
	}
}

// A removal another process (the CLI) recorded on disk is cleared too, and the
// save does not merge it back.
func TestForgetRemovedClearsWhatAnotherProcessRecorded(t *testing.T) {
	dir := t.TempDir()
	daemon, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, _, _ := ed25519.GenerateKey(rand.Reader)
	enrollWithKey(t, daemon, "web", "Mewla Web", publicKey)
	cli, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cli.RevokeDeviceBy("web", actor.Actor{Session: "mh-1", Name: "claude"}); err != nil {
		t.Fatal(err)
	}
	if len(daemon.RemovedDevices()) != 0 {
		t.Fatal("the daemon knew of it already")
	}
	if forgotten, err := daemon.ForgetRemoved("web"); err != nil || !forgotten {
		t.Fatalf("forgotten=%v err=%v", forgotten, err)
	}
	reloaded, _ := NewManager(dir)
	if len(reloaded.RemovedDevices()) != 0 {
		t.Fatalf("the record is back: %+v", reloaded.RemovedDevices())
	}
	if forgotten, _ := daemon.ForgetRemoved("web"); forgotten {
		t.Fatal("cleared twice")
	}
}

// Only the device that revoked can undo it: a second device of someone who got in cannot bring the first one back,
// and a device that pairs again, or a Session's later removal, ends what was held.
func TestOnlyTheRevokingDeviceCanUndo(t *testing.T) {
	manager, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	publicKey, _, _ := ed25519.GenerateKey(rand.Reader)
	for _, id := range []string{"e1", "e2", "x"} {
		enrollWithKey(t, manager, id, id, publicKey)
	}
	if _, err := manager.RevokeDeviceFrom("e1", "mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.RestoreDevice("e1", "e2"); !errors.Is(err, ErrRestoreExpired) {
		t.Fatalf("another device restored it: %v", err)
	}
	if _, err := manager.RestoreDevice("e1", ""); !errors.Is(err, ErrRestoreExpired) {
		t.Fatalf("an unnamed device restored it: %v", err)
	}
	if manager.IsDeviceTrusted("e1") {
		t.Fatal("e1 is trusted again")
	}
	if _, err := manager.RestoreDevice("e1", "mine"); err != nil || !manager.IsDeviceTrusted("e1") {
		t.Fatalf("the revoking device could not undo: %v", err)
	}
	// Revoked, paired again (a new key), then removed by a Session: nothing of the first revoke is left to restore.
	if _, err := manager.RevokeDeviceFrom("x", "mine"); err != nil {
		t.Fatal(err)
	}
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	enrollWithKey(t, manager, "x", "x", other)
	if _, err := manager.RevokeDeviceBy("x", actor.Actor{Session: "mh-1", Name: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.RestoreDevice("x", "mine"); !errors.Is(err, ErrRestoreExpired) {
		t.Fatalf("a stale revoke was restored over a Session's removal: %v", err)
	}
}
