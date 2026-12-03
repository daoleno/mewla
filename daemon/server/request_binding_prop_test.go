package server

import (
	"net/http/httptest"
	"testing"

	"pgregory.net/rapid"
)

// Bug 57f4f251d: over plain HTTP from loopback, a "host:" binding was checked
// against X-Forwarded-Host, which a tunnel or proxy passes on from any client,
// so a host in the middle could name the bound host there and relay. Property:
// for any plain-HTTP request, any peer address and any binding, adding any
// X-Forwarded-Host never changes whether the binding holds.
func TestPropRequestBindingIgnoresForwardedHost(t *testing.T) {
	names := []string{"mac.mewla.app", "evil.example", "Mac.Mewla.App.", "localhost", "10.0.0.2", "[::1]"}
	rapid.Check(t, func(t *rapid.T) {
		host := rapid.SampledFrom(names).Draw(t, "host")
		if rapid.Bool().Draw(t, "port") {
			host += ":8790"
		}
		remote := rapid.SampledFrom([]string{"127.0.0.1:5000", "[::1]:5000", "192.168.1.9:5000"}).Draw(t, "remote")
		forwarded := rapid.SampledFrom(names).Draw(t, "forwarded")
		binding := "host:" + bindingHostname(rapid.SampledFrom(names).Draw(t, "bound"))

		plain := httptest.NewRequest("GET", "http://x/api", nil)
		plain.Host, plain.RemoteAddr = host, remote
		viaProxy := httptest.NewRequest("GET", "http://x/api", nil)
		viaProxy.Host, viaProxy.RemoteAddr = host, remote
		viaProxy.Header.Set("X-Forwarded-Host", forwarded)

		s := &Server{}
		if want, got := s.requestBinding(plain)(binding), s.requestBinding(viaProxy)(binding); got != want {
			t.Fatalf("binding %q, Host %q from %s: %v alone, %v with X-Forwarded-Host %q", binding, host, remote, want, got, forwarded)
		}
	})
}
