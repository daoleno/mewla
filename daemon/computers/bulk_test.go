package computers_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/watcher"
)

// slowLink stands between two computers like the relay path of 12-23: it takes
// whatever it is given at once and hands it on at rate bytes a second. While
// frozen it takes everything and hands on nothing, with every connection open.
type slowLink struct {
	addr   string
	rate   float64
	frozen atomic.Bool
	// paused holds what is sent and hands it on later, as a computer that
	// stands still does.
	paused atomic.Bool
	opened atomic.Int64
	// delay is how much later each piece arrives (nanoseconds).
	delay atomic.Int64
	// carried counts the bytes handed on.
	carried atomic.Int64
}

func newSlowLink(t *testing.T, target string, rate float64) *slowLink {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &slowLink{addr: listener.Addr().String(), rate: rate}
	var mu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		listener.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range conns {
			conn.Close()
		}
	})
	go func() {
		for {
			from, err := listener.Accept()
			if err != nil {
				return
			}
			to, err := net.Dial("tcp", target)
			if err != nil {
				from.Close()
				continue
			}
			mu.Lock()
			conns = append(conns, from, to)
			mu.Unlock()
			l.opened.Add(1)
			go l.pump(to, from)
			go l.pump(from, to)
		}
	}()
	return l
}

func (l *slowLink) pump(to, from net.Conn) {
	defer to.Close()
	type piece struct {
		b    []byte
		came time.Time
	}
	held := make(chan piece, 4096) // up to 16 MB, taken at once
	go func() {
		defer close(held)
		for {
			buf := make([]byte, 4096)
			n, err := from.Read(buf)
			if n > 0 {
				held <- piece{buf[:n], time.Now()}
			}
			if err != nil {
				return
			}
		}
	}()
	// A connection that was open when the link froze stays dead.
	dead := false
	for p := range held {
		b := p.b
		for l.paused.Load() {
			time.Sleep(5 * time.Millisecond)
		}
		if dead = dead || l.frozen.Load(); dead {
			continue
		}
		time.Sleep(time.Duration(float64(len(b)) / l.rate * float64(time.Second)))
		time.Sleep(time.Until(p.came.Add(time.Duration(l.delay.Load()))))
		l.carried.Add(int64(len(b)))
		if _, err := to.Write(b); err != nil {
			from.Close()
			_, _ = io.Copy(io.Discard, from)
			return
		}
	}
}

// overSlowLink pairs two computers whose channel crosses a slow link.
func overSlowLink(t *testing.T, ctx context.Context, rate float64) (linux, mac *computer, link *slowLink, key string) {
	t.Helper()
	linux, mac = newComputer(t, ctx, "manjaro"), newComputer(t, ctx, "studio")
	link = newSlowLink(t, mac.addr, rate)
	mac.addr = link.addr
	var started []string
	bind(linux, &started)
	bind(mac, &started)
	phone := pairPhone(t, linux, mac)
	connectWithPhone(t, phone, linux, mac)
	letUse(t, phone, linux, mac)
	eventually(t, "online", func() bool { return linux.peer("mac").Online })
	key, _, err := linux.manager.PeerKey("mac")
	if err != nil {
		t.Fatal(err)
	}
	return linux, mac, link, key
}

func answersWithin(t *testing.T, linux *computer, key, when string, limit time.Duration) {
	t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), limit)
	defer stop()
	start := time.Now()
	if err := linux.manager.Call(ctx, key, "test.small", "hi", nil); err != nil {
		t.Fatalf("%s: a small call had no answer within %v: %v", when, limit, err)
	}
	t.Logf("%s: a small call took %v", when, time.Since(start).Round(time.Millisecond))
}

// 12-23: a script sent a large file to a Mac in eight pieces at a time over a
// 100 KB/s link; `uptime` there had no answer for 45 s, also after the script
// was killed, while the Mac was listed as online. Large calls and answers no
// longer hold up small ones, and are gone when their caller is.
func TestLargeCallsAndAnswersDoNotHoldUpSmallOnes(t *testing.T) {
	big := strings.Repeat("x", 600<<10)
	for _, way := range []string{"calls", "answers"} {
		t.Run(way, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			linux, mac, _, key := overSlowLink(t, ctx, 400<<10)
			var whole atomic.Int64
			mac.manager.SetHandler("test.big", func(_ context.Context, _ computers.Peer, raw json.RawMessage) (any, error) {
				if way == "calls" {
					whole.Add(1)
					return len(raw), nil
				}
				return big, nil
			})
			mac.manager.SetHandler("test.small", func(context.Context, computers.Peer, json.RawMessage) (any, error) { return "ok", nil })
			answersWithin(t, linux, key, "idle", 5*time.Second)

			bulk, kill := context.WithCancel(ctx)
			var senders sync.WaitGroup
			for range 8 {
				senders.Add(1)
				go func() {
					defer senders.Done()
					args := big
					if way == "answers" {
						args = ""
					}
					_ = linux.manager.Call(bulk, key, "test.big", args, nil)
				}()
			}
			time.Sleep(time.Second)
			for range 3 {
				answersWithin(t, linux, key, "8 large ones crossing", 3*time.Second)
			}
			kill()
			senders.Wait()
			answersWithin(t, linux, key, "after they were given up", 3*time.Second)
			if way == "calls" && whole.Load() == 8 {
				t.Fatal("every large call crossed whole after its caller was gone")
			}
		})
	}
}

