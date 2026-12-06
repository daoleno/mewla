package vdisplay

import "github.com/daoleno/mewla/daemon/applog"

var logger = applog.Component("vdisplay")

// adoptChanges keeps "took back the agent screen" to one line per change.
var adoptChanges applog.Changes
