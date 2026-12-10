package computers_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
)

// Review M1: a pair the person has not said yes to has no Workers, files,
// commands or brief folders across it; the channel stays up for presence.
// The yes is the receiving computer's to check: one side's yes does not open
// the other side.
func TestNothingCrossesBeforeThePersonSaysYes(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	eventually(t, "channel up both ways", func() bool { return linux.peer("mac").Online && mac.peer("linux").Online })
	file := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(file, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	refusedEverything := func(from *computer, to string) {
		t.Helper()
		if _, err := from.manager.Spawn(callCtx, to, computers.SpawnRequest{Executor: "claude", Cwd: "/w"}); computers.ErrorCode(err) != "not_allowed" {
			t.Fatalf("%s spawn on %s without a yes = %v", from.name, to, err)
		}
		if _, err := from.manager.Handle(callCtx, computers.Request{Action: "run", Computer: to, Argv: []string{"true"}}); err == nil || !strings.Contains(err.Error(), "lets it") {
			t.Fatalf("%s run on %s without a yes = %v", from.name, to, err)
		}
		var sink strings.Builder
		if _, _, err := from.manager.ReadFile(callCtx, to, file, &sink, 0); computers.ErrorCode(err) != "not_allowed" || sink.Len() != 0 {
			t.Fatalf("%s read on %s without a yes = %v (%q)", from.name, to, err, sink.String())
		}
		if _, err := from.manager.Stat(callCtx, to, file); computers.ErrorCode(err) != "not_allowed" {
			t.Fatalf("%s stat on %s without a yes = %v", from.name, to, err)
		}
	}
	refusedEverything(linux, "mac")
	refusedEverything(mac, "linux")
	if len(started) != 0 {
		t.Fatalf("started without a yes: %v", started)
	}
	if !linux.peer("mac").Online {
		t.Fatal("the channel went down: presence should stay")
	}

	sayYes(t, p, linux, mac)
	if _, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w"}); err != nil {
		t.Fatalf("spawn after the yes = %v", err)
	}
	var sink strings.Builder
	if _, _, err := linux.manager.ReadFile(callCtx, "mac", file, &sink, 0); err != nil || sink.String() != "private" {
		t.Fatalf("read after the yes = %v (%q)", err, sink.String())
	}
}

// The yes is per direction. Linux may use the Mac (the yes is said on the Mac
// only): it starts Workers, reads files and runs commands there. The Mac gets
// nothing on Linux: every gated call is refused with not_allowed, and the
// hello Linux sends it says who Linux is and nothing of what it offers (no
// apps, agents, rules or open requests).
func TestAOneWayYesGivesTheUsedComputerNothingBack(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	eventually(t, "channel up both ways", func() bool { return linux.peer("mac").Online && mac.peer("linux").Online })
	linux.open.Store(3)
	letUse(t, p, linux, mac)
	eventually(t, "linux hears the mac's yes", func() bool { there := linux.peer("mac").AllowedThere; return there != nil && *there })
	eventually(t, "linux sees what the mac offers", func() bool { caps := linux.peer("mac").Caps; return caps != nil && len(caps.Apps) == 1 })

	file := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(file, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	if _, err := linux.manager.Spawn(callCtx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w"}); err != nil {
		t.Fatalf("linux spawn on the mac = %v", err)
	}
	var sink strings.Builder
	if _, _, err := linux.manager.ReadFile(callCtx, "mac", file, &sink, 0); err != nil || sink.String() != "private" {
		t.Fatalf("linux read on the mac = %v (%q)", err, sink.String())
	}
	if _, err := linux.manager.Handle(callCtx, computers.Request{Action: "run", Computer: "mac", Argv: []string{"true"}}); err != nil {
		t.Fatalf("linux run on the mac = %v", err)
	}

	before := len(started)
	if _, err := mac.manager.Spawn(callCtx, "linux", computers.SpawnRequest{Executor: "claude", Cwd: "/w"}); computers.ErrorCode(err) != "not_allowed" {
		t.Fatalf("mac spawn on linux = %v", err)
	}
	if _, err := mac.manager.Handle(callCtx, computers.Request{Action: "run", Computer: "linux", Argv: []string{"true"}}); err == nil || !strings.Contains(err.Error(), "mac may not use linux") {
		t.Fatalf("mac run on linux = %v", err)
	}
	if _, _, err := mac.manager.ReadFile(callCtx, "linux", file, &sink, 0); computers.ErrorCode(err) != "not_allowed" {
		t.Fatalf("mac read on linux = %v", err)
	}
	if _, err := mac.manager.Stat(callCtx, "linux", file); computers.ErrorCode(err) != "not_allowed" {
		t.Fatalf("mac stat on linux = %v", err)
	}
	if len(started) != before {
		t.Fatalf("the mac started something on linux: %v", started[before:])
	}
	view := mac.peer("linux")
	if view.Caps == nil || view.Caps.OS != "test" || len(view.Caps.Apps) != 0 || view.Caps.Rules != "" || view.OpenRequests != nil {
		t.Fatalf("the mac learns more of linux than who it is: caps %+v, open requests %v", view.Caps, view.OpenRequests)
	}
	if !view.Allowed || view.AllowedThere == nil || *view.AllowedThere {
		t.Fatalf("the mac's view of the yes = allowed %v, there %v", view.Allowed, view.AllowedThere)
	}
}

// Review M1: a daemon started for tests never pairs with a computer, so a
// test daemon can not end up paired with the person's real ones.
func TestADaemonStartedForTestsRefusesComputers(t *testing.T) {
	t.Setenv("MEWLA_NO_COMPUTERS", "1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lane := newComputer(t, ctx, "lane")
	if result, err := lane.manager.Handle(ctx, computers.Request{Action: "invite"}); err == nil || result.Invite != "" {
		t.Fatalf("a test daemon made an invite: %+v, %v", result, err)
	}
	if _, err := lane.manager.Handle(ctx, computers.Request{Action: "add", Invite: "x"}); err == nil || !strings.Contains(err.Error(), "MEWLA_NO_COMPUTERS") {
		t.Fatalf("a test daemon took an invite: %v", err)
	}
}
