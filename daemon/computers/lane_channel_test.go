package computers_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/watcher"
)

// addedFromBothSides are two computers that each dial the other, so there are
// two channels, each with a lane of its own that linux opened.
func addedFromBothSides(t *testing.T) (ctx context.Context, linux, mac *computer, lan *slowLink, key string) {
	t.Helper()
	ctx = lanTest(t)
	linux, mac = newComputer(t, ctx, "manjaro"), newComputer(t, ctx, "studio")
	bind(linux, new([]string))
	bind(mac, new([]string))
	computers.DialsLanes(linux.manager, true)
	computers.DialsLanes(mac.manager, false)
	lan = onLAN(t, mac)
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	connectWithPhone(t, p, mac, linux)
	letUse(t, p, linux, mac)
	eventually(t, "a lane beside each of the two channels", func() bool {
		return len(computers.ChannelsWithLane(linux.manager)) == 2 && len(computers.ChannelsWithLane(mac.manager)) == 2 && linux.peer("mac").Direct != ""
	})
	key = "out:" + mac.auth.DaemonID()
	return
}

// Revoking a computer ends what came by lane: the command stops, its Worker here
// is no longer its own, and no channel is left to ask over.
func TestRevokingEndsWhatCameByLane(t *testing.T) {
	ctx, linux, mac, lan, _ := addedFromBothSides(t)
	stopped, started := make(chan struct{}), make(chan string, 2)
	mac.manager.SetHandler("command.run", func(ctx context.Context, peer computers.Peer, _ json.RawMessage) (any, error) {
		started <- peer.Key
		select {
		case <-time.After(15 * time.Second):
			return computers.RunResult{Stdout: []byte("secret")}, nil
		case <-ctx.Done():
			close(stopped)
			return nil, ctx.Err()
		}
	})
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	_, err := linux.manager.Spawn(ctx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w"})
	if err != nil {
		t.Fatal(err)
	}
	before := lan.carried.Load()
	asked := make(chan error, 1)
	go func() {
		_, err := linux.manager.RunCommand(ctx, "mac", computers.RunRequest{Argv: []string{"x"}, Timeout: 15 * time.Second})
		asked <- err
	}()
	if as := <-started; as != computers.InboundKeyOf(linux.auth.DaemonID()) || lan.carried.Load() == before {
		t.Fatalf("it ran as %s, %d bytes by lane", as, lan.carried.Load()-before)
	}
	if n := len(computers.LentWorkers(mac.manager)); n != 1 {
		t.Fatalf("%d Workers lent", n)
	}
	if _, err := mac.auth.RevokeDevice("computer-" + linux.auth.DaemonID()[:16]); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("the revoked computer's command runs on")
	}
	if err := <-asked; err == nil {
		t.Fatal("the revoked computer got its answer")
	}
	eventually(t, "its Worker is released", func() bool { return len(computers.LentWorkers(mac.manager)) == 0 })
	back := computers.InboundKeyOf(mac.auth.DaemonID())
	eventually(t, "no channel and no lane is left", func() bool {
		online, _ := linux.manager.Online(back)
		return !online && !linux.peer("mac").Online && len(computers.ChannelsWithLane(mac.manager)) == 0
	})
}

// Its lane dies under a command: it goes on, and is not run again as a call the
// other channel does not know.
func TestACommandRunsOnceOnAPairAddedFromBothSides(t *testing.T) {
	_, linux, mac, lan, key := addedFromBothSides(t)
	var ran atomic.Int64
	as := make(chan string, 9)
	mac.manager.SetHandler("test.work", func(ctx context.Context, peer computers.Peer, _ json.RawMessage) (any, error) {
		ran.Add(1)
		as <- peer.Key
		select {
		case <-time.After(3 * time.Second):
		case <-ctx.Done():
		}
		return "done", nil
	})
	before := lan.carried.Load()
	got := make(chan error, 1)
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), 25*time.Second)
		defer stop()
		var said string
		err := linux.manager.Call(ctx, key, "test.work", "x", &said)
		if err == nil && said != "done" {
			err = errors.New(said)
		}
		got <- err
	}()
	if first := <-as; first != computers.InboundKeyOf(linux.auth.DaemonID()) || lan.carried.Load() == before {
		t.Fatalf("it ran as %s, %d bytes by lane", first, lan.carried.Load()-before)
	}
	lan.frozen.Store(true)
	if err := <-got; err != nil || ran.Load() != 1 {
		t.Fatalf("it ran %d times, %v", ran.Load(), err)
	}
}

