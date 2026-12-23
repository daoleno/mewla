package computers_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
)

// twoWays pairs two computers over way a; the first also knows way b.
func twoWays(t *testing.T) (linux *computer, mac *computer, a, b *slowLink, key string, p phone) {
	t.Helper()
	t.Cleanup(computers.FastTimings())
	t.Cleanup(computers.FastChoice())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	linux, mac = newComputer(t, ctx, "manjaro"), newComputer(t, ctx, "studio")
	a, b = newSlowLink(t, mac.addr, 100<<20), newSlowLink(t, mac.addr, 100<<20)
	mac.addr = a.addr
	mac.manager.SetHandler("test.small", func(context.Context, computers.Peer, json.RawMessage) (any, error) { return "ok", nil })
	p = pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	eventually(t, "online over a", func() bool { return linux.peer("mac").Online && linux.peer("mac").URL == "http://"+a.addr })
	computers.KnowAddress(linux.manager, "http://"+b.addr)
	key, _, _ = linux.manager.PeerKey("mac")
	return
}

// 12-23: the tailnet path to an office lost a third of its packets, and the
// channel stayed on it for hours, since it never ended. A path that is up and
// slow is left by itself for the better one, with no call lost, and is not
// gone back to by a restart; once it is much the better one again, it is used.
func TestASlowPathIsLeftForTheBetterOne(t *testing.T) {
	linux, _, a, b, key, _ := twoWays(t)
	on := func(l *slowLink) func() bool {
		return func() bool { return linux.peer("mac").URL == "http://"+l.addr && linux.peer("mac").Online }
	}
	failed := make(chan error, 1)
	stop := make(chan struct{})
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
			ctx, done := context.WithTimeout(context.Background(), 8*time.Second)
			if err := linux.manager.Call(ctx, key, "test.small", nil, nil); err != nil {
				select {
				case failed <- err:
				default:
				}
			}
			done()
		}
	}()
	a.delay.Store(int64(250 * time.Millisecond))
	eventually(t, "it moves to b", on(b))
	time.Sleep(200 * time.Millisecond)
	close(stop)
	<-ended
	urls := []string{"http://" + a.addr, "http://" + b.addr}
	if order := computers.DialOrder(linux.manager, key, urls); order[0] != urls[1] {
		t.Errorf("a restart would dial %v first", order[0])
	}
	if view := linux.peer("mac"); view.Drops != 0 {
		t.Errorf("a move on purpose counted as %d drops", view.Drops)
	}
	select {
	case err := <-failed:
		t.Errorf("a call was lost in the move: %v", err)
	default:
	}
	// b is fair, a is excellent again: found at leisure.
	a.delay.Store(0)
	b.delay.Store(int64(40 * time.Millisecond))
	eventually(t, "it goes back to a", on(a))
}

func TestAPathIsKeptWhileACommandRunsOnIt(t *testing.T) {
	linux, mac, a, b, key, p := twoWays(t)
	letUse(t, p, linux, mac)
	end := make(chan struct{})
	mac.manager.SetHandler("command.run", func(ctx context.Context, _ computers.Peer, _ json.RawMessage) (any, error) {
		select {
		case <-end:
			return "done", nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	got := make(chan error, 1)
	go func() { got <- linux.manager.Call(context.Background(), key, "command.run", nil, nil) }()
	time.Sleep(200 * time.Millisecond)
	a.delay.Store(int64(200 * time.Millisecond))
	time.Sleep(3 * time.Second)
	if url := linux.peer("mac").URL; url != "http://"+a.addr {
		t.Fatalf("moved to %s under a running command", url)
	}
	close(end)
	if err := <-got; err != nil {
		t.Fatalf("the command: %v", err)
	}
	eventually(t, "it moves once the command ended", func() bool { return linux.peer("mac").URL == "http://"+b.addr })
}

func TestAPreferredOrNoWorsePathIsKept(t *testing.T) {
	linux, _, a, b, _, _ := twoWays(t)
	linux.do(computers.Request{Action: "prefer", Computer: "mac", URLs: []string{"http://" + a.addr}})
	a.delay.Store(int64(200 * time.Millisecond))
	time.Sleep(2 * time.Second)
	if url := linux.peer("mac").URL; url != "http://"+a.addr {
		t.Fatalf("left the address the person prefers for %s", url)
	}
	b.delay.Store(int64(200 * time.Millisecond))
	linux.do(computers.Request{Action: "prefer", Computer: "mac", Deny: true})
	time.Sleep(2500 * time.Millisecond)
	if url := linux.peer("mac").URL; url != "http://"+a.addr {
		t.Fatalf("moved to %s, which is as bad", url)
	}
	b.delay.Store(0)
	eventually(t, "it moves once b is good and nobody prefers a", func() bool { return linux.peer("mac").URL == "http://"+b.addr })
}

func TestBetterIsTwiceAsGood(t *testing.T) {
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	for _, c := range []struct {
		took map[string]time.Duration
		want string
	}{
		{map[string]time.Duration{"a": ms(1520), "b": ms(660)}, "b"},
		{map[string]time.Duration{"a": ms(900), "b": ms(660)}, ""},
		{map[string]time.Duration{"a": 5 * time.Second, "b": 5 * time.Second}, ""},
		{map[string]time.Duration{"a": ms(1000), "b": ms(400), "c": ms(100)}, "c"},
		{map[string]time.Duration{"b": ms(1)}, ""}, // a was not measured
	} {
		if got := computers.Better("a", c.took); got != c.want {
			t.Errorf("%v: %q, want %q", c.took, got, c.want)
		}
	}
	if !slices.Equal([]string{computers.Better("a", nil)}, []string{""}) {
		t.Error("nothing measured chose something")
	}
}
