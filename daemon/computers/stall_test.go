package computers_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
)

// standingStill are two computers beside each other whose both ways can stop
// and go on, as when one of them stands still, and a command that takes a
// moment there.
func standingStill(t *testing.T) (linux *computer, both func(still bool), key string, ran *atomic.Int64, leave func()) {
	t.Helper()
	ctx := lanTest(t)
	t.Cleanup(computers.FastLaneEnd(300*time.Millisecond, 500*time.Millisecond))
	leave = computers.SwitchableLANs() // lanTest puts the networks back
	linux, mac := newComputer(t, ctx, "manjaro"), newComputer(t, ctx, "studio")
	computers.DialsLanes(linux.manager, true)
	computers.DialsLanes(mac.manager, false)
	ran = new(atomic.Int64)
	mac.manager.SetHandler("test.work", func(context.Context, computers.Peer, json.RawMessage) (any, error) {
		ran.Add(1)
		time.Sleep(700 * time.Millisecond)
		return "done", nil
	})
	mac.manager.SetHandler("test.small", func(context.Context, computers.Peer, json.RawMessage) (any, error) { return "ok", nil })
	lan := onLAN(t, mac)
	way := newSlowLink(t, mac.addr, 200<<20)
	mac.addr = way.addr
	connectWithPhone(t, pairPhone(t, linux, mac), linux, mac)
	eventually(t, "a direct lane", func() bool { return linux.peer("mac").Direct != "" && mac.peer("manjaro").Direct != "" })
	key, _, _ = linux.manager.PeerKey("mac")
	return linux, func(still bool) { lan.paused.Store(still); way.paused.Store(still) }, key, ran, leave
}

// work asks for the command, stops both ways once it runs, for long, and is
// what came of it.
func work(t *testing.T, linux *computer, both func(bool), key string, ran *atomic.Int64, long time.Duration) (got string, err error) {
	t.Helper()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		err = linux.manager.Call(ctx, key, "test.work", nil, &got)
	}()
	eventually(t, "the command runs", func() bool { return ran.Load() > 0 })
	both(true)
	time.Sleep(long)
	both(false)
	<-ended
	return got, err
}

// 12-23: a computer out of memory stood still for some 15 s. Its lane was given
// up after 2 s, rightly, and its channel 4 s later: every command under way
// ended as "may have happened". Only the lane goes now, and comes back.
func TestAComputerThatStandsStillLosesOnlyItsLane(t *testing.T) {
	linux, both, key, ran, _ := standingStill(t)
	got, err := work(t, linux, both, key, ran, 3*time.Second)
	if err != nil || got != "done" || ran.Load() != 1 {
		t.Fatalf("the command under way: %q, %v, ran %d times", got, err, ran.Load())
	}
	if view := linux.peer("mac"); !view.Online || view.Drops != 0 {
		t.Errorf("the channel did not outlive it: %+v", view)
	}
	eventually(t, "the lane is back", func() bool { return linux.peer("mac").Direct != "" })
	answersWithin(t, linux, key, "afterwards", 2*time.Second)
}

// Longer than the channel's own patience, it is said that the command may have
// run; it does not run again.
func TestAComputerThatStandsStillTooLongIsSaid(t *testing.T) {
	t.Cleanup(computers.FastQuiet(time.Second, 2*time.Second))
	linux, both, key, ran, _ := standingStill(t)
	_, err := work(t, linux, both, key, ran, 4*time.Second)
	var offline *computers.OfflineError
	if !errors.As(err, &offline) || !offline.Sent || ran.Load() != 1 {
		t.Fatalf("err %v, ran %d times", err, ran.Load())
	}
	eventually(t, "online again", func() bool { return linux.peer("mac").Online })
}

// A computer that left the lane's network itself does not wait out a channel
// that was on it too.
func TestAComputerThatLeftTheNetworkDialsAtOnce(t *testing.T) {
	linux, both, key, ran, leave := standingStill(t)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = linux.manager.Call(context.Background(), key, "test.work", nil, nil)
	}()
	eventually(t, "a command runs", func() bool { return ran.Load() > 0 })
	leave()
	both(true)
	start := time.Now()
	eventually(t, "the channel is given up", func() bool { return !linux.peer("mac").Online })
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("it took %v", took)
	}
	both(false)
	<-ended
	eventually(t, "online again", func() bool { return linux.peer("mac").Online })
}
