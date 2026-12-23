package computers_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/link"
	"github.com/gorilla/websocket"
)

type lanSide struct {
	pin       string
	addresses []string
	identity  *link.TransportIdentity
}

// onLAN has c listen with its transport key on this computer's loopback
// "network", behind a link that can freeze, and say so to its computers.
func onLAN(t *testing.T, c *computer) *slowLink {
	t.Helper()
	identity, err := link.LoadOrCreateTransportIdentity(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: c.handler}
	go server.Serve(tls.NewListener(tcp, identity.ServerTLSConfig()))
	t.Cleanup(func() { server.Close() })
	way := newSlowLink(t, tcp.Addr().String(), 200<<20)
	c.lan.Store(&lanSide{pin: identity.SPKISHA256, addresses: []string{way.addr}, identity: identity})
	return way
}

func lanTest(t *testing.T) context.Context {
	t.Helper()
	if runtime.GOOS == "darwin" {
		t.Skip("a Mac has no second loopback address to dial from, and never dials a lane")
	}
	t.Cleanup(computers.FastTimings())
	t.Cleanup(computers.LoopbackLANs())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return ctx
}

// Two computers of a pair on one network; only dialler may open the lane.
func besideEachOther(t *testing.T, ctx context.Context, macDials bool) (linux, mac *computer, lan *slowLink, key, back string) {
	t.Helper()
	linux, mac = newComputer(t, ctx, "manjaro"), newComputer(t, ctx, "studio")
	computers.DialsLanes(linux.manager, !macDials)
	computers.DialsLanes(mac.manager, macDials)
	if macDials {
		lan = onLAN(t, linux)
	} else {
		lan = onLAN(t, mac)
	}
	connectWithPhone(t, pairPhone(t, linux, mac), linux, mac)
	eventually(t, "a direct lane", func() bool { return linux.peer("mac").Direct != "" && mac.peer("manjaro").Direct != "" })
	key, _, _ = linux.manager.PeerKey("mac")
	back, _, _ = mac.manager.PeerKey("manjaro")
	return
}

// Whichever of the two dials, the one lane carries calls both ways, and a
// computer that must not dial (a Mac) is reached all the same.
func TestOneLaneCarriesCallsBothWaysWhoeverDials(t *testing.T) {
	for _, macDials := range []bool{false, true} {
		t.Run(fmt.Sprintf("the channel's answerer dials %v", macDials), func(t *testing.T) {
			linux, mac, lan, key, back := besideEachOther(t, lanTest(t), macDials)
			echo := func(_ context.Context, _ computers.Peer, raw json.RawMessage) (any, error) { return raw, nil }
			linux.manager.SetHandler("test.echo", echo)
			mac.manager.SetHandler("test.echo", echo)
			before := lan.carried.Load()
			big := strings.Repeat("z", 600<<10)
			for _, one := range []struct {
				m   *computers.Manager
				key string
			}{{linux.manager, key}, {mac.manager, back}} {
				var got string
				if err := one.m.Call(context.Background(), one.key, "test.echo", big, &got); err != nil || got != big {
					t.Fatalf("echo by lane: %d bytes, %v", len(got), err)
				}
			}
			if crossed := lan.carried.Load() - before; crossed < 4*600<<10 {
				t.Fatalf("%d bytes crossed the local network, want both echoes", crossed)
			}
		})
	}
}

