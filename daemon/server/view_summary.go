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
	// firstVideo is when the first frame went out (zero until then).
	firstVideo time.Time
	// lastVideo is when the last stats tick that carried frames ended.
	lastVideo           time.Time
	frames, keys, bytes int
	encoder, route      string
	width, height       int
	rttMax              float64
	seen                viewerSeen
}

// viewerSeen is the phone's own account of the picture, sent every few
// seconds on the view's socket ({"type":"seen",…}): how long from the
// person's tap to the first picture shown, and the freezes its decoder
// counted (WebRTC's inbound-rtp freezeCount and totalFreezesDuration).
type viewerSeen struct {
	FirstMs  float64 `json:"first_ms"`
	FPS      float64 `json:"fps"`
	Freezes  int     `json:"freezes"`
	FreezeMs float64 `json:"freeze_ms"`
	Dropped  int     `json:"dropped"`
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
	if st.Width > 0 {
		v.width, v.height = st.Width, st.Height
	}
	v.rttMax = max(v.rttMax, st.RTTMs)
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
	v.seen = msg
}

// line is the log line for the view that ended for `end`.
func (v *viewSummary) line(end string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	lasted := time.Since(v.started)
	var b strings.Builder
	fmt.Fprintf(&b, "screen: view ended device=%s view=%s via=%s route=%s for=%s", v.device, v.view, orDash(v.path), orDash(v.route), lasted.Round(time.Second))
	if v.firstVideo.IsZero() {
		b.WriteString(" first_video=none")
	} else {
		fmt.Fprintf(&b, " first_video=%s", v.firstVideo.Sub(v.started).Round(10*time.Millisecond))
		// The rate while the picture went out: from the first frame to the last tick that carried one.
		span := v.lastVideo.Sub(v.firstVideo).Seconds() + 1
		fmt.Fprintf(&b, " fps=%.1f kbps=%d", float64(v.frames)/span, int(float64(v.bytes)*8/1000/span))
	}
	fmt.Fprintf(&b, " key_frames=%d encoder=%s size=%dx%d rtt_max=%.0fms", v.keys, orDash(v.encoder), v.width, v.height, v.rttMax)
	if v.seen.FirstMs > 0 {
		fmt.Fprintf(&b, " phone_first=%s", (time.Duration(v.seen.FirstMs) * time.Millisecond).Round(10*time.Millisecond))
	} else {
		b.WriteString(" phone_first=none")
	}
	fmt.Fprintf(&b, " phone_fps=%.1f freezes=%d freeze_time=%.1fs dropped=%d end=%s", v.seen.FPS, v.seen.Freezes, v.seen.FreezeMs/1000, v.seen.Dropped, end)
	return b.String()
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
