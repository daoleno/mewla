package grants

import "github.com/daoleno/mewla/daemon/applog"

var logger = applog.Component("grants")

// Failures the follow loop would otherwise repeat every tick are logged once
// per change.
var (
	readChanges   applog.Changes
	sealChanges   applog.Changes
	noteChanges   applog.Changes
	statusChanges applog.Changes
)
