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
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/logging"
	"github.com/pion/turn/v5"
)

const rigUser, rigPass = "viewer", "secret"

func TestPathRigTURN(t *testing.T) {
	conn, err := net.ListenPacket("udp4", os.Getenv("PATHRIG_TURN_ADDR"))
	if err != nil {
		t.Fatal(err)
	}
	host, _, _ := net.SplitHostPort(os.Getenv("PATHRIG_TURN_ADDR"))
	key := turn.GenerateAuthKey(rigUser, "mewla", rigPass)
	logs := logging.NewDefaultLoggerFactory()
	logs.DefaultLogLevel = logging.LogLevelWarn
	server, err := turn.NewServer(turn.ServerConfig{
		Realm:         "mewla",
		LoggerFactory: logs,
		AuthHandler: func(ra *turn.RequestAttributes) (string, []byte, bool) {
			return ra.Username, key, ra.Username == rigUser
		},
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: conn, RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{
			RelayAddress: net.ParseIP(host), Address: host,
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	time.Sleep(time.Duration(rigSeconds()+20) * time.Second)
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
	servers := ICEServersFor([]string{"turn:" + os.Getenv("PATHRIG_TURN_ADDR") + "?transport=udp"}, rigUser, rigPass)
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
		session, err := Start(ctx, Config{
			Source:     src,
			Signal:     send,
			Mark:       func(name string) { fmt.Printf("RIG %s mark %s\n", since(), name) },
			ICEServers: servers,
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
			}
			_ = json.Unmarshal(data, &msg)
			switch msg.Type {
			case "stat":
				fmt.Printf("RIG %s chrome ice=%s pair=%s frames=%d\n", since(), msg.ICE, rigPairKind(msg.Pair), msg.Frames)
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
  let pair = null, frames = 0;
  stats.forEach((r) => {
    if (r.type === "transport" && r.selectedCandidatePairId) pair = byId.get(r.selectedCandidatePairId);
    if (r.type === "inbound-rtp" && r.kind === "video") frames = r.framesDecoded || 0;
  });
  let desc = "";
  if (pair) {
    const l = byId.get(pair.localCandidateId), r = byId.get(pair.remoteCandidateId);
    desc = l.candidateType + ":" + (l.address || "?") + ">" + r.candidateType + ":" + (r.address || "?") + "/" + (r.protocol || "?") + " rtt=" + pair.currentRoundTripTime;
  }
  ws.send(JSON.stringify({ type: "stat", pair: desc, frames, ice: pc.iceConnectionState }));
}, 250);
</script>`
