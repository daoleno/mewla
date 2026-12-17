package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/modelprofiles"
)

// A daemon stop or restart must not end a Worker's model reply: every Worker
// reaches its model through this daemon's loopback relay. So when the daemon
// is asked to stop, the relay drains first (modelprofiles.Owner.Drain) while
// everything else keeps running; only then does the rest of the daemon shut
// down. On a restart the relay's listening sockets stay open across it
// (listenhandoff), so a request made in between waits for the new daemon
// instead of being refused, and the control socket gets a restart marker so
// commands wait too (control.MarkRestarting).
const (
	// restartDrainCap bounds the wait for replies on a restart, which keeps
	// every socket open: nothing is refused meanwhile, new replies just wait.
	restartDrainCap = 5 * time.Minute
	// stopDrainCap bounds it on a plain stop (a signal: a person, systemd,
	// launchd). It stays inside launchd's 20 s exit timeout.
	stopDrainCap = 15 * time.Second
	// restartStartAllowance is how long a restarting daemon may take, after
	// its drain, to listen again.
	restartStartAllowance = 2 * time.Minute
	// sameStopWindow: a Ctrl-C in a terminal reaches the whole process group,
	// so a supervisor that forwards it (mewla-dev) delivers the same stop a
	// second time within milliseconds. Only a signal after this window is
	// someone asking again; it used to cut every reply at once (11-19 03:25:
	// "drained in 4ms: 2 cut").
	sameStopWindow = time.Second
)

type relayStop struct {
	mu         sync.Mutex
	drain      func(context.Context) modelprofiles.DrainResult
	socketPath string
	// stopping is told the moment a stop or restart is asked for, before
	// the drain: from then on no running Session is closed
	// (watcher.SetStopping).
	stopping func()
}

// onStop names what is told when a stop or restart is asked for.
func (r *relayStop) onStop(stopping func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopping = stopping
}

// set names the relay to drain and the control socket a restart marks.
func (r *relayStop) set(drain func(context.Context) modelprofiles.DrainResult, socketPath string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.drain, r.socketPath = drain, socketPath
}

// run waits for a stop to be requested, drains the relay, then ends the
// daemon's runtime with the same cause.
func (r *relayStop) run(requested context.Context, endRuntime context.CancelCauseFunc) {
	<-requested.Done()
	cause := context.Cause(requested)
	r.mu.Lock()
	drain, socketPath, stopping := r.drain, r.socketPath, r.stopping
	r.mu.Unlock()
	if stopping != nil {
		stopping()
	}
	if drain == nil {
		endRuntime(cause)
		return
	}
	restart := keepsProcessForRestart(cause)
	limit := stopDrainCap
	if restart {
		limit = restartDrainCap
	}
	if restart && socketPath != "" {
		if err := control.MarkRestarting(socketPath, os.Getpid(), time.Now().Add(limit+restartStartAllowance)); err != nil {
			logger.Warn("could not mark the restart for waiting commands", applog.Err(err))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	// Asked again to stop: stop now.
	started := time.Now()
	again := make(chan os.Signal, 1)
	signal.Notify(again, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		for {
			select {
			case received := <-again:
				if time.Since(started) < sameStopWindow {
					continue
				}
				logger.Info("asked to stop again, not waiting for model replies", slog.String("signal", fmt.Sprint(received)))
				cancel()
				return
			case <-ctx.Done():
				return
			}
		}
	}()
	result := drain(ctx)
	signal.Stop(again)
	cancel()
	if result.Waited > 0 || result.Cut > 0 {
		logger.Info("model relay drained",
			slog.Duration("took", time.Since(started).Round(time.Millisecond)), slog.Int("waited", result.Waited), slog.Int("cut", result.Cut), slog.String("kept_open", strings.Join(result.Held, ", ")))
	}
	runtimeEndAt.Store(time.Now().UnixNano())
	endRuntime(cause)
}

// runtimeEndAt is when the runtime was told to end (after the drain): a restart
// logs how long the shutdown after it took, phones being without the daemon
// from then until the new process listens.
var runtimeEndAt atomic.Int64

// keepsProcessForRestart: the stop is a restart this process carries out
// itself (an in-place restart, an update handover), so its pid answers again.
func keepsProcessForRestart(cause error) bool {
	var reexec *daemonReexec
	var handover *updateHandover
	return errors.As(cause, &reexec) || errors.As(cause, &handover)
}
