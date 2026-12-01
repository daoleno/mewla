package main

import (
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/computers"
)

// A pair without the person's yes says so in the list, never silence (review M1).
func TestComputersListSaysAPairWaitsForTheYes(t *testing.T) {
	no := false
	var out strings.Builder
	printComputersResult(&out, "list", computers.Result{Computers: []computers.PeerView{
		{Name: "mac", Online: true, Allowed: true, AllowedThere: &no},
		{Name: "studio", Online: true},
		{Name: "lab", Online: true, Allowed: true},
	}})
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "waiting for your yes") || !strings.Contains(lines[1], "waiting for your yes") || strings.Contains(lines[2], "waiting") {
		t.Fatalf("list =\n%s", out.String())
	}
	out.Reset()
	printComputersResult(&out, "allow", computers.Result{Computer: &computers.PeerView{Name: "mac", Allowed: true}})
	if strings.TrimSpace(out.String()) != "Works as one with mac" {
		t.Fatalf("allow = %q", out.String())
	}
}
