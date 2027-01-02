// Package screencast sends a screen to a viewer as pushed video over WebRTC.
//
// The computer encodes the picture as one low-latency H.264 stream and sends
// each picture the moment it changes, without waiting to be asked; the viewer
// plays it in a <video> element with the platform's decoder. Media and input
// travel as SRTP and SCTP over UDP (DTLS-encrypted end to end, so a TURN relay
// in the middle cannot read them); only the signalling (the offer, the answer
// and the candidates) rides the authenticated Mewla link, which binds the
// DTLS fingerprints in them to the paired device.
//
// The person's input comes back on two data channels as RFB client messages,
// the same bytes every screen backend already takes: "input" (reliable,
// ordered) carries keys, button changes, the wheel and the clipboard;
// "pointer" (unordered, never retransmitted) carries pointer moves only.
package screencast

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/cc"
	"github.com/pion/interceptor/pkg/gcc"
	"github.com/pion/rtcp"
	"github.com/pion/transport/v5"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"golang.org/x/net/proxy"
)

// Config is what a session needs from its caller.
type Config struct {
	// Standby negotiates the transport without an attached view.
	Standby *Standby
	Source  Source
	// NewEncoder makes this computer's encoder (VideoToolbox on a Mac); nil
	// uses ffmpeg.
	NewEncoder func(kbps int) (Encoder, error)
	// Input takes the person's RFB client messages (KeyEvent, PointerEvent,
	// ClientCutText), whole and in order. Nil: the view is for watching.
	Input func(msg []byte) error
	// Scroll takes the person's scrolls by picture pixels (Mewla's client
	// message 250: x, y, then signed dx and dy; +dy scrolls down, as a wheel
	// turned toward the person). Non-nil, the offer says fine_scroll and the
	// viewer sends them instead of wheel notches.
	Scroll func(x, y, dx, dy int) error
	// Clipboard is the clipboard of the screen shown: the offer says
	// clipboard, the person's paste becomes it and what they copy there goes
	// back to the viewer. Nil: a screen with none to share (the viewer types
	// a paste instead).
	Clipboard Clipboard
	// Terminal says whether the app in front is a terminal, on a computer
	// whose shortcuts are elsewhere than a terminal's (a Mac); nil otherwise.
	// It is asked often, on one goroutine.
	Terminal func() bool
	// Cursor says the video carries the computer's own cursor: the offer
	// tells the viewer, which then draws no arrow of its own.
	Cursor bool
	// Signal sends a signalling message to the viewer over the Mewla link.
	Signal func(v any)
	// Stats hears what the stream did, about once a second.
	Stats func(Stats)
	// Mark hears, once each, "connected" when the link to the viewer is up
	// and "first_frame" when the first picture after that went out (nil:
	// nobody listens): the moments the view's one log line times. Also
	// "ice" when ICE first connects, and "pair" each time the picture goes
	// over another pair (the first, and each move to a better one).
	// "tap", "tap_capture" and "tap_frame" time the first primary press,
	// the next source change and when it (or a newer picture) went out.
	Mark func(mark string)
	// LoopbackOnly offers this computer's loopback address only (a daemon
	// reachable from this computer alone).
	LoopbackOnly bool
	// ICEServers are STUN and TURN servers to gather through, when any.
	ICEServers []webrtc.ICEServer
	// ViewerICEServers are the servers the offer gives the viewer (nil:
	// ICEServers): a TURN credential of its own, since one holds only a few
	// allocations and each peer takes one per TURN address.
	ViewerICEServers []webrtc.ICEServer
	// RelayFrom is the local address this computer reached its relay from
	// over UDP (the server's relay probe): its UDP TURN socket binds there
	// only, one relay candidate (relayBindAddress picks another when ICE
	// does not gather on it: a proxy's TUN). nil (not probed yet): every
	// address ICE gathers on binds one.
	RelayFrom net.IP
	// NoRelay hears that gathering ended without a relay candidate though
	// ICEServers has a TURN server (the server's choice of transport to the
	// relay was wrong: it asks again).
	NoRelay func()
	// RelayMaxKbps is the most the relay's TURN carries for one allocation
	// (0: no cap): while the picture goes through it, the video stays under.
	RelayMaxKbps int
	// SignOffer and VerifyAnswer bind the DTLS fingerprints to identities:
	// SignOffer signs the offer's (as this computer; the viewer checks it
	// with the computer's key from pairing) and VerifyAnswer checks the
	// viewer's signature over the answer's (as its paired device) before the
	// answer is used. The DTLS handshake then holds each side to them.
	SignOffer    func(fingerprints []string) (any, error)
	VerifyAnswer func(fingerprints []string, authorization string) error

	// net replaces the computer's network (tests: a virtual, lossy one).
	net transport.Net
	// gathered hears that gathering ended, after NoRelay was decided (tests).
	gathered func()
	// waitPermissions has the TURN socket leave its permissions to the relay
	// (tests: the wait turnpermit.go takes away).
	waitPermissions bool
	// dialTURN dials TURN over TCP and TLS (tests: a turns: name that
	// resolves to a local relay with a test certificate).
	dialTURN proxy.Dialer
}

