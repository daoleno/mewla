package friends

import "github.com/daoleno/mewla/daemon/applog"

var logger = applog.Component("friends")

// autoPostChanges keeps a failing auto-post pass from repeating every tick.
var autoPostChanges applog.Changes
