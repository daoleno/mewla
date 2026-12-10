//go:build !windows

package computers_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
)

// Review M2: a command another computer runs here gets no part of this
// daemon's environment beyond a login shell's, and is marked as that
// computer's, so this computer's control socket treats it as managed.
func TestACommandFromAnotherComputerIsMarkedAndScrubbed(t *testing.T) {
	t.Setenv("REVIEW_DAEMON_SECRET", "token-in-the-daemons-env")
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
	letUse(t, p, linux, mac)
	eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
	callCtx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	result, err := linux.manager.Handle(callCtx, computers.Request{Action: "run", Computer: "mac", Argv: []string{"env"}})
	if err != nil || result.Run == nil {
		t.Fatalf("run env = %+v, %v", result, err)
	}
	env := string(result.Run.Stdout)
	if strings.Contains(env, "REVIEW_DAEMON_SECRET") {
		t.Fatal("the daemon's own environment reached a command another computer ran")
	}
	if !strings.Contains(env, "MEWLA_CALLER=computer:linux") {
		t.Fatalf("the command is not marked as linux's:\n%s", env)
	}
	if !strings.Contains(env, "HOME=") || !strings.Contains(env, "PATH=") {
		t.Fatalf("the command lost what a login shell has:\n%s", env)
	}
}
