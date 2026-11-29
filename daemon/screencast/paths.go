package screencast

import (
	"net"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/pion/webrtc/v4"
)

// Which path the picture takes, and not waiting on one that does not work.
//
// A phone on the same Wi-Fi as the computer sometimes got its picture over a
// public address instead (the owner's phone, 11-29: round trips of 470-660 ms,
// 6 s to connect, or none in 14 s), the way a VPN app on the phone (Clash and
// the like) sends what leaves it: ICE takes whichever pair works first, and a
// public pair could be first. And a pair that answers ICE's checks but does
// not carry the rest (DTLS) held the view until the person gave up, since this
// end (the controlling one) never takes another pair once it chose one.
//
// So, from the viewer's answer:
//   - a viewer that reached the computer over its LAN (or Tailscale) is given
//     only the near addresses, both ways, for nearHeadStart: a near pair wins
//     when there is one; then every address;
//   - not connected by fallOver: one ICE restart, over the relay only (every
//     address again when there is no relay), on the same peer connection: a
//     second offer the viewer answers as it did the first.

const (
	// nearHeadStart is how long a viewer on the computer's LAN is offered
	// near addresses only (a LAN pair is proven in about 0.2 s).
	nearHeadStart = time.Second
	// fallOver is how long after the answer a view may go unconnected before
	// it restarts over the relay.
	fallOver = 2500 * time.Millisecond
)

// restartAlways restarts every view at fallOver, linked or not (the rig's
// proof that a viewer takes the second offer: build tag screenrestart).
var restartAlways = false

// Address classes of a candidate: where a pair through it goes.
const (
	pathNear   = "near"   // a private, link-local, Tailscale or loopback address, or a .local name
	pathPublic = "public" // an address on the internet (also a host's global IPv6)
	pathRelay  = "relay"  // a TURN allocation
)

// Path stages of a session (Session.stage).
const (
	stageNear  = iota // near addresses only
	stageAll          // every address
	stageRelay        // after the restart: relay addresses only
)

// addressPath is the class of an address: near or public.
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

// candidatePath is the class of a candidate line ("candidate:… <address> <port> typ <type> …").
func candidatePath(candidate string) string {
	fields := strings.Fields(strings.TrimPrefix(candidate, "a="))
	typ, address := "", ""
	if len(fields) > 4 {
		address = fields[4]
	}
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] == "typ" {
			typ = fields[i+1]
		}
	}
	if typ == "relay" {
		return pathRelay
	}
	return addressPath(address)
}

// localPath is the class of one of this end's candidates.
func localPath(c *webrtc.ICECandidate) string {
	if c.Typ == webrtc.ICECandidateTypeRelay {
		return pathRelay
	}
	return addressPath(c.Address)
}

// allows says whether a stage lets candidates of this class through (both
// ways in the near stage; this end's in the relay stage, addRemote for the
// viewer's).
func allows(stage int, path string) bool {
	switch stage {
	case stageNear:
		return path == pathNear
	case stageRelay:
		return path == pathRelay
	}
	return true
}

// hasTURN says whether the servers include a TURN server (a relay to restart over).
func hasTURN(servers []webrtc.ICEServer) bool {
	for _, s := range servers {
		for _, u := range s.URLs {
			if strings.HasPrefix(u, "turn:") || strings.HasPrefix(u, "turns:") {
				return true
			}
		}
	}
	return false
}

// pairName names a chosen pair by its candidates' types and classes, and the
// address family ("host/prflx near/near v4"), never the addresses.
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

// withoutCandidates is an SDP without its candidate lines (they are trickled).
func withoutCandidates(sdp string) string {
	out, _ := splitCandidates(sdp)
	return out
}

// splitCandidates takes the candidate lines out of an SDP, as candidates of
// their media section.
func splitCandidates(sdp string) (string, []webrtc.ICECandidateInit) {
	lines := strings.SplitAfter(sdp, "\n")
	var kept strings.Builder
	var found []webrtc.ICECandidateInit
	mid, index := "", -1
	for _, line := range lines {
		text := strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(text, "m="):
			index++
			mid = ""
		case strings.HasPrefix(text, "a=mid:"):
			mid = strings.TrimPrefix(text, "a=mid:")
		case strings.HasPrefix(text, "a=candidate:"):
			c := webrtc.ICECandidateInit{Candidate: strings.TrimPrefix(text, "a=")}
			if mid != "" {
				m := mid
				c.SDPMid = &m
			}
			if index >= 0 {
				i := uint16(index)
				c.SDPMLineIndex = &i
			}
			found = append(found, c)
			continue
		case text == "a=end-of-candidates":
			continue
		}
		kept.WriteString(line)
	}
	return kept.String(), found
}

// addRemote takes one of the viewer's candidates, or holds it back while the
// stage does not let its class in.
func (s *Session) addRemote(c webrtc.ICECandidateInit) {
	s.mu.Lock()
	path := candidatePath(c.Candidate)
	if s.stage == stageNear && path != pathNear {
		s.heldRemote = append(s.heldRemote, c)
		s.mu.Unlock()
		return
	}
	if s.stage == stageRelay && path != pathRelay {
		// After the restart every pair goes through a relay: this end pairs
		// all its addresses with the viewer's relay ones (and with the
		// viewer's checks through this end's relay).
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	_ = s.pc.AddICECandidate(c)
}

// widen lets every candidate through, those held back first.
func (s *Session) widen() {
	s.mu.Lock()
	if s.stage != stageNear {
		s.mu.Unlock()
		return
	}
	s.stage = stageAll
	local, remote := s.heldLocal, s.heldRemote
	s.heldLocal, s.heldRemote = nil, nil
	s.mu.Unlock()
	for i := range local {
		s.cfg.Signal(Signal{Type: "ice", Candidate: &local[i]})
	}
	for _, c := range remote {
		_ = s.pc.AddICECandidate(c)
	}
}

// watchPaths runs the stages from the viewer's first answer: the near head
// start, then one restart over the relay if the link is not up by fallOver.
func (s *Session) watchPaths() {
	start := time.Now()
	wait := func(until time.Duration) bool {
		t := time.NewTimer(time.Until(start.Add(until)))
		defer t.Stop()
		select {
		case <-s.ctx.Done():
			return false
		case <-t.C:
			return true
		}
	}
	if !wait(nearHeadStart) {
		return
	}
	if state := s.pc.ICEConnectionState(); state != webrtc.ICEConnectionStateConnected && state != webrtc.ICEConnectionStateCompleted {
		s.widen()
	}
	if !wait(fallOver) {
		return
	}
	s.mu.Lock()
	up := s.linked
	s.mu.Unlock()
	if up && !restartAlways {
		return
	}
	s.restart()
}

// restart is the one ICE restart of a view not linked by fallOver: over the
// relay when this computer has one (this end's relay addresses only), else
// over every address again.
func (s *Session) restart() {
	s.mu.Lock()
	if hasTURN(s.cfg.ICEServers) {
		s.stage = stageRelay
	} else {
		s.stage = stageAll
	}
	s.heldLocal, s.heldRemote = nil, nil
	s.remoteSet = false
	s.mu.Unlock()
	s.mark("restart")
	if err := s.offer(&webrtc.OfferOptions{ICERestart: true}); err != nil {
		s.cancel(err)
	}
}
