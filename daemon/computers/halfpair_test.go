package computers_test

import (
	"context"
	"testing"

	"github.com/daoleno/mewla/daemon/computers"
)

// One computer forgot the other while the other still trusts its old key
// (the owner's Manjaro and Mac since 11-23): joining them again must work and
// leave one entry each way.
func TestJoinAgainAfterOneSideForgot(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	eventually(t, "joined", func() bool { return linux.peer("mac").Online })
	// Linux forgets the Mac only; the Mac keeps linux's key.
	linux.do(computers.Request{Action: "remove", Computer: "mac"})
	eventually(t, "half pair", func() bool { return !mac.peer("linux").Online })
	if got := len(linux.do(computers.Request{Action: "list"}).Computers); got != 0 {
		t.Fatalf("linux still lists %d computers", got)
	}
	if got := len(mac.do(computers.Request{Action: "list"}).Computers); got != 1 {
		t.Fatalf("mac lists %d computers, want the stale linux", got)
	}
	connectWithPhone(t, p, linux, mac)
	eventually(t, "joined again", func() bool { return linux.peer("mac").Online && mac.peer("linux").Online })
	if got := len(mac.do(computers.Request{Action: "list"}).Computers); got != 1 {
		t.Fatalf("mac lists %d computers after joining again", got)
	}
}
