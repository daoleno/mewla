package main

import (
	"testing"

	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/outsideagents"
)

// Re-review N2: approving a device, and connecting or approving an outside
// agent, are refused to a command another computer runs here; a Session on
// this computer is not refused them.
func TestDeviceAndAgentApprovalAreNotAPeers(t *testing.T) {
	yes := true
	app := &controlApp{}
	requests := map[string]control.Request{
		"devices add":        {Type: "enrollment_window", EnrollmentOpen: &yes},
		"devices approve":    {Type: "enrollment_approve", EnrollmentCode: "123456"},
		"agents mcp approve": {Type: "agents", AgentsRequest: &outsideagents.ControlRequest{Action: "approve", Number: "1"}},
		"agents mcp connect": {Type: "agents", AgentsRequest: &outsideagents.ControlRequest{Action: "connect", Name: "x"}},
	}
	for name, req := range requests {
		req.Caller, req.CallerSession = "computer:x", ""
		if resp := app.HandleControlRequest(req); resp.OK || resp.Error == nil || resp.Error.Code != "peer_only" {
			t.Fatalf("%s from a peer = %+v, want peer_only", name, resp.Error)
		}
		req.Caller, req.CallerSession = "", "mh-brain"
		if resp := app.HandleControlRequest(req); resp.Error != nil && resp.Error.Code == "peer_only" {
			t.Fatalf("%s from a Session was refused: %+v", name, resp.Error)
		}
	}
}
