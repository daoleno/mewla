package watcher

import (
	"fmt"
	"log/slog"
	"runtime"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/sessionhost"
)

// Sessions the person ended leave the list (owner 12-17). The session host
// keeps a Session whose program exited, which an agent relaunch and its exit
// report need; a Session the person started has neither, so one that ended
// the way a person ends it (exit, Ctrl-D, Ctrl-C, its window closed, the
// program finishing) is closed at once and leaves every client's list.
//
// One that ended unexpectedly (a nonzero exit of an agent, a crash signal)
// stays listed as failed and says so, until the person closes it or
// unexpectedEndKept has passed. Delegated Workers, Brain's host and the
// Sessions this computer runs for another Brain keep their own lifecycle:
// Work closes them, and their Work keeps what they did.

// unexpectedEndKept is how long a Session that ended unexpectedly stays
// listed when nobody closes it.
var unexpectedEndKept = 7 * 24 * time.Hour

// windowsControlCExit is STATUS_CONTROL_C_EXIT: a Windows console program
// ended by Ctrl-C.
const windowsControlCExit = 0xC000013A

// SetEndedSessionCloser installs how a Session whose program ended is closed
// (the server's teardown, which also lets go of its model route); without one
// the watcher removes it from the host.
func (w *Watcher) SetEndedSessionCloser(close func(sessionID string) error) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.endedCloser = close
}

// endedHow says how a Session's program ended: normally (the person ended it
// or it finished), or unexpectedly. code is the host's exit code (128+N for a
// signal), signal the host's name for the signal that ended the program
// itself, agent whether the Session runs an agent rather than a shell.
func endedNormally(code int, signal string, agent bool) bool {
	if signal != "" {
		return personSignal(signal)
	}
	if code == 0 {
		return true
	}
	if !agent {
		// A shell ends with its last command's status: a person's exit or
		// Ctrl-D after a failed or interrupted command is still theirs.
		return true
	}
	if runtime.GOOS == "windows" {
		return uint32(code) == windowsControlCExit
	}
	// An agent run under the shell wrapper that did not exec it: the shell
	// ends with 128+N for the signal that ended it (HUP 1, INT 2, TERM 15).
	switch code - 128 {
	case 1, 2, 15:
		return true
	}
	return false
}

// personSignal: the signals a person's Ctrl-C, a closed window or a stop
// sends. Any other (kill -9, the OOM killer, a segfault) is a crash.
func personSignal(signal string) bool {
	switch signal {
	case sessionhost.SignalHangup, sessionhost.SignalInterrupt, sessionhost.SignalTerminate:
		return true
	}
	return false
}

// endedStatus is how a program ended, in words.
func endedStatus(code int, signal string) string {
	if signal != "" {
		return "signal " + signal
	}
	return fmt.Sprintf("exit code %d", code)
}

// personEndedKind reports whether a polled Session is one whose end is the
// person's to see: a Session the person started on this computer, whose
// program has ended with a known status, that nothing is starting again.
// Callers hold mu (read) or nothing.
func (w *Watcher) personEndedKind(r probedPollWorker) bool {
	if r.alive || r.deadStatus < 0 {
		return false
	}
	worker := r.workerSnap
	if worker.Hidden || worker.Delegated || w.delegated[r.id] || worker.Computer != "" {
		return false
	}
	if w.lentTo != nil {
		if owner, _ := w.lentTo(r.id); owner != "" {
			return false
		}
	}
	return !w.agentRelaunch().holds(r.id, "")
}

// unexpectedEndLine is the failed state and line of a person's Session whose
// program ended unexpectedly; ok is false for any other Session.
func (w *Watcher) unexpectedEndLine(r probedPollWorker, classifiedFailed bool, summary string) (string, bool) {
	if !w.personEndedKind(r) || endedNormally(r.deadStatus, r.exitSignal, r.workerSnap.ExecutorID != "") {
		return "", false
	}
	line := "Ended unexpectedly (" + endedStatus(r.deadStatus, r.exitSignal) + ")"
	if classifiedFailed && summary != "" {
		line += ": " + summary
	}
	return truncateLine(line, 160), true
}

// closeEndedSessions closes, off the poll, every person's Session whose
// program ended normally, and one that ended unexpectedly once
// unexpectedEndKept has passed. Each is closed once at a time; a failed close
// is tried again on a later poll.
func (w *Watcher) closeEndedSessions(results []probedPollWorker) {
	now := time.Now()
	w.mu.Lock()
	closer := w.endedCloser
	var ids []string
	for _, r := range results {
		if !w.personEndedKind(r) || w.endedClosing[r.id] {
			continue
		}
		normal := endedNormally(r.deadStatus, r.exitSignal, r.workerSnap.ExecutorID != "")
		expired := !r.exitedAt.IsZero() && now.Sub(r.exitedAt) >= unexpectedEndKept
		if !normal && !expired {
			continue
		}
		if w.endedClosing == nil {
			w.endedClosing = make(map[string]bool)
		}
		w.endedClosing[r.id] = true
		ids = append(ids, r.id)
		logger.Info("closing a Session whose program ended", applog.Session(r.id),
			slog.String("status", endedStatus(r.deadStatus, r.exitSignal)), slog.Bool("normal", normal))
	}
	w.mu.Unlock()
	if closer == nil {
		closer = w.KillSession
	}
	for _, id := range ids {
		go func(id string) {
			if err := closer(id); err != nil {
				logger.Warn("could not close a Session whose program ended", applog.Session(id), applog.Err(err))
			}
			w.mu.Lock()
			delete(w.endedClosing, id)
			w.mu.Unlock()
		}(id)
	}
}

func truncateLine(text string, max int) string {
	if len(text) <= max {
		return text
	}
	cut := max
	for cut > 0 && text[cut]&0xC0 == 0x80 {
		cut--
	}
	return text[:cut] + "…"
}
