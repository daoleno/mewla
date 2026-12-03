package server

import (
	"crypto/tls"
	"errors"
	"net"
	"testing"

	"pgregory.net/rapid"
)

// Bug e2de240ea: the listener that tells TLS from plain HTTP by a
// connection's first byte returned that connection's read error from Accept
// when it closed before sending one, and net/http stops serving on an Accept
// error. Property: for any run of connections, some hanging up before their
// first byte, Accept hands over exactly the ones that sent a byte, in order,
// TLS for 0x16 and plain otherwise, and fails only when the listener under it
// does.
func TestPropTLSListenerOutlivesEarlyDisconnects(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		// 0: hangs up at once; anything else: the first byte it sends.
		firsts := rapid.SliceOfN(rapid.SampledFrom([]int{0, 0x16, 'G', 'P'}), 0, 8).Draw(t, "conns")
		closed := errors.New("listener closed")
		under := &propConnListener{err: closed}
		var peers []net.Conn
		for _, first := range firsts {
			server, client := net.Pipe()
			under.conns = append(under.conns, server)
			peers = append(peers, client)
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
		for i, first := range firsts {
			if first == 0 {
				continue
			}
			conn, err := listener.Accept()
			if err != nil {
				t.Fatalf("connection %d (first byte %#x): Accept failed: %v", i, first, err)
			}
			_, isTLS := conn.(*tls.Conn)
			if isTLS != (first == 0x16) {
				t.Fatalf("connection %d (first byte %#x) handed over as TLS=%v", i, first, isTLS)
			}
			if !isTLS {
				b := make([]byte, 1)
				if _, err := conn.Read(b); err != nil || b[0] != byte(first) {
					t.Fatalf("connection %d: read %q, %v; want the byte it sent %#x", i, b, err, first)
				}
			}
			conn.Close()
		}
		if _, err := listener.Accept(); !errors.Is(err, closed) {
			t.Fatalf("after every connection, Accept = %v, want the listener's own error", err)
		}
	})
}

// propConnListener hands out conns in order, then err.
type propConnListener struct {
	conns []net.Conn
	err   error
}

func (l *propConnListener) Accept() (net.Conn, error) {
	if len(l.conns) == 0 {
		return nil, l.err
	}
	conn := l.conns[0]
	l.conns = l.conns[1:]
	return conn, nil
}

func (l *propConnListener) Close() error   { return nil }
func (l *propConnListener) Addr() net.Addr { return &net.TCPAddr{} }
