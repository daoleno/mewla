package modelprofiles

import (
	"context"
	"encoding/binary"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A client started before the gateway token existed cannot send it: Codex
// reads config.toml once, at start, so every Codex running at the upgrade
// that introduced the token (TUIs, app-servers, Mewla's own Codex Workers)
// would be refused from its next turn. Claude Code re-reads its settings and
// sends the header from the next request, but an older one may not.
//
// Such a client is let through without the token only when the process at
// the other end of the connection is one of the person's agent CLIs, run by
// the same user, that started before the current token was made. A VM or
// container forward fails that check: the host-side end of its connection is
// the forwarder (limactl, ssh, qemu, gvproxy, docker-proxy, vpnkit), never
// codex or claude. A process whose owner, start or name cannot be read is
// refused. Each client started after the token exists reads the header from
// its config, so the grace ends by itself as old processes exit.

// gatewayTokenGraceSlack covers the moment between making a token and
// writing it into the client configs (start times are read to ~10 ms on
// Linux, 1 µs on macOS).
const gatewayTokenGraceSlack = 10 * time.Second

// gatewayPeer is a process holding the client end of a gateway connection.
type gatewayPeer struct {
	PID      int
	Names    []string // command name, executable base name, argv[0] base name
	Started  time.Time
	SameUser bool
}

// gatewayAgentNames are the executables that reach the gateway from a
// config Mewla projected: Codex (its native binary, also as codex-<target>)
// and Claude Code (its native binary; run by Node it names its process
// "claude"). Node and Bun as such are not: a long-running Node or Bun
// process is as likely a dev proxy or tunnel relaying to localhost, and
// Claude Code re-reads its settings and sends the token without a restart.
var gatewayAgentNames = map[string]bool{"codex": true, "claude": true}

func isGatewayAgentName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, `\`, "/"))))
	name = strings.TrimSuffix(name, ".exe")
	if gatewayAgentNames[name] {
		return true
	}
	return strings.HasPrefix(name, "codex-")
}

// legacyGatewayPeer picks the peer the grace admits, if any.
func legacyGatewayPeer(peers []gatewayPeer, token GatewayToken) (gatewayPeer, bool) {
	if token.CreatedAt.IsZero() {
		return gatewayPeer{}, false
	}
	cutoff := token.CreatedAt.Add(gatewayTokenGraceSlack)
	for _, peer := range peers {
		if !peer.SameUser || peer.Started.IsZero() || !peer.Started.Before(cutoff) {
			continue
		}
		for _, name := range peer.Names {
			if isGatewayAgentName(name) {
				return peer, true
			}
		}
	}
	return gatewayPeer{}, false
}

// gatewayConnKey carries a connection's peer lookup, done at most once per
// connection (a keep-alive connection sends many requests).
type gatewayConnKey struct{}

type gatewayConnPeer struct {
	once   sync.Once
	peers  []gatewayPeer
	err    error
	logged sync.Once
}

func gatewayConnContext(ctx context.Context, _ net.Conn) context.Context {
	return context.WithValue(ctx, gatewayConnKey{}, &gatewayConnPeer{})
}

// gatewayLookupPeers is the platform lookup (a test seam).
var gatewayLookupPeers = lookupGatewayPeers

// requestPeers finds the processes on the client end of req's connection.
func requestPeers(req *http.Request) ([]gatewayPeer, *gatewayConnPeer, error) {
	client, err := net.ResolveTCPAddr("tcp", req.RemoteAddr)
	if err != nil {
		return nil, nil, err
	}
	local, _ := req.Context().Value(http.LocalAddrContextKey).(net.Addr)
	server, ok := local.(*net.TCPAddr)
	if !ok || server == nil {
		return nil, nil, errPeerUnknown
	}
	cached, _ := req.Context().Value(gatewayConnKey{}).(*gatewayConnPeer)
	if cached == nil {
		cached = &gatewayConnPeer{}
	}
	cached.once.Do(func() {
		cached.peers, cached.err = gatewayLookupPeers(client, server)
	})
	return cached.peers, cached, cached.err
}

type peerError string

func (e peerError) Error() string { return string(e) }

const errPeerUnknown = peerError("the connection's process could not be identified")

// parseLsofGatewayPeers reads lsof -F pcn: a "p<pid>" line starts a
// process, "c<command>" names it, and each "n<local>-><remote>" is one of its
// sockets. Only a socket whose local end is the client and remote end the
// server counts.
func parseLsofGatewayPeers(out string, client, server *net.TCPAddr, self int, describe func(int, string) gatewayPeer) []gatewayPeer {
	var peers []gatewayPeer
	pid, command, added := 0, "", false
	want := client.String() + "->" + server.String()
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
			command, added = "", false
		case 'c':
			command = line[1:]
		case 'n':
			if pid <= 0 || pid == self || added || line[1:] != want {
				continue
			}
			peers = append(peers, describe(pid, command))
			added = true
		}
	}
	return peers
}

// mibTCPStateEstab is MIB_TCP_STATE_ESTAB.
const mibTCPStateEstab = 5

// tcpTableOwner reads MIB_TCPTABLE_OWNER_PID: a row count, then rows of six
// little-endian uint32s (state, local addr, local port, remote addr, remote
// port, owning pid); addresses and ports are in network byte order.
func tcpTableOwner(table []byte, client, server *net.TCPAddr) uint32 {
	if len(table) < 4 {
		return 0
	}
	rows := binary.LittleEndian.Uint32(table)
	for i := uint32(0); i < rows; i++ {
		off := 4 + int(i)*24
		if off+24 > len(table) {
			break
		}
		row := table[off : off+24]
		field := func(n int) uint32 { return binary.LittleEndian.Uint32(row[n*4:]) }
		if field(0) != mibTCPStateEstab {
			continue
		}
		local := &net.TCPAddr{IP: net.IP(row[4:8]), Port: int(binary.BigEndian.Uint16(row[8:10]))}
		remote := &net.TCPAddr{IP: net.IP(row[12:16]), Port: int(binary.BigEndian.Uint16(row[16:18]))}
		if local.IP.Equal(client.IP) && local.Port == client.Port && remote.IP.Equal(server.IP) && remote.Port == server.Port {
			return field(5)
		}
	}
	return 0
}
