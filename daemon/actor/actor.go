// Package actor names the Session on this computer that did something which
// changes who may reach it (pair or remove a device, connect an agent, add a
// computer), so the app shows who did it and when. The person's own shell and
// the app are not recorded: the zero Actor.
package actor

import "strings"

// Actor is a Session (Brain or a Worker, MEWLA_WORKER_ID) as it was named when
// it acted; the Session is gone from the list by the time someone looks.
type Actor struct {
	Session string `json:"session,omitempty"`
	Name    string `json:"name,omitempty"`
}

// IsZero is the person (no Session): encoding/json omits it with omitzero.
func (a Actor) IsZero() bool { return strings.TrimSpace(a.Session) == "" }

// Label is what a person reads: the name, else the Session id.
func (a Actor) Label() string {
	if name := strings.TrimSpace(a.Name); name != "" {
		return name
	}
	return strings.TrimSpace(a.Session)
}
