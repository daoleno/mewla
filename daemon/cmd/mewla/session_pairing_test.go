package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"testing"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/control"
)

// A Session pairs a device and removes it with no person; the device list
// says which Session paired it, and the removal stays listed with who.
func TestASessionPairsAndRemovesADeviceAndItIsKept(t *testing.T) {
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	app := &controlApp{auth: manager}
	paired := app.HandleControlRequest(control.Request{Type: "pair", Caller: "session:mh-worker"})
	if !paired.OK || paired.Pairing == nil {
		t.Fatalf("a Session's pair = %#v", paired.Error)
	}
	publicKey, _ := enrollControlDevicePublicKey(t)
	if _, err := manager.EnrollDevice(paired.Pairing.Token, manager.DaemonID(), manager.PublicKeyHex(), "phone-x", "Test phone", publicKey); err != nil {
		t.Fatal(err)
	}
	listed := app.HandleControlRequest(control.Request{Type: "device_list"})
	if len(listed.Devices) != 1 || listed.Devices[0].PairedBy.Session != "mh-worker" {
		t.Fatalf("devices = %+v", listed.Devices)
	}
	if revoked := app.HandleControlRequest(control.Request{Type: "device_revoke", ID: "phone-x", CallerSession: "mh-worker"}); !revoked.OK {
		t.Fatalf("a Session's revoke = %#v", revoked.Error)
	}
	listed = app.HandleControlRequest(control.Request{Type: "device_list"})
	if len(listed.Devices) != 0 || len(listed.RemovedDevices) != 1 || listed.RemovedDevices[0].RemovedBy.Session != "mh-worker" || listed.RemovedDevices[0].Name != "Test phone" {
		t.Fatalf("after revoke: devices=%+v removed=%+v", listed.Devices, listed.RemovedDevices)
	}
}

func enrollControlDevicePublicKey(t *testing.T) (string, struct{}) {
	t.Helper()
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(publicKey), struct{}{}
}
