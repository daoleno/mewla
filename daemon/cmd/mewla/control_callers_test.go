package main

import (
	"testing"

	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/control"
)

// Review M2: what another computer runs here, and every managed Session, is
// refused what only the person does; a peer's mark also reaches no further
// computer. The person's own shell (no marks) is not refused here.
func TestManagedCallersAreRefusedWhatIsThePersons(t *testing.T) {
	rules := "Anything goes."
	computersReq := func(action string) *computers.Request { return &computers.Request{Action: action, Computer: "mac"} }
	cases := []struct {
		name string
		req  control.Request
	}{
		{"force", control.Request{Type: "worker_close", WorkerID: "mh-1", Force: true}},
		{"pair", control.Request{Type: "pair"}},
		{"device revoke", control.Request{Type: "device_revoke"}},
		{"invite", control.Request{Type: "computers", ComputersRequest: computersReq("invite")}},
		{"add", control.Request{Type: "computers", ComputersRequest: computersReq("add")}},
		{"remove", control.Request{Type: "computers", ComputersRequest: computersReq("remove")}},
		{"allow", control.Request{Type: "computers", ComputersRequest: computersReq("allow")}},
		{"rules set", control.Request{Type: "computers", ComputersRequest: &computers.Request{Action: "rules", Rules: &rules}}},
	}
	for _, mark := range []struct{ session, caller string }{{"mh-brain", ""}, {"", "computer:linux"}, {"mh-lent", "computer:linux"}} {
		for _, c := range cases {
			req := c.req
			req.CallerSession, req.Caller = mark.session, mark.caller
			if refused := refuseManagedCaller(req); refused == nil || refused.Error == nil || refused.Error.Code != "person_only" {
				t.Fatalf("%s from %+v was not refused", c.name, mark)
			}
			req.CallerSession, req.Caller = "", ""
			if refused := refuseManagedCaller(req); refused != nil {
				t.Fatalf("%s from the person's shell was refused", c.name)
			}
		}
	}
	onward := []control.Request{
		{Type: "computers", ComputersRequest: computersReq("run")},
		{Type: "computers", ComputersRequest: computersReq("read")},
		{Type: "worker_spawn", Computer: "studio"},
		{Type: "worker_send", WorkerID: "rw-0123456789abcdef01"},
	}
	for _, req := range onward {
		req.Caller = "computer:linux"
		if refuseManagedCaller(req) == nil {
			t.Fatalf("a peer's command reached a further computer: %+v", req)
		}
		req.Caller, req.CallerSession = "", "mh-brain"
		if refuseManagedCaller(req) != nil {
			t.Fatalf("Brain's own Worker was refused a computer: %+v", req)
		}
	}
}
