package screencast

import (
	"net"
	"testing"
	"time"

	"github.com/pion/stun/v4"
)

func TestCandidateKinds(t *testing.T) {
	for address, want := range map[string]string{
		"192.168.110.9": pathNear, "10.0.0.2": pathNear, "100.106.5.18": pathNear, "127.0.0.1": pathNear,
		"fe80::1": pathNear, "6c1f2a9e-0b6e-4a43-9d9e-1f8c7f1b2c3d.local": pathNear,
		"171.216.78.133": pathPublic, "2408:8456::1": pathPublic,
	} {
		if got := addressPath(address); got != want {
			t.Errorf("%s: %s, want %s", address, got, want)
		}
	}
	for line, want := range map[string]string{
		"candidate:1 1 udp 2122260223 192.168.110.9 54321 typ host generation 0":                              "host/near",
		"a=candidate:2 1 udp 1686052607 171.216.78.133 5699 typ srflx raddr 192.168.110.9 rport 54321":        "srflx/public",
		"candidate:3 1 udp 41885439 47.1.2.3 3478 typ relay raddr 171.216.78.133 rport 5699":                  "relay",
		"candidate:4 1 udp 2122260223 3b4c1d2e-aaaa-bbbb-cccc-1234567890ab.local 50000 typ host generation 0": "host/near",
	} {
		if got := lineKind(line); got != want {
			t.Errorf("%q: %s, want %s", line, got, want)
		}
	}
}

func TestProxyTUN(t *testing.T) {
	for ip, want := range map[string]bool{"198.18.0.1": true, "198.19.255.1": true, "198.17.0.1": false, "198.20.0.1": false, "192.168.1.2": false, "fdfe:dcba:9876::1": false} {
		if got := proxyTUN(net.ParseIP(ip)); got != want {
			t.Errorf("%s: %v, want %v", ip, got, want)
		}
	}
}

func TestPathCost(t *testing.T) {
	for _, c := range []struct {
		rtt            float64
		sent, answered uint64
		want           float64
	}{
		{0.6, 40, 40, 0.6},
		{0.907, 98, 83, 0.907 * (1 + 10*15.0/98)}, // the owner's 00:41 direct pair
		{1.0, 10, 5, 6},
		{0, 10, 10, 0},
	} {
		if got := pathCost(c.rtt, c.sent, c.answered); got < c.want-1e-9 || got > c.want+1e-9 {
			t.Errorf("pathCost(%v, %d, %d) = %v, want %v", c.rtt, c.sent, c.answered, got, c.want)
		}
	}
	// The owner's views: the direct pair costs over twice the relay's, so the view leaves it.
	if direct, relay := pathCost(0.907, 98, 83), pathCost(0.599, 47, 46); direct <= 2*relay {
		t.Errorf("00:41: direct %v, relay %v", direct, relay)
	}
	// A healthy far pair next to a relay of the same round trip stays.
	if direct, relay := pathCost(0.6, 30, 30), pathCost(0.6, 30, 29); direct > 2*relay {
		t.Errorf("healthy: direct %v, relay %v", direct, relay)
	}
}

// A retiring socket drops ICE's checks to and from a retired end, and nothing
// else: the picture still goes over the pair until it moves.
func TestRetiringConn(t *testing.T) {
	retired := &retiredEnds{}
	n, err := newRetiringNet(nil, retired)
	if err != nil {
		t.Fatal(err)
	}
	a, err := n.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	check, err := stun.Build(stun.TransactionID, stun.BindingRequest)
	if err != nil {
		t.Fatal(err)
	}
	media := []byte{0x80, 0x60, 0, 1, 0, 0, 0, 0, 0, 0, 0, 1}
	got := func() []byte {
		_ = b.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		buf := make([]byte, 1500)
		n, _, err := b.ReadFrom(buf)
		if err != nil {
			return nil
		}
		return buf[:n]
	}
	if _, err := a.WriteTo(check.Raw, b.LocalAddr()); err != nil || got() == nil {
		t.Fatal("a check to an end not retired did not go")
	}
	retired.add(b.LocalAddr().String())
	if _, err := a.WriteTo(check.Raw, b.LocalAddr()); err != nil || got() != nil {
		t.Fatal("a check to a retired end went")
	}
	if _, err := a.WriteTo(media, b.LocalAddr()); err != nil || got() == nil {
		t.Fatal("media to a retired end did not go")
	}
	// From the retired end: its check is dropped, its media taken.
	_, _ = b.WriteTo(check.Raw, a.LocalAddr())
	_, _ = b.WriteTo(media, a.LocalAddr())
	_ = a.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 1500)
	n2, _, err := a.ReadFrom(buf)
	if err != nil || n2 != len(media) || stun.IsMessage(buf[:n2]) {
		t.Fatalf("read %d bytes (%v), want the media only", n2, err)
	}
}
