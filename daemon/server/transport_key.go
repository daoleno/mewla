package server

import (
	"time"

	"github.com/daoleno/mewla/daemon/link"
	"github.com/gorilla/websocket"
)

// sendTransportKey tells an authenticated app the SHA-256 of this computer's
// transport key, signed with the daemon key the app pinned at pairing. The
// daemon's port takes TLS with that key beside plain HTTP (tlsHTTPListener), so
// an app paired at a plain LAN or Tailscale address goes on encrypted there,
// with no new pairing. Older apps and browsers pass over the message.
func (s *Server) sendTransportKey(conn *websocket.Conn) {
	if s.tlsConfig == nil || s.transportPin == "" {
		return
	}
	issued := time.Now().UnixMilli()
	payload, err := link.TransportKeyBindingPayload(s.auth.DaemonID(), s.auth.PublicKeyHex(), s.transportPin, issued)
	if err != nil {
		return
	}
	s.sendJSON(conn, map[string]any{
		"type":          "transport_key",
		"version":       link.TransportKeyVersion,
		"transport_pin": s.transportPin,
		"issued_at_ms":  issued,
		"signature":     s.auth.CreateTransportKeySignature(payload),
	})
}