// The lane dies without a word (the computer left the network) while a command
// runs and others are asked: each runs exactly once and every answer comes,
// over the channel, and what is asked next does not wait.
func TestWhatIsUnderWayOutlivesItsLane(t *testing.T) {
	linux, mac, lan, key, _ := besideEachOther(t, lanTest(t), false)
	var mu sync.Mutex
	ran := map[string]int{}
	mac.manager.SetHandler("test.work", func(ctx context.Context, _ computers.Peer, raw json.RawMessage) (any, error) {
		var name string
		_ = json.Unmarshal(raw, &name)
		mu.Lock()
		ran[name]++
		mu.Unlock()
		if name == "long" {
			select {
			case <-time.After(4 * time.Second):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return "done " + name, nil
	})
	mac.manager.SetHandler("test.small", func(context.Context, computers.Peer, json.RawMessage) (any, error) { return "ok", nil })
	var all sync.WaitGroup
	ask := func(name string) {
		defer all.Done()
		var got string
		ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
		defer stop()
		if err := linux.manager.Call(ctx, key, "test.work", name, &got); err != nil || got != "done "+name {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	all.Add(1)
	go ask("long")
	for i := range 200 {
		all.Add(1)
		go ask(fmt.Sprint("n", i))
		if i == 100 {
			lan.frozen.Store(true)
		}
		time.Sleep(time.Millisecond)
	}
	start := time.Now()
	answersWithin(t, linux, key, "the lane is dead", 4*time.Second)
	t.Logf("the first new call after the lane died took %v", time.Since(start).Round(time.Millisecond))
	eventually(t, "the lane is given up", func() bool { return linux.peer("mac").Direct == "" })
	answersWithin(t, linux, key, "after it was given up", time.Second)
	all.Wait()
	mu.Lock()
	defer mu.Unlock()
	for name, n := range ran {
		if n != 1 {
			t.Errorf("%s ran %d times", name, n)
		}
	}
	if view := linux.peer("mac"); !view.Online || view.Drops != 0 {
		t.Errorf("the channel took harm from its lane: %+v", view)
	}
}

// stranger takes the place of the other computer's address and keeps what it
// is told: inside TLS when it speaks it, raw otherwise.
func stranger(t *testing.T, config *tls.Config) (address string, heard *lockedBuffer, calls *atomic.Int64) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	heard, calls = &lockedBuffer{}, &atomic.Int64{}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			calls.Add(1)
			if config != nil {
				conn = tls.Server(conn, config)
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
				buf := make([]byte, 4096)
				for {
					n, err := conn.Read(buf)
					heard.Write(buf[:n])
					if err != nil {
						return
					}
					if config == nil {
						_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok"))
					}
				}
			}()
		}
	}()
	return listener.Addr().String(), heard, calls
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) { l.mu.Lock(); l.b.Write(p); l.mu.Unlock() }
func (l *lockedBuffer) Bytes() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]byte(nil), l.b.Bytes()...)
}

