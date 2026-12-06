package screencast

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/logging"
	"github.com/pion/transport/v5/vnet"
	"github.com/pion/turn/v5"
	"github.com/pion/webrtc/v4"
)

// homeWithVPN is the owner's network on 11-29 (Screen views 21:24-23:21): the
// computer and the phone on one home LAN, every public path far (the phone's
// VPN app and the computer's mihomo send what leaves them through a proxy
// node: round trips of 470-660 ms), and the relay's TURN behind that far route
// too. lanOpen makes the LAN path between them carry packets: until then the
// LAN drops what goes directly between the two (the LAN pair delayed).
type homeWithVPN struct {
	computer, phone *vnet.Net
	turnURL         string
	user, pass      string
	lanOpen         func()
	// stats hears the session's stats (startVPNView), when set.
	stats func(Stats)
	// waitPermissions: the computer's TURN client waits for each permission
	// (as before turnpermit.go).
	waitPermissions bool
	// noRelay hears a view gather no relay candidate, when set.
	noRelay func()
	// gathered hears the computer's gathering end, when set.
	gathered func()
}

// relayRefusesPrivate has the relay's TURN refuse permissions for private
// peers (403), as Mewla's relay did until 12-01.
func relayRefusesPrivate(_ net.Addr, peer net.IP) bool { return !peer.IsPrivate() }

func newHomeWithVPN(t *testing.T, oneWay time.Duration, permit ...func(net.Addr, net.IP) bool) *homeWithVPN {
	t.Helper()
	logs := logging.NewDefaultLoggerFactory()
	logs.DefaultLogLevel = logging.LogLevelError
	h := &homeWithVPN{user: "viewer", pass: "secret"}
	wan, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: "1.2.3.0/24", MinDelay: oneWay, LoggerFactory: logs})
	if err != nil {
		t.Fatal(err)
	}
	lan, err := vnet.NewRouter(&vnet.RouterConfig{
		CIDR: "192.168.1.0/24", StaticIPs: []string{"1.2.3.100"}, LoggerFactory: logs,
		NATType: &vnet.NATType{Mode: vnet.NATModeNormal, MappingBehavior: vnet.EndpointIndependent, FilteringBehavior: vnet.EndpointIndependent},
	})
	if err != nil {
		t.Fatal(err)
	}
	var open atomic.Bool
	h.lanOpen = func() { open.Store(true) }
	lan.AddChunkFilter(func(c vnet.Chunk) bool {
		if open.Load() {
			return true
		}
		src, dst := c.SourceAddr().(*net.UDPAddr), c.DestinationAddr().(*net.UDPAddr)
		home := func(a *net.UDPAddr) bool { return a != nil && a.IP.To4() != nil && a.IP.To4()[0] == 192 }
		return !(home(src) && home(dst))
	})
	if err := wan.AddRouter(lan); err != nil {
		t.Fatal(err)
	}
	if h.computer, err = vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{"192.168.1.2"}}); err != nil {
		t.Fatal(err)
	}
	if h.phone, err = vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{"192.168.1.3"}}); err != nil {
		t.Fatal(err)
	}
	relayNet, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{"1.2.3.4"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []*vnet.Net{h.computer, h.phone} {
		if err := lan.AddNet(n); err != nil {
			t.Fatal(err)
		}
	}
	if err := wan.AddNet(relayNet); err != nil {
		t.Fatal(err)
	}
	if err := wan.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wan.Stop() })

	conn, err := relayNet.ListenPacket("udp4", "1.2.3.4:3478")
	if err != nil {
		t.Fatal(err)
	}
	key := turn.GenerateAuthKey(h.user, "mewla", h.pass)
	server, err := turn.NewServer(turn.ServerConfig{
		Realm:         "mewla",
		LoggerFactory: logs,
		AuthHandler: func(ra *turn.RequestAttributes) (string, []byte, bool) {
			return ra.Username, key, ra.Username == h.user
		},
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: conn, RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{
			RelayAddress: net.ParseIP("1.2.3.4"), Address: "1.2.3.4", Net: relayNet,
		}, PermissionHandler: append(permit, nil)[0]}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	h.turnURL = "turn:1.2.3.4:3478?transport=udp"
	return h
}

