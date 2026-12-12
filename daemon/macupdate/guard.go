package macupdate

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/selfupdate"
)

// Guard watches an update from the app it replaced, kept beside it: it runs
// apart from launchd's job (which restarts with the new app), waits for the
// daemon that installed the update to end, then for the new daemon to answer
// as the new version. When it does, the previous app goes (Adopt). When it
// does not within Gate, the previous app is put back, the version is
// remembered as failed (it is not tried again, and Mewla says so), and
// launchd starts the job again from the app put back, whose daemon restores
// the databases as it starts.
type Guard struct {
	StateDir string
	Marker   Marker
	// Installer is the daemon that installed the update.
	Installer int
	// Gate is how long the new version has to answer once the installer has ended.
	Gate time.Duration
	// Healthy returns nil once the new daemon answers as Marker.To.
	Healthy func() error
	// Restart has launchd start the job again now.
	Restart func() error
	// HandOver, for a move (Marker.Move), runs once the installer has ended:
	// the old job goes and the new app registers its own.
	HandOver func() error
	// TakeBack, for a move, runs before the previous app is put back: the
	// new app's jobs and processes go.
	TakeBack func() error
	Poll     time.Duration
	now      func() time.Time
}

// Outcome is what the guard decided.
type Outcome struct {
	Adopted bool
	Reason  string
}

// installerWait bounds the wait for the installing daemon to end.
const installerWait = 2 * time.Minute

// Run decides the update; it returns when it has.
func (g Guard) Run(ctx context.Context) Outcome {
	if g.Poll <= 0 {
		g.Poll = time.Second
	}
	if g.now == nil {
		g.now = time.Now
	}
	sleep := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	for until := g.now().Add(installerWait); g.Installer > 1 && alive(g.Installer) && g.now().Before(until); {
		if !sleep(g.Poll) {
			return Outcome{Reason: "stopped"}
		}
	}
	if g.Marker.Move && g.HandOver != nil {
		if err := g.HandOver(); err != nil {
			logger.Warn("could not hand launchd's job to the moved app", applog.Err(err))
		}
	}
	deadline := g.now().Add(g.Gate)
	var last error
	for {
		if last = g.Healthy(); last == nil {
			Adopt(g.StateDir, g.Marker)
			logger.Info("updated Mewla answers, the previous app is removed", slog.String("version", g.Marker.To), slog.String("previous", g.Marker.From))
			return Outcome{Adopted: true}
		}
		if !g.now().Before(deadline) {
			break
		}
		if !sleep(g.Poll) {
			// Stopped (the Mac shuts down): the marker stays, and the new
			// daemon adopts the update at its next start.
			return Outcome{Reason: "stopped"}
		}
	}
	reason := fmt.Sprintf("Mewla %s did not answer within %s (%v)", g.Marker.To, g.Gate, last)
	logger.Error("updated Mewla did not answer in time, putting the previous app back", applog.Err(last), slog.String("version", g.Marker.To), slog.Duration("gate", g.Gate), slog.String("previous", g.Marker.From))
	// The daemon that starts from the app put back restores the databases
	// (no marker names its version).
	RemoveMarker(g.StateDir)
	if g.Marker.Move && g.TakeBack != nil {
		if err := g.TakeBack(); err != nil {
			logger.Warn("could not stop the moved app", applog.Err(err))
		}
	}
	if err := Restore(g.Marker.Bundle, g.Marker.Rollback, g.Marker.To); err != nil {
		reason += "; putting the previous app back failed: " + err.Error()
	}
	if err := selfupdate.RecordFailure(g.StateDir, selfupdate.Failure{Version: g.Marker.To, From: g.Marker.From, Code: "no_answer", Reason: reason, At: g.now()}); err != nil {
		logger.Warn("could not remember the failed update", applog.Err(err))
	}
	if err := g.Restart(); err != nil {
		logger.Error("could not start Mewla again", applog.Err(err))
	}
	return Outcome{Reason: reason}
}