// Another machine holds the address (another home's network, a café): it
// learns nothing, and everything goes on over the channel.
func TestAStrangerAtTheAddressLearnsNothing(t *testing.T) {
	other, err := link.LoadOrCreateTransportIdentity(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	mine, err := link.LoadOrCreateTransportIdentity(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, config := range map[string]*tls.Config{"another key": other.ServerTLSConfig(), "plain HTTP": nil} {
		t.Run(name, func(t *testing.T) {
			ctx := lanTest(t)
			address, heard, calls := stranger(t, config)
			linux, mac := newComputer(t, ctx, "manjaro"), newComputer(t, ctx, "studio")
			computers.DialsLanes(linux.manager, true)
			computers.DialsLanes(mac.manager, false)
			mac.lan.Store(&lanSide{pin: mine.SPKISHA256, addresses: []string{address}})
			mac.manager.SetHandler("test.small", func(context.Context, computers.Peer, json.RawMessage) (any, error) { return "ok", nil })
			connectWithPhone(t, pairPhone(t, linux, mac), linux, mac)
			eventually(t, "the address is tried twice", func() bool { return calls.Load() >= 2 })
			key, _, _ := linux.manager.PeerKey("mac")
			answersWithin(t, linux, key, "beside a stranger", 2*time.Second)
			got := heard.Bytes()
			if config != nil && len(got) != 0 {
				t.Fatalf("a stranger was told %q inside TLS", got)
			}
			for _, secret := range []string{linux.auth.DaemonID(), mac.auth.DaemonID(), linux.auth.PublicKeyHex(), "manjaro", "studio", "Authorization", "GET ", computers.DirectPath} {
				if bytes.Contains(got, []byte(secret)) {
					t.Fatalf("a stranger was told %q", secret)
				}
			}
			if config == nil && (len(got) == 0 || got[0] != 0x16) {
				t.Fatalf("something else than TLS was spoken: % x", got[:min(len(got), 8)])
			}
			if view := linux.peer("mac"); view.Direct != "" || !view.Online {
				t.Fatalf("view = %+v", view)
			}
		})
	}
}

// Where a computer listens and its key are believed only when the key kept at
// the pairing signed exactly that, for this computer, lately.
func TestADirectAddressIsBelievedOnlySigned(t *testing.T) {
	ctx := lanTest(t)
	linux, mac := newComputer(t, ctx, "manjaro"), newComputer(t, ctx, "studio")
	third := newComputer(t, ctx, "third")
	computers.DialsLanes(linux.manager, false)
	computers.DialsLanes(mac.manager, false)
	onLAN(t, mac)
	onLAN(t, third)
	connectWithPhone(t, pairPhone(t, linux, mac), linux, mac)
	key, _, err := linux.manager.PeerKey("mac")
	if err != nil {
		t.Fatal(err)
	}
	fresh := func() computers.Direct { return *computers.DirectFor(mac.manager, linux.auth.DaemonID()) }
	good := fresh()
	if len(good.Addresses) != 1 || computers.CheckedDirect(linux.manager, key, &good) == nil {
		t.Fatalf("a signed address was refused: %+v", good)
	}
	for name, spoil := range map[string]func(*computers.Direct){
		"another key":     func(d *computers.Direct) { d.Pin = strings.Repeat("ab", 32) },
		"another address": func(d *computers.Direct) { d.Addresses = []string{"192.168.1.66:9876"} },
		"an address more": func(d *computers.Direct) { d.Addresses = append(d.Addresses, "192.168.1.66:9876") },
		"another channel": func(d *computers.Direct) { d.Channel = "another" },
		"who dials":       func(d *computers.Direct) { d.Dials = !d.Dials },
		"no signature":    func(d *computers.Direct) { d.Assertion = nil },
		"an old one": func(d *computers.Direct) {
			d.Assertion.Timestamp = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
		},
		"signed for another": func(d *computers.Direct) { *d = *computers.DirectFor(mac.manager, third.auth.DaemonID()) },
		"signed by another":  func(d *computers.Direct) { *d = *computers.DirectFor(third.manager, linux.auth.DaemonID()) },
		"a signature elsewhere": func(d *computers.Direct) {
			a, err := mac.auth.CreateChallengeAssertionFor(auth.HealthChallengePurpose, d.Assertion.NonceHex)
			if err != nil {
				t.Fatal(err)
			}
			d.Assertion = &a
		},
	} {
		d := fresh()
		spoil(&d)
		if computers.CheckedDirect(linux.manager, key, &d) != nil {
			t.Errorf("%s was believed", name)
		}
	}
}

// Who dials a lane proves it is the paired computer: any other is let go.
func TestALaneIsOnlyForAPairedComputer(t *testing.T) {
	ctx := lanTest(t)
	linux, mac, stranger := newComputer(t, ctx, "manjaro"), newComputer(t, ctx, "studio"), newComputer(t, ctx, "stranger")
	for _, c := range []*computer{linux, mac, stranger} {
		computers.DialsLanes(c.manager, false)
	}
	lan := onLAN(t, mac)
	connectWithPhone(t, pairPhone(t, linux, mac), linux, mac)
	eventually(t, "online", func() bool { return mac.peer("manjaro").Online })
	pin := mac.lan.Load().pin
	channel := computers.ChannelName(mac.manager, computers.InboundKeyOf(linux.auth.DaemonID()))
	if err := computers.DialLaneAs(ctx, linux.manager, lan.addr, mac.auth.DaemonID(), mac.auth.PublicKeyHex(), pin, channel); err != nil {
		t.Fatalf("the paired computer was refused: %v", err)
	}
	if err := computers.DialLaneAs(ctx, stranger.manager, lan.addr, mac.auth.DaemonID(), mac.auth.PublicKeyHex(), pin, channel); err == nil {
		t.Fatal("a computer that is not paired got a lane")
	}
	// The right transport key with another identity behind it is not enough.
	if err := computers.DialLaneAs(ctx, linux.manager, lan.addr, stranger.auth.DaemonID(), stranger.auth.PublicKeyHex(), pin, channel); err == nil {
		t.Fatal("a lane opened to a computer that is not the paired one")
	}
	// The same route without TLS does not exist.
	response, err := http.Get(mac.url() + computers.DirectPath)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("the lane's route over plain HTTP: %d", response.StatusCode)
	}
}

// Holding the transport key is not being the computer: one who answers at the
// address with the right key but cannot sign as the paired computer gets no
// proof, no lane and no call; and one who dials in under a paired computer's
// name without its key is shown out.
func TestALaneNeedsTheIdentityBehindTheKey(t *testing.T) {
	ctx := lanTest(t)
	linux, mac, other := newComputer(t, ctx, "manjaro"), newComputer(t, ctx, "studio"), newComputer(t, ctx, "stranger")
	for _, c := range []*computer{linux, mac, other} {
		computers.DialsLanes(c.manager, false)
	}
	lan := onLAN(t, mac)
	connectWithPhone(t, pairPhone(t, linux, mac), linux, mac)
	eventually(t, "online", func() bool { return mac.peer("manjaro").Online })
	pin := mac.lan.Load().pin
	channel := computers.ChannelName(mac.manager, computers.InboundKeyOf(linux.auth.DaemonID()))
	macID, linuxID := mac.auth.DaemonID(), linux.auth.DaemonID()
	type said struct {
		DaemonID  string                `json:"daemon_id,omitempty"`
		Nonce     string                `json:"nonce,omitempty"`
		Channel   string                `json:"channel,omitempty"`
		Assertion *auth.ServerAssertion `json:"assertion,omitempty"`
	}
	sign := func(c *computer, purpose auth.ChallengePurpose, challenge string) *auth.ServerAssertion {
		proof, err := c.auth.CreateChallengeAssertionFor(purpose, challenge)
		if err != nil {
			t.Fatal(err)
		}
		return &proof
	}
	nonce := strings.Repeat("ab", 16)
	type message struct {
		Type string `json:"type"`
		Lane said   `json:"lane"`
	}
	say := func(ws *websocket.Conn, what said) error { return ws.WriteJSON(message{"lane", what}) }
	hear := func(ws *websocket.Conn) (said, error) {
		var got message
		err := ws.ReadJSON(&got)
		return got.Lane, err
	}

	for name, answer := range map[string]func(hello said) *auth.ServerAssertion{
		"the paired computer": func(h said) *auth.ServerAssertion {
			return sign(mac, auth.ComputerLanePurpose, computers.LaneChallenge("answers", h.Nonce, macID, linuxID, pin, channel))
		},
		"no signature": func(said) *auth.ServerAssertion { return nil },
		"another's signature": func(h said) *auth.ServerAssertion {
			return sign(other, auth.ComputerLanePurpose, computers.LaneChallenge("answers", h.Nonce, macID, linuxID, pin, channel))
		},
		"another time's signature": func(said) *auth.ServerAssertion {
			return sign(mac, auth.ComputerLanePurpose, computers.LaneChallenge("answers", nonce, macID, linuxID, pin, channel))
		},
		"a signature for another computer": func(h said) *auth.ServerAssertion {
			return sign(mac, auth.ComputerLanePurpose, computers.LaneChallenge("answers", h.Nonce, macID, other.auth.DaemonID(), pin, channel))
		},
		"a signature for another key": func(h said) *auth.ServerAssertion {
			return sign(mac, auth.ComputerLanePurpose, computers.LaneChallenge("answers", h.Nonce, macID, linuxID, strings.Repeat("0", 64), channel))
		},
		"a signature for another channel": func(h said) *auth.ServerAssertion {
			return sign(mac, auth.ComputerLanePurpose, computers.LaneChallenge("answers", h.Nonce, macID, linuxID, pin, "another"))
		},
		"a signature for the other end": func(h said) *auth.ServerAssertion {
			return sign(mac, auth.ComputerLanePurpose, computers.LaneChallenge("dials", h.Nonce, macID, linuxID, pin, channel))
		},
		"a signature for another purpose": func(h said) *auth.ServerAssertion {
			return sign(mac, auth.ComputerDirectPurpose, computers.LaneChallenge("answers", h.Nonce, macID, linuxID, pin, channel))
		},
	} {
		t.Run("answered with "+name, func(t *testing.T) {
			proved := make(chan bool, 1)
			tcp, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer ws.Close()
				hello, err := hear(ws)
				if err != nil {
					return
				}
				_ = say(ws, said{Nonce: nonce, Assertion: answer(hello)})
				_, err = hear(ws)
				proved <- err == nil
				for { // It lets anyone in, and answers their pings.
					if _, _, err := ws.ReadMessage(); err != nil {
						return
					}
				}
			})}
			go server.Serve(tls.NewListener(tcp, mac.lan.Load().identity.ServerTLSConfig()))
			defer server.Close()
			err = computers.DialLaneAs(ctx, linux.manager, tcp.Addr().String(), macID, mac.auth.PublicKeyHex(), pin, channel)
			if honest := name == "the paired computer"; (err == nil) != honest || <-proved != honest {
				t.Fatalf("lane: %v", err)
			}
		})
	}

	config, err := link.PinnedClientTLSConfig("", pin)
	if err != nil {
		t.Fatal(err)
	}
	for name, proof := range map[string]func(challenge said) *auth.ServerAssertion{
		"the paired computer": func(c said) *auth.ServerAssertion {
			return sign(linux, auth.ComputerLanePurpose, computers.LaneChallenge("dials", c.Nonce, macID, linuxID, pin, channel))
		},
		"no signature": func(said) *auth.ServerAssertion { return nil },
		"another's signature": func(c said) *auth.ServerAssertion {
			return sign(other, auth.ComputerLanePurpose, computers.LaneChallenge("dials", c.Nonce, macID, linuxID, pin, channel))
		},
		"another time's signature": func(said) *auth.ServerAssertion {
			return sign(linux, auth.ComputerLanePurpose, computers.LaneChallenge("dials", nonce, macID, linuxID, pin, channel))
		},
		"a signature for another channel": func(c said) *auth.ServerAssertion {
			return sign(linux, auth.ComputerLanePurpose, computers.LaneChallenge("dials", c.Nonce, macID, linuxID, pin, "another"))
		},
		"the answer sent back": func(c said) *auth.ServerAssertion { return c.Assertion },
	} {
		t.Run("dialled with "+name, func(t *testing.T) {
			ws, _, err := (&websocket.Dialer{TLSClientConfig: config}).Dial("wss://"+lan.addr+computers.DirectPath, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ws.Close()
			if err := say(ws, said{DaemonID: linuxID, Nonce: nonce, Channel: channel}); err != nil {
				t.Fatal(err)
			}
			challenge, err := hear(ws)
			if err != nil {
				t.Fatal(err)
			}
			_ = say(ws, said{Assertion: proof(challenge)})
			let := make(chan bool, 2)
			ws.SetPongHandler(func(string) error { let <- true; return nil })
			go func() {
				for {
					if _, _, err := ws.ReadMessage(); err != nil {
						let <- false
						return
					}
				}
			}()
			_ = ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second))
			select {
			case in := <-let:
				if in != (name == "the paired computer") {
					t.Fatalf("let in: %v", in)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("neither let in nor shown out")
			}
		})
	}
}

