package server

import (
	"context"
	"github.com/daoleno/mewla/daemon/connections"
	"github.com/gorilla/websocket"
)

func (s *Server) SetConnections(manager *connections.Manager) {
	s.connections = manager
	if manager != nil {
		manager.SetWebOrigins(s.servesWebOrigin)
		manager.SetChanged(func(response connections.Response) {
			s.broadcastJSON(map[string]any{"type": "connections_changed", "connections": response})
		})
	}
}

// NotifyMailChanged tells the paired apps that this computer's Agent Mail
// addresses or mail changed, so an open Agent Mail page reads them again.
func (s *Server) NotifyMailChanged() {
	s.broadcastJSON(map[string]any{"type": "mail_changed"})
}

func (s *Server) handleConnections(conn *websocket.Conn, raw clientMessage) {
	if raw.ConnectionRequest == nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "invalid_request", "Plugin request is required")
		return
	}
	result, err := s.connections.Handle(context.Background(), *raw.ConnectionRequest)
	if err != nil {
		s.sendErrorWithRequestID(conn, raw.RequestID, "plugin_request_failed", err.Error())
		return
	}
	s.sendJSON(conn, map[string]any{"type": "connections_result", "request_id": raw.RequestID, "connections": result})
}
