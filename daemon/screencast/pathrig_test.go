//go:build pathrig

package screencast

// The path rig: a real Chrome viewer (libwebrtc, as the phone's WebView) on a
// made network of network namespaces (scripts/tests/screen_path_rig.sh): a
// LAN between the computer and the phone, every other path far, the relay's
// TURN behind it. TestPathRigTURN runs the relay, TestPathRigComputer the
// computer's side and the page Chrome opens; the script runs Chrome and opens
// the LAN when it says. The computer prints one line per quarter second of
// what Chrome reports (its selected pair, frames decoded) and the session's
// trace at the end.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/relay"
	"github.com/gorilla/websocket"
	"github.com/pion/logging"
	"github.com/pion/turn/v5"
	"golang.org/x/net/proxy"
)

const rigUser, rigPass = "viewer", "secret"

// rigRelaySecret is the TURN secret when the rig runs Mewla's own relay
// (PATHRIG_TURN=relay): its rules, its credentials.
var rigRelaySecret = bytes.Repeat([]byte{7}, 32)

func TestPathRigTURN(t *testing.T) {
	host, _, _ := net.SplitHostPort(os.Getenv("PATHRIG_TURN_ADDR"))
	if os.Getenv("PATHRIG_TURN") == "relay" {
		for i := range max(rigRelays(), 1) {
			cfg := relay.TURNConfig{PublicIP: net.ParseIP(host), UDPAddr: rigTURNPort(i), Secret: rigRelaySecret, Logf: t.Logf}
			if rigTCP() {
				cfg.TCPAddr = rigTURNPort(i)
			}
			srv, err := relay.StartTURN(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer srv.Close()
		}
		time.Sleep(time.Duration(rigSeconds()+20) * time.Second)
		return
	}
	var conns []turn.PacketConnConfig
	for i := range max(rigRelays(), 1) {
		conn, err := net.ListenPacket("udp4", rigTURNPort(i))
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, turn.PacketConnConfig{PacketConn: conn, RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{
			RelayAddress: net.ParseIP(host), Address: host,
		}, PermissionHandler: rigPermit})
	}
	key := turn.GenerateAuthKey(rigUser, "mewla", rigPass)
	logs := logging.NewDefaultLoggerFactory()
	logs.DefaultLogLevel = logging.LogLevelWarn
	server, err := turn.NewServer(turn.ServerConfig{
		Realm:         "mewla",
		LoggerFactory: logs,
		AuthHandler: func(ra *turn.RequestAttributes) (string, []byte, bool) {
			return ra.Username, key, ra.Username == rigUser
		},
		PacketConnConfigs: conns,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	time.Sleep(time.Duration(rigSeconds()+20) * time.Second)
}

// rigRelays is PATHRIG_RELAYS: how many relay candidates the computer gathers,
// one allocation each on its own TURN port (the owner's Mac had 4, 12-01).
func rigRelays() int {
	var n int
	fmt.Sscan(os.Getenv("PATHRIG_RELAYS"), &n)
	return n
}

// rigTURNPort is the relay's i-th address (PATHRIG_TURN_ADDR, then the ports above it).
func rigTURNPort(i int) string {
	host, port, _ := net.SplitHostPort(os.Getenv("PATHRIG_TURN_ADDR"))
	var p int
	fmt.Sscan(port, &p)
	return net.JoinHostPort(host, fmt.Sprint(p+i))
}

// rigPermit is the relay's rule for which peers an allocation may reach:
// PATHRIG_TURN_PERMIT=public refuses private ones (403), as Mewla's relay
// does (relay/turn.go publicPeer); otherwise every peer.
func rigPermit(_ net.Addr, peer net.IP) bool {
	if os.Getenv("PATHRIG_TURN_PERMIT") != "public" {
		return true
	}
	return !(peer.IsPrivate() || peer.IsLoopback() || peer.IsLinkLocalUnicast())
}

// rigRelayFrom is the address the computer leaves from toward the relay, as
// the server's relay probe finds it.
func rigRelayFrom() net.IP {
	c, err := net.Dial("udp4", os.Getenv("PATHRIG_TURN_ADDR"))
	if err != nil {
		return nil
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP
}

// rigTCP is PATHRIG_TURN_TCP=1: the computer reaches the relay (Mewla's) over
// TCP only, as behind a proxy's TUN.
func rigTCP() bool { return os.Getenv("PATHRIG_TURN_TCP") == "1" }

// rigRelayKbps is the per-allocation rate the relay tells the computer: 8000,
// as production's (-turn-kbps, and the rate the relay holds each allocation
// to); PATHRIG_RELAY_KBPS=0 tells none, and the encoder may go up to maxKbps
// through a relay that drops what goes over 8000.
func rigRelayKbps() int {
	n := 8000
	if v := os.Getenv("PATHRIG_RELAY_KBPS"); v != "" {
		fmt.Sscan(v, &n)
	}
	return n
}

// rigTURNDialer, with PATHRIG_TCP_TRACE=1, dials TURN over TCP and prints a
// line a second of the writes to it: how many, their bytes, the slowest.
func rigTURNDialer() proxy.Dialer {
	if os.Getenv("PATHRIG_TCP_TRACE") != "1" {
		return nil
	}
	return rigTracingDialer{}
}

type rigTracingDialer struct{}

func (rigTracingDialer) Dial(network, addr string) (net.Conn, error) {
	conn, err := net.Dial(network, addr)
	if err != nil {
		return nil, err
	}
	c := &rigTracedConn{Conn: conn, start: time.Now()}
	go c.report()
	return c, nil
}

type rigTracedConn struct {
	net.Conn
	start            time.Time
	mu               sync.Mutex
	writes, bytes    int
	slowest, blocked time.Duration
	closed           bool
}

func (c *rigTracedConn) Write(b []byte) (int, error) {
	at := time.Now()
	n, err := c.Conn.Write(b)
	took := time.Since(at)
	c.mu.Lock()
	c.writes++
	c.bytes += n
	c.slowest = max(c.slowest, took)
	c.blocked += took
	c.mu.Unlock()
	return n, err
}

func (c *rigTracedConn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return c.Conn.Close()
}

func (c *rigTracedConn) report() {
	for range time.Tick(time.Second) {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		fmt.Printf("RIG tcpw t=%.0fs writes=%d kbps=%d slowest=%s blocked=%s\n", time.Since(c.start).Seconds(), c.writes, c.bytes*8/1000,
			c.slowest.Round(time.Millisecond), c.blocked.Round(time.Millisecond))
		c.writes, c.bytes, c.slowest, c.blocked = 0, 0, 0, 0
		c.mu.Unlock()
	}
}

func rigSeconds() int {
	var n int
	fmt.Sscan(os.Getenv("PATHRIG_SECONDS"), &n)
	if n == 0 {
		n = 30
	}
	return n
}

func TestPathRigComputer(t *testing.T) {
	if _, _, err := findEncoder(); err != nil {
		t.Skip(err)
	}
	transport := "udp"
	if rigTCP() {
		transport = "tcp"
	}
	urls := []string{"turn:" + os.Getenv("PATHRIG_TURN_ADDR") + "?transport=" + transport}
	for i := 1; i < rigRelays(); i++ {
		urls = append(urls, "turn:"+rigTURNPort(i)+"?transport="+transport)
	}
	user, pass := rigUser, rigPass
	if os.Getenv("PATHRIG_TURN") == "relay" {
		issuer, err := relay.NewTURNIssuer(rigRelaySecret, urls, 0, rigRelayKbps())
		if err != nil {
			t.Fatal(err)
		}
		if _, user, pass, _, err = issuer.Credentials("0123456789abcdef0123456789abcdef"); err != nil {
			t.Fatal(err)
		}
	}
	servers := ICEServersFor(urls, user, pass)
	done := make(chan string, 1)
	var once sync.Once
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Println("RIG page")
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(rigPage))
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			fmt.Printf("RIG upgrade: %v\n", err)
			return
		}
		fmt.Println("RIG socket")
		defer conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(rigSeconds())*time.Second)
		defer cancel()
		var wmu sync.Mutex
		send := func(v any) {
			wmu.Lock()
			defer wmu.Unlock()
			_ = conn.WriteJSON(v)
		}
		start := time.Now()
		var answered time.Time
		since := func() string {
			if answered.IsZero() {
				return "-"
			}
			return time.Since(answered).Round(10 * time.Millisecond).String()
		}
		src := &fakeSource{w: 640, h: 400, ch: make(chan struct{}, 1)}
		taps := &tapDelays{}
		defer func() { fmt.Println("RIG taps " + taps.String()) }()
		session, err := Start(ctx, Config{
			Source:     src,
			Signal:     send,
			Mark:       func(name string) { fmt.Printf("RIG %s mark %s\n", since(), name) },
			ICEServers: servers,
			RelayFrom:  rigRelayFrom(),
			// The relay's per-allocation rate, told as production's relay tells it (PATHRIG_RELAY_KBPS=0: not told).
			RelayMaxKbps: rigRelayKbps(),
			// PATHRIG_TCP_TRACE=1: how long each write to the relay's TCP connection took.
			dialTURN: rigTURNDialer(),
			// PATHRIG_WAIT_PERMISSIONS=1: the TURN client waits for each permission (before 12-01).
			waitPermissions: os.Getenv("PATHRIG_WAIT_PERMISSIONS") == "1",
			Stats: func(st Stats) {
				fmt.Printf("RIG %s stats enc=%s pair=%s video=%d keys=%d kbps=%d sent_kbps=%d encode_max=%.0fms rtt=%.0fms ice_wait=%.0fms\n", since(), st.Encoder, strings.ReplaceAll(st.Pair, " ", ","), st.Video, st.Keys, st.Kbps, st.Bytes*8/1000, st.EncodeMax, st.RTTMs, st.ICEWaitMs)
			},
			// The page stamps a key event every 100 ms (its key: the time it was
			// sent, ms mod 2^31; the namespaces share a clock): how late a tap
			// reaches the computer.
			Input: func(msg []byte) error {
				if len(msg) == 8 && msg[0] == 4 && msg[1] == 1 {
					sent := int64(binary.BigEndian.Uint32(msg[4:]))
					taps.add(time.Now().UnixMilli()%(1<<31) - sent)
				}
				return nil
			},
		})
		if err != nil {
			fmt.Printf("RIG start: %v\n", err)
			return
		}
		fmt.Println("RIG session")
		go func() {
			tick := time.NewTicker(33 * time.Millisecond)
			defer tick.Stop()
			for ctx.Err() == nil {
				<-tick.C
				src.change()
			}
		}()
		go func() {
			<-ctx.Done()
			_ = conn.Close()
		}()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				break
			}
			var msg struct {
				Type    string `json:"type"`
				SDPType string `json:"sdp_type"`
				Pair    string `json:"pair"`
				Frames  int    `json:"frames"`
				ICE     string `json:"ice"`
				Video   string `json:"video"`
			}
			_ = json.Unmarshal(data, &msg)
			switch msg.Type {
			case "stat":
				fmt.Printf("RIG %s chrome ice=%s pair=%s frames=%d %s\n", since(), msg.ICE, rigPairKind(msg.Pair), msg.Frames, msg.Video)
			default:
				if msg.Type == "rtc" && msg.SDPType == "answer" && answered.IsZero() {
					answered = time.Now()
					fmt.Printf("RIG answer after %s\n", time.Since(start).Round(10*time.Millisecond))
				}
				if err := session.HandleSignal(data); err != nil {
					fmt.Printf("RIG signal error: %v\n", err)
				}
			}
		}
		session.Close()
		once.Do(func() { done <- session.Trace() })
	})
	l, err := net.Listen("tcp", os.Getenv("PATHRIG_HTTP_ADDR"))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = http.Serve(l, mux) }()
	fmt.Println("RIG listening")
	select {
	case trace := <-done:
		fmt.Println("RIG trace " + trace)
	case <-time.After(time.Duration(rigSeconds()+30) * time.Second):
		t.Fatal("no view")
	}
}

