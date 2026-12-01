package main

import (
	"testing"

	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/outsideagents"
)

// Re-review N2: approving a device, and connecting or approving an outside
// agent, are the person's: a command another computer runs here, and any
// managed Session, hear person_only.
func TestDeviceAndAgentApprovalAreThePersons(t *testing.T) {
	yes := true
	app := &controlApp{}
	requests := map[string]control.Request{
		"devices approve":    {Type: "enrollment_decide", ID: "1", Approve: &yes},
		"agents mcp approve": {Type: "agents", AgentsRequest: &outsideagents.ControlRequest{Action: "approve", Number: "1"}},
		"agents mcp connect": {Type: "agents", AgentsRequest: &outsideagents.ControlRequest{Action: "connect", Name: "x"}},
	}
	for name, req := range requests {
		for _, mark := range []struct{ session, caller string }{{"", "computer:x"}, {"mh-brain", ""}} {
			req.Caller, req.CallerSession = mark.caller, mark.session
			if resp := app.HandleControlRequest(req); resp.OK || resp.Error == nil || resp.Error.Code != "person_only" {
				t.Fatalf("%s from %+v = %+v, want person_only", name, mark, resp.Error)
			}
		}
	}
}
