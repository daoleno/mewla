package screencast

import (
	"crypto/tls"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
	"golang.org/x/net/proxy"
)

// TURN over TCP and TLS. A computer behind a proxy's TUN (mihomo on the
// owner's Linux machine and Mac, 12-01) reaches its relay over TCP or TLS
// only, and there too the TURN client waits a relay round trip for each first
// permission on ICE's loop (turnpermit.go). ICE dials those connections
// through the session's dialer (SettingEngine.SetICEProxyDialer), TLS
// included, so the session dials them itself and answers first permissions
// in the stream, between two of the relay's frames. TCP keeps the request:
// the relay has it before the packets behind it, so nothing is sent again.

// turnDialer dials a view's TURN servers over TCP and TLS: TLS to the
// address of a turns: URL (its host the certificate's name), TCP otherwise;
// the connection answers first permissions (permitStream).
type turnDialer struct {
	// tls are the turns: URLs' addresses ("host:port", as ICE dials them).
	tls      map[string]bool
	password func(string) (string, bool)
	refused  func(int)
	// next dials instead of the system (tests: a local relay with a test
	// certificate), TLS and all.
	next proxy.Dialer

	// dialed are the servers dialed already: ICE dials one per local address,
	// all the same connection (the bind address is not the dialer's), and one
	// relay candidate is enough.
	mu     sync.Mutex
	dialed map[string]bool
}

var errOneRelayStream = errors.New("one relay candidate: this server is dialed already")

func newTURNDialer(servers []webrtc.ICEServer, password func(string) (string, bool), refused func(int), next proxy.Dialer) *turnDialer {
	d := &turnDialer{tls: map[string]bool{}, password: password, refused: refused, next: next, dialed: map[string]bool{}}
	for _, server := range servers {
		for _, u := range server.URLs {
			if rest, ok := strings.CutPrefix(u, "turns:"); ok {
				hostPort, _, _ := strings.Cut(rest, "?")
				if _, _, err := net.SplitHostPort(hostPort); err != nil {
					hostPort = net.JoinHostPort(hostPort, "5349")
				}
				d.tls[hostPort] = true
			}
		}
	}
	return d
}

