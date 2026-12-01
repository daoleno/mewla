package screencast

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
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
//     far route by design;
//   - pathChooser: a relay pair the viewer is checking on (it uses it, or
//     keeps it ready) that costs under half the direct pair the picture goes
//     over (pathCost: the round trip, made dearer by lost checks) takes the
//     picture at once, the old pair still there until it does. Every other
//     move (to the LAN above all) is Pion's renomination's, which nominates
//     it, so every viewer follows.
//
// Why pathChooser. Pion's renomination ranks pairs by their candidates' types
// before their round trips: on the owner's home Wi-Fi with a VPN app (11-30,
// the LAN closed to the phone's web view), a direct pair to the VPN's exit
// at 1.7 s and 1 fps outranked every relay pair at 0.6-0.8 s, for the whole
// view (and at 00:41 a direct pair at 0.9 s that lost 15 % of its checks held
// a view at 0.5 fps: the loss, more than the round trip, starved it). Pion takes no other ranking and has no call to move the view; its
// binding request hook (SetICEBindingRequestHandler: "custom CandidatePair
// switching logic") is how an application moves it, on a check that came in
// over the better pair. The viewer is on that pair already or follows the
// picture there (a browser prefers the pair its data last came in on).

// maxChecks is how many checks a pair gets before it is given up: at Pion's
// 200 ms check interval, about 10 s (Pion's own 7 give a pair 1.4 s). After
// the first pair works, the pairs not given up are checked on, whatever their
// count (renomination's keepalive). A LAN that comes later than that is still
// found from the phone's side: its browser keeps checking the pair, and the
// computer takes the address its checks come from (the path rig, 11-30). It
// also bounds how long a view with no path at all waits before ICE fails.
const maxChecks = 50

// pathSettings sets how the session's ICE agent chooses and keeps a path.
func pathSettings(se *webrtc.SettingEngine, choose *pathChooser) error {
	se.SetICEMaxBindingRequests(maxChecks)
	se.SetICEBindingRequestHandler(func(_ *stun.Message, local, remote ice.Candidate, pair *ice.CandidatePair) bool {
		return choose.better(local, remote, pair)
	})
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
	if remote.Protocol == webrtc.ICEProtocolTCP {
		family += "/tcp"
	}
	return local.Typ.String() + "/" + remote.Typ.String() + " " + class(local) + "/" + class(remote) + " " + family
}

// pathChooser moves the picture to a better pair the viewer is checking on
// (see "Why pathChooser" above). Its state is the pair the picture goes over,
// from Pion's selected-pair callback and the session's stats.
type pathChooser struct {
	mu sync.Mutex
	// local and remote are the selected pair's ends ("address:port"), empty
	// until ICE took its first pair; near: both are near addresses.
	local, remote string
	near          bool
	// direct: neither end of the selected pair is a relay.
	direct bool
	// cost is the selected pair's pathCost (0: not measured yet).
	cost float64
	// moved: the picture moved once for its cost already.
	moved bool
	// retired: far ends the picture must not move back to (retire.go).
	retired *retiredEnds
	event   func(string)
}

// selected takes the pair Pion moved the picture to.
func (c *pathChooser) selected(p *webrtc.ICECandidatePair) {
	c.mu.Lock()
	defer c.mu.Unlock()
	local := end(p.Local.Address, int(p.Local.Port))
	remote := end(p.Remote.Address, int(p.Remote.Port))
	if local != c.local || remote != c.remote {
		c.cost = 0 // the new pair's own cost comes with the next stats
	}
	c.local, c.remote = local, remote
	c.direct = p.Local.Typ != webrtc.ICECandidateTypeRelay && p.Remote.Typ != webrtc.ICECandidateTypeRelay
	c.near = p.Local.Typ != webrtc.ICECandidateTypeRelay && p.Remote.Typ != webrtc.ICECandidateTypeRelay &&
		addressPath(p.Local.Address) == pathNear && addressPath(p.Remote.Address) == pathNear
}

// measured takes the selected pair's round trip (seconds) and checks, from the stats.
func (c *pathChooser) measured(rtt float64, sent, answered uint64) {
	c.mu.Lock()
	c.cost = pathCost(rtt, sent, answered)
	c.mu.Unlock()
}

