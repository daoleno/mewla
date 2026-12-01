package main

import (
	"context"
	"log"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/downtime"
	"github.com/daoleno/mewla/daemon/userunit"
)

// keepThroughOOM makes the daemon the last thing an out-of-memory kill takes,
// before it starts anything: it leaves a unit that one OOM kill stops whole
// (a terminal's or tmux pane's scope, where the kill of one Chrome it started
// stopped the daemon on 12-01) for a scope of its own that keeps going, and
// lowers its own oom_score_adj as far as the kernel lets it. What it starts
// is raised above it on every resource sample (server.runResourceTelemetry).
// An installed service's unit file carries OOMPolicy=continue itself.
func keepThroughOOM() {
	placement, err := userunit.KeepThroughOOM("mewla-daemon", "Mewla daemon")
	if err != nil {
		log.Printf("WARN out-of-memory guard: %v; %s", err, placement)
	} else if placement.From != "" && placement.Policy != "continue" {
		log.Printf("out-of-memory guard: %s", placement)
	}
	if _, err := userunit.LowerOwnOOMScore(); err != nil {
		log.Printf("WARN out-of-memory guard: oom_score_adj: %v", err)
	}
}

// outageReportDelay is how long a daemon back from an unclean death lets
// its own recovery run (turn recovery resumes refused Workers on its first
// polls) before telling Brain what resumed and what did not.
const outageReportDelay = 3 * time.Minute

// startOutageMark starts this daemon's alive mark and returns the outages to
// tell Brain: the one the daemon before it left by ending without stopping,
// and any found earlier but not told yet (a reload inside the wait).
func startOutageMark(stateDir string) (*downtime.Keeper, []downtime.Outage) {
	keeper, outage, err := downtime.Start(stateDir, time.Now().UTC(), downtime.JournalCause)
	if err != nil {
		log.Printf("WARN alive mark: %v", err)
	}
	if outage != nil {
		log.Printf("%s", outage.Summary(time.Local))
	}
	return keeper, downtime.Pending(stateDir)
}

// reportOutage tells Brain about each outage worth telling: one a person
// noticed (two minutes or more), or one the OS explains. A dev reload's
// killed daemon back in seconds is not one. Each stays pending until told.
func reportOutage(ctx context.Context, stateDir string, outages []downtime.Outage, service *brain.Service) {
	if len(outages) == 0 || service == nil {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(outageReportDelay):
	}
	for _, outage := range outages {
		if outage.Down() >= 2*time.Minute || outage.Cause != "" || outage.Rebooted {
			if err := service.RouteDaemonOutage(outage, outage.To); err != nil {
				log.Printf("WARN telling Brain about the outage: %v", err)
				continue
			}
		}
		if err := downtime.Told(stateDir, outage); err != nil {
			log.Printf("WARN outage told, but still marked pending: %v", err)
		}
	}
}
