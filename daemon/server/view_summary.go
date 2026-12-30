package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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
	source, offer, answer time.Time
	// linked and shown are when the link to the viewer came up and the first
	// picture after it went out (screencast.Config.Mark).
	linked, shown time.Time
	// ice is when ICE first connected (before the link: connected is after
	// DTLS); pairs counts the pairs the picture went over (the first, then
	// each move to a better one: screencast paths.go).
	ice, picked         time.Time
	tap, captured, sent time.Time
	pairs               int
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
	BeforeMs  float64 `json:"before_ms"`
	RevealMs  float64 `json:"reveal_ms"`
	OpenMs    float64 `json:"open_ms"`
	FirstMs   float64 `json:"first_ms"`
	ReadyMs   float64 `json:"ready_ms"`
	DecodeMs  float64 `json:"decode_ms"`
	ReceiveMs float64 `json:"receive_ms"`
	TapMs     float64 `json:"tap_ms"`
	WaitMs    float64 `json:"tap_wait_ms"`
	ChangeMs  float64 `json:"tap_change_ms"`
	RedrawMs  float64 `json:"tap_redraw_ms"`
	FPS       float64 `json:"fps"`
	Freezes   int     `json:"freezes"`
	FreezeMs  float64 `json:"freeze_ms"`
	Dropped   int     `json:"dropped"`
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
	case name == "source":
		v.source = time.Now()
	case name == "connected" && v.linked.IsZero():
		v.linked = time.Now()
	case name == "first_frame" && v.shown.IsZero():
		v.shown = time.Now()
	case name == "ice" && v.ice.IsZero():
		v.ice = time.Now()
	case name == "tap" && v.tap.IsZero():
		v.tap = time.Now()
	case name == "tap_capture" && !v.tap.IsZero() && time.Since(v.tap) <= 3*time.Second:
		v.captured = time.Now()
	case name == "tap_frame" && !v.captured.IsZero():
		v.sent = time.Now()
	case name == "pair":
		if v.pairs == 0 {
			v.picked = time.Now()
		}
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
	v.mu.Lock()
	defer v.mu.Unlock()
	// Timing-only updates can arrive between quality reports. Decode into
	// a copy so absent fields survive and a malformed update changes nothing.
	msg := v.seen
	if json.Unmarshal(data, &msg) != nil {
		return
	}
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

// attrs are the log attributes for the view that ended for `end`: values are
// already formatted, so a line reads the same as it always did.
func (v *viewSummary) attrs(end string) []any {
	v.mu.Lock()
	defer v.mu.Unlock()
	at := func(t time.Time) string {
		if t.IsZero() {
			return "none"
		}
		return t.Sub(v.started).Round(10 * time.Millisecond).String()
	}
	attrs := []any{
		slog.String("device", v.device),
		slog.String("view", v.view),
		slog.String("via", orDash(v.path)),
		slog.String("route", orDash(v.route)),
		slog.Duration("for", time.Since(v.started).Round(time.Second)),
		slog.String("source", at(v.source)),
		slog.String("offer", at(v.offer)),
		slog.String("answer", at(v.answer)),
		slog.String("ice", at(v.ice)),
		slog.String("connected", at(v.linked)),
		slog.String("first_frame", at(v.shown)),
		slog.String("picked", at(v.picked)),
		slog.String("tap_in", at(v.tap)),
		slog.String("tap_capture", at(v.captured)),
		slog.String("tap_frame", at(v.sent)),
		slog.String("pair", strings.ReplaceAll(orDash(v.pair), " ", ",")),
		slog.Int("moves", max(v.pairs-1, 0)),
		slog.String("phone_pair", orDash(v.seen.Pair)),
	}
	if !v.retiredAt.IsZero() {
		// The far pair retired as too dear, and how long the picture stayed on it after.
		left := "never"
		if v.left > 0 {
			left = v.left.Round(100 * time.Millisecond).String()
		}
		attrs = append(attrs,
			slog.String("retired", strings.ReplaceAll(orDash(v.retired), " ", ",")),
			slog.String("left_after", left))
	}
	if !v.firstVideo.IsZero() {
		// The rate while the picture went out: from the first frame to the last tick that carried one.
		span := v.lastVideo.Sub(v.firstVideo).Seconds() + 1
		attrs = append(attrs,
			slog.String("fps", fmt.Sprintf("%.1f", float64(v.frames)/span)),
			slog.Int("kbps", int(float64(v.bytes)*8/1000/span)))
	}
	// The phone's clock: from its tap to its socket open, and to the first picture it showed.
	phone := func(ms float64) string {
		if ms <= 0 || ms > 24*60*60*1000 {
			return "none"
		}
		return time.Duration(ms * float64(time.Millisecond)).Round(time.Millisecond).String()
	}
	wait := phone(v.seen.WaitMs)
	if v.seen.TapMs > 0 && v.seen.WaitMs == 0 {
		wait = "0s" // the input channel was already open
	}
	return append(attrs,
		slog.Int("key_frames", v.keys),
		slog.String("encoder", orDash(v.encoder)),
		slog.String("size", fmt.Sprintf("%dx%d", v.width, v.height)),
		slog.String("rtt_max", fmt.Sprintf("%.0fms", v.rttMax)),
		slog.String("ice_wait_max", fmt.Sprintf("%.0fms", v.iceWaitMax)),
		slog.String("phone_before", phone(v.seen.BeforeMs)),
		slog.String("phone_reveal", phone(v.seen.RevealMs)),
		slog.String("phone_open", phone(v.seen.OpenMs)),
		slog.String("phone_first", phone(v.seen.FirstMs)),
		slog.String("phone_ready", phone(v.seen.ReadyMs)),
		slog.String("first_decode", phone(v.seen.DecodeMs)),
		slog.String("first_rx_show", phone(v.seen.ReceiveMs)),
		slog.String("phone_tap", phone(v.seen.TapMs)),
		slog.String("tap_wait", wait),
		slog.String("tap_change", phone(v.seen.ChangeMs)),
		slog.String("tap_redraw", phone(v.seen.RedrawMs)),
		slog.String("phone_fps", fmt.Sprintf("%.1f", v.seen.FPS)),
		slog.Int("freezes", v.seen.Freezes),
		slog.String("freeze_time", fmt.Sprintf("%.1fs", v.seen.FreezeMs/1000)),
		slog.Int("dropped", v.seen.Dropped),
		slog.String("end", end))
}

// iceAttrs say how the view's path came about (screencast.Session.Trace).
func (v *viewSummary) iceAttrs(trace string) []any {
	return []any{slog.String("device", v.device), slog.String("view", v.view), slog.String("trace", trace)}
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
