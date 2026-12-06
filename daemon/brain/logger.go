package brain

import "github.com/daoleno/mewla/daemon/applog"

var logger = applog.Component("brain")

// passChanges makes a background pass that fails the same way every tick
// log once per change instead of once per tick.
var passChanges applog.Changes
