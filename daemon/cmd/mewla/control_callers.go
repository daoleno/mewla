package main

import (
	"strings"

	"github.com/daoleno/mewla/daemon/control"
)

// personOnlyRule is one thing only the person does, from a terminal of their
// own or the app. Anything Mewla runs is refused it: a managed Session (its
// Workers and Brain, MEWLA_WORKER_ID) and what another computer runs here
// (MEWLA_CALLER: its commands and the Workers it started). A peerOnly rule is
// refused only to what another computer runs: reaching a further computer, so
// a pair is never a path onward (review M2).
//
// It is cooperative: a process that clears its environment looks like the
// person's shell. Every control request the CLI sends carries the marks
// (control.WithCallerMarks), so no command can forget them (re-check N2b).
type personOnlyRule struct {
	what     string
	peerOnly bool
	matches  func(req control.Request) bool
	// cli is a command line that asks for it ("{state}" is the state dir):
	// TestEveryPersonOnlyRuleHoldsThroughTheCLI runs each one with the mark.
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

var personOnly = []personOnlyRule{
	{what: "-force", matches: func(req control.Request) bool { return req.Force },
		cli: []string{"worker", "send", "-state-dir", "{state}", "-id", "mh-1", "-text", "x", "-force"}},
	{what: "Pairing a device", matches: func(req control.Request) bool { return req.Type == "pair" },
		cli: []string{"pair", "-state-dir", "{state}", "-json"}},
	{what: "Removing a device", matches: func(req control.Request) bool { return req.Type == "device_revoke" },
		cli: []string{"devices", "revoke", "-state-dir", "{state}", "-id", "phone-1"}},
	// An approved device key opens every app route, consent included (re-review N2).
	{what: "Approving or turning down a device", matches: func(req control.Request) bool { return req.Type == "enrollment_decide" },
		cli: []string{"devices", "approve", "-state-dir", "{state}", "-id", "e-1", "-number", "123456"}},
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
	{what: "Reaching a further computer", peerOnly: true, matches: func(req control.Request) bool {
		return computersAction(req, "run", "read", "ls", "login") ||
			strings.TrimSpace(req.Computer) != "" ||
			strings.HasPrefix(strings.TrimSpace(req.WorkerID), "rw-")
	}, cli: []string{"computers", "run", "mac", "-state-dir", "{state}", "--", "true"}},
	{what: "Starting a Worker on a further computer", peerOnly: true, matches: func(req control.Request) bool {
		return req.Type == "worker_spawn" && strings.TrimSpace(req.Computer) != ""
	}, cli: []string{"worker", "spawn", "-state-dir", "{state}", "-computer", "studio", "-cwd", "/tmp", "-prompt", "x"}},
	{what: "Steering a Worker on a further computer", peerOnly: true, matches: func(req control.Request) bool {
		return strings.HasPrefix(strings.TrimSpace(req.WorkerID), "rw-")
	}, cli: []string{"worker", "send", "-state-dir", "{state}", "-id", "rw-0123456789abcdef01", "-text", "x"}},
}

// refuseManagedCaller answers person_only when anything Mewla runs asks for
// what only the person does.
func refuseManagedCaller(req control.Request) *control.Response {
	session := strings.TrimSpace(req.CallerSession)
	caller := strings.TrimSpace(req.Caller)
	peer := strings.HasPrefix(caller, control.PeerCallerPrefix)
	if strings.HasPrefix(caller, control.SessionCallerPrefix) && session == "" {
		session = strings.TrimPrefix(caller, control.SessionCallerPrefix)
	}
	if session == "" && caller == "" {
		return nil
	}
	who := "Session " + session
	if peer {
		who = "a command or Worker another computer (" + strings.TrimPrefix(caller, control.PeerCallerPrefix) + ") runs here"
	}
	for _, rule := range personOnly {
		if rule.peerOnly && !peer {
			continue
		}
		if rule.matches(req) {
			resp := control.ErrorResponse("person_only", rule.what+" is the person's to do, in a terminal of their own or the app; "+who+" cannot.")
			return &resp
		}
	}
	return nil
}
