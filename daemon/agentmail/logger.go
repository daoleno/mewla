package agentmail

import "github.com/daoleno/mewla/daemon/applog"

var logger = applog.Component("mail")

// fetchFailures keeps a failing fetch loop to a first line, a summary every
// five minutes by kind of failure, and one line when it works again.
var fetchFailures applog.Episode
