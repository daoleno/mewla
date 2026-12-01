package server

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
)

func stunAnswer(b []byte) []byte {
	m := &stun.Message{Raw: b}
	if m.Decode() != nil || m.Type != stun.BindingRequest {
		return nil
	}
	answer, _ := stun.Build(stun.NewTransactionIDSetter(m.TransactionID), stun.BindingSuccess, stun.Fingerprint)
	return answer.Raw
}

// A relay that answers over UDP when udp, over TCP when tcp; and a TCP port
// that takes connections and never answers (a proxy's TUN).
func fakeRelay(t *testing.T, udp, tcp bool) (udpURL, tcpURL, deafURL string) {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if a := stunAnswer(buf[:n]); udp && a != nil {
				_, _ = pc.WriteTo(a, from)
			}
		}
	}()
	listen := func(answer bool) string {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() {
					defer c.Close()
					head := make([]byte, 20)
					if _, err := io.ReadFull(c, head); err != nil {
						return
					}
					body := make([]byte, int(head[2])<<8|int(head[3]))
					if _, err := io.ReadFull(c, body); err != nil {
						return
					}
					if answer {
						_, _ = c.Write(stunAnswer(append(head, body...)))
					}
					time.Sleep(5 * time.Second)
				}()
			}
		}()
		return ln.Addr().String()
	}
	return "turn:" + pc.LocalAddr().String() + "?transport=udp", "turn:" + listen(tcp) + "?transport=tcp", "turn:" + listen(false) + "?transport=tcp"
}

func TestProbeRelayNeedsTheRelaysAnswer(t *testing.T) {
	udpURL, tcpURL, deafURL := fakeRelay(t, true, true)
	for _, u := range []string{udpURL, tcpURL} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		from, err := probeRelay(ctx, u, nil)
		cancel()
		if err != nil || !from.IsLoopback() {
			t.Errorf("%s: from %v, %v; want the relay's answer from a loopback address", u, from, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if _, err := probeRelay(ctx, deafURL, nil); err == nil {
		t.Error("a TCP port that took the connection and never answered counted as the relay")
	}
}

// A view gathers through every transport until the probe has answered for
// these addresses, then through the first that answered (UDP, TCP, TLS), and
// through every one again on other addresses.
func TestRelayRouteKeepsTheComputerToOneTransport(t *testing.T) {
	_, tcpURL, deafURL := fakeRelay(t, false, true)
	deafUDP := "turn:127.0.0.1:9?transport=udp" // nothing answers there
	urls := []string{deafUDP, tcpURL, deafURL}
	network := "a"
	r := &relayRoute{addresses: func() string { return network }, probe: func(ctx context.Context, u string) (net.IP, error) {
		ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		return probeRelay(ctx, u, nil)
	}}
	if got, _ := r.choose(urls); len(got) != 3 {
		t.Fatalf("before the probe: %v, want every URL", got)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		got, _ := r.choose(urls)
		if len(got) == 1 {
			if got[0] != tcpURL {
				t.Fatalf("chose %s, want the one that answered (%s)", got[0], tcpURL)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still %v after the probe", got)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// A view through it gathered no relay candidate: every transport, until the addresses change.
	r.forget()
	for range 3 {
		if got, _ := r.choose(urls); len(got) != 3 {
			t.Fatalf("after a view without a relay candidate: %v, want every URL", got)
		}
		time.Sleep(100 * time.Millisecond)
	}
	network = "b"
	if got, _ := r.choose(urls); len(got) != 3 {
		t.Fatalf("on other addresses: %v, want every URL again", got)
	}
	if rank := []int{turnRank("turn:h:3478?transport=udp"), turnRank("turn:h:3478?transport=tcp"), turnRank("turns:h:443?transport=tcp")}; rank[0] >= rank[1] || rank[1] >= rank[2] {
		t.Fatalf("ranks %v, want UDP before TCP before TLS", rank)
	}
	servers := oneTURN([]webrtc.ICEServer{
		{URLs: urls, Username: "u", Credential: "p"},
		{URLs: []string{"stun:127.0.0.1:9"}},
	}, []string{tcpURL})
	if len(servers) != 2 || strings.Join(servers[0].URLs, " ") != tcpURL || servers[1].URLs[0] != "stun:127.0.0.1:9" {
		t.Fatalf("oneTURN gave %v, want the one TURN URL and the STUN kept", servers)
	}
}

// UDP's answer is taken at once: a view does not wait on a slow TLS or a deaf port.
func TestRelayRouteTakesUDPWithoutWaitingOnTheRest(t *testing.T) {
	udpURL, _, deafURL := fakeRelay(t, true, false)
	r := &relayRoute{addresses: func() string { return "a" }, probe: func(ctx context.Context, u string) (net.IP, error) {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return probeRelay(ctx, u, nil)
	}}
	urls := []string{udpURL, deafURL}
	r.warm(urls)
	start := time.Now()
	for {
		if got, _ := r.choose(urls); len(got) == 1 {
			if got[0] != udpURL {
				t.Fatalf("chose %s, want UDP", got[0])
			}
			break
		}
		if time.Since(start) > time.Second {
			t.Fatal("UDP answered, but the choice waited on the deaf port")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
