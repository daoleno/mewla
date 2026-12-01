package main

import (
	"strings"

	"github.com/daoleno/mewla/daemon/control"
)

// refuseManagedCaller keeps what only the person does from anything Mewla
// runs: a managed Session (its Workers and Brain, MEWLA_WORKER_ID) and what
// another computer runs here (MEWLA_CALLER: its commands and the Workers it
// started). They get no -force, no pairing, device, consent or rules writes;
// what another computer runs here also reaches no further computer, so a
// pair is never a path onward (review M2). It is cooperative: a process that
// clears its environment looks like the person's shell.
func refuseManagedCaller(req control.Request) *control.Response {
	session := strings.TrimSpace(req.CallerSession)
	caller := strings.TrimSpace(req.Caller)
	if session == "" && caller == "" {
		return nil
	}
	who := "Session " + session
	if caller != "" {
		who = "a command or Worker another computer (" + strings.TrimPrefix(caller, "computer:") + ") runs here"
	}
	refuse := func(what string) *control.Response {
		resp := control.ErrorResponse("person_only", what+" is the person's to do, in a terminal of their own or the app; "+who+" cannot.")
		return &resp
	}
	if req.Force {
		return refuse("-force")
	}
	switch strings.TrimSpace(req.Type) {
	case "pair":
		return refuse("Pairing a device")
	case "device_revoke":
		return refuse("Removing a device")
	case "enrollment_decide":
		// An approved device key opens every app route, consent included (re-review N2).
		return refuse("Approving or turning down a device")
	case "agents":
		if req.AgentsRequest == nil {
			return nil
		}
		switch action := strings.TrimSpace(req.AgentsRequest.Action); action {
		case "connect", "approve", "deny", "revoke":
			return refuse("mewla agents mcp " + action)
		}
	case "computers":
		if req.ComputersRequest == nil {
			return nil
		}
		action := strings.TrimSpace(req.ComputersRequest.Action)
		switch action {
		case "invite", "add", "remove", "allow":
			return refuse("mewla computers " + action)
		case "rules":
			if req.ComputersRequest.Rules != nil {
				return refuse("Writing a computer's rules")
			}
		case "run", "read", "ls":
			if caller != "" {
				return refuse("Reaching a further computer")
			}
		}
	}
	if caller != "" {
		if strings.TrimSpace(req.Computer) != "" || strings.HasPrefix(strings.TrimSpace(req.WorkerID), "rw-") {
			return refuse("Reaching a further computer")
		}
	}
	return nil
}
