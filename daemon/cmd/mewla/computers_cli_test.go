package main

import (
	"os"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/computers"
)

// The list names each direction of a pair: whether this computer may use the
// other (its yes, said there) and whether the other may use this one, never
// silence (review M1). The reverse of a one-way pair is not a wait.
func TestComputersListNamesEachDirection(t *testing.T) {
	no, yes := false, true
	var out strings.Builder
	printComputersResult(&out, "list", computers.Result{Computers: []computers.PeerView{
		{Name: "mac", Online: true, Allowed: true, AllowedThere: &no},
		{Name: "mini", Online: true, AllowedThere: &yes},
		{Name: "lab", Online: true, Allowed: true, AllowedThere: &yes},
	}})
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 ||
		!strings.Contains(lines[0], "this computer may not use it") || !strings.Contains(lines[0], "may use this computer") ||
		strings.Contains(lines[1], "may not use") || strings.Contains(lines[1], "may use this computer") ||
		strings.Contains(lines[2], "may not use") || !strings.Contains(lines[2], "may use this computer") ||
		strings.Contains(out.String(), "waiting") {
		t.Fatalf("list =\n%s", out.String())
	}
	out.Reset()
	printComputersResult(&out, "allow", computers.Result{Computer: &computers.PeerView{Name: "mac", Allowed: true}})
	if strings.TrimSpace(out.String()) != "May now use this computer: mac" {
		t.Fatalf("allow = %q", out.String())
	}
}

func TestComputersRunReadsOnlyPipedInput(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() { w.Write([]byte("secret\n")); w.Close() }()
	if got, err := pipedInput(r, 64); err != nil || string(got) != "secret\n" {
		t.Fatalf("pipe = %q, %v", got, err)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if got, err := pipedInput(null, 64); err != nil || got != nil {
		t.Fatalf("/dev/null = %q, %v; want nothing read", got, err)
	}
	big, w2, _ := os.Pipe()
	go func() { w2.Write(make([]byte, 100)); w2.Close() }()
	if _, err := pipedInput(big, 64); err == nil {
		t.Fatal("input over the limit was accepted")
	}
}
