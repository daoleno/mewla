package computers_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
)

// 12-11: at peak hours the channel to two Macs dropped every half minute and
// came back 2-8 s later; every call made in between failed at once with
// "not connected", the briefs of new Workers among them. A call made right
// after a drop now waits for the redial, and a link that keeps dropping says
// it is reconnecting, with how often it dropped.
func TestACallMadeDuringABriefDropWaitsForTheRedial(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "manjaro")
	mac := newComputer(t, ctx, "studio")
	mac.manager.SetHandler("test.echo", func(_ context.Context, _ computers.Peer, raw json.RawMessage) (any, error) {
		return string(raw), nil
	})
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	eventually(t, "online", func() bool { return linux.peer("mac").Online })
	key, _, err := linux.manager.PeerKey("mac")
	if err != nil {
		t.Fatal(err)
	}

	for drop := 1; drop <= 2; drop++ {
		mac.stop()
		eventually(t, "the drop is noticed", func() bool { return !linux.peer("mac").Online })
		go func() {
			time.Sleep(300 * time.Millisecond)
			mac.restart()
		}()
		var got string
		callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
		err = linux.manager.Call(callCtx, key, "test.echo", "hi", &got)
		stop()
		if err != nil || got != `"hi"` {
			t.Fatalf("drop %d: a call made while the link redials: %q, %v", drop, got, err)
		}
	}
	if view := linux.peer("mac"); view.Drops != 2 {
		t.Fatalf("drops in the last 10 min: %d, want 2", view.Drops)
	}

	// A computer that stays away still fails, and says it is reconnecting.
	mac.stop()
	eventually(t, "offline", func() bool { return !linux.peer("mac").Online })
	callCtx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	start := time.Now()
	err = linux.manager.Call(callCtx, key, "test.echo", "hi", nil)
	if !computers.IsOffline(err) || !strings.Contains(err.Error(), "reconnecting: its link dropped 3 times") {
		t.Fatalf("a computer that stays away: %v", err)
	}
	if waited := time.Since(start); waited > 20*time.Second {
		t.Fatalf("waited %v for a computer that stayed away", waited)
	}
}

// 12-11 23:36: a reload of Manjaro's daemon closed its relay channel to a Mac
// and the close counted as trouble of the relay address, tying it with the
// lossy tailnet one, so the next dial went back to the tailnet. A daemon that
// stops says so, and the other end counts no drop.
func TestAComputerThatStopsIsNotALinkDrop(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "manjaro")
	mac := newComputer(t, ctx, "studio")
	connectWithPhone(t, pairPhone(t, linux, mac), linux, mac)
	eventually(t, "online", func() bool { return linux.peer("mac").Online })

	mac.stopRun()
	<-mac.stopped
	eventually(t, "the stop is noticed", func() bool { return !linux.peer("mac").Online })
	if view := linux.peer("mac"); view.Drops != 0 {
		t.Fatalf("a computer that stopped counted as %d link drops", view.Drops)
	}
}
