package screencast

import (
	"errors"
	"net"
	"os"
	"sync"
	"time"

	"github.com/pion/stun/v4"
)

// A TURN client asks the relay's permission for a peer address before its
// first packet to that address, and waits a relay round trip for the answer
// (pion/turn's UDPConn.createPermission). ICE writes from its one loop, so each
// new pair of a relay candidate and a phone address held the whole loop, the
// LAN pairs' checks too: 1-4.6 s at the start of every view (12-01, relay
// candidates × phone addresses × the relay's round trip). pion/turn's own
// comment means that wait not to be there: "CreatePermission transaction may
// not be complete before all the data transmission. This is done assuming
// that the request will be most likely successful and we can tolerate some
// loss of UDP packet". Until pion/turn does so (the upstream patch, worklog
// mewla-screen-slow-view-1201), the computer's UDP socket to its TURN server
// answers the client's first CreatePermission for an address itself, signed
// with the view's own credential, as it sends the request on: the relay has
// the request before the packets behind it, and Mewla's relay grants every
// permission (its allocation's socket keeps it off peers it may not reach), so
// the answer is the one the relay gives. The request is sent again until the
// relay answers it. Refreshes (the client's own timer, off ICE's loop) pass
// untouched, so one the relay refuses lapses the permission as before.  TCP and
// TLS connections to the relay get the same (turnstream.go).

// permitResend is how long a request this socket answered waits for the
// relay's own answer before it is sent again (pion/turn's RTO is 200 ms; the
// relay is often farther). permitTries bounds the sends.
const (
	permitResend = 500 * time.Millisecond
	permitTries  = 5
)

// permitConn is a UDP socket to a TURN server (ICE's ListenPacket) that
// answers first permissions (above).
type permitConn struct {
	net.PacketConn
	password func(username string) (string, bool)
	// refused, when set, hears of a relay refusing a permission this socket
	// answered (its STUN error code).
	refused func(code int)

	mu       sync.Mutex
	asked    map[string]bool // peer IPs whose first permission was answered here
	pending  map[[stun.TransactionIDSize]byte]*permitAsk
	answers  [][]byte      // answers for the client, in order
	answerTo net.Addr      // the server they come from
	wake     chan struct{} // an answer is waiting
	deadline time.Time
	closed   chan struct{}
	pumped   chan pumped
	pumpOnce sync.Once
	closeMu  sync.Once
}

// permitAsk is a request answered here that the relay has not answered yet.
type permitAsk struct {
	raw   []byte
	to    net.Addr
	tries int
	timer *time.Timer
}

type pumped struct {
	b    []byte
	from net.Addr
	err  error
}

func newPermitConn(conn net.PacketConn, password func(string) (string, bool), refused func(int)) *permitConn {
	return &permitConn{
		PacketConn: conn,
		password:   password,
		refused:    refused,
		asked:      map[string]bool{},
		pending:    map[[stun.TransactionIDSize]byte]*permitAsk{},
		wake:       make(chan struct{}, 1),
		closed:     make(chan struct{}),
		pumped:     make(chan pumped),
	}
}

