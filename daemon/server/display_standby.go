package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/daoleno/mewla/daemon/screencast"
	"github.com/daoleno/mewla/daemon/stills"
	"github.com/daoleno/mewla/daemon/vdisplay"
	"github.com/gorilla/websocket"
)

// A separate door is important: an old server must never take a preparation
// request as permission to open a view.
type reservable interface {
	Reserve(string) (int, int, <-chan struct{}, func() (*vdisplay.Viewer, error), error)
}

func supportsStandby(d Displays) bool { _, ok := d.(reservable); return ok }

func (s *Server) handleDisplayStandby(w http.ResponseWriter, r *http.Request) {
	device, ok := s.authenticateRequest(w, r, "mewla-display-view")
	if !ok {
		return
	}
	displays, ok := s.displays.(reservable)
	if !ok || !playsVideo(r) {
		http.NotFound(w, r)
		return
	}
	if _, busy := s.standbyDevices.LoadOrStore(device.ID, true); busy {
		http.Error(w, "already reserved", http.StatusConflict)
		return
	}
	defer s.standbyDevices.Delete(device.ID)
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	defer s.auth.SubscribeRevocations(func(id string) {
		if id == device.ID {
			cancel(errors.New("device revoked"))
		}
	})()
	worker := r.URL.Query().Get("worker")
	width, height, invalid, show, err := displays.Reserve(worker)
	if err != nil || !s.auth.IsDeviceTrusted(device.ID) {
		http.NotFound(w, r)
		return
	}
	conn, err := displayUpgrader.Upgrade(w, r, websocketAuthResponseHeader(r))
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(1 << 20)
	go func() {
		select {
		case <-ctx.Done():
		case <-invalid:
			cancel(errors.New("display changed"))
		}
	}()
	go s.keepTrusted(ctx, cancel, device.ID, nil)
	out := startViewerOutbox(ctx, cancel, conn, func(error) string { return "display closed" })
	defer out.wait()

	// Use the regular offer, paired-device signature, path priorities and
	// relay credentials. Do not acquire even a still or a clipboard here.
	sign, verify := s.screenBinding(device.ID)
	ice, viewerICE, from, limit := s.screenICE(ctx)
	path := clientaddr.Path(r)
	gate := screencast.NewStandby(width, height)
	var current atomic.Pointer[viewSummary]
	cast, err := screencast.Start(ctx, screencast.Config{
		Standby: gate, Signal: func(v any) { out.sendJSON(v) }, NewEncoder: castEncoder(),
		SignOffer: sign, VerifyAnswer: verify, LoopbackOnly: s.screenLoopbackOnly,
		ICEServers: ice, ViewerICEServers: viewerICE, RelayFrom: from, NoRelay: s.relayRoute.forget, RelayMaxKbps: limit,
		Mark: func(k string) {
			if v := current.Load(); v != nil {
				v.mark(k)
			}
		},
		Stats: func(st screencast.Stats) {
			if v := current.Load(); v != nil {
				v.stats(st)
				out.advise(struct {
					Type string `json:"type"`
					Path string `json:"path"`
					screencast.Stats
				}{"stats", path, st})
			}
		},
	})
	if err != nil {
		return
	}
	defer cast.Close()
	reads := readViewer(conn, cancel, func(next func() (int, []byte, error)) {
		defer cancel(nil)
		var live *activeDisplay
		var through uint32
		var expires *time.Timer
		release := func() {
			if live == nil {
				return
			}
			live.close()
			live = nil
			s.viewers.Add(-1)
			v := current.Swap(nil)
			screenLogger.Info("display view ended", v.attrs(viewEnd(ctx, cast.Err()))...)
		}
		defer func() {
			if expires != nil {
				expires.Stop()
			}
			release()
		}()
		for {
			kind, raw, err := next()
			if err != nil || ctx.Err() != nil {
				return
			}
			if kind != websocket.TextMessage {
				continue
			}
			var msg struct {
				Type               string
				T                  json.RawMessage
				Width, Height, DPR float64
				Presented          uint64
				Through            uint32
			}
			if json.Unmarshal(raw, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "rtc", "ice":
				if err := cast.HandleSignal(raw); err != nil {
					return
				}
			case "ping":
				out.sendJSON(map[string]any{"type": "pong", "t": msg.T})
			case "reveal":
				if live != nil || !s.auth.IsDeviceTrusted(device.ID) {
					return
				}
				if expires != nil && (msg.Presented != gate.Written() || !expires.Stop()) {
					return
				}
				expires = nil
				select {
				case <-invalid:
					return
				default:
				}
				view, err := show()
				if err != nil {
					return
				}
				if ctx.Err() != nil || view.Next == nil || view.Input == nil {
					view.Close()
					return
				}
				summary := newViewSummary(device.ID, "display:"+worker, path)
				summary.mark("source")
				current.Store(summary)
				live, err = s.attachDisplay(ctx, worker, view, cast, out, through)
				if err != nil {
					current.Store(nil)
					return
				}
				s.viewers.Add(1)
				out.sendJSON(map[string]any{"type": "ready", "clipboard": view.Clipboard != nil})
			case "park":
				if live == nil {
					return
				}
				if live.view.Away != nil {
					live.view.Away()
				}
				release()
				// Late video must never be the next opening's first picture.
				// Keep only a drained peer, with a floor for late user input too.
				if msg.Presented == 0 || msg.Presented > gate.Written() {
					return
				}
				through = msg.Through
				out.sendJSON(map[string]any{"type": "parked", "written": gate.Written()})
				expires = time.AfterFunc(5*time.Second, func() { cancel(errors.New("reservation expired")) })
			case "away":
				if live != nil && live.view.Away != nil {
					live.view.Away()
				}
				return
			case "fit":
				if live != nil {
					live.fit([3]float64{msg.Width, msg.Height, msg.DPR})
				}
			case "seen":
				if v := current.Load(); v != nil {
					v.seenMessage(raw)
				}
			}
		}
	})
	defer reads.stop()
	select {
	case <-ctx.Done():
	case <-cast.Done():
	}
}

