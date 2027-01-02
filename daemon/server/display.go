package server

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/daoleno/mewla/daemon/link"
	"github.com/daoleno/mewla/daemon/screencast"
	"github.com/daoleno/mewla/daemon/stills"
	"github.com/daoleno/mewla/daemon/vdisplay"
	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
)

var displayUpgrader = websocket.Upgrader{
	ReadBufferSize:  16 << 10,
	WriteBufferSize: 16 << 10,
	CheckOrigin:     func(*http.Request) bool { return true },
}

// Displays are the agents' displays Screen lists, views and stops one by one:
// on Linux each agent's monitor of the agent screen (vdisplay.Service), on a
// Mac the agents' browser windows on the agent display (screen.AgentWindows).
type Displays interface {
	// Capability says why agents have no display here, or nil.
	Capability() error
	List() []vdisplay.Info
	View(worker string) (*vdisplay.Viewer, error)
	Halt(worker string) error
	Resume(worker string) error
}

// SetScreenLoopbackOnly keeps Screen's video on this computer's loopback
// address, for a daemon reachable from this computer only.
func (s *Server) SetScreenLoopbackOnly(on bool) { s.screenLoopbackOnly = on }

// SetDisplays installs the agents' displays.
func (s *Server) SetDisplays(service Displays) { s.displays = service }

// SetStills installs the small pictures of agents' screens a chat shows.
func (s *Server) SetStills(book *stills.Book) { s.stills = book }

// stillWait is how long a request for the next live picture waits for one.
const stillWait = 10 * time.Second

// layWait is how long the first live picture waits for its page to be laid out for the phone.
const layWait = 2 * time.Second