// vpnView is one view on homeWithVPN, from the viewer's answer: when the
// picture came, and the pairs the viewer was on.
type vpnView struct {
	mu       sync.Mutex
	answered time.Time
	pictures []time.Time
	pairs    []string // "at kind": the viewer's selected pair, as it changed
	session  *Session
	viewer   *webrtc.PeerConnection
	marks    []string
}

func (v *vpnView) since(at time.Time) time.Duration {
	if v.answered.IsZero() {
		return 0
	}
	return at.Sub(v.answered).Round(10 * time.Millisecond)
}

// firstPicture is when the viewer had its third frame, after the answer (0: none).
func (v *vpnView) firstPicture() time.Duration {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.pictures) < 3 {
		return 0
	}
	return v.since(v.pictures[2])
}

// picturesAfter counts the frames the viewer had after `after` from the answer.
func (v *vpnView) picturesAfter(after time.Duration) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	n := 0
	for _, at := range v.pictures {
		if v.since(at) > after {
			n++
		}
	}
	return n
}

// pairNow is the kind of the viewer's selected pair now ("lan", "far", "relay" or "").
func (v *vpnView) pairNow() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.pairs) == 0 {
		return ""
	}
	last := v.pairs[len(v.pairs)-1]
	return last[strings.LastIndex(last, " ")+1:]
}

func (v *vpnView) story() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return fmt.Sprintf("pairs %v, marks %v, %d frames", v.pairs, v.marks, len(v.pictures))
}

// vpnPairKind names a viewer's pair by where it goes.
func vpnPairKind(p *webrtc.ICECandidatePair) string {
	switch {
	case p == nil:
		return ""
	case p.Local.Typ == webrtc.ICECandidateTypeRelay || p.Remote.Typ == webrtc.ICECandidateTypeRelay:
		return "relay"
	case strings.HasPrefix(p.Local.Address, "192.168.") && strings.HasPrefix(p.Remote.Address, "192.168."):
		return "lan"
	}
	return "far"
}

// startVPNView opens a view on h: the session as the daemon starts it, and a
// Pion viewer answering as the phone's page does. The viewer gives its host
// addresses (a phone's WebView gives mDNS names this end cannot resolve, and
// its LAN pair forms from its own checks instead; but a Pion viewer, unlike a
// browser, stops checking other pairs once it is connected, so here the
// computer must know the address to find the LAN when it comes late). A real
// browser on that path: scripts/tests/screen_path_rig.sh.
func startVPNView(ctx context.Context, t *testing.T, h *homeWithVPN) *vpnView {
	t.Helper()
	v := &vpnView{}
	servers := []webrtc.ICEServer{{URLs: []string{h.turnURL}, Username: h.user, Credential: h.pass}}
	var se webrtc.SettingEngine
	se.SetNet(h.phone)
	viewer, err := webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(webrtc.Configuration{ICEServers: servers})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = viewer.Close() })
	v.viewer = viewer
	viewer.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			pkt, _, err := track.ReadRTP()
			if err != nil {
				return
			}
			if pkt.Marker {
				v.mu.Lock()
				v.pictures = append(v.pictures, time.Now())
				v.mu.Unlock()
			}
		}
	})
	viewer.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		if state != webrtc.ICEConnectionStateConnected {
			return
		}
		ice := viewer.SCTP().Transport().ICETransport()
		note := func(p *webrtc.ICECandidatePair) {
			v.mu.Lock()
			v.pairs = append(v.pairs, fmt.Sprintf("%s %s", v.since(time.Now()), vpnPairKind(p)))
			v.mu.Unlock()
		}
		if p, err := ice.GetSelectedCandidatePair(); err == nil {
			note(p)
		}
		ice.OnSelectedCandidatePairChange(func(p *webrtc.ICECandidatePair) { note(p) })
	})

	toViewer := make(chan Signal, 256)
	src := &fakeSource{w: 320, h: 240, ch: make(chan struct{}, 1)}
	cfg := Config{
		Source: src,
		Signal: func(x any) { toViewer <- x.(Signal) },
		Mark: func(name string) {
			v.mu.Lock()
			v.marks = append(v.marks, fmt.Sprintf("%s@%s", name, v.since(time.Now())))
			v.mu.Unlock()
		},
		ICEServers:      servers,
		Stats:           h.stats,
		net:             h.computer,
		waitPermissions: h.waitPermissions,
		NoRelay:         h.noRelay,
		gathered:        h.gathered,
	}
	session, err := Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	v.session = session

	viewer.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		init := c.ToJSON()
		raw, _ := json.Marshal(Signal{Type: "ice", Candidate: &init})
		_ = session.HandleSignal(raw)
	})
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case sig := <-toViewer:
				switch sig.Type {
				case "rtc":
					if err := viewer.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: sig.SDP}); err != nil {
						t.Error(err)
						return
					}
					answer, _ := viewer.CreateAnswer(nil)
					_ = viewer.SetLocalDescription(answer)
					raw, _ := json.Marshal(Signal{Type: "rtc", SDPType: "answer", SDP: answer.SDP})
					v.mu.Lock()
					if v.answered.IsZero() {
						v.answered = time.Now()
					}
					v.mu.Unlock()
					_ = session.HandleSignal(raw)
				case "ice":
					if sig.Candidate != nil {
						_ = viewer.AddICECandidate(*sig.Candidate)
					}
				}
			}
		}
	}()
	go func() {
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				src.change()
			}
		}
	}()
	return v
}