func (d *turnDialer) Dial(network, addr string) (net.Conn, error) {
	d.mu.Lock()
	again := d.dialed[network+" "+addr]
	d.dialed[network+" "+addr] = true
	d.mu.Unlock()
	if again {
		return nil, errOneRelayStream
	}
	var conn net.Conn
	var err error
	switch {
	case d.next != nil:
		conn, err = d.next.Dial(network, addr)
	case d.tls[addr]:
		host, _, _ := net.SplitHostPort(addr)
		dialer := &net.Dialer{Timeout: 10 * time.Second}
		conn, err = tls.DialWithDialer(dialer, network, addr, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	default:
		conn, err = net.DialTimeout(network, addr, 10*time.Second)
	}
	if err != nil || d.password == nil {
		return conn, err
	}
	return newPermitStream(conn, d.password, d.refused), nil
}

// permitStream is a TCP or TLS connection to a TURN server that answers the
// client's first permission for each peer address at once (turnpermit.go).
type permitStream struct {
	net.Conn
	password func(string) (string, bool)
	refused  func(int)

	mu       sync.Mutex
	asked    map[string]bool
	pending  map[[stun.TransactionIDSize]byte]bool
	answers  [][]byte // answers for the client, in order
	rest     []byte   // what is left of a frame the client read in part
	wake     chan struct{}
	deadline time.Time
	frames   chan streamFrame
	closed   chan struct{}
	once     sync.Once
	closing  sync.Once
}

type streamFrame struct {
	b   []byte
	err error
}

func newPermitStream(conn net.Conn, password func(string) (string, bool), refused func(int)) *permitStream {
	return &permitStream{
		Conn:     conn,
		password: password,
		refused:  refused,
		asked:    map[string]bool{},
		pending:  map[[stun.TransactionIDSize]byte]bool{},
		wake:     make(chan struct{}, 1),
		frames:   make(chan streamFrame),
		closed:   make(chan struct{}),
	}
}

// Write takes one frame of the client's (pion/turn's STUNConn writes whole
// ones).
func (c *permitStream) Write(b []byte) (int, error) {
	req, ok := firstPermission(b, c.password)
	if ok {
		c.mu.Lock()
		ok = !c.asked[req.peer]
		c.asked[req.peer] = true
		c.mu.Unlock()
	}
	n, err := c.Conn.Write(b)
	if ok && err == nil {
		c.mu.Lock()
		c.answers = append(c.answers, req.answer)
		c.pending[req.id] = true
		c.mu.Unlock()
		select {
		case c.wake <- struct{}{}:
		default:
		}
	}
	return n, err
}

// pump reads the relay's stream a whole frame at a time, so an answer goes
// between two frames, never into one.
func (c *permitStream) pump() {
	var buf []byte
	chunk := make([]byte, 64*1024)
	for {
		for {
			size, ok := turnFrameSize(buf)
			if !ok {
				break
			}
			frame := append([]byte(nil), buf[:size]...)
			buf = buf[size:]
			select {
			case c.frames <- streamFrame{b: frame}:
			case <-c.closed:
				return
			}
		}
		n, err := c.Conn.Read(chunk)
		buf = append(buf, chunk[:n]...)
		if err != nil {
			if len(buf) > 0 {
				// Not framed as TURN (or cut short): pass it on as it came.
				select {
				case c.frames <- streamFrame{b: buf}:
				case <-c.closed:
					return
				}
				buf = nil
			}
			select {
			case c.frames <- streamFrame{err: err}:
			case <-c.closed:
			}
			return
		}
	}
}

// turnFrameSize is the size of the TURN frame at the start of b (STUN, or
// ChannelData padded to four bytes, as over TCP); false until it is all there.
func turnFrameSize(b []byte) (int, bool) {
	if len(b) < 4 {
		return 0, false
	}
	length := int(binary.BigEndian.Uint16(b[2:4]))
	size := 0
	switch b[0] >> 6 {
	case 0: // STUN
		size = 20 + length
	case 1: // ChannelData
		size = 4 + (length+3)&^3
	default:
		size = len(b) // not TURN: whatever came
	}
	return size, len(b) >= size
}

func (c *permitStream) Read(b []byte) (int, error) {
	c.once.Do(func() { go c.pump() })
	for {
		c.mu.Lock()
		if len(c.rest) > 0 {
			n := copy(b, c.rest)
			c.rest = c.rest[n:]
			c.mu.Unlock()
			return n, nil
		}
		if len(c.answers) > 0 {
			answer := c.answers[0]
			c.answers = c.answers[1:]
			n := copy(b, answer)
			c.rest = answer[n:]
			c.mu.Unlock()
			return n, nil
		}
		deadline := c.deadline
		c.mu.Unlock()
		var expire <-chan time.Time
		var timer *time.Timer
		if !deadline.IsZero() {
			wait := time.Until(deadline)
			if wait <= 0 {
				return 0, os.ErrDeadlineExceeded
			}
			timer = time.NewTimer(wait)
			expire = timer.C
		}
		var frame streamFrame
		got := false
		select {
		case frame = <-c.frames:
			got = true
		case <-c.wake:
		case <-expire:
			frame, got = streamFrame{err: os.ErrDeadlineExceeded}, true
		case <-c.closed:
			frame, got = streamFrame{err: net.ErrClosed}, true
		}
		if timer != nil {
			timer.Stop()
		}
		if !got {
			continue
		}
		if frame.err != nil {
			return 0, frame.err
		}
		c.heard(frame.b)
		n := copy(b, frame.b)
		c.mu.Lock()
		c.rest = frame.b[n:]
		c.mu.Unlock()
		return n, nil
	}
}

// heard takes the relay's own answer to a request answered here out of the way.
func (c *permitStream) heard(b []byte) {
	id, code, ok := permissionAnswer(b)
	if !ok {
		return
	}
	c.mu.Lock()
	mine := c.pending[id]
	delete(c.pending, id)
	c.mu.Unlock()
	if mine && code != 0 && c.refused != nil {
		c.refused(code)
	}
}

func (c *permitStream) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadline = t
	c.mu.Unlock()
	return nil
}

func (c *permitStream) SetDeadline(t time.Time) error {
	_ = c.SetReadDeadline(t)
	return c.Conn.SetWriteDeadline(t)
}

func (c *permitStream) Close() error {
	c.closing.Do(func() { close(c.closed) })
	return c.Conn.Close()
}
