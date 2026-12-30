package server

import (
	"crypto/tls"
	"errors"
	"maps"
	"net"
	"testing"

	"pgregory.net/rapid"
)

// Bug e2de240ea: the listener that tells TLS from plain HTTP by a
// connection's first byte returned that connection's read error from Accept
// when it closed before sending one, and net/http stops serving on an Accept
// error. Property: for any run of connections, some hanging up before their
// first byte or staying silent, Accept hands over exactly the ones that sent a
// byte, TLS for 0x16 and plain otherwise, and fails only when the listener
// under it does.
func TestPropTLSListenerOutlivesEarlyDisconnects(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		// 0: hangs up at once; -1: says nothing; anything else: the first byte it sends.
		firsts := rapid.SliceOfN(rapid.SampledFrom([]int{0, -1, 0x16, 'G', 'P'}), 0, 8).Draw(t, "conns")
		closed := errors.New("listener closed")
		under := &propConnListener{err: closed, closed: make(chan struct{})}
		want := map[int]int{}
		var peers []net.Conn
		for _, first := range firsts {
			server, client := net.Pipe()
			under.conns = append(under.conns, server)
			peers = append(peers, client)
			if first == -1 {
				continue
			}
			if first != 0 {
				want[first]++
			}
			go func() {
				if first == 0 {
					client.Close()
					return
				}
				_, _ = client.Write([]byte{byte(first)})
			}()
		}
		defer func() {
			for _, peer := range peers {
				peer.Close()
			}
		}()
		listener := &tlsHTTPListener{Listener: under, config: &tls.Config{}}
		sent := 0
		for _, n := range want {
			sent += n
		}
		got := map[int]int{}
		for range sent {
			conn, err := listener.Accept()
			if err != nil {
				t.Fatalf("Accept failed after %v of %v: %v", got, want, err)
			}
			if _, isTLS := conn.(*tls.Conn); isTLS {
				got[0x16]++
			} else {
				b := make([]byte, 1)
				if _, err := conn.Read(b); err != nil {
					t.Fatalf("read of a plain connection: %v", err)
				}
				got[int(b[0])]++
			}
			conn.Close()
		}
		if !maps.Equal(got, want) {
			t.Fatalf("handed over %v, want %v", got, want)
		}
		under.Close()
		if _, err := listener.Accept(); !errors.Is(err, closed) {
			t.Fatalf("after every connection, Accept = %v, want the listener's own error", err)
		}
	})
}

// propConnListener hands out conns in order, then waits until it is closed.
type propConnListener struct {
	conns  []net.Conn
	err    error
	closed chan struct{}
}

func (l *propConnListener) Accept() (net.Conn, error) {
	if len(l.conns) == 0 {
		<-l.closed
		return nil, l.err
	}
	conn := l.conns[0]
	l.conns = l.conns[1:]
	return conn, nil
}

func (l *propConnListener) Close() error   { close(l.closed); return nil }
func (l *propConnListener) Addr() net.Addr { return &net.TCPAddr{} }
