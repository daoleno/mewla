package server

import (
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/gorilla/websocket"
)

// slowSessionInputLog is how long one send_input may hold its worker's input
// lane before the daemon says so; a lane that long is why a later message or
// a reconnected resend waits.
const slowSessionInputLog = 3 * time.Second

// sessionInputLanes runs each worker's send_input requests one at a time, in
// the order they were read. Input waits on the provider, so it must not run on
// the connection's read loop: that loop also answers subscribes, diagnostics
// and keepalive. A lane belongs to the worker, not the connection: a message
// resent on a reconnected socket queues behind the dead socket's still running
// handler, so the same request id is always handled one after the other and the
// second sees the first's receipt instead of racing it.
type sessionInputLanes struct {
	mu    sync.Mutex
	lanes map[string]*sessionInputLane
}

type sessionInputLane struct {
	pending []func()
}

// submit queues run on workerID's lane and returns at once.
func (l *sessionInputLanes) submit(workerID string, run func()) {
	l.mu.Lock()
	if l.lanes == nil {
		l.lanes = map[string]*sessionInputLane{}
	}
	lane := l.lanes[workerID]
	if lane != nil {
		lane.pending = append(lane.pending, run)
		l.mu.Unlock()
		return
	}
	lane = &sessionInputLane{pending: []func(){run}}
	l.lanes[workerID] = lane
	l.mu.Unlock()
	go l.drain(workerID, lane)
}

// drain is the lane's only goroutine; it ends, and the lane is forgotten, once
// nothing is waiting.
func (l *sessionInputLanes) drain(workerID string, lane *sessionInputLane) {
	for {
		l.mu.Lock()
		if len(lane.pending) == 0 {
			delete(l.lanes, workerID)
			l.mu.Unlock()
			return
		}
		run := lane.pending[0]
		lane.pending[0] = nil
		lane.pending = lane.pending[1:]
		l.mu.Unlock()
		run()
	}
}

// handleQueuedSessionInput orders a client's send_input behind earlier input to
// the same worker without holding up the connection's read loop.
func (s *Server) handleQueuedSessionInput(conn *websocket.Conn, raw clientMessage) {
	queuedAt := time.Now()
	s.inputLanes.submit(raw.WorkerID, func() {
		started := time.Now()
		s.handleSessionInputMessage(conn, raw)
		if took := time.Since(started); took >= slowSessionInputLog {
			wsLogger.Warn("slow send_input",
				applog.Session(raw.WorkerID), slog.String("request", raw.RequestID),
				slog.Duration("waited", started.Sub(queuedAt).Round(time.Millisecond)), slog.Duration("took", took.Round(time.Millisecond)))
		}
	})
}

// remoteKeyWait is how long a key for a Worker elsewhere may wait behind the
// ones before it. The app says after 15 s that a Stop did not go; one pressed
// after that would stop whatever the agent does by then.
var remoteKeyWait = 10 * time.Second

// queueRemoteKey presses a key, or Stop, in a Worker elsewhere. Its computer
// may not answer for a while, so it is off the connection's read loop, on a
// lane of keys only: in the order they were pressed, and never behind a
// message, which may be what Stop is for.
func (s *Server) queueRemoteKey(conn *websocket.Conn, raw clientMessage) {
	queuedAt := time.Now()
	s.keyLanes.submit(raw.WorkerID, func() {
		if time.Since(queuedAt) > remoteKeyWait {
			s.answerSessionKey(conn, raw, errors.New("its computer did not answer in time; this was not sent"))
			return
		}
		s.answerSessionKey(conn, raw, s.pressSessionKey(raw))
	})
}

func (s *Server) pressSessionKey(raw clientMessage) error {
	if raw.Type == "send_action" {
		return s.sendAction(raw.WorkerID, raw.Action)
	}
	return s.watcher.SendKey(raw.WorkerID, raw.Key)
}

func (s *Server) answerSessionKey(conn *websocket.Conn, raw clientMessage, err error) {
	if err != nil {
		logger.Error(raw.Type+" failed", applog.Err(err), applog.Session(raw.WorkerID), slog.String("request", raw.RequestID), slog.String("key", raw.Key), slog.String("action", raw.Action))
	}
	switch {
	case raw.Type == "send_action" && err != nil:
		s.sendJSON(conn, map[string]any{
			"type":       "action_failed",
			"request_id": raw.RequestID,
			"code":       "send_action_failed",
			"message":    err.Error(),
		})
	case raw.Type == "send_action":
		s.sendJSON(conn, map[string]any{
			"type":       "action_sent",
			"request_id": raw.RequestID,
		})
	case err != nil:
		s.sendErrorWithRequestID(conn, raw.RequestID, "send_key_failed", err.Error())
	case raw.RequestID != "":
		s.sendJSON(conn, map[string]any{
			"type":       "key_sent",
			"request_id": raw.RequestID,
			"worker_id":  raw.WorkerID,
			"key":        raw.Key,
		})
	}
}
