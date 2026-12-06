package agentmail

import "github.com/daoleno/mewla/daemon/applog"

var logger = applog.Component("mail")

// fetchChanges keeps a failing fetch loop to one line per change.
var fetchChanges applog.Changes
