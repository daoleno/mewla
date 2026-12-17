package watcher

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
)

// A daemon stop or restart never ends a running agent (owner 12-17). The
// session host keeps every Session across it, and the model relay drains so no
// reply is cut (cmd/mewla/relay_stop.go); but the rest of the daemon keeps
// running while the relay drains, which can take minutes, and on 12-17 three
// Workers waiting on that drain were closed one after another by a teardown
// nothing logged. From the moment a stop is asked for, KillSession leaves
// every Session whose program still runs where it is: whoever asked asks again
// once the daemon is back, and the Session is still there to close then.
// Closing one whose program has ended is still allowed (nothing runs in it).

// ErrDaemonStopping is a close refused because the daemon is stopping or
// restarting while the Session's program still runs. It is retryable.
var ErrDaemonStopping = errors.New("Mewla is restarting, so a running Session is not closed now; ask again once Mewla is back")

// SetStopping marks the daemon as stopping or restarting (true) from the
// moment that is asked for, before the model relay drains.
func (w *Watcher) SetStopping(stopping bool) {
	if w == nil {
		return
	}
	w.stopping.Store(stopping)
}

// Stopping reports whether SetStopping(true) is in force.
func (w *Watcher) Stopping() bool {
	return w != nil && w.stopping.Load()
}

// keepRunningSessionWhileStopping refuses to close sessionID while the daemon
// stops, when its program still runs. caller names who asked, for the log.
func (w *Watcher) keepRunningSessionWhileStopping(sessionID, caller string) error {
	if !w.Stopping() {
		return nil
	}
	if _, err := w.sessions().processRoot(sessionID); err != nil {
		return nil // its program has ended (or it is gone): nothing to keep
	}
	logger.Warn("kept a running Session: Mewla is stopping or restarting", "session", sessionID, "asked_by", caller)
	return fmt.Errorf("%w: %s", ErrDaemonStopping, sessionID)
}

// sessionCloseCaller names the code that asked for a Session to close: the
// first function in this package (the watcher's own route to the close, which
// may run inside a lock's closure), then the first few outside it, past the
// teardown helpers that only pass the request on. A close then always says who
// asked (12-17: three Workers were closed and nothing said by whom).
func sessionCloseCaller() string {
	pcs := make([]uintptr, 48)
	n := runtime.Callers(3, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	var functions []string
	for {
		frame, more := frames.Next()
		functions = append(functions, frame.Function)
		if !more {
			break
		}
	}
	return describeCloseCaller(functions)
}

// closeCallerOutside is how many functions outside this package a close names.
const closeCallerOutside = 3

// describeCloseCaller is sessionCloseCaller's reading of a call stack
// (innermost first, full function names).
func describeCloseCaller(functions []string) string {
	var names []string
	sawInside, outside := false, 0
	for _, name := range functions {
		if name == "" || passThroughCloser(name) {
			continue
		}
		inside := strings.Contains(name, "daemon/watcher.")
		if inside && sawInside {
			continue
		}
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		names = append(names, name)
		if inside {
			sawInside = true
		} else if outside++; outside == closeCallerOutside {
			break
		}
	}
	if len(names) == 0 {
		return "unknown"
	}
	return strings.Join(names, " < ")
}

// passThroughCloser: a function that only passes a close on to KillSession.
func passThroughCloser(function string) bool {
	for _, suffix := range []string{
		"daemon/watcher.(*Watcher).KillSession",
		"daemon/modelprofiles.TeardownSession",
		"daemon/modelprofiles.(*Owner).TeardownSession",
		"daemon/brain.(*Service).teardownSessionWith",
		"daemon/brain.(*Service).teardownOwnedSession",
		"daemon/server.(*Server).killSession",
		"daemon/server.(*Server).teardownWorkerSession",
	} {
		if strings.HasSuffix(function, suffix) {
			return true
		}
	}
	return strings.HasPrefix(function, "runtime.")
}
