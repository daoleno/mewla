package server

import (
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/applog/applogtest"
)

func TestClientDiagnosticLineIsOneBoundedLine(t *testing.T) {
	line := viewLine(clientDiagnosticAttrs("device-a", clientMessage{
		Name:      "stream gap\nforged line",
		RequestID: "stream-1",
		Body:      "base=7 current=9\n" + strings.Repeat("x", 1000),
	}))
	if strings.ContainsAny(line, "\r\n") {
		t.Fatalf("diagnostic must stay one line: %q", line)
	}
	if !strings.HasPrefix(line, "device=device-a event=stream_gap_forged_line stream=stream-1 detail=base=7 current=9 xxx") {
		t.Fatalf("unexpected line: %q", line)
	}
	if len(line) > 520 {
		t.Fatalf("diagnostic line is not bounded: %d bytes", len(line))
	}
}

// How a connection ended is info; what else an app reports in normal use is
// debug; a fault it reports is a warning. All keep the phrase the
// troubleshooting guide greps for.
func TestClientDiagnosticLevels(t *testing.T) {
	buf := applogtest.Capture(t)
	s := &Server{}
	s.handleClientDiagnostic(nil, clientMessage{Name: "link_drop", RequestID: "drop-1", Body: "why=error"})
	s.handleClientDiagnostic(nil, clientMessage{Name: "link_move", RequestID: "move-1", Body: "from=relay"})
	s.handleClientDiagnostic(nil, clientMessage{Name: "stream_gap", RequestID: "stream-1", Body: "base=7"})
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 ||
		!strings.HasPrefix(lines[0], "INFO  client") || !strings.Contains(lines[0], "client diagnostic") || !strings.Contains(lines[0], "event=link_drop") ||
		!strings.HasPrefix(lines[1], "DEBUG client") || !strings.Contains(lines[1], "event=link_move") ||
		!strings.HasPrefix(lines[2], "WARN  client") || !strings.Contains(lines[2], "event=stream_gap") {
		t.Fatalf("lines = %q", lines)
	}
}

// A message that held a connection's read loop is named in its slow line by
// its type alone, never its body.
func TestClientMessageTypeNamesOnlyTheType(t *testing.T) {
	for raw, want := range map[string]string{
		`{"type":"terminal_open","worker_id":"mh-1","cols":82}`: "terminal_open",
		`{"type":"codex conversation\nsubscribe"}`:              "codex_conversation_subscribe",
		`not json`: "unreadable",
	} {
		if got := clientMessageType([]byte(raw)); got != want {
			t.Errorf("type of %q = %q, want %q", raw, got, want)
		}
	}
}