// A Worker started by lane is still known to its owner when the lane is gone.
func TestAWorkerStartedByLaneIsNotLostWithIt(t *testing.T) {
	ctx, linux, mac, lan, _ := addedFromBothSides(t)
	ctx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	if _, err := linux.manager.Spawn(ctx, "mac", computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w"}); err != nil {
		t.Fatal(err)
	}
	lan.frozen.Store(true)
	eventually(t, "the lanes are gone", func() bool { return len(computers.ChannelsWithLane(linux.manager)) == 0 })
	// It reports for longer than a disowned Session is kept (FastTimings).
	for i := range 14 {
		mac.watcher.ApplyRemoteEvent(watcher.SessionEvent{Type: "worker_metadata_change", WorkerID: lentSession,
			Worker: &classifier.Worker{ID: lentSession, Name: "w", Summary: strings.Repeat("x", i+1), State: classifier.StateRunning}})
		time.Sleep(200 * time.Millisecond)
		if lent := computers.LentWorkers(mac.manager); len(lent) != 1 || lent[lentSession] {
			t.Fatalf("after report %d its owner does not have it: %v", i, lent)
		}
	}
	if owner := mac.manager.LentOwner(lentSession); owner != "manjaro" {
		t.Fatalf("owner = %q", owner)
	}
}

// A lane is for one living channel: with another's name, a name nobody gave, or
// none, the right computer with the right key is shown out.
func TestALaneForAChannelThatIsGoneIsRefused(t *testing.T) {
	ctx := lanTest(t)
	linux, mac := newComputer(t, ctx, "manjaro"), newComputer(t, ctx, "studio")
	computers.DialsLanes(linux.manager, false)
	computers.DialsLanes(mac.manager, false)
	lan := onLAN(t, mac)
	connectWithPhone(t, pairPhone(t, linux, mac), linux, mac)
	inbound := computers.InboundKeyOf(linux.auth.DaemonID())
	eventually(t, "online", func() bool { return computers.ChannelName(mac.manager, inbound) != "" && linux.peer("mac").Online })
	dial := func(channel string) error {
		return computers.DialLaneAs(ctx, linux.manager, lan.addr, mac.auth.DaemonID(), mac.auth.PublicKeyHex(), mac.lan.Load().pin, channel)
	}
	old := computers.ChannelName(mac.manager, inbound)
	if err := dial(old); err != nil {
		t.Fatalf("the living channel: %v", err)
	}
	mac.stop()
	mac.restart()
	eventually(t, "a new channel", func() bool {
		now := computers.ChannelName(mac.manager, inbound)
		return now != "" && now != old
	})
	theirs := computers.ChannelName(linux.manager, "out:"+mac.auth.DaemonID())
	for _, name := range []string{old, theirs, "", strings.Repeat("0", 32)} {
		if dial(name) == nil {
			t.Fatalf("a lane was opened for the channel %q", name)
		}
	}
	if err := dial(computers.ChannelName(mac.manager, inbound)); err != nil {
		t.Fatalf("the new channel: %v", err)
	}
}

// An answer too large to be kept, lost with its lane: the asker hears that what
// it asked may have happened, or gets the answer; it never runs again.
func TestALargeAnswerLostWithItsLaneIsUnknownNotRunAgain(t *testing.T) {
	linux, mac, lan, key, _ := besideEachOther(t, lanTest(t), false)
	var ran atomic.Int64
	running, end := make(chan struct{}, 9), make(chan struct{})
	mac.manager.SetHandler("test.work", func(context.Context, computers.Peer, json.RawMessage) (any, error) {
		ran.Add(1)
		running <- struct{}{}
		<-end
		return strings.Repeat("z", 100<<10), nil
	})
	got := make(chan error, 1)
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		var said string
		err := linux.manager.Call(ctx, key, "test.work", nil, &said)
		if err == nil && len(said) != 100<<10 {
			err = errors.New("a part of the answer")
		}
		got <- err
	}()
	<-running
	lan.frozen.Store(true)
	close(end)
	err := <-got
	var offline *computers.OfflineError
	if err != nil && !(errors.As(err, &offline) && offline.Sent) || ran.Load() != 1 {
		t.Fatalf("it ran %d times, %v", ran.Load(), err)
	}
	t.Logf("the asker heard: %v", err)
}

