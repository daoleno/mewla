//go:build !linux && !darwin && !windows

package modelprofiles

import "net"

// lookupGatewayPeers cannot identify a connection's process here: a client
// without the token is refused.
func lookupGatewayPeers(_, _ *net.TCPAddr) ([]gatewayPeer, error) {
	return nil, errPeerUnknown
}
