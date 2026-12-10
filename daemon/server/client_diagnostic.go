package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

const maxClientDiagnosticDetail = 300

// slowClientMessageLog is how long one client message may hold its
// connection's read loop before a line says so.
const slowClientMessageLog = time.Second

// clientMessageType is a raw client message's type, for a log line.
func clientMessageType(msg []byte) string {
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(msg, &head) != nil {
		return "unreadable"
	}
	return sanitizeDiagnosticToken(head.Type)
}

// handleClientDiagnostic logs one line a paired app reports about its own
// state (a stream gap, a snapshot that never arrived, a send that timed out).
// The app is the only place those moments are visible, and without a line here
// a stuck screen leaves nothing to look at afterwards.
func (s *Server) handleClientDiagnostic(conn *websocket.Conn, raw clientMessage) {
	s.mu.Lock()
	owner := s.clients[conn]
	s.mu.Unlock()
	deviceID := ""
	if owner != nil {
		deviceID = owner.deviceID
	}
	level := slog.LevelWarn
	name := sanitizeDiagnosticToken(raw.Name)
	if linkClientDiagnostics[name] {
		level = slog.LevelInfo
	} else if routineClientDiagnostics[name] {
		level = slog.LevelDebug
	}
	clientLogger.Log(context.Background(), level, "client diagnostic", clientDiagnosticAttrs(deviceID, raw)...)
}

// routineClientDiagnostics are the reports an app sends in normal use: a
// connection that dropped and came back, one that moved to another path, a
// chat that opened slowly. They are for tracing a stuck screen afterwards
// (MEWLA_LOG_LEVEL=debug); the rest report a fault in the app.
var routineClientDiagnostics = map[string]bool{
	"link_move": true,
	"chat_slow": true,
	"ws_closed": true,
}

// linkClientDiagnostics are the reports that say how long a phone was without
// its connection and why (link_drop: why it ended, time down, attempts, time
// since the app came back in front). One line per reconnect: info, so "the app
// is Offline too often" can be answered from the log as it runs (12-10: at
// debug, the owner's reconnects left nothing to read).
var linkClientDiagnostics = map[string]bool{
	"link_drop": true,
}

func clientDiagnosticAttrs(deviceID string, raw clientMessage) []any {
	return []any{
		slog.String("device", deviceID),
		slog.String("event", sanitizeDiagnosticToken(raw.Name)),
		slog.String("stream", sanitizeDiagnosticToken(raw.RequestID)),
		slog.String("detail", boundDiagnosticDetail(raw.Body)),
	}
}

func sanitizeDiagnosticToken(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 80 {
		value = value[:80]
	}
	return strings.Map(func(r rune) rune {
		if r == ' ' || r < 0x21 || r == 0x7f {
			return '_'
		}
		return r
	}, value)
}

// boundDiagnosticDetail is the app's free-text detail cut to a bounded single line.
func boundDiagnosticDetail(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > maxClientDiagnosticDetail {
		value = value[:maxClientDiagnosticDetail]
	}
	return strings.Join(strings.Fields(value), " ")
}
