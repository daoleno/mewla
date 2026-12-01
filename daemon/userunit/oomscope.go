package userunit

import (
	"fmt"
	"strings"
)

// OOMPlacement is what KeepThroughOOM found and did. From is the user-manager
// unit this process ran in ("" when it runs in none), Policy that unit's
// OOMPolicy, and To the scope of its own it moved into ("" when it stayed).
// Kept says why it stayed in a unit that one OOM kill stops whole.
type OOMPlacement struct {
	From   string
	Policy string
	To     string
	Kept   string
}

// String is the one log line for a placement.
func (p OOMPlacement) String() string {
	switch {
	case p.To != "":
		return fmt.Sprintf("moved out of %s (OOMPolicy=%s) into %s (OOMPolicy=continue): an OOM kill of one child no longer stops this process", p.From, p.Policy, p.To)
	case p.Kept != "":
		return fmt.Sprintf("stays in %s (OOMPolicy=%s): %s", p.From, p.Policy, p.Kept)
	case p.From != "":
		return fmt.Sprintf("runs in %s (OOMPolicy=%s)", p.From, p.Policy)
	}
	return "not in a unit of the user manager"
}

// userManagerUnit is the unit of the person's user manager (user@<uid>.service)
// that a cgroup text puts this process in: the leaf scope or service, "" when
// the process is not under that user manager (a login session scope of the
// system manager, a container, no cgroup v2).
func userManagerUnit(cgroup string, uid int) string {
	manager := fmt.Sprintf("user@%d.service", uid)
	for _, line := range strings.Split(cgroup, "\n") {
		path, ok := strings.CutPrefix(strings.TrimSpace(line), "0::")
		if !ok {
			continue
		}
		parts := strings.Split(strings.Trim(path, "/"), "/")
		under := false
		for _, part := range parts[:len(parts)-1] {
			if part == manager {
				under = true
			}
		}
		leaf := parts[len(parts)-1]
		if under && leaf != manager && (strings.HasSuffix(leaf, scopeSuffix) || strings.HasSuffix(leaf, ".service")) {
			return leaf
		}
	}
	return ""
}

// unlimited reports whether a cgroup memory property (bytes) is unset:
// systemd reports "infinity" as the largest uint64.
func unlimited(value uint64) bool { return value == ^uint64(0) }
