package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/remote"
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

// A computer that cannot be reached is not called offline as a fact: the link
// may be broken on this side. While this computer has itself lost Mewla Relay
// the list says so first.
func TestComputersListSaysWhichSideLostTheLink(t *testing.T) {
	seen := time.Date(2031, 5, 4, 9, 30, 0, 0, time.Local)
	list := computers.Result{Computers: []computers.PeerView{
		{Name: "studio", LastSeen: &seen, LastError: "EOF"},
		{Name: "desk", Online: true},
		{Name: "attic", LastError: "dial tcp 192.0.2.7:9876: i/o timeout"},
	}}
	since := seen.Add(time.Minute)
	print := func(result computers.Result, own remote.Status) string {
		var out strings.Builder
		printComputersList(&out, result, own)
		return out.String()
	}

	got := print(list, remote.Status{Phase: "connected", LastFailureAt: &since})
	want := "studio\toffline or out of reach from here, last seen May 4 09:30\tthe connection was closed without an answer (EOF)\n" +
		"desk\tonline\n" +
		"attic\toffline or out of reach from here\tdial tcp 192.0.2.7:9876: i/o timeout\n"
	if got != want {
		t.Fatalf("list =\n%s\nwant\n%s", got, want)
	}

	notice := "This computer has not reached Mewla Relay since May 4 09:31: a computer below that is out of reach may be running.\n"
	// The connector goes offline and connecting in turn while it retries.
	for _, phase := range []string{"offline", "connecting"} {
		if got := print(list, remote.Status{Phase: phase, LastFailureAt: &since}); got != notice+want {
			t.Fatalf("%s: list =\n%s", phase, got)
		}
	}
	// Every computer is reached (another way), remote access is off, or the
	// daemon only just started: nothing to explain.
	reached := computers.Result{Computers: list.Computers[1:2]}
	later := since.Add(time.Minute)
	for name, got := range map[string]string{
		"all reached":  print(reached, remote.Status{Phase: "offline", LastFailureAt: &since}),
		"off":          print(reached, remote.Status{}),
		"just started": print(reached, remote.Status{Phase: "connecting", LastFailureAt: &since, ConnectedAt: &later}),
	} {
		if got != "desk\tonline\n" {
			t.Fatalf("%s: list =\n%s", name, got)
		}
	}
	if got := print(list, remote.Status{Phase: "connecting", LastFailureAt: &since, ConnectedAt: &later}); got != want {
		t.Fatalf("a failure before the last connection was told:\n%s", got)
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
