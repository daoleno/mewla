package main

import (
	"github.com/daoleno/mewla/daemon/applog"
)

// The command's log areas. A line says which area it is from, so one daemon
// start reads as lifecycle, updates, skills, agent event feeds and so on.
var (
	logger           = applog.Component("mewla")
	updateLogger     = applog.Component("update")
	skillsLogger     = applog.Component("skills")
	permissionLogger = applog.Component("permission")
	displayLogger    = applog.Component("display")
	hostLogger       = applog.Component("host")
	pprofLogger      = applog.Component("pprof")
	bootLogger       = applog.Component("boot")
	oomLogger        = applog.Component("outage")
	eventsLogger     = applog.Component("agentevents")
	brainLogger      = applog.Component("brain")
	workLogger       = applog.Component("work")
)

var relayLogger = applog.Component("relay")
