package screencast

import (
	"net"
	"strings"
	"sync/atomic"

	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/pion/webrtc/v4"
)

// Which path the picture takes.
//
// The owner's phone on the computer's own Wi-Fi, a VPN app on it and mihomo
// on the computer (11-29), got its picture over the LAN at once (21:32), over
// a far public pair with 470-660 ms round trips after 6 s (21:31, and it
// stayed there), or not at all. Underneath: this end is ICE's controlling
// one, and Pion's controlling agent takes the first pair that works and
// never another, and gives up for good on a pair that did not answer its
// first seven checks (about 1.4 s). So whichever path answered first held
// the view, however slow, and a LAN path late by a second was gone. Holding
// the far addresses back for a head start and restarting ICE over the relay
// when the link was not up by 2.5 s (22de1da37) made it worse: the restart
// cut a far path halfway to working and dropped the LAN from the view, and
// the relay alone, behind the same far route, took 13 s (23:20, no picture
// in two views; TestAViewOnAHomeLANWithAVPN reproduces both).
//
// So the view takes the first path that works and keeps looking:
//   - every candidate goes out and is taken at once (trickle), no stage, no
//     timer: the first working pair carries the picture;
//   - renomination: this end keeps checking every pair while the picture
//     goes, and moves the view to a better one (a lower round trip, or
//     direct for a relay) when it works (Pion's automatic renomination; the
//     viewer follows a nomination with a higher number, as Chrome does);
//   - a pair is checked for maxChecks before it is given up (about 10 s,
//     not 1.4 s);
//   - no candidates on a proxy's TUN address (198.18.0.0/15, what mihomo,
//     Clash and sing-box give their TUN): a pair through it is the proxy's
//     far route by design.

// maxChecks is how many checks a pair gets before it is given up: at Pion's
// 200 ms check interval, about 10 s (Pion's own 7 give a pair 1.4 s). After
// the first pair works, the pairs not given up are checked on, whatever their
// count (renomination's keepalive). A LAN that comes later than that is still
// found from the phone's side: its browser keeps checking the pair, and the
// computer takes the address its checks come from (the path rig, 11-30). It
// also bounds how long a view with no path at all waits before ICE fails.
const maxChecks = 50

// pathSettings sets how the session's ICE agent chooses and keeps a path.
func pathSettings(se *webrtc.SettingEngine) error {
	se.SetICEMaxBindingRequests(maxChecks)
	// Renominations count from 2: the first nomination (USE-CANDIDATE alone)
	// counts as 1 to a Chrome viewer, which follows only a higher number
	// (Pion's own counter starts at 1, which Chrome would ignore).
	var nomination atomic.Uint32
	nomination.Store(1)
	return se.SetICERenomination(webrtc.WithRenominationGenerator(func() uint32 { return nomination.Add(1) }))
}

// proxyTUN reports whether ip is on a proxy's TUN (the benchmarking range
// 198.18.0.0/15, which mihomo, Clash and sing-box give their TUN devices).
func proxyTUN(ip net.IP) bool {
	v4 := ip.To4()
	return v4 != nil && v4[0] == 198 && v4[1]&0xfe == 18
}

// Address classes of a candidate: where a pair through it goes.
const (
	pathNear   = "near"   // a private, link-local, Tailscale or loopback address, or a .local name
	pathPublic = "public" // an address on the internet (also a host's global IPv6)
	pathRelay  = "relay"  // a TURN allocation
)

// addressPath classes a candidate's address.
func addressPath(address string) string {
	if strings.HasSuffix(strings.ToLower(address), ".local") {
		return pathNear // a browser's mDNS name for its host address
	}
	switch clientaddr.Kind(net.ParseIP(address)) {
	case "lan", "tailscale", "loopback":
		return pathNear
	}
	return pathPublic
}

// candidateKind names a candidate by its type and address class ("host/near",
// "srflx/public", "relay"), never its address.
func candidateKind(typ, address string) string {
	if typ == "relay" {
		return "relay"
	}
	return typ + "/" + addressPath(address)
}

// lineKind is candidateKind for an SDP candidate line ("candidate:… typ host …").
func lineKind(line string) string {
	fields := strings.Fields(strings.TrimPrefix(line, "a="))
	typ, address := "", ""
	if len(fields) > 4 {
		address = fields[4]
	}
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] == "typ" {
			typ = fields[i+1]
		}
	}
	return candidateKind(typ, address)
}

// pairName names a pair by its candidates' types and address classes and
// its address family ("host/prflx near/near v4"), never its addresses.
func pairName(local, remote *webrtc.ICECandidate) string {
	class := func(c *webrtc.ICECandidate) string {
		if c.Typ == webrtc.ICECandidateTypeRelay {
			return pathRelay
		}
		return addressPath(c.Address)
	}
	family := "v4"
	if ip := net.ParseIP(remote.Address); ip != nil && ip.To4() == nil {
		family = "v6"
	}
	return local.Typ.String() + "/" + remote.Typ.String() + " " + class(local) + "/" + class(remote) + " " + family
}
