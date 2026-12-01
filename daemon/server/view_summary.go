package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/screencast"
	"github.com/gorilla/websocket"
)

// viewSummary is what one Screen view (the computer's screen or an agent's
// display) did, for the one line the daemon logs when it ends: how soon the
// first picture went out and was shown, the frame rate and bandwidth, the
// freezes the phone saw, the path and why it ended. Numbers only: nothing
// the person typed or saw.
type viewSummary struct {
	mu      sync.Mutex
	device  string
	view    string
	path    string
	started time.Time
	// offer and answer are when the computer's offer went out and the
	// viewer's answer came back (zero until then): with firstVideo they split
	// the time to the first picture into the computer's start (TURN
	// credentials, encoder, offer), the phone's (its viewer, its signature)
	// and the link's (ICE, DTLS, the first key frame).
	offer, answer time.Time
	// linked and shown are when the link to the viewer came up and the first
	// picture after it went out (screencast.Config.Mark).
	linked, shown time.Time
	// ice is when ICE first connected (before the link: connected is after
	// DTLS); pairs counts the pairs the picture went over (the first, then
	// each move to a better one: screencast paths.go).
	ice   time.Time
	pairs int
	// firstVideo is the stats tick that first carried a frame (zero until
	// then), where the frame rate is counted from.
	firstVideo time.Time
	// lastVideo is when the last stats tick that carried frames ended.
	lastVideo           time.Time
	frames, keys, bytes int
	encoder, route      string
	pair                string
	width, height       int
	rttMax              float64
	// iceWaitMax is the longest a read of ICE's stats waited on the ICE
	// agent's loop (screencast.Stats.ICEWaitMs): ICE's checks and answers
	// waited as long, so rtt_max is only the link's when this is small.
	iceWaitMax float64
	// retired is the pair the picture went over when it was retired (too
	// dear: screencast retire.go), retiredAt when, left how long the picture
	// stayed on it after (0: still there).
	retired   string
	retiredAt time.Time
	left      time.Duration
	seen      viewerSeen
}

// viewerSeen is the phone's own account of the picture, sent every few
// seconds on the view's socket ({"type":"seen",…}): how long from the
// person's tap to the first picture shown, and the freezes its decoder
// counted (WebRTC's inbound-rtp freezeCount and totalFreezesDuration).
type viewerSeen struct {
	OpenMs   float64 `json:"open_ms"`
	FirstMs  float64 `json:"first_ms"`
	FPS      float64 `json:"fps"`
	Freezes  int     `json:"freezes"`
	FreezeMs float64 `json:"freeze_ms"`
	Dropped  int     `json:"dropped"`
	// Pair is the pair the phone sends over, by its candidates' kinds
	// ("srflx/public>relay"): the phone's end, then the computer's.
	Pair string `json:"pair"`
}

func newViewSummary(device, view, path string) *viewSummary {
	return &viewSummary{device: device, view: view, path: path, started: time.Now()}
}

// stats adds one of the encoder's stats ticks (screencast.Config.Stats).
func (v *viewSummary) stats(st screencast.Stats) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now()
	if st.Video > 0 {
		if v.firstVideo.IsZero() {
			v.firstVideo = now
		}
		v.lastVideo = now
	}
	v.frames += st.Video
	v.keys += st.Keys
	v.bytes += st.Bytes
	if st.Encoder != "" {
		v.encoder = st.Encoder
	}
	if st.Route != "" {
		v.route = st.Route
	}
	if st.Pair != "" {
		v.pair = st.Pair
	}
	if st.Width > 0 {
		v.width, v.height = st.Width, st.Height
	}
	v.rttMax = max(v.rttMax, st.RTTMs)
	v.iceWaitMax = max(v.iceWaitMax, st.ICEWaitMs)
}

// signal notes the computer's offer as it goes out (screencast.Config.Signal).
func (v *viewSummary) signal(msg any) {
	if sig, ok := msg.(screencast.Signal); ok && sig.Type == "rtc" && sig.SDPType == "offer" {
		v.mu.Lock()
		if v.offer.IsZero() {
			v.offer = time.Now()
		}
		v.mu.Unlock()
	}
}

// mark takes screencast.Config.Mark's moments.
func (v *viewSummary) mark(name string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case name == "connected" && v.linked.IsZero():
		v.linked = time.Now()
	case name == "first_frame" && v.shown.IsZero():
		v.shown = time.Now()
	case name == "ice" && v.ice.IsZero():
		v.ice = time.Now()
	case name == "pair":
		v.pairs++
		if !v.retiredAt.IsZero() && v.left == 0 {
			v.left = time.Since(v.retiredAt)
		}
	case name == "retire" && v.retiredAt.IsZero():
		v.retiredAt, v.retired = time.Now(), v.pair
	}
}

