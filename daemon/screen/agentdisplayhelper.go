package screen

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// A Mac's agent display (CGVirtualDisplay) lives as long as the process that made it. Made by the daemon, it went
// with every restart, update or crash of Mewla, and the window server moved the agents' browser windows that were on
// it onto the person's own screen; the extension then closed them, with their pages (12-13). So a helper process
// makes it and keeps it: this same program, started with agentDisplayHelperEnv, in a session of its own, which
// outlives the daemon. The daemon attaches to it over a private socket and asks it for the display's mode or to
// close it; a new daemon attaches again and finds the same display, with the windows where they were. A helper that
// nobody attaches to for its linger time closes the display and ends, after the extension has closed the windows it
// kept for a daemon that never came back.
//
// The protocol is one JSON object a line each way, one answer per request, so an old helper (left by the Mewla
// before an update) and a new daemon understand each other: attach, mode and close, each answered with the
// helper's version and the display's number, or an error.

// agentDisplayHelperEnv holds the helper's spec (agentDisplayHelperSpec, JSON) for a process that is one.
const agentDisplayHelperEnv = "MEWLA_AGENT_DISPLAY_HELPER"

// agentDisplayHelperVersion is what a helper answers; a daemon that needs more of one asks a newer one.
const agentDisplayHelperVersion = 1

// agentDisplayHelperLinger is how long a helper keeps the display with no daemon attached: longer than the
// extension keeps the windows on it for one (AGENT_KEEP_MS, ten minutes), so they close before it goes.
var agentDisplayHelperLinger = 11 * time.Minute

// agentDisplayHelperSpec is what a helper is started with.
type agentDisplayHelperSpec struct {
	Socket string `json:"socket"`
	// LingerMS is agentDisplayHelperLinger, in milliseconds.
	LingerMS int64  `json:"linger_ms"`
	Log      string `json:"log,omitempty"`
}

// agentDisplayRequest is one line from the daemon.
type agentDisplayRequest struct {
	Op     string `json:"op"` // attach, mode, close
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// agentDisplayAnswer is the helper's answer to one request.
type agentDisplayAnswer struct {
	Version int    `json:"version"`
	ID      uint32 `json:"id,omitempty"`
	Error   string `json:"error,omitempty"`
}

// madeDisplay is the display a helper keeps.
type madeDisplay interface {
	DisplayID() uint32
	SetMode(w, h int, hz float64, hiDPI bool) error
	Close()
}

// agentDisplaySocket is where the helper of the state directory dir listens: a short path of the user's own, as a
// Mac's unix socket path is at most 104 bytes, the same for every daemon of that state (not $TMPDIR, which differs
// between a launchd job and a shell).
func agentDisplaySocket(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join("/tmp", fmt.Sprintf("mewla-%d", os.Getuid()), "ad-"+hex.EncodeToString(sum[:6])+".sock")
}

// serveAgentDisplay keeps display behind ln until it is told to close or nobody is attached for linger; it closes
// the display then and returns. One daemon is attached at a time: a newer one takes the place of an older.
func serveAgentDisplay(ln net.Listener, display madeDisplay, linger time.Duration) {
	var (
		mu       sync.Mutex
		attached int
		current  net.Conn
		done     = make(chan struct{})
		once     sync.Once
	)
	finish := func() { once.Do(func() { close(done) }) }
	idle := time.AfterFunc(linger, finish)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				finish()
				return
			}
			mu.Lock()
			if current != nil {
				current.Close() // a newer daemon took over
			}
			current = conn
			attached++
			idle.Stop()
			mu.Unlock()
			go func() {
				closed := serveAgentDisplayConn(conn, display)
				mu.Lock()
				attached--
				if current == conn {
					current = nil
				}
				if attached == 0 {
					idle.Reset(linger)
				}
				mu.Unlock()
				if closed {
					finish()
				}
			}()
		}
	}()
	<-done
	idle.Stop()
	ln.Close()
	mu.Lock()
	if current != nil {
		current.Close()
	}
	mu.Unlock()
	display.Close()
}

// serveAgentDisplayConn answers one daemon's requests; closed says it asked to close the display.
func serveAgentDisplayConn(conn net.Conn, display madeDisplay) (closed bool) {
	defer conn.Close()
	dec := json.NewDecoder(bufio.NewReader(conn))
	enc := json.NewEncoder(conn)
	for {
		var req agentDisplayRequest
		if err := dec.Decode(&req); err != nil {
			return false
		}
		answer := agentDisplayAnswer{Version: agentDisplayHelperVersion, ID: display.DisplayID()}
		switch req.Op {
		case "attach":
		case "mode":
			if err := display.SetMode(req.Width, req.Height, 60, false); err != nil {
				answer.Error = err.Error()
			}
		case "close":
			_ = enc.Encode(answer)
			return true
		default:
			answer.Error = fmt.Sprintf("unknown request %q", req.Op)
		}
		if err := enc.Encode(answer); err != nil {
			return false
		}
	}
}

// helperDisplay is the daemon's side of a helper's display.
type helperDisplay struct {
	mu   sync.Mutex
	conn net.Conn
	dec  *json.Decoder
	enc  *json.Encoder
	id   uint32
}

// helperAnswerWait bounds one request to a helper (a mode change waits for the window server).
var helperAnswerWait = 10 * time.Second

// attachAgentDisplay attaches to the helper listening at socket and answers its display.
func attachAgentDisplay(socket string) (*helperDisplay, error) {
	conn, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return nil, err
	}
	h := &helperDisplay{conn: conn, dec: json.NewDecoder(bufio.NewReader(conn)), enc: json.NewEncoder(conn)}
	answer, err := h.ask(agentDisplayRequest{Op: "attach"})
	if err != nil {
		conn.Close()
		return nil, err
	}
	h.id = answer.ID
	return h, nil
}

func (h *helperDisplay) ask(req agentDisplayRequest) (agentDisplayAnswer, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var answer agentDisplayAnswer
	if h.conn == nil {
		return answer, errors.New("the agent display's helper is gone")
	}
	_ = h.conn.SetDeadline(time.Now().Add(helperAnswerWait))
	defer h.conn.SetDeadline(time.Time{})
	if err := h.enc.Encode(req); err != nil {
		return answer, err
	}
	if err := h.dec.Decode(&answer); err != nil {
		return answer, err
	}
	if answer.Error != "" {
		return answer, errors.New(answer.Error)
	}
	return answer, nil
}

func (h *helperDisplay) DisplayID() uint32 { return h.id }

func (h *helperDisplay) SetMode(w, hgt int, _ float64, _ bool) error {
	_, err := h.ask(agentDisplayRequest{Op: "mode", Width: w, Height: hgt})
	return err
}

// Close has the helper close the display and end.
func (h *helperDisplay) Close() {
	_, _ = h.ask(agentDisplayRequest{Op: "close"})
	h.Detach()
}

// Detach lets go of the helper and leaves the display to it (a daemon that goes away for a restart).
func (h *helperDisplay) Detach() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conn != nil {
		h.conn.Close()
		h.conn = nil
	}
}