// answerFor is the answer this socket gives to b, a packet to addr, when b is
// the first CreatePermission for a single peer address; nil otherwise.
func (c *permitConn) answerFor(b []byte, addr net.Addr) []byte {
	req, ok := firstPermission(b, c.password)
	if !ok {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.asked[req.peer] {
		return nil // a refresh
	}
	c.asked[req.peer] = true
	ask := &permitAsk{raw: req.raw, to: addr, tries: 1}
	c.pending[req.id] = ask
	ask.timer = time.AfterFunc(permitResend, func() { c.resend(req.id) })
	return req.answer
}

// permissionRequest is a CreatePermission for one peer and the answer the
// relay gives it (Mewla's relay grants every permission).
type permissionRequest struct {
	id     [stun.TransactionIDSize]byte
	peer   string // its peer's IP
	raw    []byte
	answer []byte
}

// firstPermission reads b as a CreatePermission request for a single peer,
// signed with a credential password knows, and builds the relay's success
// answer to it, signed the same way.
func firstPermission(b []byte, password func(string) (string, bool)) (permissionRequest, bool) {
	if !stun.IsMessage(b) {
		return permissionRequest{}, false
	}
	m := &stun.Message{Raw: append([]byte(nil), b...)}
	if m.Decode() != nil || m.Type != stun.NewType(stun.MethodCreatePermission, stun.ClassRequest) {
		return permissionRequest{}, false
	}
	peers := 0
	for _, a := range m.Attributes {
		if a.Type == stun.AttrXORPeerAddress {
			peers++
		}
	}
	if peers != 1 {
		return permissionRequest{}, false // a refresh of several
	}
	var peer stun.XORMappedAddress
	var user stun.Username
	var realm stun.Realm
	if peer.GetFromAs(m, stun.AttrXORPeerAddress) != nil || user.GetFrom(m) != nil || realm.GetFrom(m) != nil {
		return permissionRequest{}, false
	}
	pass, ok := password(user.String())
	if !ok {
		return permissionRequest{}, false
	}
	answer, err := stun.Build(stun.NewTransactionIDSetter(m.TransactionID),
		stun.NewType(stun.MethodCreatePermission, stun.ClassSuccessResponse),
		stun.NewLongTermIntegrity(user.String(), realm.String(), pass), stun.Fingerprint)
	if err != nil {
		return permissionRequest{}, false
	}
	return permissionRequest{id: m.TransactionID, peer: peer.IP.String(), raw: m.Raw, answer: answer.Raw}, true
}

// permissionAnswer reads b as the relay's answer to a CreatePermission: its
// transaction, and its error code (0: granted).
func permissionAnswer(b []byte) ([stun.TransactionIDSize]byte, int, bool) {
	if len(b) < 20 || !stun.IsMessage(b) {
		return [stun.TransactionIDSize]byte{}, 0, false
	}
	m := &stun.Message{Raw: append([]byte(nil), b...)}
	if m.Decode() != nil || m.Type.Method != stun.MethodCreatePermission || m.Type.Class == stun.ClassRequest {
		return [stun.TransactionIDSize]byte{}, 0, false
	}
	code := 0
	if m.Type.Class == stun.ClassErrorResponse {
		var attr stun.ErrorCodeAttribute
		_ = attr.GetFrom(m)
		code = int(attr.Code)
		if code == 0 {
			code = -1
		}
	}
	return m.TransactionID, code, true
}

// resend sends a request answered here again, until the relay answers it.
func (c *permitConn) resend(id [stun.TransactionIDSize]byte) {
	c.mu.Lock()
	ask := c.pending[id]
	if ask == nil {
		c.mu.Unlock()
		return
	}
	if ask.tries >= permitTries {
		delete(c.pending, id)
		c.mu.Unlock()
		return
	}
	ask.tries++
	ask.timer = time.AfterFunc(permitResend<<min(ask.tries-1, 3), func() { c.resend(id) })
	c.mu.Unlock()
	_, _ = c.PacketConn.WriteTo(ask.raw, ask.to)
}

func (c *permitConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	answer := c.answerFor(b, addr)
	n, err := c.PacketConn.WriteTo(b, addr)
	if answer != nil {
		c.mu.Lock()
		c.answers = append(c.answers, answer)
		c.answerTo = addr
		c.mu.Unlock()
		select {
		case c.wake <- struct{}{}:
		default:
		}
	}
	return n, err
}

// heard takes the relay's answer to a request answered here out of the way.
func (c *permitConn) heard(b []byte) {
	id, code, ok := permissionAnswer(b)
	if !ok {
		return
	}
	c.mu.Lock()
	ask := c.pending[id]
	delete(c.pending, id)
	c.mu.Unlock()
	if ask == nil {
		return
	}
	ask.timer.Stop()
	if code != 0 && c.refused != nil {
		c.refused(code)
	}
}

// pump reads the socket for ReadFrom, so an answer can come between two of
// the relay's packets.
func (c *permitConn) pump() {
	for {
		buf := make([]byte, 1500)
		n, from, err := c.PacketConn.ReadFrom(buf)
		select {
		case c.pumped <- pumped{b: buf[:n], from: from, err: err}:
		case <-c.closed:
			return
		}
		if err != nil {
			var timeout interface{ Timeout() bool }
			if errors.As(err, &timeout) && timeout.Timeout() {
				continue
			}
			return
		}
	}
}

func (c *permitConn) ReadFrom(b []byte) (int, net.Addr, error) {
	c.pumpOnce.Do(func() { go c.pump() })
	for {
		c.mu.Lock()
		if len(c.answers) > 0 {
			answer, from := c.answers[0], c.answerTo
			c.answers = c.answers[1:]
			c.mu.Unlock()
			return copy(b, answer), from, nil
		}
		deadline := c.deadline
		c.mu.Unlock()
		var expire <-chan time.Time
		var timer *time.Timer
		if !deadline.IsZero() {
			wait := time.Until(deadline)
			if wait <= 0 {
				return 0, nil, os.ErrDeadlineExceeded
			}
			timer = time.NewTimer(wait)
			expire = timer.C
		}
		n, from, err, again := c.next(b, expire)
		if timer != nil {
			timer.Stop()
		}
		if !again {
			return n, from, err
		}
	}
}

// next waits for the relay's next packet, an answer (again), the deadline or
// the end.
func (c *permitConn) next(b []byte, expire <-chan time.Time) (int, net.Addr, error, bool) {
	select {
	case p := <-c.pumped:
		if p.err != nil {
			return 0, p.from, p.err, false
		}
		c.heard(p.b)
		return copy(b, p.b), p.from, nil, false
	case <-c.wake:
		return 0, nil, nil, true
	case <-expire:
		return 0, nil, os.ErrDeadlineExceeded, false
	case <-c.closed:
		return 0, nil, net.ErrClosed, false
	}
}

func (c *permitConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadline = t
	c.mu.Unlock()
	return nil
}

func (c *permitConn) SetDeadline(t time.Time) error {
	_ = c.SetReadDeadline(t)
	return c.PacketConn.SetWriteDeadline(t)
}

func (c *permitConn) Close() error {
	c.closeMu.Do(func() {
		close(c.closed)
		c.mu.Lock()
		for id, ask := range c.pending {
			ask.timer.Stop()
			delete(c.pending, id)
		}
		c.mu.Unlock()
	})
	return c.PacketConn.Close()
}