// tapDelays are how late the page's stamped key events came in (ms).
type tapDelays struct {
	mu sync.Mutex
	ms []int64
}

func (d *tapDelays) add(ms int64) {
	d.mu.Lock()
	d.ms = append(d.ms, ms)
	d.mu.Unlock()
}

func (d *tapDelays) String() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.ms) == 0 {
		return "n=0"
	}
	sorted := append([]int64(nil), d.ms...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	q := func(f float64) int64 { return sorted[int(f*float64(len(sorted)-1))] }
	over := 0
	for _, v := range sorted {
		if v > 250 {
			over++
		}
	}
	return fmt.Sprintf("n=%d p50=%dms p90=%dms max=%dms over250ms=%d", len(sorted), q(0.5), q(0.9), sorted[len(sorted)-1], over)
}

// rigPairKind names Chrome's selected pair ("host:…>prflx:…") by the computer's end of it.
func rigPairKind(pair string) string {
	switch {
	case pair == "":
		return "none"
	case strings.Contains(pair, "relay"):
		return "relay:" + pair
	case strings.Contains(pair, ">host:192.168.1.") || strings.Contains(pair, ">prflx:192.168.1.") || strings.Contains(pair, ":192.168.1.3>"):
		return "lan:" + pair
	}
	return "far:" + pair
}

