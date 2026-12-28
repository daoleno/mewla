package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/phonedata"
	"github.com/gorilla/websocket"
)

const (
	phoneDataPath    = "/phone/data"
	phoneDataPurpose = "mewla-phone-data"
	// An answer is day totals and a few samples.
	phoneDataReadLimit = 2 << 20
)

// SetPhoneData installs what this computer may ask the person's phone (daemon/phonedata).
func (s *Server) SetPhoneData(m *phonedata.Manager) {
	s.phoneData = m
	if s.auth != nil {
		// An unpaired phone's copy goes with it.
		s.auth.SubscribeRevocations(func(device string) { m.ForgetDevice(device) })
	}
}

// AskPhone wakes the app on a paired phone with a push that carries nothing, so it connects to /phone/data.
func (s *Server) AskPhone(device string) error {
	asker, ok := s.pusher.(interface{ SendAsk(deviceID string) error })
	if !ok {
		return errors.New("this computer sends no pushes")
	}
	return asker.SendAsk(device)
}

// handlePhoneData is a phone's WebSocket for its own data: JSON text frames, the phone's hello first. It is open
// while the app is, or for the moment a push asked for.
func (s *Server) handlePhoneData(w http.ResponseWriter, r *http.Request) {
	device, ok := s.authenticateRequest(w, r, phoneDataPurpose)
	if !ok {
		return
	}
	if s.phoneData == nil {
		http.Error(w, "phone data unavailable", http.StatusServiceUnavailable)
		return
	}
	ws, err := phoneUpgrader.Upgrade(w, r, websocketAuthResponseHeader(r))
	if err != nil {
		return
	}
	conn := &phoneConn{conn: ws}
	defer ws.Close()
	ws.SetReadLimit(phoneDataReadLimit)

	var hello phonedata.Hello
	_ = ws.SetReadDeadline(time.Now().Add(phoneHelloWait))
	kind, data, err := ws.ReadMessage()
	if err != nil || kind != websocket.TextMessage || json.Unmarshal(data, &hello) != nil || hello.Type != phonedata.TypeHello {
		conn.Close(phonedata.CloseProtocol, "The first message must be the phone's hello.")
		return
	}
	hello.Device = device.ID
	link, err := s.phoneData.Attach(hello, conn)
	if err != nil {
		conn.Close(phonedata.CloseUnsupported, err.Error())
		return
	}
	defer link.Detach()
	phoneLogger.Info("phone data connected", slog.String("device", device.ID), slog.String("model", hello.Model), slog.Int("kinds", len(hello.Kinds)))
	var endedBy error
	defer func() {
		phoneLogger.Info("phone data disconnected", slog.String("device", device.ID), applog.Err(endedBy))
	}()
	stop := make(chan struct{})
	defer close(stop)
	alive := s.keepPhone(ws, conn, device.ID, stop)
	for {
		kind, data, err := ws.ReadMessage()
		if err != nil {
			endedBy = err
			return
		}
		alive()
		if kind != websocket.TextMessage {
			continue
		}
		if err := link.Receive(data); err != nil {
			conn.Close(phonedata.CloseProtocol, "A message was not valid JSON.")
			return
		}
	}
}
