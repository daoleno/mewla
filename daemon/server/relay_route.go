package server

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/screencast"
	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
)

// The relay's TURN comes over UDP, TCP and TLS (turn:…?transport=udp,
// …?transport=tcp, turns:…:443), and a computer gathering through all three
// had a relay candidate for each, and one more for each local address over UDP
// (4 on the owner's Mac): each one more relay pair per phone address, checked
// and kept alive every second through the relay. The computer needs one: the
// transport it reaches the relay over, UDP where it can (the TURN socket's
// permissions then never wait, screencast/turnpermit.go), then TCP, then TLS.
// relayRoute asks the relay over each with a STUN Binding (a real answer: a
// proxy's TUN takes any TCP connection) when a phone looks at Screen and when
// the computer's addresses change, and a view takes what it found. The
// viewer keeps every transport: a phone on a strange network may need TLS.

const (
	// relayRouteFresh is how long a probe's answer holds on the same
	// addresses.
	relayRouteFresh = 30 * time.Minute
	// relayProbeWait bounds the probe of one transport.
	relayProbeWait = 3 * time.Second
)

type relayRoute struct {
	mu      sync.Mutex
	urls    string // the URLs probed, joined
	network string // the computer's addresses then
	at      time.Time
	pick    string // the TURN URL to gather through; "" none answered
	from    net.IP // the local address its UDP leaves from
	probing bool
	// distrusted is the addresses a view gathered no relay candidate on
	// through the transport found (forget): every transport there.
	distrusted string
	// probe asks the relay over one TURN URL and gives the local address it
	// left from (probeRelay; tests replace it). addresses gives the
	// computer's addresses (localNetwork).
	probe     func(ctx context.Context, turnURL string) (net.IP, error)
	addresses func() string
}

// choose gives the TURN URLs a view's computer gathers through, and the local
// address for UDP: the one transport found for these addresses, or all of
// them (and a probe starts) when none is known yet.
func (r *relayRoute) choose(urls []string) ([]string, net.IP) {
	network := r.network0()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.distrusted != "" && r.distrusted == network {
		return urls, nil
	}
	if r.urls == strings.Join(urls, " ") && r.network == network && time.Since(r.at) < relayRouteFresh && r.pick != "" {
		return []string{r.pick}, r.from
	}
	r.start(urls, network)
	return urls, nil
}

// forget drops the transport found: a view through it gathered no relay
// candidate. Views gather through every transport until the computer's
// addresses change.
func (r *relayRoute) forget() {
	network := r.network0()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pick, r.from, r.distrusted = "", nil, network
}

// warm probes when what is known is not for these URLs and addresses.
func (r *relayRoute) warm(urls []string) {
	if len(urls) == 0 {
		return
	}
	network := r.network0()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.urls == strings.Join(urls, " ") && r.network == network && time.Since(r.at) < relayRouteFresh {
		return
	}
	r.start(urls, network)
}

func (r *relayRoute) network0() string {
	if r.addresses != nil {
		return r.addresses()
	}
	return localNetwork()
}

// start probes every TURN URL at once (mu held).
func (r *relayRoute) start(urls []string, network string) {
	if r.probing || len(urls) == 0 {
		return
	}
	r.probing = true
	probe := r.probe
	if probe == nil {
		probe = func(ctx context.Context, u string) (net.IP, error) {
			return probeRelay(ctx, u, screencast.RelayBindAddresses())
		}
	}
	go func() {
		type answer struct {
			url  string
			from net.IP
		}
		answers := make(chan *answer, len(urls))
		for _, u := range urls {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), relayProbeWait)
				defer cancel()
				from, err := probe(ctx, u)
				if err != nil {
					answers <- nil
					return
				}
				answers <- &answer{u, from}
			}()
		}
		// Recorded as soon as no transport still out could rank above the
		// best that answered: UDP's answer at once, without waiting on TLS.
		best := (*answer)(nil)
		out := map[int]int{}
		for _, u := range urls {
			out[turnRank(u)]++
		}
		recorded := false
		record := func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.urls, r.network, r.at, r.pick, r.from = strings.Join(urls, " "), network, time.Now(), "", nil
			if best != nil {
				r.pick, r.from = best.url, best.from
			}
			recorded = true
		}
		for range urls {
			a := <-answers
			if a != nil && (best == nil || turnRank(a.url) < turnRank(best.url)) {
				best = a
			}
			if a != nil {
				out[turnRank(a.url)]--
			} else {
				// A failed probe: its rank is no longer out (which one is not known; count the lowest).
				for rank := 0; rank <= 2; rank++ {
					if out[rank] > 0 && (best == nil || rank < turnRank(best.url)) {
						out[rank]--
						break
					}
				}
			}
			if !recorded && best != nil {
				above := 0
				for rank := 0; rank < turnRank(best.url); rank++ {
					above += out[rank]
				}
				if above == 0 {
					record()
				}
			}
		}
		if !recorded {
			record()
		}
		r.mu.Lock()
		r.probing = false
		r.mu.Unlock()
	}()
}

// turnRank orders TURN URLs by transport: UDP, TCP, TLS.
func turnRank(turnURL string) int {
	switch {
	case strings.HasPrefix(turnURL, "turns:"):
		return 2
	case strings.Contains(turnURL, "transport=tcp"):
		return 1
	}
	return 0
}

