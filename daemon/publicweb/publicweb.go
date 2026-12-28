// Package publicweb fetches addresses that came from outside (a search result, a
// link an agent found): only public ones, so none points the computer at its
// own network.
package publicweb

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

// Client dials only public addresses (and the fake-IP answers of a local proxy, which the TLS name check
// still holds to the real host): a search result cannot point the computer at its own network.
func Client(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if !Public(ip) {
					return nil, errors.New("not a public address")
				}
			}
			if len(ips) == 0 {
				return nil, errors.New("no address")
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
		},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
		MaxIdleConns:          4,
	}
	return &http.Client{Timeout: timeout, Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || req.URL.Scheme != "https" {
			return errors.New("redirect refused")
		}
		return nil
	}}
}

var fakeIPs = &net.IPNet{IP: net.IPv4(198, 18, 0, 0), Mask: net.CIDRMask(15, 32)}

// Public says whether an address is one of the public internet.
func Public(ip net.IP) bool {
	if fakeIPs.Contains(ip) {
		return true
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64 {
		return false // carrier NAT, Tailscale
	}
	return true
}