const rigPage = `<!doctype html><meta charset="utf-8"><body><script>
const ws = new WebSocket("ws://" + location.host + "/ws");
const pc = new RTCPeerConnection({ bundlePolicy: "max-bundle" });
const video = document.createElement("video");
video.muted = true; video.autoplay = true; video.playsInline = true;
document.body.append(video);
pc.ondatachannel = (e) => {
  const ch = e.channel;
  if (ch.label !== "input") return;
  let seq = 0;
  ch.onopen = () => setInterval(() => {
    if (ch.readyState !== "open") return;
    const b = new DataView(new ArrayBuffer(12));
    b.setUint32(0, ++seq); b.setUint8(4, 4); b.setUint8(5, 1); b.setUint32(8, Date.now() % 2147483648);
    ch.send(b.buffer);
  }, 100);
};
pc.ontrack = (e) => { video.srcObject = new MediaStream([e.track]); video.play().catch(() => {}); };
pc.onicecandidate = (e) => ws.send(JSON.stringify({ type: "ice", candidate: e.candidate ? e.candidate.toJSON() : null }));
const pending = [];
ws.onmessage = async (m) => {
  const msg = JSON.parse(m.data);
  try {
    if (msg.type === "rtc" && msg.sdp_type === "offer") {
      if (Array.isArray(msg.ice_servers) && msg.ice_servers.length) {
        pc.setConfiguration({ ...pc.getConfiguration(), iceServers: msg.ice_servers.map((s) => ({ urls: s.urls, username: s.username, credential: s.credential })) });
      }
      await pc.setRemoteDescription({ type: "offer", sdp: msg.sdp });
      for (const c of pending.splice(0)) await pc.addIceCandidate(c).catch(() => {});
      const answer = await pc.createAnswer();
      await pc.setLocalDescription(answer);
      ws.send(JSON.stringify({ type: "rtc", sdp_type: "answer", sdp: pc.localDescription.sdp }));
    } else if (msg.type === "ice" && msg.candidate) {
      if (!pc.remoteDescription) pending.push(msg.candidate);
      else await pc.addIceCandidate(msg.candidate).catch(() => {});
    }
  } catch (e) { ws.send(JSON.stringify({ type: "stat", pair: "error " + e, frames: 0, ice: pc.iceConnectionState })); }
};
setInterval(async () => {
  if (ws.readyState !== 1) return;
  const stats = await pc.getStats();
  const byId = new Map();
  stats.forEach((r) => byId.set(r.id, r));
  let pair = null, frames = 0, video = "";
  stats.forEach((r) => {
    if (r.type === "transport" && r.selectedCandidatePairId) pair = byId.get(r.selectedCandidatePairId);
    if (r.type === "inbound-rtp" && r.kind === "video") {
      frames = r.framesDecoded || 0;
      // Where frames stop: received, dropped, lost packets, resends asked, key frames asked, freezes, bytes.
      video = "recv=" + (r.framesReceived || 0) + " dropped=" + (r.framesDropped || 0) + " lost=" + (r.packetsLost || 0) +
        " nack=" + (r.nackCount || 0) + " pli=" + (r.pliCount || 0) + " freezes=" + (r.freezeCount || 0) +
        " bytes=" + (r.bytesReceived || 0) + " jb_ms=" + Math.round(1000 * (r.jitterBufferDelay || 0) / Math.max(1, r.jitterBufferEmittedCount || 0));
    }
  });
  let desc = "";
  if (pair) {
    const l = byId.get(pair.localCandidateId), r = byId.get(pair.remoteCandidateId);
    desc = l.candidateType + ":" + (l.address || "?") + ">" + r.candidateType + ":" + (r.address || "?") + "/" + (r.protocol || "?") + " rtt=" + pair.currentRoundTripTime;
  }
  ws.send(JSON.stringify({ type: "stat", pair: desc, frames, ice: pc.iceConnectionState, video }));
}, 250);
</script>`
