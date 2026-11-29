package screencast

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/relay"
	"github.com/pion/webrtc/v4"
)

func TestAddressPaths(t *testing.T) {
	for address, want := range map[string]string{
		"192.168.110.9": pathNear, "10.0.0.2": pathNear, "100.106.5.18": pathNear, "127.0.0.1": pathNear,
		"fe80::1": pathNear, "6c1f2a9e-0b6e-4a43-9d9e-1f8c7f1b2c3d.local": pathNear,
		"171.216.78.133": pathPublic, "2408:8456::1": pathPublic,
	} {
		if got := addressPath(address); got != want {
			t.Errorf("%s: %s, want %s", address, got, want)
		}
	}
	for line, want := range map[string]string{
		"candidate:1 1 udp 2122260223 192.168.110.9 54321 typ host generation 0":                              pathNear,
		"candidate:2 1 udp 1686052607 171.216.78.133 5699 typ srflx raddr 192.168.110.9 rport 54321":          pathPublic,
		"candidate:3 1 udp 41885439 47.1.2.3 3478 typ relay raddr 171.216.78.133 rport 5699":                  pathRelay,
		"candidate:4 1 udp 2122260223 3b4c1d2e-aaaa-bbbb-cccc-1234567890ab.local 50000 typ host generation 0": pathNear,
	} {
		if got := candidatePath(line); got != want {
			t.Errorf("%q: %s, want %s", line, got, want)
		}
	}
}

func TestSplitCandidates(t *testing.T) {
	sdp := "v=0\r\nm=video 9 UDP/TLS/RTP/SAVPF 102\r\na=mid:0\r\na=candidate:1 1 udp 1 192.168.1.2 5000 typ host\r\na=end-of-candidates\r\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\na=mid:1\r\na=candidate:2 1 udp 1 8.8.8.8 6000 typ srflx raddr 192.168.1.2 rport 5000\r\n"
	rest, found := splitCandidates(sdp)
	if len(found) != 2 || *found[0].SDPMid != "0" || *found[1].SDPMid != "1" || *found[1].SDPMLineIndex != 1 {
		t.Fatalf("found %+v", found)
	}
	if want := "v=0\r\nm=video 9 UDP/TLS/RTP/SAVPF 102\r\na=mid:0\r\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\na=mid:1\r\n"; rest != want {
		t.Fatalf("rest %q", rest)
	}
}

