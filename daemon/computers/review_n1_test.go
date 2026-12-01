//go:build !windows

package computers_test

import (
	"context"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
)

// Re-review N1: the person's yes belongs to one pairing. A pair removed (from
// either side) and paired again waits for a new yes, both ways.
func TestAYesDoesNotOutliveTheRemoval(t *testing.T) {
	for _, remover := range []string{"mac", "linux"} {
		t.Run("removed on "+remover, func(t *testing.T) {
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
			sayYes(t, p, linux, mac)
			eventually(t, "channel up", func() bool { return linux.peer("mac").Online })
			run := func(from *computer, to string) error {
				callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
				defer stop()
				_, err := from.manager.Handle(callCtx, computers.Request{Action: "run", Computer: to, Argv: []string{"true"}})
				return err
			}
			if err := run(linux, "mac"); err != nil {
				t.Fatalf("run after the yes: %v", err)
			}
			// The person removes the pair on one side (the Mac revokes linux's key,
			// or linux drops the Mac it dials), then pairs the two again.
			if remover == "mac" {
				if _, err := mac.manager.Handle(ctx, computers.Request{Action: "remove", Computer: "linux"}); err != nil {
					t.Fatal(err)
				}
			} else if _, err := linux.manager.Handle(ctx, computers.Request{Action: "remove", Computer: "mac"}); err != nil {
				t.Fatal(err)
			}
			connectWithPhone(t, p, linux, mac)
			eventually(t, "joined again", func() bool { return linux.peer("mac").Online })
			if err := run(linux, "mac"); computers.ErrorCode(err) != "not_allowed" {
				t.Fatalf("linux ran on the Mac after a re-pair with no new yes: %v", err)
			}
			eventually(t, "the Mac's channel to linux", func() bool { return mac.peer("linux").Online })
			if err := run(mac, "linux"); computers.ErrorCode(err) != "not_allowed" {
				t.Fatalf("the Mac ran on linux after a re-pair with no new yes: %v", err)
			}
			if linux.peer("mac").Allowed || mac.peer("linux").Allowed {
				t.Fatal("a list still shows the old yes")
			}
		})
	}
}
