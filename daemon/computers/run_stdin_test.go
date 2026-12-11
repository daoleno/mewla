//go:build !windows

package computers_test

import (
	"context"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
)

// What was piped into mewla computers run reaches the command there, so a
// token crosses without being an argument (which ps shows every user).
func TestARunGetsWhatWasPipedIn(t *testing.T) {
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
	result, err := linux.manager.Handle(callCtx, computers.Request{Action: "run", Computer: "mac", Argv: []string{"cat"}, Stdin: []byte("gho_not_an_argument\n")})
	if err != nil || result.Run == nil {
		t.Fatalf("run cat = %+v, %v", result, err)
	}
	if got := string(result.Run.Stdout); got != "gho_not_an_argument\n" {
		t.Fatalf("cat there printed %q, want what was piped in", got)
	}
}