// A viewer on the computer's LAN gets near addresses only for a head start: the public ones (here, made up) are
// held back both ways, so a public pair cannot be proven first, and given after it when no near pair came up.
func TestANearViewerGetsAHeadStart(t *testing.T) {
	if _, _, err := findEncoder(); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var mu sync.Mutex
	var sent []Signal
	session, err := Start(ctx, Config{
		Source: &fakeSource{w: 320, h: 240, ch: make(chan struct{}, 1)},
		Signal: func(v any) {
			mu.Lock()
			sent = append(sent, v.(Signal))
			mu.Unlock()
		},
		LoopbackOnly: true,
		Near:         true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	// A candidate this end gathered from the internet (Pion's loopback-only setup gathers none).
	public := webrtc.ICECandidateInit{Candidate: "candidate:9 1 udp 1686052607 171.216.78.133 5699 typ srflx raddr 127.0.0.1 rport 5000"}
	session.mu.Lock()
	session.heldLocal = append(session.heldLocal, public) // as OnICECandidate holds one in the near stage
	session.mu.Unlock()

	viewer, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	var offer Signal
	deadline := time.Now().Add(5 * time.Second)
	for offer.SDP == "" && time.Now().Before(deadline) {
		mu.Lock()
		for _, s := range sent {
			if s.Type == "rtc" {
				offer = s
			}
		}
		mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	if err := viewer.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer.SDP}); err != nil {
		t.Fatal(err)
	}
	answer, _ := viewer.CreateAnswer(nil)
	_ = viewer.SetLocalDescription(answer)
	raw, _ := json.Marshal(Signal{Type: "rtc", SDPType: "answer", SDP: answer.SDP})
	if err := session.HandleSignal(raw); err != nil {
		t.Fatal(err)
	}
	theirs, _ := json.Marshal(Signal{Type: "ice", Candidate: &webrtc.ICECandidateInit{Candidate: "candidate:7 1 udp 1686052607 203.0.113.9 7000 typ srflx raddr 10.0.0.2 rport 7000"}})
	_ = session.HandleSignal(theirs)

	held := func() (int, int) {
		session.mu.Lock()
		defer session.mu.Unlock()
		return len(session.heldLocal), len(session.heldRemote)
	}
	if local, remote := held(); local != 1 || remote != 1 {
		t.Fatalf("held %d of this end's and %d of the viewer's, want the public one each", local, remote)
	}
	for _, s := range sentNow(&mu, &sent) {
		if s.Type == "ice" && s.Candidate != nil && candidatePath(s.Candidate.Candidate) != pathNear {
			t.Fatalf("a public candidate went out in the head start: %s", s.Candidate.Candidate)
		}
	}
	// No near pair here (the viewer's candidates never reach it): after the head start every address goes.
	time.Sleep(nearHeadStart + 300*time.Millisecond)
	if local, remote := held(); local != 0 || remote != 0 {
		t.Fatalf("still held %d and %d after the head start", local, remote)
	}
	gone := false
	for _, s := range sentNow(&mu, &sent) {
		if s.Type == "ice" && s.Candidate != nil && s.Candidate.Candidate == public.Candidate {
			gone = true
		}
	}
	if !gone {
		t.Fatal("the held public candidate never went out")
	}
}

func sentNow(mu *sync.Mutex, sent *[]Signal) []Signal {
	mu.Lock()
	defer mu.Unlock()
	return append([]Signal(nil), *sent...)
}

// A view whose first try does not link (here the two ends never learn each other's addresses, as when a pair that
// answers ICE's checks never carries DTLS) restarts over the relay at fallOver, on the same peer connection, and
// gets its picture: one restart, the route a relay.
func TestAViewNotLinkedRestartsOverTheRelay(t *testing.T) {
	if _, _, err := findEncoder(); err != nil {
		t.Skip(err)
	}
	secret := []byte("0123456789abcdef0123456789abcdef")
	cert, _ := testCertificate(t, "turn.relay.test")
	turnServer, err := relay.StartTURN(relay.TURNConfig{
		PublicIP: net.IPv4(127, 0, 0, 1), UDPAddr: "127.0.0.1:0", TCPAddr: "127.0.0.1:0", Secret: secret,
		TLSAddr: "127.0.0.1:0", TLS: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer turnServer.Close()
	udp, _, _ := turnServer.Addrs()
	issuer, err := relay.NewTURNIssuer(secret, []string{"turn:" + udp + "?transport=udp"}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	urls, user, pass, _, err := issuer.Credentials("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	viewer, err := webrtc.NewPeerConnection(webrtc.Configuration{ICEServers: []webrtc.ICEServer{{URLs: []string{"turn:" + udp + "?transport=udp"}, Username: user, Credential: pass}}})
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	var frames atomic.Int64
	viewer.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			pkt, _, err := track.ReadRTP()
			if err != nil {
				return
			}
			if pkt.Marker {
				frames.Add(1)
			}
		}
	})
	var marks sync.Map
	toViewer := make(chan Signal, 128)
	src := &fakeSource{w: 320, h: 240, ch: make(chan struct{}, 1)}
	session, err := Start(ctx, Config{
		Source:       src,
		Signal:       func(v any) { toViewer <- v.(Signal) },
		Mark:         func(name string) { marks.Store(name, time.Now()) },
		LoopbackOnly: true,
		ICEServers:   ICEServersFor(urls, user, pass),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	// The viewer trades candidates only from the second offer on.
	var offers atomic.Int32
	viewer.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil || offers.Load() < 2 {
			return
		}
		init := c.ToJSON()
		raw, _ := json.Marshal(Signal{Type: "ice", Candidate: &init})
		_ = session.HandleSignal(raw)
	})
	var answeredAt time.Time
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case sig := <-toViewer:
				switch sig.Type {
				case "rtc":
					n := offers.Add(1)
					if err := viewer.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: sig.SDP}); err != nil {
						t.Error(err)
						return
					}
					answer, _ := viewer.CreateAnswer(nil)
					_ = viewer.SetLocalDescription(answer)
					raw, _ := json.Marshal(Signal{Type: "rtc", SDPType: "answer", SDP: withoutCandidates(answer.SDP)})
					if n == 1 {
						answeredAt = time.Now()
					}
					if err := session.HandleSignal(raw); err != nil {
						t.Errorf("answer %d: %v", n, err)
					}
				case "ice":
					if sig.Candidate != nil && offers.Load() >= 2 {
						_ = viewer.AddICECandidate(*sig.Candidate)
					}
				}
			}
		}
	}()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for frames.Load() < 3 {
		select {
		case <-tick.C:
			src.change()
		case <-ctx.Done():
			t.Fatalf("no picture after the restart (offers %d)", offers.Load())
		}
	}
	if offers.Load() != 2 {
		t.Fatalf("%d offers, want the first and one restart", offers.Load())
	}
	if _, ok := marks.Load("restart"); !ok {
		t.Fatal("no restart marked")
	}
	linked, _ := marks.Load("connected")
	took := linked.(time.Time).Sub(answeredAt)
	if took > fallOver+2*time.Second {
		t.Fatalf("linked %s after the answer", took)
	}
	if route, _ := session.route(); route != "relay" {
		t.Fatalf("route %q, want relay", route)
	}
	session.mu.Lock()
	pair := session.pair
	session.mu.Unlock()
	t.Logf("linked %s after the first answer over %s", took.Round(10*time.Millisecond), pair)
}
