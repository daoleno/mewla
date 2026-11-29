package screencast

import (
	"net"
	"testing"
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