// The owner's 23:20 views: on the home LAN with a VPN app on, the LAN path
// late (here, 4 s after the answer) and every other path far. A view gets its
// picture over whatever path works first, and is on the LAN soon after the
// LAN works, never held on a far pair, never ended for being slow.
func TestAViewOnAHomeLANWithAVPN(t *testing.T) {
	if testing.Short() {
		t.Skip("20 s")
	}
	if _, _, err := findEncoder(); err != nil {
		t.Skip(err)
	}
	h := newHomeWithVPN(t, 300*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	v := startVPNView(ctx, t, h)
	const lanAt = 4 * time.Second
	time.Sleep(lanAt + 500*time.Millisecond) // the answer comes about half a second in
	h.lanOpen()
	time.Sleep(10 * time.Second)
	t.Logf("first picture %s; %s; session %v", v.firstPicture(), v.story(), v.session.Err())
	defer func() { v.session.Close(); t.Log(v.session.Trace()) }()
	if err := v.session.Err(); err != nil {
		t.Fatalf("the view ended: %v", err)
	}
	if first := v.firstPicture(); first == 0 || first > 8*time.Second {
		t.Errorf("first picture %s after the answer, want within 8 s", first)
	}
	if kind := v.pairNow(); kind != "lan" {
		t.Errorf("on a %q pair 10 s after the LAN came up, want the LAN", kind)
	}
	if n := v.picturesAfter(lanAt + 9*time.Second); n < 5 {
		t.Errorf("%d pictures in the last second, want the picture still coming", n)
	}
}

// The owner's 12-01 views: the phone on the LAN, the relay far and refusing
// the phone's LAN address. ICE's agent loop is held most of every second (the
// computer's relay candidate writes to that address on each renomination
// round, and each write waits for the relay's refusal), so every read of
// ICE's stats waits on it: the pictures must not (they went at 7 fps), and the
// stats must say how long ICE waited.
func TestPicturesDoNotWaitOnAHeldICELoop(t *testing.T) {
	if testing.Short() {
		t.Skip("10 s")
	}
	if _, _, err := findEncoder(); err != nil {
		t.Skip(err)
	}
	h := newHomeWithVPN(t, 400*time.Millisecond, relayRefusesPrivate)
	h.waitPermissions = true // the hold this proves the pictures do not wait on
	h.lanOpen()
	var mu sync.Mutex
	var iceWait float64
	h.stats = func(st Stats) {
		mu.Lock()
		iceWait = max(iceWait, st.ICEWaitMs)
		mu.Unlock()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	v := startVPNView(ctx, t, h)
	time.Sleep(9 * time.Second)
	defer func() { v.session.Close(); t.Log(v.session.Trace()) }()
	// The source changes every 50 ms: 20 pictures a second while it moves.
	n := v.picturesAfter(4*time.Second) - v.picturesAfter(8*time.Second)
	mu.Lock()
	held := iceWait
	mu.Unlock()
	t.Logf("%d pictures from 4 s to 8 s; ICE waited up to %.0f ms; %s", n, held, v.story())
	if held < 500 {
		t.Fatalf("ICE waited at most %.0f ms: the relay's refusals did not hold its loop, so this proves nothing", held)
	}
	if n < 60 {
		t.Errorf("%d pictures in 4 s while ICE's loop was held, want at least 60 (15 a second)", n)
	}
}

// The same home, the LAN path never working (a VPN that takes LAN traffic
// too): the picture comes over the far route or the relay and stays.
func TestAViewWithAVPNAndNoLAN(t *testing.T) {
	if testing.Short() {
		t.Skip("15 s")
	}
	if _, _, err := findEncoder(); err != nil {
		t.Skip(err)
	}
	h := newHomeWithVPN(t, 300*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	v := startVPNView(ctx, t, h)
	time.Sleep(14 * time.Second)
	t.Logf("first picture %s; %s; session %v", v.firstPicture(), v.story(), v.session.Err())
	defer func() { v.session.Close(); t.Log(v.session.Trace()) }()
	if err := v.session.Err(); err != nil {
		t.Fatalf("the view ended: %v", err)
	}
	if first := v.firstPicture(); first == 0 || first > 8*time.Second {
		t.Errorf("first picture %s after the answer, want within 8 s", first)
	}
	if n := v.picturesAfter(13 * time.Second); n < 5 {
		t.Errorf("%d pictures in the last second, want the picture still coming", n)
	}
}

// The start of every view after 12-01: the phone on the LAN, the relay far
// and granting every permission. Each first write of the computer's relay
// candidate to a phone address waited a relay round trip for its permission
// on ICE's one loop (4.6 s on this machine's views). The TURN socket answers
// those itself now (turnpermit.go): ICE never waits, and the relay's pairs
// still work.
func TestICEDoesNotWaitOnTheRelaysPermissions(t *testing.T) {
	if testing.Short() {
		t.Skip("2 × 7 s")
	}
	if _, _, err := findEncoder(); err != nil {
		t.Skip(err)
	}
	run := func(wait bool) (float64, string) {
		h := newHomeWithVPN(t, 400*time.Millisecond)
		h.waitPermissions = wait
		h.lanOpen()
		var mu sync.Mutex
		var iceWait float64
		h.stats = func(st Stats) {
			mu.Lock()
			iceWait = max(iceWait, st.ICEWaitMs)
			mu.Unlock()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		v := startVPNView(ctx, t, h)
		time.Sleep(7 * time.Second)
		v.session.Close()
		trace := v.session.Trace()
		mu.Lock()
		defer mu.Unlock()
		t.Logf("wait=%v: ICE waited up to %.0f ms; %s; %s", wait, iceWait, v.story(), trace)
		return iceWait, trace
	}
	before, _ := run(true)
	after, trace := run(false)
	if before < 500 {
		t.Fatalf("ICE waited at most %.0f ms with the client's own permissions: the relay's round trip did not hold it, so this proves nothing", before)
	}
	if after > 150 {
		t.Errorf("ICE waited up to %.0f ms with the socket's answers, want under 150 (it waited %.0f ms without)", after, before)
	}
	if !strings.Contains(trace, "relay/udp>srflx/public:succeeded") {
		t.Errorf("no relay pair succeeded: the relay did not carry what followed its permission: %s", trace)
	}
}

// A TURN server the computer cannot reach: the view goes on without a relay
// candidate, and the server hears so (it then gathers through every transport).
func TestNoRelayCandidateIsTold(t *testing.T) {
	if _, _, err := findEncoder(); err != nil {
		t.Skip(err)
	}
	for _, reachable := range []bool{false, true} {
		h := newHomeWithVPN(t, 20*time.Millisecond)
		h.lanOpen()
		if !reachable {
			h.turnURL = "turn:1.2.3.4:9?transport=udp" // nothing there
		}
		told := make(chan struct{}, 1)
		h.noRelay = func() { told <- struct{}{} }
		// The end of gathering is when the computer decides, not a fixed wait (it was 10 s).
		gathered := make(chan struct{}, 1)
		h.gathered = func() { gathered <- struct{}{} }
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		v := startVPNView(ctx, t, h)
		select {
		case <-gathered:
		case <-time.After(10 * time.Second):
			t.Fatalf("gathering never ended: %s", v.session.Trace())
		}
		select {
		case <-told:
			if reachable {
				t.Errorf("told of no relay candidate though the relay was there: %s", v.session.Trace())
			}
		default:
			if !reachable {
				t.Errorf("not told of a view without a relay candidate: %s", v.session.Trace())
			}
		}
		v.session.Close()
		cancel()
	}
}
