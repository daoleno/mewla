package main

import (
	"strings"

	"github.com/daoleno/mewla/daemon/control"
)

// peerRule is one thing another computer's command, or a Worker it started
// here, is refused (MEWLA_CALLER): a Session on this computer (a managed
// Session, its Workers and Brain, MEWLA_WORKER_ID) does all of it itself, and
// the person's own shell too. What a Session does that changes who may reach
// this computer is kept with who did it and when (auth, outsideagents,
// computers). A remote box is not this computer's own agent: a pair, an
// approval or a rule written through it would be a path onward (review M2).
//
// It is cooperative: a process that clears its environment looks like the
// person's shell. Every control request the CLI sends carries the marks
// (control.WithCallerMarks), so no command can forget them (re-check N2b).
type peerRule struct {
	what    string
	matches func(req control.Request) bool
	// cli is a command line that asks for it ("{state}" is the state dir):
	// TestEveryPeerRuleHoldsThroughTheCLI runs each one with the mark.
	cli []string
}

func computersAction(req control.Request, actions ...string) bool {
	if req.Type != "computers" || req.ComputersRequest == nil {
		return false
	}
	action := strings.TrimSpace(req.ComputersRequest.Action)
	for _, want := range actions {
		if action == want {
			return true
		}
	}
	return false
}

func agentsAction(req control.Request, actions ...string) bool {
	if req.Type != "agents" || req.AgentsRequest == nil {
		return false
	}
	action := strings.TrimSpace(req.AgentsRequest.Action)
	for _, want := range actions {
		if action == want {
			return true
		}
	}
	return false
}

var peerRules = []peerRule{
	{what: "-force", matches: func(req control.Request) bool { return req.Force },
		cli: []string{"worker", "send", "-state-dir", "{state}", "-id", "mh-1", "-text", "x", "-force"}},
	{what: "Pairing a device", matches: func(req control.Request) bool { return req.Type == "pair" },
		cli: []string{"pair", "-state-dir", "{state}", "-json"}},
	{what: "Removing a device", matches: func(req control.Request) bool { return req.Type == "device_revoke" },
		cli: []string{"devices", "revoke", "-state-dir", "{state}", "-id", "phone-1"}},
	// An approved device key opens every app route, consent included (re-review N2).
	{what: "Opening Add a browser", matches: func(req control.Request) bool {
		return req.Type == "enrollment_window" && req.EnrollmentOpen != nil && *req.EnrollmentOpen
	}, cli: []string{"devices", "add", "-state-dir", "{state}"}},
	{what: "Letting a browser in", matches: func(req control.Request) bool { return req.Type == "enrollment_approve" },
		cli: []string{"devices", "approve", "-state-dir", "{state}", "123456"}},
	{what: "mewla agents mcp connect", matches: func(req control.Request) bool { return agentsAction(req, "connect") },
		cli: []string{"agents", "mcp", "connect", "-state-dir", "{state}", "-name", "x", "-no-wait"}},
	{what: "mewla agents mcp approve", matches: func(req control.Request) bool { return agentsAction(req, "approve") },
		cli: []string{"agents", "mcp", "approve", "123456", "-state-dir", "{state}"}},
	{what: "mewla agents mcp deny", matches: func(req control.Request) bool { return agentsAction(req, "deny") },
		cli: []string{"agents", "mcp", "deny", "123456", "-state-dir", "{state}"}},
	{what: "mewla agents mcp revoke", matches: func(req control.Request) bool { return agentsAction(req, "revoke") },
		cli: []string{"agents", "mcp", "revoke", "ag_1", "-state-dir", "{state}"}},
	{what: "mewla computers invite", matches: func(req control.Request) bool { return computersAction(req, "invite") },
		cli: []string{"computers", "invite", "-state-dir", "{state}"}},
	{what: "mewla computers add", matches: func(req control.Request) bool { return computersAction(req, "add") },
		cli: []string{"computers", "add", "mewla-computer:x", "-state-dir", "{state}"}},
	{what: "mewla computers remove", matches: func(req control.Request) bool { return computersAction(req, "remove") },
		cli: []string{"computers", "remove", "mac", "-state-dir", "{state}"}},
	{what: "mewla computers allow", matches: func(req control.Request) bool { return computersAction(req, "allow") },
		cli: []string{"computers", "allow", "mac", "-state-dir", "{state}"}},
	{what: "Writing a computer's rules", matches: func(req control.Request) bool {
		return computersAction(req, "rules") && req.ComputersRequest.Rules != nil
	}, cli: []string{"computers", "rules", "-state-dir", "{state}", "-set", "x"}},
	{what: "Reaching a further computer", matches: func(req control.Request) bool {
		return computersAction(req, "run", "read", "ls", "login") ||
			strings.TrimSpace(req.Computer) != "" ||
			strings.HasPrefix(strings.TrimSpace(req.WorkerID), "rw-")
	}, cli: []string{"computers", "run", "mac", "-state-dir", "{state}", "--", "true"}},
	{what: "Starting a Worker on a further computer", matches: func(req control.Request) bool {
		return req.Type == "worker_spawn" && strings.TrimSpace(req.Computer) != ""
	}, cli: []string{"worker", "spawn", "-state-dir", "{state}", "-computer", "studio", "-cwd", "/tmp", "-prompt", "x"}},
	{what: "Steering a Worker on a further computer", matches: func(req control.Request) bool {
		return strings.HasPrefix(strings.TrimSpace(req.WorkerID), "rw-")
	}, cli: []string{"worker", "send", "-state-dir", "{state}", "-id", "rw-0123456789abcdef01", "-text", "x"}},
}

// refuseManagedCaller answers peer_only when what another computer runs here
// asks for what only this computer's own Sessions and the person do.
func refuseManagedCaller(req control.Request) *control.Response {
	caller := strings.TrimSpace(req.Caller)
	if !strings.HasPrefix(caller, control.PeerCallerPrefix) {
		return nil
	}
	who := "a command or Worker another computer (" + strings.TrimPrefix(caller, control.PeerCallerPrefix) + ") runs here"
	for _, rule := range peerRules {
		if rule.matches(req) {
			resp := control.ErrorResponse("peer_only", rule.what+" is not for "+who+"; a Session on this computer, or the person, does it.")
			return &resp
		}
	}
	return nil
}