type activeDisplay struct {
	view  *vdisplay.Viewer
	close func()
	fit   func([3]float64)
}

// Everything scoped to a view, including monitoring the page, is released
// synchronously at park. The next grant starts with a fresh input pipe.
func (s *Server) attachDisplay(parent context.Context, worker string, v *vdisplay.Viewer, cast *screencast.Session, out *viewerOutbox, through uint32) (*activeDisplay, error) {
	ctx, cancel := context.WithCancel(parent)
	reader, writer := io.Pipe()
	inputDone := make(chan struct{})
	go func() { defer close(inputDone); _ = reader.CloseWithError(v.Input(reader)) }()
	detach, err := cast.Attach(displaySource{v}, func(data []byte) error { _, err := writer.Write(data); return err }, v.Clipboard, through)
	if err != nil {
		cancel()
		writer.Close()
		v.Close()
		return nil, err
	}
	unwatch := s.pageNews.watch(worker, out.advise)
	report := func(state vdisplay.Reflow) {
		if ctx.Err() == nil {
			out.sendJSON(map[string]any{"type": "reflow", "on": state.On, "host": state.Host, "front": state.Front})
		}
	}
	if v.Notify != nil {
		v.Notify(report)
	}
	if v.Trouble != nil {
		v.Trouble(func(problem string) {
			if ctx.Err() == nil {
				out.advise(map[string]string{"type": "input", "problem": problem})
			}
		})
	}
	fits := make(chan [3]float64, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case f := <-fits:
				if ctx.Err() != nil {
					return
				}
				if v.Fit == nil {
					report(vdisplay.Reflow{})
					continue
				}
				if s.stills != nil {
					s.stills.Phone(stills.Shape{Width: int(f[0]), Height: int(f[1]), DPR: f[2]})
				}
				report(v.Fit(int(f[0]), int(f[1]), f[2]))
			}
		}
	}()
	return &activeDisplay{view: v, fit: func(f [3]float64) {
		select {
		case <-fits:
		default:
		}
		fits <- f
	}, close: func() {
		cancel()
		unwatch()
		detach()
		writer.Close()
		<-inputDone
		<-done
		v.Close()
	}}, nil
}