// Stats is one second of the stream, in the fields the viewer's Connection
// panel reads (the RFB stream's names where they mean the same).
type Stats struct {
	Transport string `json:"transport"`
	Route     string `json:"route,omitempty"`
	// Pair names the pair the picture goes over: its candidates' kinds (pairName).
	Pair      string  `json:"pair,omitempty"`
	Encoder   string  `json:"encoder,omitempty"`
	Updates   int     `json:"updates"`
	Video     int     `json:"video"`
	Bytes     int     `json:"bytes"`
	EncodeMs  float64 `json:"encode_ms"`
	EncodeMax float64 `json:"encode_max_ms"`
	RTTMs     float64 `json:"rtt_ms"`
	// ICEWaitMs is the longest a read of ICE's stats waited for the ICE
	// agent's loop in this second (probePath): how late ICE handled its
	// checks and answers. Tens of ms at most on a healthy link.
	ICEWaitMs float64 `json:"ice_wait_ms"`
	Kbps      int     `json:"kbps"`
	Keys      int     `json:"key_frames"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
}

// Signal is a signalling message, in either direction.
type Signal struct {
	Type      string                   `json:"type"` // "rtc" or "ice"
	SDPType   string                   `json:"sdp_type,omitempty"`
	SDP       string                   `json:"sdp,omitempty"`
	Candidate *webrtc.ICECandidateInit `json:"candidate,omitempty"`
	// ICEServers, on the offer, are the STUN and TURN servers the viewer
	// gathers through too (the relay's TURN, when there is one).
	ICEServers []webrtc.ICEServer `json:"ice_servers,omitempty"`
	// Assertion, on the offer, is the computer's signature over the offer's
	// DTLS fingerprints (Config.SignOffer); Authorization, on the answer, the
	// viewer device's over the answer's (Config.VerifyAnswer).
	Assertion     any    `json:"assertion,omitempty"`
	Authorization string `json:"authorization,omitempty"`
	// FineScroll and Cursor, on the offer: the computer takes pixel scrolls
	// (Config.Scroll), and its video carries its own cursor (Config.Cursor).
	// Cursor is always said on an offer (an older computer's offer has no
	// cursor, and its video may carry one); nil elsewhere.
	FineScroll bool  `json:"fine_scroll,omitempty"`
	Cursor     *bool `json:"cursor,omitempty"`
	// Stamps, on the offer: the computer takes the viewer's time of a press
	// (Mewla's message 249) and keeps presses that arrive bunched as far
	// apart as the person made them.
	Stamps bool `json:"stamps,omitempty"`
	// Clipboard, on the offer: the computer takes and gives clipboards
	// (Mewla's message 248, clipboard.go).
	Clipboard bool `json:"clipboard,omitempty"`
}

const (
	minInterval = time.Second / 60 // at most 60 pictures a second
	// stillFor is how long a still picture keeps being sent after the last
	// change, so the encoder sharpens it (each repeat refines what the last
	// one left blurred); stillEvery is how often in that time.
	stillFor   = time.Second
	stillEvery = 100 * time.Millisecond
	// Bit rates in kbit/s: where a session starts and its bounds.
	startKbps = 6000
	minKbps   = 300
	maxKbps   = 20000
	// riseAfterLoss is how long after the viewer lost a picture an encoder
	// whose rate costs a key frame may rise in motion.
	riseAfterLoss = 5 * time.Second
	// blindBytes is a second's video that the estimator should have heard
	// about (a still screen sends less).
	blindBytes = 20_000
)

// Session is one viewer's stream.
type Session struct {
	cfg   Config
	pc    *webrtc.PeerConnection
	track *webrtc.TrackLocalStaticSample
	enc   Encoder
	bwe   chan cc.BandwidthEstimator

	ctx    context.Context
	cancel context.CancelCauseFunc

	mu        sync.Mutex
	remoteSet bool
	pending   []webrtc.ICECandidateInit
	needKey   bool
	lastKey   time.Time
	// lostAt is when the viewer last asked for a picture it lost (PLI, FIR).
	lostAt time.Time
	// linked: the link to the viewer has been up (Config.Mark "connected").
	linked bool
	// pair names the pair the picture goes over (pairName), for Stats.
	pair    string
	trace   *pathTrace
	chooser *pathChooser
	// retired are the far ends retired this view (retire.go): one at most.
	retired *retiredEnds
	// path is the latest probePath reading; probing is when the probe in
	// flight began (zero: none), iceWait the longest a probe waited since
	// the last stats tick took it.
	path    pathReading
	probing time.Time
	iceWait time.Duration

	// kick asks for a picture now (the viewer connected and needs a key frame).
	kick chan struct{}

	inMu        sync.Mutex
	clip        clipState
	input       *webrtc.DataChannel // the "input" channel, for this computer's clipboard
	mask        byte
	lastSeq     uint32
	tapped      bool // first primary press, under inMu
	awaitChange atomic.Bool
	// stamp is the viewer's time of the press that comes next (Mewla's
	// message 249), and press the last press passed on: its viewer time and
	// when it was passed on here (keepApart).
	stamp     uint32
	stamped   bool
	press     uint32
	pressAt   time.Time
	pressSeen bool
	// pressX and pressY are where the last press was.
	pressX, pressY int
}

// Start makes the peer, its video track and data channels, and sends the
// offer through cfg.Signal. The session ends with ctx, Close, or a lost link.
func Start(ctx context.Context, cfg Config) (*Session, error) {
	if cfg.Standby != nil {
		cfg.Input = cfg.Standby.deliver
		cfg.Source = nil
		cfg.Clipboard = nil
		cfg.Terminal = nil
		cfg.Scroll = nil
	}
	var enc Encoder
	var err error
	if cfg.NewEncoder != nil {
		enc, err = cfg.NewEncoder(startKbps)
	} else {
		enc, err = newFFmpegEncoder(startKbps)
	}
	if err != nil {
		return nil, err
	}
	s := &Session{cfg: cfg, enc: enc, bwe: make(chan cc.BandwidthEstimator, 1), kick: make(chan struct{}, 1), trace: newPathTrace()}
	s.ctx, s.cancel = context.WithCancelCause(ctx)
	if err := s.setup(); err != nil {
		enc.Close()
		s.cancel(err)
		if s.pc != nil {
			_ = s.pc.Close()
		}
		return nil, err
	}
	go func() {
		<-s.ctx.Done()
		s.trace.finish(s.pc)
		_ = s.pc.Close()
	}()
	go s.run()
	go s.probePath()
	if cfg.Clipboard != nil && cfg.Input != nil {
		go cfg.Clipboard.Watch(s.ctx, s.copied)
	}
	if cfg.Terminal != nil && cfg.Input != nil {
		go s.watchTerminal()
	}
	return s, nil
}

// pathReading is what probePath last read of the picture's path.
type pathReading struct {
	route string
	rtt   float64
}

// probePath reads the picture's path once a second (route) on a goroutine
// of its own. Every read of ICE's stats waits its turn on the ICE agent's one
// loop, and that loop can be held for seconds (a TURN write to a peer the
// relay refuses waits a round trip to the relay, each time: 12-01). The
// pictures never wait on it: the sending loop takes the last reading. How
// long a read waited goes in the stats (ICEWaitMs), the loop's own delay,
// which is also how late every ICE check and its answer were handled.
func (s *Session) probePath() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
		start := time.Now()
		s.mu.Lock()
		s.probing = start
		s.mu.Unlock()
		route, rtt := s.route()
		s.mu.Lock()
		s.path = pathReading{route: route, rtt: rtt}
		s.probing = time.Time{}
		s.iceWait = max(s.iceWait, time.Since(start))
		s.mu.Unlock()
	}
}

// takePath is the last path reading and the longest a probe waited since the
// last call (a probe still waiting counts as far as it got).
func (s *Session) takePath() (pathReading, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	wait := s.iceWait
	if !s.probing.IsZero() {
		wait = max(wait, time.Since(s.probing))
	}
	s.iceWait = 0
	return s.path, wait
}

// mark tells Config.Mark, when set.
func (s *Session) mark(name string) {
	if s.cfg.Mark != nil {
		s.cfg.Mark(name)
	}
}

// Done is closed when the session ends; Err says why.
func (s *Session) Done() <-chan struct{} { return s.ctx.Done() }

func (s *Session) Err() error { return context.Cause(s.ctx) }

// Trace is how the view's path came about (pathTrace), for the daemon's log:
// taken as the session ended (it waits a moment for that after Close).
func (s *Session) Trace() string { return s.trace.report() }

// rateCostsKey reports whether enc changes its bit rate only with a key frame.
func rateCostsKey(enc Encoder) bool {
	r, ok := enc.(interface{ RateCostsKeyFrame() bool })
	return ok && r.RateCostsKeyFrame()
}

// ErrViewerLost ends a session whose link to the viewer failed (ICE): the
// phone's network went away under it.
var ErrViewerLost = errors.New("the connection to the viewer failed")

// ErrEncoder ends a session whose encoder failed (with every fallback).
var ErrEncoder = errors.New("The computer could not encode its screen")

// Close ends the session.
func (s *Session) Close() { s.cancel(errors.New("closed")) }

func (s *Session) setup() error {
	m := &webrtc.MediaEngine{}
	feedback := []webrtc.RTCPFeedback{{Type: "nack"}, {Type: "nack", Parameter: "pli"}, {Type: "ccm", Parameter: "fir"}, {Type: "transport-cc"}}
	if err := m.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
			SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f", RTCPFeedback: feedback},
		PayloadType: 102,
	}, webrtc.RTPCodecTypeVideo); err != nil {
		return err
	}
	if err := m.RegisterHeaderExtension(webrtc.RTPHeaderExtensionCapability{URI: playoutDelayURI}, webrtc.RTPCodecTypeVideo); err != nil {
		return err
	}
	reg := &interceptor.Registry{}
	reg.Add(playoutDelayFactory{})
	if err := webrtc.ConfigureRTCPReports(reg); err != nil {
		return err
	}
	// The link's capacity, from the viewer's transport-wide feedback. No
	// pacer: a picture leaves at once, the encoder's rate is what follows the
	// link.
	congestion, err := cc.NewInterceptor(func() (cc.BandwidthEstimator, error) {
		return gcc.NewSendSideBWE(gcc.SendSideBWEInitialBitrate(startKbps*1000), gcc.SendSideBWEMinBitrate(minKbps*1000),
			gcc.SendSideBWEMaxBitrate(maxKbps*1000), gcc.SendSideBWEPacer(gcc.NewNoOpPacer()))
	})
	if err != nil {
		return err
	}
	congestion.OnNewPeerConnection(func(_ string, e cc.BandwidthEstimator) {
		select {
		case s.bwe <- e:
		default:
		}
	})
	reg.Add(congestion)
	// After the estimator, so its packets already carry the sequence numbers it reads.
	if err := webrtc.ConfigureTWCCHeaderExtensionSender(m, reg); err != nil {
		return err
	}
	// Outermost: a resent packet takes a new sequence number and passes the
	// estimator, which then counts it. Inside them, a resend kept its first
	// number, came a queue late, and read to the estimator as a link always
	// overused (it held a thin link's rate at its floor).
	if err := webrtc.ConfigureNack(m, reg); err != nil {
		return err
	}

	var se webrtc.SettingEngine
	// UDP, and TCP to a TURN server for networks that block UDP.
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6, webrtc.NetworkTypeTCP4})
	se.SetICETimeouts(4*time.Second, 10*time.Second, time.Second)
	// How long a working pair waits before this end (the controlling one)
	// takes it, by its kind. Pion waits 1 s on a peer-reflexive address, and
	// a phone's WebView hides its host addresses, so every view waited that
	// second with a working pair in hand (rig 11-29: pair valid 190 ms after
	// the answer, nominated 1.1 s after it). A tenth of a second lets a
	// better pair proven at the same moment win; a relay waits a little
	// longer for a direct pair (Pion: 2 s).
	se.SetSrflxAcceptanceMinWait(100 * time.Millisecond)
	se.SetPrflxAcceptanceMinWait(100 * time.Millisecond)
	se.SetRelayAcceptanceMinWait(600 * time.Millisecond)
	// Take the first path that works and keep looking for a better one (paths.go).
	s.retired = &retiredEnds{}
	s.chooser = &pathChooser{event: s.trace.event, retired: s.retired}
	if err := pathSettings(&se, s.chooser); err != nil {
		return err
	}
	// TURN over TCP and TLS, dialed here, its first permissions answered (turnstream.go).
	var passwords func(string) (string, bool)
	if !s.cfg.waitPermissions {
		passwords = turnPasswords(s.cfg.ICEServers)
	}
	refused := func(code int) { s.trace.event(fmt.Sprintf("relay_refused:%d", code)) }
	if passwords != nil || s.cfg.dialTURN != nil {
		se.SetICEProxyDialer(newTURNDialer(s.cfg.ICEServers, passwords, refused, s.cfg.dialTURN))
	}
	// The system's network (or a test's), with retired ends' checks dropped (retire.go).
	netw, err := newRetiringNet(s.cfg.net, s.retired)
	if err != nil {
		return err
	}
	// One relay candidate, whose permissions never hold ICE (turnpermit.go).
	netw.password, netw.refused = passwords, refused
	if s.cfg.net != nil {
		netw.relayFrom = s.cfg.RelayFrom // a test's
	} else if s.cfg.RelayFrom != nil && !s.cfg.LoopbackOnly {
		netw.relayFrom = relayBindAddress(s.cfg.RelayFrom)
	}
	se.SetNet(netw)
	if s.cfg.net != nil {
		// A test's virtual network: its own addresses, no filters.
	} else if s.cfg.LoopbackOnly {
		se.SetIncludeLoopbackCandidate(true)
		se.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() })
	} else {
		se.SetInterfaceFilter(func(name string) bool { return !skippedInterface(name) })
		se.SetIPFilter(func(ip net.IP) bool { return !proxyTUN(ip) })
		// The LAN over TCP too, for a phone whose VPN takes its UDP (paths.go).
		if mux := sharedTCPMux(); mux != nil {
			se.SetICETCPMux(mux)
		}
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(reg), webrtc.WithSettingEngine(se))
	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: s.cfg.ICEServers})
	if err != nil {
		return err
	}
	s.pc = pc
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		s.trace.event("link:" + state.String())
		switch state {
		case webrtc.PeerConnectionStateConnected:
			// Pictures sent before this went nowhere: start with a key frame.
			s.mu.Lock()
			s.needKey = true
			s.lastKey = time.Time{}
			first := !s.linked
			s.linked = true
			s.mu.Unlock()
			if first {
				s.mark("connected")
			}
			select {
			case s.kick <- struct{}{}:
			default:
			}
		case webrtc.PeerConnectionStateFailed:
			s.cancel(ErrViewerLost)
		case webrtc.PeerConnectionStateClosed:
			s.cancel(errors.New("closed"))
		}
	})
	relayed := false
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			// Gathering done: no relay candidate through a TURN server given is the server's to hear.
			if !relayed && s.cfg.NoRelay != nil && hasTURN(s.cfg.ICEServers) {
				s.cfg.NoRelay()
			}
			if s.cfg.gathered != nil {
				s.cfg.gathered()
			}
			return
		}
		if c.Typ == webrtc.ICECandidateTypeRelay {
			relayed = true
		}
		init := c.ToJSON()
		s.trace.candidate(true, candidateKind(c.Typ.String(), c.Address))
		s.cfg.Signal(Signal{Type: "ice", Candidate: &init})
	})
	pc.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		s.trace.event("ice:" + state.String())
		if state == webrtc.ICEConnectionStateConnected {
			s.mark("ice")
		}
	})
	// The pair the picture goes over, as ICE takes it and moves it (renomination).
	pc.SCTP().Transport().ICETransport().OnSelectedCandidatePairChange(func(p *webrtc.ICECandidatePair) {
		name := pairName(p.Local, p.Remote)
		s.chooser.selected(p)
		s.mu.Lock()
		s.pair = name
		s.mu.Unlock()
		s.trace.event("pair:" + strings.ReplaceAll(name, " ", ","))
		s.mark("pair")
	})

	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000}, "video", "screen")
	if err != nil {
		return err
	}
	s.track = track
	sender, err := pc.AddTransceiverFromTrack(track, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly})
	if err != nil {
		return err
	}
	go s.readRTCP(sender.Sender())

	if s.cfg.Input != nil {
		ordered := true
		input, err := pc.CreateDataChannel("input", &webrtc.DataChannelInit{Ordered: &ordered})
		if err != nil {
			return err
		}
		s.input = input
		input.OnMessage(func(msg webrtc.DataChannelMessage) { s.reliable(msg.Data) })
		unordered, none := false, uint16(0)
		pointer, err := pc.CreateDataChannel("pointer", &webrtc.DataChannelInit{Ordered: &unordered, MaxRetransmits: &none})
		if err != nil {
			return err
		}
		pointer.OnMessage(func(msg webrtc.DataChannelMessage) { s.move(msg.Data) })
	}

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		return err
	}
	offerSDP := pc.LocalDescription().SDP
	var assertion any
	if s.cfg.SignOffer != nil {
		if assertion, err = s.cfg.SignOffer(Fingerprints(offerSDP)); err != nil {
			return err
		}
	}
	viewerServers := s.cfg.ViewerICEServers
	if viewerServers == nil {
		viewerServers = s.cfg.ICEServers
	}
	s.cfg.Signal(Signal{Type: "rtc", SDPType: "offer", SDP: offerSDP, ICEServers: viewerServers, Assertion: assertion, FineScroll: s.cfg.Scroll != nil && s.cfg.Input != nil, Cursor: &s.cfg.Cursor, Stamps: s.cfg.Input != nil, Clipboard: s.cfg.Clipboard != nil && s.cfg.Input != nil})
	return nil
}

// HandleSignal takes the viewer's answer and candidates.
func (s *Session) HandleSignal(raw []byte) error {
	var msg Signal
	if err := json.Unmarshal(raw, &msg); err != nil {
		return err
	}
	switch msg.Type {
	case "rtc":
		if msg.SDPType != "answer" {
			return errors.New("expected an answer")
		}
		s.mu.Lock()
		answered := s.remoteSet
		s.mu.Unlock()
		if answered {
			return errors.New("the viewer has answered already")
		}
		if s.cfg.VerifyAnswer != nil {
			if err := s.cfg.VerifyAnswer(Fingerprints(msg.SDP), msg.Authorization); err != nil {
				s.cancel(err)
				return err
			}
		}
		for _, line := range strings.Split(msg.SDP, "\n") {
			if strings.HasPrefix(line, "a=candidate:") {
				s.trace.candidate(false, lineKind(strings.TrimSpace(line)))
			}
		}
		s.trace.event("answer")
		if err := s.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: msg.SDP}); err != nil {
			return err
		}
		s.mu.Lock()
		s.remoteSet = true
		pending := s.pending
		s.pending = nil
		s.mu.Unlock()
		for _, c := range pending {
			_ = s.pc.AddICECandidate(c)
		}
	case "ice":
		if msg.Candidate == nil {
			return nil
		}
		s.trace.candidate(false, lineKind(msg.Candidate.Candidate))
		s.mu.Lock()
		if !s.remoteSet {
			s.pending = append(s.pending, *msg.Candidate)
			s.mu.Unlock()
			return nil
		}
		s.mu.Unlock()
		return s.pc.AddICECandidate(*msg.Candidate)
	}
	return nil
}

// readRTCP turns the viewer's requests for a picture it can decode from (a
// lost one) into a key frame.
func (s *Session) readRTCP(sender *webrtc.RTPSender) {
	for {
		pkts, _, err := sender.ReadRTCP()
		if err != nil {
			return
		}
		for _, p := range pkts {
			switch p.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				s.mu.Lock()
				s.needKey = true
				s.lostAt = time.Now()
				s.mu.Unlock()
			}
		}
	}
}

// hasTURN is whether servers has a TURN server.
func hasTURN(servers []webrtc.ICEServer) bool {
	for _, server := range servers {
		for _, u := range server.URLs {
			if strings.HasPrefix(u, "turn:") || strings.HasPrefix(u, "turns:") {
				return true
			}
		}
	}
	return false
}

// turnPasswords gives the TURN servers' passwords by username.
func turnPasswords(servers []webrtc.ICEServer) func(string) (string, bool) {
	passwords := map[string]string{}
	for _, server := range servers {
		if password, ok := server.Credential.(string); ok && server.Username != "" {
			passwords[server.Username] = password
		}
	}
	return func(username string) (string, bool) {
		password, ok := passwords[username]
		return password, ok
	}
}

// RelayBindAddresses are the addresses a view's UDP socket to the relay can
// bind to, best first: the IPv4 addresses of the interfaces ICE gathers on
// (not a proxy's TUN, which ICE leaves out), private ones first, no
// link-local or carrier-grade NAT one (a tailnet's). The server's relay probe
// asks the relay over UDP from these, as ICE will: a proxy's TUN can take what
// an unbound socket sends and drop what one bound here sends (mihomo, 12-01).
func RelayBindAddresses() []net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var private, other []net.IP
	for _, iface := range ifaces {
		if skippedInterface(iface.Name) || iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok || proxyTUN(n.IP) {
				continue
			}
			v4 := n.IP.To4()
			switch {
			case v4 == nil || v4.IsLinkLocalUnicast() || cgnat.Contains(v4):
			case v4.IsPrivate():
				private = append(private, v4)
			default:
				other = append(other, v4)
			}
		}
	}
	return append(private, other...)
}

// relayBindAddress is from when ICE gathers on it (the probe's answer), else
// nil: every address binds a socket to the relay.
func relayBindAddress(from net.IP) net.IP {
	for _, ip := range RelayBindAddresses() {
		if ip.Equal(from) {
			return ip
		}
	}
	return nil
}

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

// skippedInterface is an interface ICE does not gather on: containers' and
// virtual machines' bridges.
func skippedInterface(name string) bool {
	for _, skip := range []string{"docker", "br-", "veth", "virbr", "vmnet", "vboxnet"} {
		if strings.HasPrefix(name, skip) {
			return true
		}
	}
	return false
}

// ICEServersFor turns a relay's TURN URLs and credential into the servers both
// peers gather through: TURN as given, and STUN on each UDP TURN address (a
// direct path through NAT when one exists).
func ICEServersFor(urls []string, username, password string) []webrtc.ICEServer {
	if len(urls) == 0 {
		return nil
	}
	var stun []string
	for _, u := range urls {
		if strings.HasPrefix(u, "turn:") && !strings.Contains(u, "transport=tcp") {
			host := strings.TrimPrefix(u, "turn:")
			if i := strings.IndexByte(host, '?'); i >= 0 {
				host = host[:i]
			}
			stun = append(stun, "stun:"+host)
		}
	}
	servers := []webrtc.ICEServer{{URLs: urls, Username: username, Credential: password}}
	if len(stun) > 0 {
		servers = append(servers, webrtc.ICEServer{URLs: stun})
	}
	return servers
}

// ---- input --------------------------------------------------------------

// reliable takes a sequence number and whole RFB messages.
func (s *Session) reliable(data []byte) {
	if len(data) < 4 {
		return
	}
	seq := binary.BigEndian.Uint32(data)
	msgs := data[4:]

	s.inMu.Lock()
	defer s.inMu.Unlock()
	if s.cfg.Standby != nil && !s.cfg.Standby.accepts(seq) {
		return
	}
	s.lastSeq = seq
	for len(msgs) > 0 {
		n := rfbLength(msgs)
		if n <= 0 || n > len(msgs) {
			return // not a message this channel carries: drop the rest
		}
		msg := msgs[:n]
		msgs = msgs[n:]
		if msg[0] == stampMessage {
			// Mewla's own: never passed on as an RFB message.
			s.stamp, s.stamped = binary.BigEndian.Uint32(msg[4:]), true
			continue
		}
		if msg[0] == clipboardMessage {
			// Mewla's own: never passed on as an RFB message.
			s.clipboardPiece(msg)
			continue
		}
		s.clipboardActs(msg)
		if msg[0] == 5 {
			if !s.tapped && msg[1]&^s.mask&1 != 0 {
				s.tapped = true
				s.mark("tap")
				s.awaitChange.Store(true)
			}
			if msg[1]&^s.mask&0b111 != 0 {
				s.keepApart(int(binary.BigEndian.Uint16(msg[2:])), int(binary.BigEndian.Uint16(msg[4:])))
			}
			s.mask = msg[1]
		}
		if msg[0] == scrollMessage {
			// Mewla's own: never passed on as an RFB message.
			if s.cfg.Scroll == nil {
				continue
			}
			x, y := int(binary.BigEndian.Uint16(msg[2:])), int(binary.BigEndian.Uint16(msg[4:]))
			dx, dy := int(int16(binary.BigEndian.Uint16(msg[6:]))), int(int16(binary.BigEndian.Uint16(msg[8:])))
			if err := s.cfg.Scroll(x, y, dx, dy); err != nil {
				s.cancel(err)
				return
			}
			continue
		}
		if err := s.cfg.Input(msg); err != nil {
			s.cancel(err)
			return
		}
	}
}

// move takes a pointer move: a sequence number, x and y. One sent before the
// last reliable message arrived late and is dropped; the buttons are the ones
// the reliable channel last set, never the move's own.
func (s *Session) move(data []byte) {
	if len(data) != 8 {
		return
	}
	seq := binary.BigEndian.Uint32(data)
	s.inMu.Lock()
	defer s.inMu.Unlock()
	if s.cfg.Standby != nil && !s.cfg.Standby.accepts(seq) {
		return
	}
	if int32(seq-s.lastSeq) < 0 {
		return
	}
	msg := []byte{5, s.mask, data[4], data[5], data[6], data[7]}
	if err := s.cfg.Input(msg); err != nil {
		s.cancel(err)
	}
}

// stampMessage is Mewla's client message for the viewer's time of the press
// that follows it: type, 3 bytes of padding, milliseconds (uint32, the
// viewer's own clock, wrapping), big-endian. A viewer sends it only when the
// offer says stamps.
const stampMessage = 249

// apartUpTo is how far apart, at most, presses that arrive bunched are kept,
// as the person made them: more than any double-click time, so taps the
// person made a second apart never land as one double or triple click after
// the link stalled and let them through at once (12-01: the owner's taps
// on a Mac reached the page in bursts 4–12 ms apart).
const apartUpTo = 600 * time.Millisecond

// apartWithin is how near (framebuffer pixels) a press must be to the last
// one to count as a second click of it: further than any system's
// double-click slop, at twice the scale.
const apartWithin = 16

// keepApart waits, before a press is passed on, until it is as far from the
// last press as the viewer made them, up to apartUpTo: what is on the other
// end (an app counting a double click, the X server, macOS) sees the
// person's timing, not the link's. Only a press at the last one's place can
// become its double click, so only that one waits: a press elsewhere goes at
// once, or one stall would hold back every tap after it while the person
// keeps tapping (12-18: +270 ms on each tap after one loss on a 4G-like
// link). A press without a stamp goes at once.
func (s *Session) keepApart(x, y int) {
	stamp, stamped := s.stamp, s.stamped
	s.stamped = false
	now := time.Now()
	samePlace := s.pressSeen && abs(x-s.pressX) <= apartWithin && abs(y-s.pressY) <= apartWithin
	if stamped && s.pressSeen && samePlace {
		apart := min(time.Duration(stamp-s.press)*time.Millisecond, apartUpTo)
		if wait := apart - now.Sub(s.pressAt); wait > 0 {
			var ended <-chan struct{}
			if s.ctx != nil {
				ended = s.ctx.Done()
			}
			t := time.NewTimer(wait)
			select {
			case <-t.C:
			case <-ended:
				t.Stop()
			}
			now = time.Now()
		}
	}
	s.press, s.pressAt, s.pressSeen = stamp, now, stamped
	s.pressX, s.pressY = x, y
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// scrollMessage is Mewla's client message for a scroll by picture pixels:
// type, padding, x, y (uint16), dx, dy (int16), big-endian. RFB leaves message
// types from 128 to vendors; a viewer sends it only when the offer says
// fine_scroll.
const scrollMessage = 250

// rfbLength is the length of the RFB client message msg starts with, or 0.
func rfbLength(msg []byte) int {
	switch msg[0] {
	case scrollMessage:
		return 10
	case stampMessage:
		return 8
	case 4: // KeyEvent
		return 8
	case 5: // PointerEvent
		return 6
	case clipboardMessage:
		if len(msg) < clipHead {
			return 0
		}
		n := binary.BigEndian.Uint32(msg[4:])
		if n > 64<<10 {
			return 0
		}
		return clipHead + int(n)
	case 6: // ClientCutText
		if len(msg) < 8 {
			return 0
		}
		n := binary.BigEndian.Uint32(msg[4:])
		if n > 1<<20 {
			return 0
		}
		return 8 + int(n)
	}
	return 0
}

// ---- pictures -------------------------------------------------------------

func (s *Session) runFrames(ctx context.Context, source Source) {
	// The newest picture, pulled from the source as it changes; an older one
	// not yet sent is replaced, never queued.
	pictures := make(chan Picture, 1)
	// Track the source sequence, not the next write. A queued picture or
	// a repeat to sharpen still text can predate the person's press.
	var tapSeq atomic.Uint64
	// free holds the buffers of pictures done with (replaced unsent, or sent
	// and since replaced): the copies reuse them instead of a new picture's
	// worth of garbage each time the screen changes.
	free := make(chan []byte, 3)
	recycle := func(pix []byte) {
		select {
		case free <- pix:
		default:
		}
	}
	captureDone := make(chan struct{})
	if s.cfg.Standby != nil {
		defer func() { <-captureDone }()
	}
	go func() {
		defer close(captureDone)
		var after uint64
		for {
			p, err := source.Next(ctx, after)
			if err != nil {
				if ctx.Err() == nil {
					s.cancel(err)
				}
				return
			}
			after = p.Seq
			if s.awaitChange.Load() {
				s.awaitChange.Store(false)
				s.mark("tap_capture")
				tapSeq.Store(p.Seq)
			}
			n := p.Height * p.Stride
			var buf []byte
			select {
			case buf = <-free:
			default:
			}
			if cap(buf) < n {
				buf = make([]byte, n)
			}
			p.Pix = append(buf[:0], p.Pix[:n]...)
			select {
			case old := <-pictures:
				recycle(old.Pix)
			default:
			}
			pictures <- p
		}
	}()
	var (
		last     *Picture
		pending  *Picture
		lastSent time.Time
		// shown: a picture went out after the link was up (Config.Mark "first_frame").
		shown     bool
		changedAt time.Time
		estimator cc.BandwidthEstimator
		kbps      = startKbps
		ceiling   = maxKbps
		rateAt    time.Time
		st        = statsWindow{start: time.Now()}
		// blindCap holds the rate under what the link took while the
		// estimator could not see it (see the stats tick).
		blindCap = maxKbps
		heard    string
		minRTT   float64
		deaf     bool // the estimator heard nothing new in the last second of video
		// budget is what the link may take now, in bytes, at the rate the
		// video is held to; below zero, what went over it. An encoder over
		// its rate (VA-API at its coarsest on a screen in full motion) then
		// sends fewer pictures, never more than the link carries.
		budget   float64
		budgetAt time.Time
	)
	// held is the rate the link is held to: what the estimator says it
	// carries (an encoder's own rate may lag it, or overshoot), under the
	// ceiling and blindCap.
	held := func() int {
		if estimator == nil {
			return min(kbps, ceiling)
		}
		if deaf {
			return max(minKbps, min(ceiling, blindCap))
		}
		return max(minKbps, min(ceiling, blindCap, estimator.GetTargetBitrate()/1000))
	}
	refill := func(now time.Time) {
		rate := float64(held()) * 125 // bytes a second
		if budgetAt.IsZero() {
			budget = rate / 4
		} else {
			budget = min(rate/4, budget+now.Sub(budgetAt).Seconds()*rate)
		}
		budgetAt = now
	}
	// overBudget is how long until the link has taken what went over it.
	overBudget := func(now time.Time) time.Duration {
		refill(now)
		if budget >= 0 {
			return 0
		}
		return time.Duration(-budget / (float64(held()) * 125) * float64(time.Second))
	}
	defer func() {
		if s.cfg.Standby != nil && estimator != nil {
			select {
			case s.bwe <- estimator:
			default:
			}
		}
	}()
	tick := time.NewTicker(stillEvery)
	defer tick.Stop()
	statsTick := time.NewTicker(time.Second)
	defer statsTick.Stop()
	send := func(p *Picture) {
		if ctx.Err() != nil {
			return
		}
		now := time.Now()
		s.mu.Lock()
		// A lost picture is answered with a key frame at most once a second:
		// on a lossy link more would only add to the loss.
		key := s.needKey && now.Sub(s.lastKey) > time.Second
		if key {
			s.needKey = false
			s.lastKey = now
		}
		lostAt := s.lostAt
		s.mu.Unlock()
		// Follow the link: a lower rate at once, a higher one when it holds;
		// never over the ceiling (the relay's, when the picture goes through it).
		if kbps > ceiling {
			kbps = ceiling
			rateAt = now
			s.enc.SetBitrate(kbps)
		}
		if estimator != nil {
			target := held()
			// An encoder that changes its rate only with a key frame (ffmpeg)
			// drops at most every 2 s. It rises at once when a key frame is due
			// anyway or the screen is still; in motion, it pays a key frame for
			// it, so only on a link the estimator hears and that lost no
			// picture for a while (a big key frame on a link that just lost
			// packets loses more), and to twice its rate at most.
			restarts := rateCostsKey(s.enc)
			dropAfter, quiet, step := 500*time.Millisecond, true, target
			if restarts {
				dropAfter, quiet = 2*time.Second, key || now.Sub(changedAt) > stillFor
				if !quiet && !deaf && now.Sub(lostAt) > riseAfterLoss {
					quiet, step = true, min(target, kbps*2)
				}
			}
			drop := target < kbps*6/10 && now.Sub(rateAt) > dropAfter
			rise := target > kbps*14/10 && now.Sub(rateAt) > 3*time.Second && quiet
			if rise {
				target = step
			}
			if drop || rise {
				kbps = target
				rateAt = now
				s.enc.SetBitrate(kbps)
				if restarts {
					// Its next picture is a key frame: it answers a lost one too.
					s.mu.Lock()
					s.needKey, s.lastKey = false, now
					s.mu.Unlock()
				}
			}
		}
		start := time.Now()
		au, err := s.enc.Encode(*p, key)
		took := time.Since(start)
		if err != nil {
			logger.Error("screencast encode failed", applog.Err(err))
			s.cancel(fmt.Errorf("%w: %v", ErrEncoder, err))
			return
		}
		if ctx.Err() != nil {
			return
		}
		if len(au) == 0 {
			return // the encoder skipped it; the stream is as it was
		}
		var dur time.Duration
		if !lastSent.IsZero() {
			dur = now.Sub(lastSent)
		}
		lastSent = now
		if last != nil && !sameBuffer(last.Pix, p.Pix) && (pending == nil || !sameBuffer(last.Pix, pending.Pix)) {
			recycle(last.Pix)
		}
		last = p
		if err := s.track.WriteSample(media.Sample{Data: au, Duration: dur}); err != nil {
			return
		}
		if p := s.cfg.Standby; p != nil {
			p.written.Add(1)
		}
		if seq := tapSeq.Load(); seq != 0 && p.Seq >= seq {
			tapSeq.Store(0)
			s.mark("tap_frame")
		}
		if !shown {
			s.mu.Lock()
			shown = s.linked
			s.mu.Unlock()
			if shown {
				s.mark("first_frame")
			}
		}
		// A key frame may go over, by a second's worth at most: a lost
		// picture is always repaired, and the pictures after it wait.
		refill(time.Now())
		budget = max(budget-float64(len(au)), -float64(held())*125)
		st.add(len(au), took, key || nalStartsKey(au))
	}
	var wait <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-s.bwe:
			estimator = e
		case <-statsTick.C:
			// The estimator learns the link from the viewer's feedback, but
			// only on the last 250 packets sent (Pion keeps no more): when
			// more are on the way (a long path at a high rate, or a queue: a
			// relay over TCP, 600 ms and 600 KB, holds 900), every report is
			// on packets it has forgotten; after heavy loss it can stop
			// reading for seconds too. It then holds its rate while the
			// picture freezes. While it hears nothing new as the video goes
			// out, the round trip says instead, from the rate the link was
			// held to: well over its lowest (a queue), the rate halves each
			// second; near it, it rises a tenth, to half again the encoder's
			// rate at most; with no reading yet, it holds. Once the estimator
			// hears again, the rate rises a quarter a second and the
			// estimator, which now sees a queue grow, takes over.
			reading, iceWait := s.takePath()
			route, rtt := reading.route, reading.rtt
			if rtt > 0 && (minRTT == 0 || rtt < minRTT) {
				minRTT = rtt
			}
			if estimator != nil {
				was := held()
				m := estimator.GetStats()
				now := fmt.Sprint(m["delayMeasurement"], m["delayEstimate"], m["averageLoss"])
				// Pictures from before the link was up went nowhere: nothing
				// to hear about.
				deaf = now == heard && shown && st.bytes > blindBytes
				switch {
				case now != heard:
					blindCap = min(maxKbps, blindCap*5/4+1)
				case !deaf:
				case rtt == 0:
					blindCap = was
				case rtt < minRTT+max(30, minRTT/4):
					// A step at a time: never half again over the rate the
					// encoder is at, which the link has carried.
					blindCap = min(maxKbps, kbps*3/2, was*11/10+1)
				default:
					blindCap = max(minKbps, was/2)
				}
				heard = now
			}
			ceiling = maxKbps
			if route == "relay" && s.cfg.RelayMaxKbps > 0 {
				// Headroom for the packets' own headers (RTP, SRTP, UDP, TURN).
				ceiling = max(minKbps, s.cfg.RelayMaxKbps*85/100)
			}
			if kbps > ceiling {
				kbps = ceiling
				rateAt = time.Now()
				s.enc.SetBitrate(kbps)
			}
			if s.cfg.Stats != nil {
				out := st.flush(kbps)
				out.Encoder = s.enc.Name()
				if last != nil {
					out.Width, out.Height = last.Width&^1, last.Height&^1
				}
				out.Route, out.RTTMs = route, rtt
				out.ICEWaitMs = float64(iceWait.Microseconds()) / 1000
				s.mu.Lock()
				out.Pair = s.pair
				s.mu.Unlock()
				s.cfg.Stats(out)
			}
		case <-s.kick:
			if p := pending; p != nil {
				pending, wait = nil, nil
				send(p)
			} else if last != nil {
				send(last)
			}
		case <-tick.C:
			// The first second of stillness: send the still picture again
			// so it sharpens, and a key frame when the viewer lost one.
			s.mu.Lock()
			needKey := s.needKey
			s.mu.Unlock()
			if last == nil || pending != nil || (time.Since(changedAt) > stillFor && !needKey) || time.Since(lastSent) < stillEvery ||
				(!needKey && overBudget(time.Now()) > 0) {
				continue
			}
			send(last)
		case p := <-pictures:
			changedAt = time.Now()
			if pending != nil && (last == nil || !sameBuffer(last.Pix, pending.Pix)) {
				recycle(pending.Pix) // replaced before it went out
			}
			pending = &p
			if wait != nil {
				continue // already due
			}
			if d := max(minInterval-time.Since(lastSent), overBudget(time.Now())); d > 0 {
				wait = time.After(d)
				continue
			}
			pending = nil
			send(&p)
		case <-wait:
			wait = nil
			if d := overBudget(time.Now()); d > 0 && pending != nil {
				wait = time.After(d)
				continue
			}
			if p := pending; p != nil {
				pending = nil
				send(p)
			}
		}
	}
}

// sameBuffer says whether a and b share their backing array.
func sameBuffer(a, b []byte) bool {
	return cap(a) > 0 && cap(b) > 0 && &a[:cap(a)][cap(a)-1] == &b[:cap(b)][cap(b)-1]
}

func nalStartsKey(au []byte) bool { return len(au) > 4 && au[4]&0x1f == 7 }

// route names the path the picture takes (as clientaddr does for requests)
// and the link's round trip.
func (s *Session) route() (string, float64) {
	sctp := s.pc.SCTP()
	if sctp == nil {
		return "", 0
	}
	pair, err := sctp.Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || pair == nil {
		return "", 0
	}
	route := "direct"
	if pair.Local.Typ == webrtc.ICECandidateTypeRelay || pair.Remote.Typ == webrtc.ICECandidateTypeRelay {
		route = "relay"
	} else if ip := net.ParseIP(pair.Remote.Address); ip != nil {
		route = clientaddr.Kind(ip)
	}
	// The round trip of that pair (with renomination more than one pair has been nominated).
	stats := s.pc.GetStats()
	at := func(id string, c *webrtc.ICECandidate) bool {
		st, ok := stats[id].(webrtc.ICECandidateStats)
		return ok && st.IP == c.Address && st.Port == int32(c.Port)
	}
	var rtt float64
	for _, v := range stats {
		p, ok := v.(webrtc.ICECandidatePairStats)
		if ok && p.CurrentRoundTripTime > 0 && at(p.LocalCandidateID, pair.Local) && at(p.RemoteCandidateID, pair.Remote) {
			rtt = p.CurrentRoundTripTime * 1000
			s.chooser.measured(p.CurrentRoundTripTime, p.RequestsSent, p.ResponsesReceived)
		}
	}
	s.retireIfDear(stats, pair)
	return route, rtt
}

type statsWindow struct {
	start  time.Time
	frames int
	keys   int
	bytes  int
	encode []time.Duration
}

func (w *statsWindow) add(n int, took time.Duration, key bool) {
	w.frames++
	w.bytes += n
	if key {
		w.keys++
	}
	w.encode = append(w.encode, took)
}

func (w *statsWindow) flush(kbps int) Stats {
	out := Stats{Transport: "webrtc", Updates: w.frames, Video: w.frames, Bytes: w.bytes, Kbps: kbps, Keys: w.keys}
	if len(w.encode) > 0 {
		sort.Slice(w.encode, func(i, j int) bool { return w.encode[i] < w.encode[j] })
		out.EncodeMs = float64(w.encode[len(w.encode)/2].Microseconds()) / 1000
		out.EncodeMax = float64(w.encode[len(w.encode)-1].Microseconds()) / 1000
	}
	*w = statsWindow{start: time.Now(), encode: w.encode[:0]}
	return out
}
