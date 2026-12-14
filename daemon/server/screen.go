package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/agentuse"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/daoleno/mewla/daemon/screen"
	"github.com/daoleno/mewla/daemon/screencast"
	"github.com/gorilla/websocket"
)

// castEncoder makes the views' encoder (nil: ffmpeg); tests replace it.
var castEncoder = screen.CastEncoder

// The screen socket carries only signalling and small control messages.
var screenUpgrader = websocket.Upgrader{
	CheckOrigin:     func(r *http.Request) bool { return true },
	ReadBufferSize:  16 << 10,
	WriteBufferSize: 16 << 10,
}

func (s *Server) SetScreen(service *screen.Service) {
	s.screen = service
	// Devices revoked while Mewla was stopped.
	s.forgetUnpairedScreenDevices()
}

// forgetUnpairedScreenDevices drops Screen approvals of devices that are no
// longer paired.
func (s *Server) forgetUnpairedScreenDevices() {
	if s.screen == nil || s.auth == nil {
		return
	}
	if err := s.screen.Forget(s.auth.IsDeviceTrusted); err != nil {
		screenLogger.Warn("could not forget revoked devices", applog.Err(err))
	}
}

// handleScreen reports this computer's Screen support, permissions and the
// asking device's approval (GET), or runs one action (POST):
//
//	{"action":"enable"}                              ask the person at the computer to allow this device
//	{"action":"open_settings","permission":"<id>"}   show a permission's settings page on the computer
//	{"keep_awake":true|false}                        change keep-awake
//	{"action":"restart"}                             restart Mewla to apply a permission (202)
//
// Enable waits for the answer on the computer, up to a few minutes.
func (s *Server) handleScreen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	device, ok := s.authenticateRequest(w, r, "mewla-screen")
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if s.screen == nil {
		_ = json.NewEncoder(w).Encode(screen.Status{Reason: screen.ErrUnsupported.Error()})
		return
	}
	if r.Method == http.MethodGet {
		s.warmTURN()
	}
	if r.Method == http.MethodPost {
		var body struct {
			Action     string `json:"action"`
			Permission string `json:"permission"`
			Worker     string `json:"worker"`
			KeepAwake  *bool  `json:"keep_awake"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&body) != nil {
			http.Error(w, "Invalid screen request", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		var err error
		switch {
		case body.Action == "enable":
			name := device.Name
			if name == "" {
				name = "A paired device"
			}
			err = s.screen.Enable(ctx, device.ID, name)
		case body.Action == "open_settings" && body.Permission != "":
			err = s.screen.OpenSettings(ctx, device.ID, body.Permission)
		case body.Action == "" && body.KeepAwake != nil:
			err = s.screen.SetKeepAwake(device.ID, *body.KeepAwake)
		case body.Action == "stop_agent":
			// Stopping an agent is always safe, so any paired device may. With a
			// Worker, only that one's control ends.
			if body.Worker != "" {
				s.screen.StopAgentFor(body.Worker)
			} else {
				s.screen.StopAgentsByPerson()
			}
		case body.Action == "restart":
			if err = s.screen.Restart(device.ID); err == nil {
				w.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(w).Encode(map[string]bool{"restarting": true})
				return
			}
		default:
			http.Error(w, "Invalid screen request", http.StatusBadRequest)
			return
		}
		if err != nil {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
	}
	status := s.screen.Status(r.Context(), device.ID)
	status.Started = agentuse.ProcessStarted()
	status.Local = clientaddr.Local(r)
	status.Video = "webrtc"
	if !playsVideo(r) && status.Supported {
		// It shows "Screen can't start on this Mac" with this reason.
		status.Supported, status.Ready, status.Reason = false, false, oldAppScreen
	}
	_ = json.NewEncoder(w).Encode(status)
}

// An app that plays pushed video says so with video=webrtc on its Screen
// requests and viewer sockets. One without it (a release from before the
// video) knows only the RFB stream this computer no longer serves: it is told, in
// words it already shows, to update.
const oldAppScreen = "Update the Mewla app to see this screen"

func playsVideo(r *http.Request) bool { return r.URL.Query().Get("video") == "webrtc" }

// refuseOldApp ends a viewer socket of an app that cannot play the video,
// with the error and close reason that app shows.
func refuseOldApp(conn *websocket.Conn) {
	_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	_ = conn.WriteJSON(map[string]string{"type": "error", "error": oldAppScreen})
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, oldAppScreen), time.Now().Add(time.Second))
}

// Viewers is how many Screen and display views are open now: a restart would
// end each one under the person watching it.
func (s *Server) Viewers() int { return int(s.viewers.Load()) }

// handleScreenViewer shows this computer's screen (or an agent's use of it)
// to an authenticated, allowed device as pushed video over WebRTC. The
// WebSocket carries JSON: the offer, answer and candidates, ping/pong, the
// lock, stats and errors.
func (s *Server) handleScreenViewer(w http.ResponseWriter, r *http.Request) {
	device, ok := s.authenticateRequest(w, r, "mewla-screen-view")
	if !ok {
		return
	}
	if s.screen == nil {
		http.Error(w, "Screen control is unavailable", http.StatusServiceUnavailable)
		return
	}
	conn, err := screenUpgrader.Upgrade(w, r, websocketAuthResponseHeader(r))
	if err != nil {
		return
	}
	defer conn.Close()
	s.viewers.Add(1)
	defer s.viewers.Add(-1)
	if !playsVideo(r) {
		refuseOldApp(conn)
		return
	}
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)

	out := startViewerOutbox(ctx, cancel, conn, func(cause error) string {
		if errors.Is(cause, screen.ErrScreenReplaced) {
			return cause.Error()
		}
		return "screen closed"
	})
	defer out.wait()
	sendJSON, advise := out.sendJSON, out.advise

	// watch=1 watches the agent using the screen through its own capture: the
	// viewer sees the agent's capture; what the person does reaches the screen
	// and is told to the agent.
	watch := r.URL.Query().Get("watch") == "1"
	path := clientaddr.Path(r)
	// Advisories may be dropped, so the lock rides on every stats message too.
	var locked atomic.Bool
	observer := &screen.Observer{
		Locked: func(now bool) {
			locked.Store(now)
			advise(map[string]any{"type": "state", "locked": now})
		},
	}
	var cast *screen.Cast
	if watch {
		cast, err = s.screen.WatchWorkerCast(ctx, device.ID, r.URL.Query().Get("worker"))
	} else {
		cast, err = s.screen.OpenCast(ctx, device.ID, observer, r.URL.Query().Get("pointer") == "local", phoneShape(r.URL.Query().Get("shape")))
	}
	if err != nil {
		sendJSON(map[string]string{"type": "error", "error": err.Error()})
		return
	}
	defer cast.Close()
	// A phone that asked for its desktop in its shape and didn't get it is told, and sees the screen as it is.
	if problem := cast.ShapeProblem(); problem != "" {
		sendJSON(map[string]string{"type": "shape", "problem": problem})
	}
	// The phone turned: its desktop is made again in the new shape, in the same view. A turn that comes while
	// that is under way replaces the one waiting (never a queue of them), and the shape the screen has now is
	// not made again.
	shapes := newReshaper()
	if !watch {
		// A view whose phone-shaped desktop went away goes on by itself showing the screen as it is: the phone is told.
		cast.OnShapeProblem(func(problem string) {
			sendJSON(map[string]string{"type": "shape", "problem": problem})
		})
		go shapes.run(ctx, phoneShape(r.URL.Query().Get("shape")), func(want image.Point) {
			sendJSON(map[string]string{"type": "shape", "problem": cast.Reshape(want.X, want.Y)})
		})
	}
	name := device.Name
	if name == "" {
		name = "A paired device"
	}
	doing, ended := "viewing and controlling", "stopped controlling"
	if watch {
		doing, ended = "watching the agent on", "stopped watching"
	} else {
		// One device views the screen at a time; agents using it go on beside the person.
		controller := s.screen.TakeControl(cancel)
		defer s.screen.ReleaseControl(controller)
		screen.WakeDisplay()
	}
	screen.Notify("Mewla Screen", name+" is "+doing+" this computer.")
	view := "screen"
	if watch {
		view = "screen-watch"
	}
	summary := newViewSummary(device.ID, view, path)
	// The picture is pushed video over WebRTC (package screencast); this
	// socket carries its signalling beside the control messages.
	var session *screencast.Session
	defer func() {
		screen.Notify("Mewla Screen", name+" "+ended+" this computer.")
		var sessionErr error
		if session != nil {
			sessionErr = session.Err()
		}
		screenLogger.Info("screen view ended", summary.attrs(viewEnd(ctx, sessionErr))...)
		if session != nil {
			screenLogger.Debug("screen view ice", summary.iceAttrs(session.Trace())...)
		}
	}()

	castReady := make(chan struct{})
	conn.SetReadLimit(1 << 20)
	// Revoking the device or turning Screen off ends the view within seconds,
	// whatever the viewer sends (its input rides the data channels).
	go s.keepTrusted(ctx, cancel, device.ID, func() error {
		if !s.screen.Allowed(device.ID) {
			sendJSON(map[string]string{"type": "error", "error": screen.ErrNotApproved.Error()})
			return screen.ErrNotApproved
		}
		return nil
	})
	reads := readViewer(conn, cancel, func(next func() (int, []byte, error)) {
		for {
			kind, data, err := next()
			if err != nil {
				cancel(err)
				return
			}
			if kind != websocket.TextMessage {
				continue // input rides the data channels
			}
			var msg struct {
				Type   string          `json:"type"`
				T      json.RawMessage `json:"t"`
				Width  int             `json:"width"`
				Height int             `json:"height"`
			}
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "ping":
				sendJSON(map[string]any{"type": "pong", "t": msg.T})
			case "shape":
				if want := phoneShapeOf(msg.Width, msg.Height); want != (image.Point{}) {
					shapes.offer(want)
				}
			case "seen":
				summary.seenMessage(data)
			case "rtc", "ice":
				select {
				case <-castReady:
				case <-ctx.Done():
					return
				}
				if session != nil {
					summary.viewerSignal(data)
					if err := session.HandleSignal(data); err != nil {
						screenLogger.Warn("screen viewer signalling failed", applog.Err(err), slog.String("device", device.ID))
					}
				}
			}
		}
	})
	defer reads.stop()

	signOffer, verifyAnswer := s.screenBinding(device.ID)
	iceServers, viewerICE, relayFrom, relayMaxKbps := s.screenICE(ctx)
	// Where the system scrolls by pixels (a Mac, Windows), the page follows the finger, not wheel notches.
	var scroll func(x, y, dx, dy int) error
	if cast.FineScroll() {
		scroll = cast.Scroll
	}
	session, err = screencast.Start(ctx, screencast.Config{
		Source:     cast,
		Input:      cast.Input,
		Scroll:     scroll,
		Cursor:     cast.Cursor(),
		NewEncoder: castEncoder(),
		Signal:     func(v any) { summary.signal(v); sendJSON(v) },
		Mark:       summary.mark,
		Stats: func(st screencast.Stats) {
			summary.stats(st)
			advise(struct {
				Type   string `json:"type"`
				Path   string `json:"path"`
				Locked bool   `json:"locked"`
				screencast.Stats
			}{"stats", path, locked.Load(), st})
		},
		SignOffer:        signOffer,
		VerifyAnswer:     verifyAnswer,
		LoopbackOnly:     s.screenLoopbackOnly,
		ICEServers:       iceServers,
		ViewerICEServers: viewerICE,
		RelayFrom:        relayFrom,
		NoRelay:          s.relayRoute.forget,
		RelayMaxKbps:     relayMaxKbps,
	})
	close(castReady)
	if err != nil {
		sendJSON(map[string]string{"type": "error", "error": err.Error()})
		return
	}
	defer session.Close()
	sendJSON(map[string]string{"type": "ready"})
	select {
	case <-ctx.Done():
	case <-session.Done():
		if ctx.Err() == nil {
			message := "The connection to the screen was lost"
			switch {
			case errors.Is(session.Err(), screencast.ErrEncoder):
				message = screencast.ErrEncoder.Error()
			case watch:
				message = "The agent is done with the screen"
			}
			sendJSON(map[string]string{"type": "error", "error": message})
		}
	}
}

// phoneShape reads a viewer's shape=WxH, its view in points: a phone asks the
// computer to lay its screen out in that shape while it controls it. Out of
// a phone's range, or malformed, it is none.
func phoneShape(value string) image.Point {
	var w, h int
	if n, err := fmt.Sscanf(value, "%dx%d", &w, &h); err != nil || n != 2 {
		return image.Point{}
	}
	return phoneShapeOf(w, h)
}

// phoneShapeOf is a phone's view of w x h points, or none when it is out of a phone's range.
func phoneShapeOf(w, h int) image.Point {
	if w < 240 || h < 240 || w > 1400 || h > 1400 {
		return image.Point{}
	}
	return image.Point{X: w, Y: h}
}
