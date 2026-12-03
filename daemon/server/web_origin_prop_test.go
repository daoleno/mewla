package server

import (
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug c831858a9: the web UI's sign-in return was served to any loopback http
// origin on any port (another local service's page included) and to none on
// localhost. Property: an http origin is served exactly when it is this
// daemon's own loopback address as a browser writes it: localhost, 127.x or
// [::1], lowercase, on the port the daemon listens on, nothing after it.
func TestPropWebOriginIsOnlyThisDaemonsLoopback(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		own := rapid.IntRange(1024, 65535).Draw(t, "own")
		s := &Server{}
		s.webPort.Store(int32(own))

		host := rapid.SampledFrom([]string{"localhost", "LocalHost", "127.0.0.1", "127.9.8.7", "[::1]", "10.0.0.1", "example.com"}).Draw(t, "host")
		port := rapid.SampledFrom([]string{"own", "other", "none"}).Draw(t, "port")
		tail := rapid.SampledFrom([]string{"", "", "/", "/plugins"}).Draw(t, "tail")
		origin := "http://" + host
		switch port {
		case "own":
			origin += ":" + strconv.Itoa(own)
		case "other":
			origin += ":" + strconv.Itoa(own%64511+1024+rapid.IntRange(1, 100).Draw(t, "delta"))
		}
		origin += tail

		loopback := host == "localhost" || strings.HasPrefix(host, "127.") || host == "[::1]"
		want := loopback && port == "own" && tail == ""
		if got := s.servesWebOrigin(origin); got != want {
			t.Fatalf("origin %q (daemon on %d): served %v, want %v", origin, own, got, want)
		}
	})
}
