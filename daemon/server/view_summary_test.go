package server

import (
	"context"
	"errors"
	"image"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/screencast"
	"github.com/gorilla/websocket"
)

func TestViewSummaryLine(t *testing.T) {
	v := newViewSummary("dev1", "screen", "lan")
	v.started = time.Now().Add(-10 * time.Second)
	v.signal(screencast.Signal{Type: "ice"})
	v.signal(screencast.Signal{Type: "rtc", SDPType: "offer"})
	v.viewerSignal([]byte(`{"type":"ice","candidate":null}`))
	v.viewerSignal([]byte(`{"type":"rtc","sdp_type":"answer","sdp":"v=0"}`))
	v.mark("connected")
	v.mark("first_frame")
	v.mark("ice")
	v.mark("pair")
	v.mark("pair") // moved to a better pair
	v.stats(screencast.Stats{Video: 0, Route: "host", Encoder: "h264_vaapi", Pair: "host/prflx near/near v4"})
	v.stats(screencast.Stats{Video: 30, Bytes: 125_000, Keys: 1, Width: 1280, Height: 800, RTTMs: 12, ICEWaitMs: 1900.4})
	v.stats(screencast.Stats{RTTMs: 9, ICEWaitMs: 3})
	v.seenMessage([]byte(`{"type":"seen","open_ms":420,"first_ms":1830,"fps":24.5,"freezes":2,"freeze_ms":1300,"dropped":3}`))
	// A later message without the first picture's time keeps it.
	v.seenMessage([]byte(`{"type":"seen","fps":25,"freezes":2,"freeze_ms":1300,"dropped":3,"pair":"prflx/near>host/near"}`))
	// A pair that names more than kinds (an address) is not taken.
	v.seenMessage([]byte(`{"type":"seen","fps":25,"freezes":2,"freeze_ms":1300,"dropped":3,"pair":"host:192.168.1.3>host"}`))
	line := viewLine(v.attrs("closed"))
	for _, want := range []string{
		"device=dev1", "view=screen", "offer=10s", "answer=10s", "ice=10s", "connected=10s", "first_frame=10s", "pair=host/prflx,near/near,v4", "moves=1", "phone_pair=prflx/near>host/near", "via=lan", "route=host", "fps=30.0", "kbps=1000", "key_frames=1",
		"encoder=h264_vaapi", "size=1280x800", "rtt_max=12ms", "ice_wait_max=1900ms", "phone_open=420ms", "phone_first=1.83s", "phone_fps=25.0", "freezes=2", "freeze_time=1.3s",
		"dropped=3", "end=closed",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("line lacks %q: %s", want, line)
		}
	}
}

func TestViewTimingUpdates(t *testing.T) {
	v := newViewSummary("dev", "screen", "relay")
	v.mark("source")
	v.mark("pair")
	first := v.picked
	v.mark("pair")
	if first.IsZero() || v.picked != first {
		t.Fatal("renomination changed the first selected pair time")
	}
	v.mark("tap")
	v.mark("tap_capture")
	v.mark("tap_frame")
	v.seenMessage([]byte(`{"type":"seen","fps":25,"freezes":2,"open_ms":410,"first_ms":1800}`))
	v.seenMessage([]byte(`{"type":"seen","before_ms":120,"reveal_ms":2020,"ready_ms":1791,"decode_ms":3,"receive_ms":34}`))
	v.seenMessage([]byte(`{"type":"seen","tap_ms":3240,"tap_wait_ms":0,"tap_change_ms":128}`))
	v.seenMessage([]byte(`{"type":"seen","tap_redraw_ms":679,"url":"secret"}`))
	v.seenMessage([]byte(`{"type":"seen","tap_change_ms":1,"tap_redraw_ms":"secret"}`))
	v.seenMessage([]byte(`{"type":"seen","fps":30,"first_ms":0}`))
	line := viewLine(v.attrs("closed"))
	for _, want := range []string{"phone_open=410ms", "phone_first=1.8s", "phone_ready=1.791s", "phone_before=120ms", "phone_reveal=2.02s",
		"first_decode=3ms", "first_rx_show=34ms", "phone_tap=3.24s", "tap_wait=0s", "tap_change=128ms",
		"tap_redraw=679ms", "phone_fps=30.0", "freezes=2"} {
		if !strings.Contains(line, want) {
			t.Fatalf("missing %s in %s", want, line)
		}
	}
	for _, unwanted := range []string{"source=none", "tap_in=none", "tap_capture=none", "tap_frame=none", "secret"} {
		if strings.Contains(line, unwanted) {
			t.Fatal(line)
		}
	}
}

func TestViewSummaryNoPicture(t *testing.T) {
	line := viewLine(newViewSummary("dev1", "display:w1", "relay").attrs("socket_silent"))
	for _, want := range []string{"offer=none answer=none ice=none connected=none first_frame=none", "phone_first=none", "picked=none", "first_decode=none", "tap_change=none", "route=-", "end=socket_silent"} {
		if !strings.Contains(line, want) {
			t.Errorf("line lacks %q: %s", want, line)
		}
	}
}

func TestViewEnd(t *testing.T) {
	cancelled := func(cause error) context.Context {
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(cause)
		return ctx
	}
	for name, c := range map[string]struct {
		ctx     context.Context
		session error
		want    string
	}{
		"viewer closed":  {cancelled(&websocket.CloseError{Code: websocket.CloseNormalClosure}), nil, "closed"},
		"viewer lost":    {cancelled(&websocket.CloseError{Code: websocket.CloseAbnormalClosure}), nil, "socket_lost(1006)"},
		"handler return": {cancelled(nil), errors.New("ice failed"), "ice_failed"},
		"encoder":        {cancelled(screencast.ErrEncoder), nil, "encoder"},
		"still running":  {context.Background(), nil, "closed"},
	} {
		if got := viewEnd(c.ctx, c.session); got != c.want {
			t.Errorf("%s: viewEnd = %q, want %q", name, got, c.want)
		}
	}
}

func TestPhoneShape(t *testing.T) {
	for value, want := range map[string]image.Point{
		"412x728": {412, 728}, "": {}, "412": {}, "100x700": {}, "412x9000": {}, "axb": {},
	} {
		if got := phoneShape(value); got != want {
			t.Errorf("phoneShape(%q) = %v, want %v", value, got, want)
		}
	}
}

// A retired far pair, and how long the picture stayed on it: the line says
// which path a view was stuck on.
func TestViewSummaryRetired(t *testing.T) {
	v := newViewSummary("dev1", "screen", "relay")
	v.stats(screencast.Stats{Pair: "host/srflx near/public v4"})
	v.mark("retire")
	if line := viewLine(v.attrs("closed")); !strings.Contains(line, "retired=host/srflx,near/public,v4 left_after=never") {
		t.Errorf("still on the retired pair: %s", line)
	}
	v.retiredAt = v.retiredAt.Add(-3 * time.Second)
	v.mark("pair")
	if line := viewLine(v.attrs("closed")); !strings.Contains(line, "retired=host/srflx,near/public,v4 left_after=3s") {
		t.Errorf("left the retired pair after 3 s: %s", line)
	}
	if line := viewLine(newViewSummary("dev1", "screen", "lan").attrs("closed")); strings.Contains(line, "retired=") {
		t.Errorf("no retire, yet: %s", line)
	}
}

// viewLine is the attributes as the log line shows them: key=value pairs.
func viewLine(attrs []any) string {
	var parts []string
	for _, a := range attrs {
		attr := a.(slog.Attr)
		parts = append(parts, attr.Key+"="+attr.Value.String())
	}
	return strings.Join(parts, " ")
}