// handleDisplayPicture answers one small picture of a Worker's screen, as the
// card in a chat shows it (GET worker=): the next live one after the one
// numbered after, waiting a while for it, else the last one kept; or, with
// before (Unix milliseconds), the last one kept from before that time. 204:
// the live picture has not changed; 404: there is none.
func (s *Server) handleDisplayPicture(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateRequest(w, r, "mewla-display"); !ok {
		return
	}
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	worker := q.Get("worker")
	number := func(name string) (int64, bool) {
		if q.Get(name) == "" {
			return 0, true
		}
		n, err := strconv.ParseInt(q.Get(name), 10, 64)
		return n, err == nil && n >= 0
	}
	after, okAfter := number("after")
	before, okBefore := number("before")
	if worker == "" || !okAfter || !okBefore {
		http.Error(w, "Invalid picture request", http.StatusBadRequest)
		return
	}
	if s.stills == nil {
		http.Error(w, "No picture", http.StatusNotFound)
		return
	}
	var still stills.Still
	err := stills.ErrNone
	// live=0 asks for the last kept one alone.
	shape, fits := stillShape(q.Get("fit"))
	if fits {
		s.stills.Phone(shape)
	}
	if before == 0 && q.Get("live") != "0" {
		// fit: the phone that asks shows it in a chat, and this is its full view's shape ("390x760@3").
		if fits {
			laid := make(chan struct{})
			go func() {
				defer close(laid)
				s.stills.Lay(worker, shape)
			}()
			// The first picture is of the page as it is laid out for the phone, not of one a desktop wide.
			if after == 0 {
				select {
				case <-laid:
				case <-r.Context().Done():
				case <-time.After(layWait):
				}
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), stillWait)
		defer cancel()
		still, err = s.stills.Live(ctx, worker, uint64(after))
		if err != nil && ctx.Err() != nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	if err != nil {
		var until time.Time
		if before > 0 {
			until = time.UnixMilli(before)
		}
		if still, err = s.stills.Before(worker, until, fits && shape.OfPhone()); err != nil {
			http.Error(w, "No picture", http.StatusNotFound)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Vary", "Accept-Encoding")
	var body io.Writer = w
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		// The picture is text in here, a third larger than it is: that third goes again.
		w.Header().Set("Content-Encoding", "gzip")
		packed, _ := gzip.NewWriterLevel(w, gzip.HuffmanOnly)
		defer packed.Close()
		body = packed
	}
	_ = json.NewEncoder(body).Encode(map[string]any{"seq": still.Seq, "at": still.At.UnixMilli(), "width": still.Width, "height": still.Height, "webp": still.WebP, "edge": still.Edge})
}

// pageNews tells the open views of a Worker's display what its page says of
// itself: where the agent's pointer is, that a press landed in a text field.
type pageNews struct {
	mu    sync.Mutex
	next  int
	views map[string]map[int]func(message any)
}

func (p *pageNews) watch(worker string, hear func(message any)) (stop func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.views == nil {
		p.views = map[string]map[int]func(any){}
	}
	if p.views[worker] == nil {
		p.views[worker] = map[int]func(any){}
	}
	p.next++
	id := p.next
	p.views[worker][id] = hear
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if delete(p.views[worker], id); len(p.views[worker]) == 0 {
			delete(p.views, worker)
		}
	}
}

func (p *pageNews) tell(worker string, message any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, hear := range p.views[worker] {
		hear(message)
	}
}

// AgentPointed tells whoever watches a Worker's page what its agent's mouse
// did and where: parts of the page's width and height.
func (s *Server) AgentPointed(worker, act string, x, y float64) {
	if x >= 0 && x <= 1 && y >= 0 && y <= 1 {
		s.pageNews.tell(worker, map[string]any{"type": "pointer", "act": act, "x": x, "y": y})
	}
}

// AgentField tells whoever watches a Worker's page that a press on it landed
// in a field that takes text (on), or left it: a phone brings its keyboard up
// for the person's own press.
func (s *Server) AgentField(worker string, on bool) {
	s.pageNews.tell(worker, map[string]any{"type": "field", "on": on})
}

func stillShape(fit string) (stills.Shape, bool) {
	var shape stills.Shape
	size, dpr, _ := strings.Cut(fit, "@")
	width, height, _ := strings.Cut(size, "x")
	var errs [3]error
	shape.Width, errs[0] = strconv.Atoi(width)
	shape.Height, errs[1] = strconv.Atoi(height)
	shape.DPR, errs[2] = strconv.ParseFloat(dpr, 64)
	// A view's own bounds (the viewer's "fit" message).
	ok := errors.Join(errs[:]...) == nil && shape.Width >= 200 && shape.Width <= 1200 && shape.Height >= 200 && shape.Height <= 3000 && shape.DPR >= 1 && shape.DPR <= 5
	return shape, ok
}

// handleDisplay lists the agents' displays (GET) and stops or resumes one, or
// closes a page left for the person (POST).
func (s *Server) handleDisplay(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateRequest(w, r, "mewla-display"); !ok {
		return
	}
	if s.displays == nil {
		http.Error(w, "Displays are unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		s.warmTURN()
		list := s.displays.List()
		if list == nil {
			list = []vdisplay.Info{}
		}
		// step is what each agent does on its screen now; kept, whose screens have pictures (handleDisplayPicture).
		kept := []stills.Span{}
		if s.stills != nil {
			for i := range list {
				list[i].Step = s.stills.Step(list[i].ID)
				list[i].Work = s.stills.Work(list[i].ID)
				if list[i].Browser > 0 && list[i].Apps == 0 {
					s.stills.Look(list[i].ID)
					list[i].Blank = s.stills.Blank(list[i].ID)
				}
			}
			kept = s.stills.Kept()
		}
		// reason says what is missing when agents cannot have a screen (or,
		// on the agent screen, a browser on it) on this computer.
		reason := ""
		capability := s.displays.Capability()
		if capability != nil {
			reason = capability.Error()
		} else if _, agentScreen := s.displays.(*vdisplay.Service); agentScreen {
			if s.browsers != nil {
				if c := s.browsers.Capability(r.Context()); !c.Available {
					reason = c.Reason
				}
			}
			// Agents work without ffmpeg; watching them does not.
			if reason == "" {
				if err := s.videoReady(); err != nil {
					reason = err.Error()
				}
			}
		}
		// front: an agent's window can be brought onto this computer's own screen (a Mac's agent windows).
		_, front := s.displays.(interface{ Front(worker string) error })
		_ = json.NewEncoder(w).Encode(map[string]any{"displays": list, "available": capability == nil, "reason": reason, "video": "webrtc", "front": front, "pictures": s.stills != nil, "kept": kept, "standby": supportsStandby(s.displays) && reason == ""})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		var q struct {
			Action string `json:"action"`
			Worker string `json:"worker"`
			Fit    string `json:"fit"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		bad := dec.Decode(&q) != nil
		// view: the phone says its full view's shape ("390x760@3"), for the last pictures of pages nobody watches.
		if shape, ok := stillShape(q.Fit); !bad && q.Action == "view" && ok && s.stills != nil {
			s.stills.Phone(shape)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			return
		}
		if bad || !validDisplayAction(q.Action) || q.Worker == "" {
			http.Error(w, "Invalid display request", http.StatusBadRequest)
			return
		}
		change := s.displays.Halt
		switch q.Action {
		case "resume":
			change = s.displays.Resume
		case "close":
			// Close: a page left for the person, which they are done with.
			closer, ok := s.displays.(interface{ CloseHandoff(worker string) error })
			if !ok {
				http.Error(w, "Invalid display request", http.StatusBadRequest)
				return
			}
			change = closer.CloseHandoff
		case "front", "back":
			// Front: the person, at the computer, brings the agent's window onto its own screen, in front;
			// Back: they are done with it there (a Mac's agent windows).
			fronter, ok := s.displays.(interface {
				Front(worker string) error
				Back(worker string) error
			})
			if !ok {
				http.Error(w, "Invalid display request", http.StatusBadRequest)
				return
			}
			change = fronter.Front
			if q.Action == "back" {
				change = fronter.Back
			}
		}
		if err := change(q.Worker); err != nil {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// validDisplayAction says whether a display POST names an action there is.
func validDisplayAction(action string) bool {
	switch action {
	case "halt", "resume", "close", "front", "back":
		return true
	}
	return false
}

// handleDisplayViewer shows one agent's display to an authenticated device as
// pushed video over WebRTC (package screencast); the WebSocket carries the
// signalling and these control messages. The person and the agent share the
// display: what the person does reaches it at once and is told to the agent
// (never what they typed), which is never paused for it. A
// {"type":"fit","width":w,"height":h,"dpr":d} message lays the agent's display
// out for the person's view (the newest view that asked has it; width 0, or the
// view ending, puts it back; a view that said {"type":"away"} first, its app
// gone to the background, leaves it for vdisplay.AwayKeep); the socket answers {"type":"reflow","on":bool,"host":"…"}
// then and whenever that changes. When the person's input cannot reach the
// page it says {"type":"input","problem":"…"} (an empty problem once it can
// again), and on a Mac {"type":"state","locked":bool} when the view opens and
// whenever the lock changes. A reflow message says "front":true while the
// person has the window on the Mac's own screen (POST action "front", until
// "back").
func (s *Server) handleDisplayViewer(w http.ResponseWriter, r *http.Request) {
	device, ok := s.authenticateRequest(w, r, "mewla-display-view")
	if !ok {
		return
	}
	if s.displays == nil {
		http.Error(w, "Displays are unavailable", http.StatusServiceUnavailable)
		return
	}
	worker := r.URL.Query().Get("worker")
	conn, err := displayUpgrader.Upgrade(w, r, websocketAuthResponseHeader(r))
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

	out := startViewerOutbox(ctx, cancel, conn, func(error) string { return "display closed" })
	defer out.wait()
	sendJSON := func(v any) { out.sendJSON(v) }
	summary := newViewSummary(device.ID, "display:"+worker, clientaddr.Path(r))
	view, err := s.displays.View(worker)
	if err != nil {
		sendJSON(map[string]string{"type": "error", "error": err.Error()})
		return
	}
	var cast *screencast.Session
	var release sync.Once
	let := func() { release.Do(view.Close) }
	defer let()
	if view.Notify != nil {
		view.Notify(func(state vdisplay.Reflow) {
			sendJSON(map[string]any{"type": "reflow", "on": state.On, "host": state.Host, "front": state.Front})
		})
	}
	// What the page says of itself: the agent's pointer, for the view to draw
	// ({"type":"pointer","act":"move"|"press"|"scroll","x":…,"y":…}, parts of the page's width and height), and a
	// press in a text field ({"type":"field","on":…}). A slow viewer misses some; the agent's browser never waits for it.
	defer s.pageNews.watch(worker, out.advise)()
	// Input that cannot reach the page is said: {"type":"input","problem":"…"},
	// and {"type":"input"} once it reaches it again.
	if view.Trouble != nil {
		view.Trouble(func(problem string) {
			sendJSON(map[string]any{"type": "input", "problem": problem})
		})
	}
	// A Mac's agent windows: the lock, as the Mac's own screen says it.
	if view.Locked != nil {
		view.Locked(func(locked bool) {
			sendJSON(map[string]any{"type": "state", "locked": locked})
		})
	}
	// Fits run one at a time, off the read loop (a window change takes the
	// extension a moment); only the newest waiting one runs.
	fits := make(chan [3]float64, 1)
	if view.Fit != nil {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case f := <-fits:
					if s.stills != nil {
						s.stills.Phone(stills.Shape{Width: int(f[0]), Height: int(f[1]), DPR: f[2]})
					}
					state := view.Fit(int(f[0]), int(f[1]), f[2])
					sendJSON(map[string]any{"type": "reflow", "on": state.On, "host": state.Host, "front": state.Front})
				}
			}
		}()
	}

	if view.Next == nil || view.Input == nil {
		sendJSON(map[string]string{"type": "error", "error": "This display can't be shown"})
		return
	}
	summary.mark("source")
	defer func() {
		var castErr error
		if cast != nil {
			castErr = cast.Err()
		}
		screenLogger.Info("display view ended", summary.attrs(viewEnd(ctx, castErr))...)
		if cast != nil {
			screenLogger.Debug("display view ice", summary.iceAttrs(cast.Trace())...)
		}
	}()
	castReady := make(chan struct{})
	conn.SetReadLimit(1 << 20)
	go s.keepTrusted(ctx, cancel, device.ID, nil)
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
				Type string          `json:"type"`
				T    json.RawMessage `json:"t"`
				// fit
				Width  float64 `json:"width"`
				Height float64 `json:"height"`
				DPR    float64 `json:"dpr"`
			}
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "rtc", "ice":
				select {
				case <-castReady:
				case <-ctx.Done():
					return
				}
				if cast != nil {
					summary.viewerSignal(data)
					if err := cast.HandleSignal(data); err != nil {
						screenLogger.Warn("display viewer signalling failed", applog.Err(err), applog.Session(worker))
					}
				}
			case "ping":
				sendJSON(map[string]any{"type": "pong", "t": msg.T})
			case "away":
				// The person's app went to the background; this socket closes next, and the layout outlives it a while.
				if view.Away != nil {
					view.Away()
				}
			case "seen":
				summary.seenMessage(data)
			case "fit":
				if view.Fit == nil {
					sendJSON(map[string]any{"type": "reflow", "on": false})
					break
				}
				select {
				case <-fits:
				default:
				}
				fits <- [3]float64{msg.Width, msg.Height, msg.DPR}
			}
		}
	})
	defer reads.stop()
	go func() {
		<-ctx.Done()
		let()
	}()

	// The person's input goes through the display's own relay, which tells
	// the agent what they did.
	inputReader, inputWriter := io.Pipe()
	defer inputWriter.Close()
	go func() {
		err := view.Input(inputReader)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrClosedPipe) && ctx.Err() == nil {
			screenLogger.Warn("display viewer input ended", applog.Err(err), applog.Session(worker))
		}
		_ = inputReader.CloseWithError(err)
	}()
	path := clientaddr.Path(r)
	signOffer, verifyAnswer := s.screenBinding(device.ID)
	iceServers, viewerICE, relayFrom, relayMaxKbps := s.screenICE(ctx)
	cast, err = screencast.Start(ctx, screencast.Config{
		Source: displaySource{view},
		Input: func(msg []byte) error {
			_, err := inputWriter.Write(msg)
			return err
		},
		Clipboard: view.Clipboard,
		// No display's video carries a cursor: a Mac's agent windows are captured without it (their input moves no
		// pointer) and a Linux agent screen has none, so the viewer draws the pointer where the person taps.
		Cursor: false,
		Signal: func(v any) { summary.signal(v); sendJSON(v) },
		Mark:   summary.mark,
		Stats: func(st screencast.Stats) {
			summary.stats(st)
			out.advise(struct {
				Type string `json:"type"`
				Path string `json:"path"`
				screencast.Stats
			}{"stats", path, st})
		},
		NewEncoder:       castEncoder(),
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
	defer cast.Close()
	sendJSON(map[string]string{"type": "ready"})
	select {
	case <-ctx.Done():
	case <-cast.Done():
		if ctx.Err() == nil {
			message := "The connection to the display was lost"
			if errors.Is(cast.Err(), screencast.ErrEncoder) {
				message = screencast.ErrEncoder.Error()
			}
			sendJSON(map[string]string{"type": "error", "error": message})
		}
	}
}

// screenBinding binds a Screen session's DTLS certificates to this computer
// and to the viewer's paired device: the offer carries this computer's
// signature over its fingerprints, and an answer is used only when the same
// device (the one this socket authenticated) signed the answer's.
func (s *Server) screenBinding(deviceID string) (func([]string) (any, error), func([]string, string) error) {
	sign := func(fingerprints []string) (any, error) {
		if len(fingerprints) == 0 {
			return nil, errors.New("the offer names no DTLS certificate")
		}
		assertion, err := s.auth.CreateServerAssertion(auth.ScreenDTLSPurpose(fingerprints))
		if err != nil {
			return nil, err
		}
		return map[string]string{"timestamp": assertion.Timestamp, "nonce_hex": assertion.NonceHex, "signature_hex": assertion.SignatureHex}, nil
	}
	verify := func(fingerprints []string, authorization string) error {
		if len(fingerprints) == 0 {
			return errors.New("the viewer's answer names no DTLS certificate")
		}
		device, err := s.auth.VerifyAuthorization(authorization, auth.ScreenDTLSPurpose(fingerprints), 5*time.Minute, nil)
		if err != nil {
			return fmt.Errorf("the viewer's answer is not signed by a paired device: %w", err)
		}
		if device.ID != deviceID {
			return errors.New("the viewer's answer is signed by another device")
		}
		return nil
	}
	return sign, verify
}

// screenICE gives a view's two peers, the computer's and the viewer's, a
// fresh TURN credential each (asked ahead, turnPool) from the relay this computer is registered with
// (none: direct paths only), and the most the relay carries for one
// allocation. A credential holds a few allocations and a peer takes one per
// TURN address, so no credential is shared between peers or views.
func (s *Server) screenICE(ctx context.Context) (computer, viewer []webrtc.ICEServer, relayFrom net.IP, relayMaxKbps int) {
	if s.screenLoopbackOnly {
		return nil, nil, nil, 0
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var both [2]link.TURNCredentials
	var errs [2]error
	var wg sync.WaitGroup
	for i := range both {
		wg.Go(func() { both[i], errs[i] = s.turnPool.take(ctx) })
	}
	wg.Wait()
	servers := func(i int) []webrtc.ICEServer {
		if errs[i] != nil {
			return nil
		}
		relayMaxKbps = both[i].MaxKbps
		return screencast.ICEServersFor(both[i].URLs, both[i].Username, both[i].Password)
	}
	computer, viewer = servers(0), servers(1)
	if computer != nil {
		// One relay candidate: the transport this computer reaches the relay over (relay_route.go).
		var turnURLs []string
		turnURLs, relayFrom = s.relayRoute.choose(both[0].URLs)
		computer = oneTURN(computer, turnURLs)
	}
	if viewer == nil {
		viewer = []webrtc.ICEServer{} // not the computer's credential
	}
	return computer, viewer, relayFrom, relayMaxKbps
}

// keepTrusted ends a view (cancel) within 2 s of its device being revoked,
// or of allowed, when given, saying no.
func (s *Server) keepTrusted(ctx context.Context, cancel context.CancelCauseFunc, device string, allowed func() error) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if !s.auth.IsDeviceTrusted(device) {
				cancel(errors.New("device revoked"))
				return
			}
			if allowed != nil {
				if err := allowed(); err != nil {
					cancel(err)
					return
				}
			}
		}
	}
}

// displaySource is a display view's pictures for screencast.
type displaySource struct{ view *vdisplay.Viewer }

func (d displaySource) Next(ctx context.Context, after uint64) (screencast.Picture, error) {
	p, err := d.view.Next(ctx, after)
	return screencast.Picture{Pix: p.Pix, Width: p.Width, Height: p.Height, Stride: p.Stride, RGB: p.RGB, Seq: p.Seq}, err
}

// warmTURN asks the relay for a view's TURN credentials ahead, as a phone
// looks at Screen (turnPool).
func (s *Server) warmTURN() {
	if !s.screenLoopbackOnly {
		s.turnPool.warm()
		s.relayRoute.warm(s.turnPool.urls())
	}
}