// Large frames arrive complete, many at once and in both directions.
func TestLargeFramesArriveWhole(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux, mac, _, key := overSlowLink(t, ctx, 50<<20)
	mac.manager.SetHandler("test.echo", func(_ context.Context, _ computers.Peer, raw json.RawMessage) (any, error) { return raw, nil })
	var calls sync.WaitGroup
	for i := range 20 {
		calls.Add(1)
		go func() {
			defer calls.Done()
			sent := strings.Repeat(string(rune('a'+i)), 1+i*40<<10)
			var got string
			if err := linux.manager.Call(ctx, key, "test.echo", sent, &got); err != nil || got != sent {
				t.Errorf("a %d KB echo came back as %d bytes: %v", len(sent)>>10, len(got), err)
			}
		}()
	}
	calls.Wait()
}

// A link that is open and carries nothing back is not called online, and is
// opened anew without anyone asking.
func TestALinkThatAnswersNothingIsRenewed(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	t.Cleanup(computers.FastQuiet(400*time.Millisecond, 1500*time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux, mac, link, key := overSlowLink(t, ctx, 10<<20)
	mac.manager.SetHandler("test.small", func(context.Context, computers.Peer, json.RawMessage) (any, error) { return "ok", nil })
	answersWithin(t, linux, key, "before", 5*time.Second)
	spawned, err := linux.manager.Spawn(ctx, mac.auth.DaemonID()[:12], computers.SpawnRequest{Executor: "claude", Cwd: "/w", Name: "w"})
	if err != nil {
		t.Fatal(err)
	}
	quietSince := func() *time.Time {
		if worker := linux.watcher.GetWorker(spawned.ID); worker != nil {
			return worker.ComputerQuietSince
		}
		return nil
	}
	says := func() {
		mac.watcher.ApplyRemoteEvent(watcher.SessionEvent{Type: "worker_metadata_change", WorkerID: lentSession, Worker: &classifier.Worker{ID: lentSession, Name: "w"}})
	}
	says()
	eventually(t, "its Worker is listed", func() bool { return linux.watcher.GetWorker(spawned.ID) != nil })
	opened, frozen := link.opened.Load(), time.Now()

	link.frozen.Store(true)
	eventually(t, "a link that answers nothing is not called online", func() bool {
		view := linux.peer("mac")
		return !view.Online && view.NotAnswering
	})
	eventually(t, "its Worker says since when", func() bool { return quietSince() != nil })
	if since := *quietSince(); since.After(frozen.Add(200 * time.Millisecond)) {
		t.Fatalf("not heard from since %s, frozen at %s", since, frozen)
	}
	time.Sleep(200 * time.Millisecond)
	link.frozen.Store(false) // for new connections; the old one stays dead
	eventually(t, "the link is opened anew", func() bool { return linux.peer("mac").Online && link.opened.Load() > opened })
	answersWithin(t, linux, key, "after", 5*time.Second)
	says()
	eventually(t, "its Worker is heard from again", func() bool { return quietSince() == nil })
}

// Calls that fill every slot of a channel do not keep it from hearing the
// answers to its own calls, nor that nobody waits for the others any more.
func TestABusyComputerStillHearsAnswers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux, mac, _, key := overSlowLink(t, ctx, 50<<20)
	hold := make(chan struct{})
	defer close(hold)
	var running atomic.Int64
	mac.manager.SetHandler("test.hold", func(context.Context, computers.Peer, json.RawMessage) (any, error) {
		running.Add(1)
		<-hold
		return nil, nil
	})
	linux.manager.SetHandler("test.small", func(context.Context, computers.Peer, json.RawMessage) (any, error) { return "ok", nil })
	refused := make(chan error, 256)
	for range 200 {
		go func() { refused <- linux.manager.Call(ctx, key, "test.hold", nil, nil) }()
	}
	eventually(t, "every slot is taken", func() bool { return running.Load() == 64 })
	back, _, err := mac.manager.PeerKey("manjaro")
	if err != nil {
		t.Fatal(err)
	}
	answersWithin(t, mac, back, "with every slot taken", 5*time.Second)
	// What it had no room for never started there; its caller hears that as a
	// computer that could not be asked, which it knows to ask again.
	for range 200 - 64 - 128 {
		select {
		case err := <-refused:
			if !computers.IsOffline(err) || !strings.Contains(err.Error(), "too many requests") {
				t.Fatalf("a call past the limit: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a call past the limit was not refused")
		}
	}
}
