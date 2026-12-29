package main

import (
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/push"
	"github.com/daoleno/mewla/daemon/vdisplay"
)

// windowClosed is what Mewla does with the news that it closed an agent's
// display and the browser window on it; the Worker hears it with its next
// result in every case.
type windowClosed struct {
	forget func(worker string)
	// record writes a line into the record of the Worker's Work.
	record func(worker, line string, at time.Time) error
	// notify sends a notification to the person's phones.
	notify func(worker, title, body string) error
	logger *slog.Logger
}

func (c windowClosed) tell(worker, name, why string) {
	c.forget(worker)
	if why == vdisplay.WhyDone {
		// The person closed a page left for them: nobody to tell.
		c.logger.Info("closed the window left for the person", applog.Session(worker), slog.String("reason", why))
		return
	}
	who := strings.TrimSpace(name)
	if who == "" {
		who = "An agent"
	}
	c.logger.Info("closed the display and browser window of an agent", applog.Session(worker), slog.String("agent", who), slog.String("reason", why))
	line := who + "'s browser window closed: " + why + "."
	if why == vdisplay.WhyIdle {
		// Tidying up: nobody has to do anything, so no phone rings for it.
		if err := c.record(worker, line, time.Now()); err != nil {
			c.logger.Warn("could not note the closed window in the Work", applog.Err(err), applog.Session(worker))
		}
		return
	}
	if err := c.notify(worker, "Screen", line); err != nil && !errors.Is(err, push.ErrNoRegistration) {
		c.logger.Warn("could not tell the person the display closed", applog.Err(err), applog.Session(worker))
	}
}