// A computer whose version knows no lanes says nothing about its network, and
// is never dialed on it: its channel is all there is, and works.
func TestAnOlderComputerIsNotDialedOnTheLAN(t *testing.T) {
	ctx := lanTest(t)
	linux, mac := newComputer(t, ctx, "manjaro"), newComputer(t, ctx, "studio")
	computers.DialsLanes(linux.manager, true)
	mine, err := link.LoadOrCreateTransportIdentity(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	address, _, calls := stranger(t, mine.ServerTLSConfig())
	mac.manager.SetHandler("test.small", func(context.Context, computers.Peer, json.RawMessage) (any, error) { return "ok", nil })
	connectWithPhone(t, pairPhone(t, linux, mac), linux, mac)
	eventually(t, "online", func() bool { return linux.peer("mac").Online && mac.peer("manjaro").Online })
	key, _, _ := linux.manager.PeerKey("mac")
	// What an old hello amounts to: no addresses and pin, or unsigned ones.
	for _, old := range []*computers.Direct{nil, {}, {Addresses: []string{address}, Pin: mine.SPKISHA256, Dials: true}} {
		if got := computers.CheckedDirect(linux.manager, key, old); got != nil && len(got.Addresses) > 0 {
			t.Fatalf("%+v was believed: %+v", old, got)
		}
	}
	answersWithin(t, linux, key, "to an older computer", 2*time.Second)
	time.Sleep(time.Second) // twenty looks for a lane
	if view := linux.peer("mac"); view.Direct != "" || !view.Online || calls.Load() != 0 {
		t.Fatalf("dialed %d times, view = %+v", calls.Load(), view)
	}
}

func TestWhichNetworksAreShared(t *testing.T) {
	const lan, vpn = net.FlagUp | net.FlagBroadcast | net.FlagMulticast, net.FlagUp | net.FlagPointToPoint | net.FlagMulticast
	for _, c := range []struct {
		name   string
		flags  net.Flags
		mac    bool
		prefix string
		want   int
	}{
		{"enp11s0", lan, true, "192.168.110.223/24", 1}, {"wlp12s0", lan, true, "10.0.4.7/16", 1}, {"en0", lan, true, "192.168.110.81/24", 1}, {"br0", lan, true, "192.168.1.4/24", 1}, {"Wi-Fi", lan, true, "172.16.3.9/20", 1},
		{"enp11s0", lan &^ net.FlagUp, true, "192.168.110.223/24", 0}, {"enp11s0", lan, true, "203.0.113.4/24", 0}, {"enp11s0", lan, true, "192.168.1.4/32", 0},
		{"lo", net.FlagUp | net.FlagLoopback, false, "127.0.0.1/8", 0}, {"docker0", lan, true, "172.17.0.1/16", 0}, {"br-6cb5f0149b8e", lan, true, "192.168.112.1/20", 0}, {"br-bcf091060448", lan, true, "192.168.160.1/20", 0},
		{"Meta", vpn, false, "198.18.0.1/30", 0}, {"tailscale0", vpn, false, "100.106.5.18/32", 0}, {"tun0", vpn, false, "10.8.0.6/24", 0}, {"wg0", vpn, false, "10.6.0.2/24", 0}, {"corp", vpn, false, "10.9.0.2/24", 0}, {"noarp", lan, false, "10.9.0.2/24", 0},
		{"utun4", vpn, false, "10.2.0.2/24", 0}, {"bridge100", lan, true, "192.168.64.1/24", 0}, {"awdl0", lan, true, "192.168.7.1/24", 0}, {"virbr0", lan, true, "192.168.122.1/24", 0}, {"vEthernet (WSL)", lan, true, "172.29.0.1/20", 0}, {"ztabc", lan, true, "10.147.17.3/24", 0},
	} {
		if got := computers.LANs(c.name, c.flags, c.mac, c.prefix); got != c.want {
			t.Errorf("%s %s: %d shared networks, want %d", c.name, c.prefix, got, c.want)
		}
	}
	for address, want := range map[string]int{"192.168.110.81:9876": 1, "192.168.111.81:9876": 0, "192.168.110.223:9876": 0, "100.75.206.40:9876": 0, "8.8.8.8:9876": 0, "swift.example:9876": 0, "192.168.110.81:0": 0, "[fd00::1]:9876": 0, "127.0.0.1:9876": 0} {
		if got := computers.LaneTargets(address, "192.168.110.223/24"); got != want {
			t.Errorf("%s: %d targets, want %d", address, got, want)
		}
	}
}