// viewerSignal notes the viewer's answer as it comes in.
func (v *viewSummary) viewerSignal(data []byte) {
	var msg struct {
		Type    string `json:"type"`
		SDPType string `json:"sdp_type"`
	}
	if json.Unmarshal(data, &msg) != nil || msg.Type != "rtc" || msg.SDPType != "answer" {
		return
	}
	v.mu.Lock()
	if v.answer.IsZero() {
		v.answer = time.Now()
	}
	v.mu.Unlock()
}

// seenMessage takes the phone's {"type":"seen",…}; a malformed one is ignored.
func (v *viewSummary) seenMessage(data []byte) {
	var msg viewerSeen
	if json.Unmarshal(data, &msg) != nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	// The first picture is timed once; later messages carry it again or not at all.
	if msg.FirstMs <= 0 {
		msg.FirstMs = v.seen.FirstMs
	}
	if msg.OpenMs <= 0 {
		msg.OpenMs = v.seen.OpenMs
	}
	if !kindsOnly(msg.Pair) {
		msg.Pair = v.seen.Pair
	}
	v.seen = msg
}

// line is the log line for the view that ended for `end`.
func (v *viewSummary) line(end string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	lasted := time.Since(v.started)
	var b strings.Builder
	fmt.Fprintf(&b, "screen: view ended device=%s view=%s via=%s route=%s for=%s", v.device, v.view, orDash(v.path), orDash(v.route), lasted.Round(time.Second))
	at := func(t time.Time) string {
		if t.IsZero() {
			return "none"
		}
		return t.Sub(v.started).Round(10 * time.Millisecond).String()
	}
	fmt.Fprintf(&b, " offer=%s answer=%s ice=%s connected=%s first_frame=%s", at(v.offer), at(v.answer), at(v.ice), at(v.linked), at(v.shown))
	fmt.Fprintf(&b, " pair=%s moves=%d phone_pair=%s", strings.ReplaceAll(orDash(v.pair), " ", ","), max(v.pairs-1, 0), orDash(v.seen.Pair))
	if !v.retiredAt.IsZero() {
		// The far pair retired as too dear, and how long the picture stayed on it after.
		left := "never"
		if v.left > 0 {
			left = v.left.Round(100 * time.Millisecond).String()
		}
		fmt.Fprintf(&b, " retired=%s left_after=%s", strings.ReplaceAll(orDash(v.retired), " ", ","), left)
	}
	if !v.firstVideo.IsZero() {
		// The rate while the picture went out: from the first frame to the last tick that carried one.
		span := v.lastVideo.Sub(v.firstVideo).Seconds() + 1
		fmt.Fprintf(&b, " fps=%.1f kbps=%d", float64(v.frames)/span, int(float64(v.bytes)*8/1000/span))
	}
	fmt.Fprintf(&b, " key_frames=%d encoder=%s size=%dx%d rtt_max=%.0fms ice_wait_max=%.0fms", v.keys, orDash(v.encoder), v.width, v.height, v.rttMax, v.iceWaitMax)
	// The phone's clock: from its tap to its socket open, and to the first picture it showed.
	phone := func(ms float64) string {
		if ms <= 0 {
			return "none"
		}
		return (time.Duration(ms) * time.Millisecond).Round(10 * time.Millisecond).String()
	}
	fmt.Fprintf(&b, " phone_open=%s phone_first=%s", phone(v.seen.OpenMs), phone(v.seen.FirstMs))
	fmt.Fprintf(&b, " phone_fps=%.1f freezes=%d freeze_time=%.1fs dropped=%d end=%s", v.seen.FPS, v.seen.Freezes, v.seen.FreezeMs/1000, v.seen.Dropped, end)
	return b.String()
}

// iceLine is the log line of how the view's path came about (screencast.Session.Trace).
func (v *viewSummary) iceLine(trace string) string {
	return fmt.Sprintf("screen: view ice device=%s view=%s %s", v.device, v.view, trace)
}

// kindsOnly reports whether a pair name from the phone holds candidate kinds
// only (letters, "/" and ">"): anything else, an address above all, is not logged.
func kindsOnly(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r == '/' || r == '>') {
			return false
		}
	}
	return true
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// viewEnd says in a word or two why a view ended: the cause its context was
// cancelled with (the viewer's socket closing or going silent, a revoke), or
// else the video session's own end.
func viewEnd(ctx context.Context, session error) string {
	cause := context.Cause(ctx)
	if cause == nil || errors.Is(cause, context.Canceled) && session != nil {
		cause = session
	}
	var closed *websocket.CloseError
	var timeout net.Error
	switch {
	case cause == nil || errors.Is(cause, context.Canceled):
		return "closed"
	case errors.As(cause, &closed):
		if closed.Code == websocket.CloseNormalClosure || closed.Code == websocket.CloseGoingAway {
			return "closed"
		}
		return fmt.Sprintf("socket_lost(%d)", closed.Code)
	case errors.As(cause, &timeout) && timeout.Timeout():
		return "socket_silent"
	case errors.Is(cause, screencast.ErrEncoder):
		return "encoder"
	}
	word := strings.Join(strings.Fields(cause.Error()), "_")
	if len(word) > 60 {
		word = word[:60]
	}
	return word
}
