package server

import (
	"bufio"
	"crypto/tls"
	"net"
	"sync"
	"time"
)

type peekedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c peekedConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}

// NetConn is the accepted connection under the peek, as tls.Conn's NetConn is
// under TLS (keepBacklogInOutbox reaches the TCP socket through both).
func (c peekedConn) NetConn() net.Conn {
	return c.Conn
}

// firstByteWait is how long a connection may stay silent before it is closed.
const firstByteWait = 5 * time.Second

// tlsHTTPListener takes TLS and plain HTTP on one port, told apart by a
// connection's first byte. Each connection is waited on by itself: a browser
// opens spare ones that send nothing, and waiting on those in Accept held up
// every connection behind them, five seconds each (2026-12-30).
type tlsHTTPListener struct {
	net.Listener
	config *tls.Config

	start  sync.Once
	ready  chan net.Conn
	failed chan error
	// ended closes when the listener under this one fails for good, with err.
	ended chan struct{}
	err   error
}

func (l *tlsHTTPListener) Accept() (net.Conn, error) {
	l.start.Do(func() {
		l.ready, l.failed, l.ended = make(chan net.Conn), make(chan error), make(chan struct{})
		go l.acceptLoop()
	})
	select {
	case conn := <-l.ready:
		return conn, nil
	case err := <-l.failed:
		return nil, err
	case <-l.ended:
		return nil, l.err
	}
}

func (l *tlsHTTPListener) acceptLoop() {
	for {
		conn, err := l.Listener.Accept()
		if err == nil {
			go l.sort(conn)
			continue
		}
		// net/http waits and accepts again after a temporary error (too many open
		// files), and stops at any other.
		if temporary, ok := err.(interface{ Temporary() bool }); ok && temporary.Temporary() {
			l.failed <- err
			continue
		}
		l.err = err
		close(l.ended)
		return
	}
}

// sort hands conn over as TLS or plain once its first byte is here. One that
// closes or stays silent is dropped: the failure is its own.
func (l *tlsHTTPListener) sort(conn net.Conn) {
	_ = conn.SetDeadline(time.Now().Add(firstByteWait))
	reader := bufio.NewReader(conn)
	first, err := reader.Peek(1)
	if err != nil {
		_ = conn.Close()
		return
	}
	_ = conn.SetDeadline(time.Time{})
	var sorted net.Conn = peekedConn{Conn: conn, reader: reader}
	if first[0] == 0x16 {
		sorted = tls.Server(sorted, l.config)
	}
	select {
	case l.ready <- sorted:
	case <-l.ended:
		_ = conn.Close()
	}
}