// localNetwork names the computer's addresses (sorted), so a probe's answer is
// for the network it was made on.
func localNetwork() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	var names []string
	for _, a := range addrs {
		names = append(names, a.String())
	}
	slices.Sort(names)
	return strings.Join(names, " ")
}

// probeRelay sends a STUN Binding to a TURN URL's server over its transport
// and waits for the answer; it gives the local address the request left from.
// Over UDP it asks from each of from (ICE binds its socket to the relay to one
// of the computer's addresses) and gives the first that is answered; with
// none, from an unbound socket. Over TCP and TLS it dials unbound, as ICE does.
func probeRelay(ctx context.Context, turnURL string, from []net.IP) (net.IP, error) {
	scheme, rest, ok := strings.Cut(turnURL, ":")
	if !ok || (scheme != "turn" && scheme != "turns") {
		return nil, errors.New("not a TURN URL")
	}
	hostPort, query, _ := strings.Cut(rest, "?")
	params, _ := url.ParseQuery(query)
	transport := params.Get("transport")
	if transport == "" {
		transport = "udp"
		if scheme == "turns" {
			transport = "tcp"
		}
	}
	host, port, err := net.SplitHostPort(hostPort)
	if err != nil {
		host, port = hostPort, "3478"
		if scheme == "turns" {
			port = "5349"
		}
	}
	if _, err := strconv.Atoi(port); err != nil {
		return nil, err
	}
	address := net.JoinHostPort(host, port)
	request, err := stun.Build(stun.TransactionID, stun.BindingRequest, stun.Fingerprint)
	if err != nil {
		return nil, err
	}
	deadline, _ := ctx.Deadline()
	var dialer net.Dialer
	var conn net.Conn
	switch {
	case transport == "udp" && scheme == "turn" && len(from) > 0:
		return probeUDPFrom(ctx, address, from)
	case transport == "udp" && scheme == "turn":
		conn, err = dialer.DialContext(ctx, "udp4", address)
	case transport == "tcp" && scheme == "turn":
		conn, err = dialer.DialContext(ctx, "tcp4", address)
	case transport == "tcp" && scheme == "turns":
		conn, err = (&tls.Dialer{NetDialer: &dialer, Config: &tls.Config{ServerName: host}}).DialContext(ctx, "tcp4", address)
	default:
		return nil, errors.New("TURN transport not probed")
	}
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)
	local := localIP(conn.LocalAddr())
	if transport == "udp" {
		if err := udpBinding(ctx, conn); err != nil {
			return nil, err
		}
		return local, nil
	}
	if _, err := conn.Write(request.Raw); err != nil {
		return nil, err
	}
	header := make([]byte, 20)
	if _, err := io.ReadFull(conn, header); err != nil {
		return nil, err
	}
	size := int(header[2])<<8 | int(header[3])
	body := make([]byte, size)
	if _, err := io.ReadFull(conn, body); err != nil {
		return nil, err
	}
	if !bindingAnswer(append(header, body...), request) {
		return nil, errors.New("not the relay's answer")
	}
	return local, nil
}

// probeUDPFrom asks the relay over UDP from each local address at once, and
// gives the first answered.
func probeUDPFrom(ctx context.Context, address string, from []net.IP) (net.IP, error) {
	answered := make(chan net.IP, len(from))
	for _, ip := range from {
		go func() {
			dialer := net.Dialer{LocalAddr: &net.UDPAddr{IP: ip}}
			conn, err := dialer.DialContext(ctx, "udp4", address)
			if err != nil {
				answered <- nil
				return
			}
			defer conn.Close()
			deadline, _ := ctx.Deadline()
			_ = conn.SetDeadline(deadline)
			if udpBinding(ctx, conn) == nil {
				answered <- ip
				return
			}
			answered <- nil
		}()
	}
	for range from {
		if ip := <-answered; ip != nil {
			return ip, nil
		}
	}
	return nil, errors.New("the relay answered no local address over UDP")
}

// udpBinding sends a STUN Binding on conn, again each half second, until the
// relay answers it.
func udpBinding(ctx context.Context, conn net.Conn) error {
	request, err := stun.Build(stun.TransactionID, stun.BindingRequest, stun.Fingerprint)
	if err != nil {
		return err
	}
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			if _, err := conn.Write(request.Raw); err != nil {
				return
			}
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-time.After(500 * time.Millisecond):
			}
		}
	}()
	buf := make([]byte, 1500)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return err
		}
		if bindingAnswer(buf[:n], request) {
			return nil
		}
	}
}

func bindingAnswer(b []byte, request *stun.Message) bool {
	m := &stun.Message{Raw: b}
	return stun.IsMessage(b) && m.Decode() == nil && m.TransactionID == request.TransactionID && m.Type == stun.BindingSuccess
}

func localIP(a net.Addr) net.IP {
	switch a := a.(type) {
	case *net.UDPAddr:
		return a.IP
	case *net.TCPAddr:
		return a.IP
	}
	return nil
}

// oneTURN keeps the computer's TURN server to the URLs given (its STUN, for a
// direct path, stays).
func oneTURN(servers []webrtc.ICEServer, turnURLs []string) []webrtc.ICEServer {
	for i := range servers {
		if servers[i].Username != "" {
			servers[i].URLs = turnURLs
		}
	}
	return servers
}
