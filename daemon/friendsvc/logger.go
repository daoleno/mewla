package friendsvc

import "github.com/daoleno/mewla/daemon/applog"

var logger = applog.Component("friends")

// sweepChanges keeps a failing sweep from repeating on every pass.
var sweepChanges applog.Changes
