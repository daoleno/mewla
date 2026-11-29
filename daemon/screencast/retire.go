package screencast

import (
	"net"
	"sync"

	"github.com/pion/stun/v4"
	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
)

// Retiring a pair. Neither end leaves a pair the picture goes over while it
// still answers ICE's checks: Pion keeps it (its renomination ranks a direct
// pair above every relay pair, whatever their round trips), and the viewer's
// browser stops checking the other pairs once it has one. So a pair that
// costs over twice another (pathCost) is retired, once a view: this end stops
// the ICE checks to and from its far end (the picture itself still goes over
// it). The viewer's browser finds the pair silent, checks every pair again,
// and the first check over a working one moves the picture there
// (pathChooser) while the old pair still carries it. Pion's own attempts to
// nominate the retired pair again go unanswered, so it never moves back.

// retiredEnds are the far ends ("address:port") whose ICE checks this end no
// longer sends or takes.
type retiredEnds struct {
	mu   sync.RWMutex
	ends map[string]bool
}

func (r *retiredEnds) add(end string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ends == nil {
		r.ends = map[string]bool{}
	}
	r.ends[end] = true
}

func (r *retiredEnds) has(addr net.Addr) bool {
	if addr == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.ends) > 0 && r.ends[addr.String()]
}

// count is how many ends are retired.
func (r *retiredEnds) count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.ends)
}

// hasEnd is has for an "address:port".
func (r *retiredEnds) hasEnd(end string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.ends[end]
}

// retiringNet is the session's network (the system's, or a test's virtual
// one) with the retired ends' ICE checks dropped on its UDP sockets (the
// direct ones: a relay's traffic goes through the TURN server, never to a
// retired end).
type retiringNet struct {
	transport.Net
	retired *retiredEnds
}

func newRetiringNet(base transport.Net, retired *retiredEnds) (*retiringNet, error) {
	if base == nil {
		std, err := stdnet.NewNet()
		if err != nil {
			return nil, err
		}
		base = std
	}
	return &retiringNet{Net: base, retired: retired}, nil
}

func (n *retiringNet) ListenUDP(network string, laddr *net.UDPAddr) (transport.UDPConn, error) {
	conn, err := n.Net.ListenUDP(network, laddr)
	if err != nil {
		return nil, err
	}
	return &retiringConn{UDPConn: conn, retired: n.retired}, nil
}

// retiringConn drops STUN messages (ICE's checks and their answers) to and
// from retired ends; everything else passes.
type retiringConn struct {
	transport.UDPConn
	retired *retiredEnds
}

func (c *retiringConn) drop(b []byte, addr net.Addr) bool {
	return c.retired.has(addr) && stun.IsMessage(b)
}

func (c *retiringConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	if c.drop(b, addr) {
		return len(b), nil
	}
	return c.UDPConn.WriteTo(b, addr)
}

func (c *retiringConn) WriteToUDP(b []byte, addr *net.UDPAddr) (int, error) {
	if addr != nil && c.drop(b, addr) {
		return len(b), nil
	}
	return c.UDPConn.WriteToUDP(b, addr)
}

func (c *retiringConn) WriteMsgUDP(b, oob []byte, addr *net.UDPAddr) (int, int, error) {
	if addr != nil && c.drop(b, addr) {
		return len(b), len(oob), nil
	}
	return c.UDPConn.WriteMsgUDP(b, oob, addr)
}

func (c *retiringConn) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, addr, err := c.UDPConn.ReadFrom(b)
		if err != nil || !c.drop(b[:n], addr) {
			return n, addr, err
		}
	}
}

func (c *retiringConn) ReadFromUDP(b []byte) (int, *net.UDPAddr, error) {
	for {
		n, addr, err := c.UDPConn.ReadFromUDP(b)
		if err != nil || addr == nil || !c.drop(b[:n], addr) {
			return n, addr, err
		}
	}
}

func (c *retiringConn) ReadMsgUDP(b, oob []byte) (int, int, int, *net.UDPAddr, error) {
	for {
		n, oobn, flags, addr, err := c.UDPConn.ReadMsgUDP(b, oob)
		if err != nil || addr == nil || !c.drop(b[:n], addr) {
			return n, oobn, flags, addr, err
		}
	}
}