// pathCost is what a pair costs a picture: its round trip (seconds), and ten
// times that again for the share of its checks that got no answer (a pair
// losing one check in ten counts as twice as slow: each loss is a resend a
// round trip late, and a picture waits on its slowest packet).
func pathCost(rtt float64, sent, answered uint64) float64 {
	if rtt <= 0 {
		return 0
	}
	loss := 0.0
	if sent > 0 && answered < sent {
		loss = float64(sent-answered) / float64(sent)
	}
	return rtt * (1 + 10*loss)
}

// better reports whether the pair a viewer's check came in on should take
// the picture now: it answered this end's checks and the picture's pair was
// retired, or (once a view) it goes through a relay and costs under half the
// picture's direct pair, which is not on the LAN: the one move Pion's
// renomination never makes (it ranks a direct pair above any relay pair).
// Any other better pair is Pion's to nominate. Never while ICE is still
// taking its first pair.
func (c *pathChooser) better(local, remote ice.Candidate, pair *ice.CandidatePair) bool {
	if pair == nil || local == nil || remote == nil || pair.ResponsesReceived() == 0 {
		return false
	}
	cost := pathCost(pair.CurrentRoundTripTime(), pair.RequestsSent(), pair.ResponsesReceived())
	if cost <= 0 {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.local == "" || end(local.Address(), local.Port()) == c.local && end(remote.Address(), remote.Port()) == c.remote {
		return false
	}
	if local.Type() != ice.CandidateTypeRelay && c.retired != nil && c.retired.hasEnd(end(remote.Address(), remote.Port())) {
		return false
	}
	relayed := local.Type() == ice.CandidateTypeRelay || remote.Type() == ice.CandidateTypeRelay
	var why string
	switch {
	case c.direct && c.retired != nil && c.retired.hasEnd(c.remote):
		why = "retired" // the picture's pair was retired (retireIfDear): any working pair the viewer checks on
	case relayed && c.direct && !c.near && !c.moved && c.cost > 2*cost:
		why = fmt.Sprintf("cost:%.0fms<%.0fms", cost*1000, c.cost*1000)
		c.moved = true
		// Retire the pair it leaves, so Pion's renomination (which ranks it
		// higher) cannot move the picture back.
		if c.direct && c.retired != nil {
			c.retired.add(c.remote)
		}
	default:
		return false
	}
	if c.event != nil {
		c.event("choose:" + why + ":" + candidateKind(local.Type().String(), local.Address()) + ">" + candidateKind(remote.Type().String(), remote.Address()))
	}
	return true
}

func end(address string, port int) string { return net.JoinHostPort(address, strconv.Itoa(port)) }

// retireIfDear retires the far end of the pair the picture goes over (once a
// view, retire.go) when that pair is direct, not on the LAN, and costs over
// twice the cheapest other pair that answered this end's checks (pathCost),
// one that is not the same direct route to that end. stats are the session's
// last; sel the selected pair.
func (s *Session) retireIfDear(stats webrtc.StatsReport, sel *webrtc.ICECandidatePair) {
	if s.retired.count() > 0 {
		return
	}
	if sel.Local.Typ == webrtc.ICECandidateTypeRelay || sel.Remote.Typ == webrtc.ICECandidateTypeRelay {
		s.retireAhead(stats, sel)
		return
	}
	if addressPath(sel.Local.Address) == pathNear && addressPath(sel.Remote.Address) == pathNear {
		return
	}
	selRemote := end(sel.Remote.Address, int(sel.Remote.Port))
	candidate := func(id string) (webrtc.ICECandidateStats, bool) {
		c, ok := stats[id].(webrtc.ICECandidateStats)
		return c, ok
	}
	var current, best float64
	var bestName string
	for _, v := range stats {
		p, ok := v.(webrtc.ICECandidatePairStats)
		if !ok || p.State != webrtc.StatsICECandidatePairStateSucceeded {
			continue
		}
		l, okL := candidate(p.LocalCandidateID)
		r, okR := candidate(p.RemoteCandidateID)
		if !okL || !okR {
			continue
		}
		cost := pathCost(p.CurrentRoundTripTime, p.RequestsSent, p.ResponsesReceived)
		if cost <= 0 {
			continue
		}
		remote := end(r.IP, int(r.Port))
		direct := l.CandidateType != webrtc.ICECandidateTypeRelay
		if remote == selRemote && direct {
			if l.IP == sel.Local.Address && int(l.Port) == int(sel.Local.Port) {
				current = cost
			}
			continue // the same direct route to that end
		}
		if direct && s.retired.hasEnd(remote) {
			continue
		}
		if best == 0 || cost < best {
			best = cost
			bestName = candidateKind(l.CandidateType.String(), l.IP) + ">" + candidateKind(r.CandidateType.String(), r.IP)
		}
	}
	if current == 0 || best == 0 || current <= 2*best {
		return
	}
	s.retired.add(selRemote)
	s.trace.event(fmt.Sprintf("retire:%s:%.0fms>2x%.0fms:%s", strings.ReplaceAll(pairName(sel.Local, sel.Remote), " ", ","), current*1000, best*1000, bestName))
	s.mark("retire")
}

// retireAhead retires, while the picture goes through the relay, the far ends
// of working direct pairs (not on the LAN) that cost over twice the relay's
// pair, before Pion's renomination moves the picture onto one: it ranks a
// direct pair above a relay pair whatever their costs, and once the picture
// is there the viewer's browser drops its relay pairs and leaves only when
// the far pair fails its checks, about 10 s on (rig S1, 12-01: on the relay at
// 2.1 s, moved to a far pair at 2 s round trips at 5.1 s, back at 16 s).
func (s *Session) retireAhead(stats webrtc.StatsReport, sel *webrtc.ICECandidatePair) {
	candidate := func(id string) (webrtc.ICECandidateStats, bool) {
		c, ok := stats[id].(webrtc.ICECandidateStats)
		return c, ok
	}
	type far struct {
		end, name string
		cost      float64
	}
	var current float64
	var dear []far
	for _, v := range stats {
		p, ok := v.(webrtc.ICECandidatePairStats)
		if !ok || p.State != webrtc.StatsICECandidatePairStateSucceeded {
			continue
		}
		l, okL := candidate(p.LocalCandidateID)
		r, okR := candidate(p.RemoteCandidateID)
		if !okL || !okR {
			continue
		}
		cost := pathCost(p.CurrentRoundTripTime, p.RequestsSent, p.ResponsesReceived)
		if cost <= 0 {
			continue
		}
		if l.IP == sel.Local.Address && int(l.Port) == int(sel.Local.Port) && r.IP == sel.Remote.Address && int(r.Port) == int(sel.Remote.Port) {
			current = cost
			continue
		}
		if l.CandidateType == webrtc.ICECandidateTypeRelay || r.CandidateType == webrtc.ICECandidateTypeRelay ||
			addressPath(l.IP) == pathNear && addressPath(r.IP) == pathNear {
			continue
		}
		dear = append(dear, far{end(r.IP, int(r.Port)), candidateKind(l.CandidateType.String(), l.IP) + ">" + candidateKind(r.CandidateType.String(), r.IP), cost})
	}
	if current == 0 {
		return
	}
	for _, f := range dear {
		if f.cost > 2*current && !s.retired.hasEnd(f.end) {
			s.retired.add(f.end)
			s.trace.event(fmt.Sprintf("retire_ahead:%s:%.0fms>2x%.0fms", f.name, f.cost*1000, current*1000))
		}
	}
}

// The LAN over TCP. A VPN app on the phone (the owner's, 11-30) can send every
// UDP datagram the phone's web view sends through its far exit, to the
// computer's LAN address too, while TCP to that address goes straight (the
// app's own connection to the computer stayed on the LAN all evening). So the
// computer also offers ICE over TCP (passive candidates: the viewer's browser
// connects to them), on one listener for every view (ICE tells the views'
// connections apart by their usernames). A pair over it is near, and Pion's
// renomination moves the picture there once it works.

var (
	tcpMuxOnce sync.Once
	tcpMux     ice.TCPMux
)

// sharedTCPMux is the daemon's ICE-over-TCP listener (nil when it cannot listen).
func sharedTCPMux() ice.TCPMux {
	tcpMuxOnce.Do(func() {
		l, err := net.Listen("tcp4", ":0")
		if err != nil {
			return
		}
		tcpMux = ice.NewTCPMuxDefault(ice.TCPMuxParams{Listener: l, ReadBufferSize: 64, WriteBufferSize: 4 << 20})
	})
	return tcpMux
}
