package main

import (
	"testing"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/control"
)

// A Session on this computer (Brain or a Worker, MEWLA_WORKER_ID set) removes a
// paired device itself, so its own checks need no person; what another
// computer runs here is still refused (review M2), and the phone stays paired.
func TestASessionRevokesADeviceButAPeerCannot(t *testing.T) {
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	enrollControlDevice(t, manager, "phone-one", "Phone")
	app := &controlApp{auth: manager}
	response := app.HandleControlRequest(control.Request{Type: "device_revoke", ID: "phone-one", Caller: "computer:linux"})
	if response.OK || response.Error == nil || response.Error.Code != "peer_only" || len(manager.ListDevices()) != 1 {
		t.Fatalf("another computer's command revoked the phone: %#v devices=%d", response, len(manager.ListDevices()))
	}
	response = app.HandleControlRequest(control.Request{Type: "device_revoke", ID: "phone-one", CallerSession: "mh-brain"})
	if !response.OK || len(manager.ListDevices()) != 0 {
		t.Fatalf("a Session's revoke = %#v devices=%d", response, len(manager.ListDevices()))
	}
}