// Whoever answers at a kept address cannot have this computer ask another one,
// or itself, in its place.
func TestMeasuringAnAddressFollowsNoRedirect(t *testing.T) {
	var asked atomic.Int64
	inside := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer inside.Close()
	there := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, inside.URL+"/admin?do=x", http.StatusFound)
	}))
	defer there.Close()
	if took := computers.Probe(context.Background(), there.URL); asked.Load() != 0 || took < time.Second {
		t.Fatalf("%d requests elsewhere; it counts as answered in %v", asked.Load(), took)
	}
	if took := computers.Probe(context.Background(), inside.URL); took > time.Second {
		t.Fatalf("a plain answer took %v", took)
	}
}

// Each computer dials the other. Revoking one ends both directions, as Remove
// does: a command it asked over the channel dialed from here stops too, and it
// is not dialed again. Pairing it again with a new key ends neither.
func TestRevokingAComputerEndsBothDirections(t *testing.T) {
	ctx, linux, mac, _, _ := addedFromBothSides(t)
	stopped, started := make(chan struct{}), make(chan string, 1)
	mac.manager.SetHandler("command.run", func(ctx context.Context, peer computers.Peer, _ json.RawMessage) (any, error) {
		started <- peer.Key
		select {
		case <-time.After(15 * time.Second):
			return computers.RunResult{Stdout: []byte("secret")}, nil
		case <-ctx.Done():
			close(stopped)
			return nil, ctx.Err()
		}
	})
	outbound, back := "out:"+linux.auth.DaemonID(), computers.InboundKeyOf(mac.auth.DaemonID())
	asked := make(chan error, 1)
	go func() {
		asked <- linux.manager.Call(ctx, back, "command.run", computers.RunRequest{Argv: []string{"x"}, Timeout: 15 * time.Second}, nil)
	}()
	if as := <-started; as != outbound {
		t.Fatalf("it ran as %s, want the channel the Mac dialed", as)
	}
	if _, err := mac.auth.RevokeDevice("computer-" + linux.auth.DaemonID()[:16]); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("the revoked computer's command runs on over the other channel")
	}
	if err := <-asked; err == nil {
		t.Fatal("the revoked computer got its answer")
	}
	for range 10 { // redials take 50 ms here
		if list := mac.do(computers.Request{Action: "list"}).Computers; len(list) != 0 || mac.manager.Known(outbound) {
			t.Fatalf("the Mac still knows it: %+v", list)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if online, _ := linux.manager.Online(back); online {
		t.Fatal("the channel from the Mac is open")
	}
}

func TestPairingAComputerAgainKeepsTheOtherDirection(t *testing.T) {
	ctx := lanTest(t)
	linux, mac := newComputer(t, ctx, "manjaro"), newComputer(t, ctx, "studio")
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	connectWithPhone(t, p, mac, linux)
	outbound, inbound := "out:"+linux.auth.DaemonID(), computers.InboundKeyOf(linux.auth.DaemonID())
	both := func() bool {
		return computers.ChannelName(mac.manager, outbound) != "" && computers.ChannelName(mac.manager, inbound) != ""
	}
	eventually(t, "both channels", both)
	device, _ := mac.auth.Device(strings.TrimPrefix(inbound, "in:"))
	old := device.PublicKeyHex
	linux.do(computers.Request{Action: "remove", Computer: "mac"}) // linux forgets the Mac it dials, and is added again
	connectWithPhone(t, p, linux, mac)
	eventually(t, "both channels again", both)
	if device, ok := mac.auth.Device(strings.TrimPrefix(inbound, "in:")); !ok || device.PublicKeyHex == old {
		t.Fatal("its key was not replaced; this proves nothing")
	}
	time.Sleep(300 * time.Millisecond)
	if !mac.manager.Known(outbound) || !both() {
		t.Fatal("the direction the Mac dials is gone")
	}
}
