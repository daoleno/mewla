package remote

import "github.com/daoleno/mewla/daemon/applog"

var logger = applog.Component("remote")

// remoteChanges keeps a problem that repeats on every poll or retry to one
// line per change.
var remoteChanges applog.Changes
