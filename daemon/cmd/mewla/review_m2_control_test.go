package main

import (
	"testing"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/control"
)

// Review M2, through the control socket as it was before the fix: a managed
// Session (Brain or a Worker, MEWLA_WORKER_ID set) asks to revoke the
// person's phone. Only the person does that; the phone stays paired.
func TestAManagedSessionCannotRevokeThePersonsPhone(t *testing.T) {
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	enrollControlDevice(t, manager, "phone-one", "Phone")
	app := &controlApp{auth: manager}
	response := app.HandleControlRequest(control.Request{Type: "device_revoke", ID: "phone-one", CallerSession: "mh-brain"})
	if response.OK || response.Error == nil || response.Error.Code != "person_only" || len(manager.ListDevices()) != 1 {
		t.Fatalf("a managed Session revoked the phone: %#v devices=%d", response, len(manager.ListDevices()))
	}
	// The person's own shell still can.
	if response := app.HandleControlRequest(control.Request{Type: "device_revoke", ID: "phone-one"}); !response.OK {
		t.Fatalf("the person's revoke = %#v", response)
	}
}
