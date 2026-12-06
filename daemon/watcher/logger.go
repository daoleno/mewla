package watcher

import "github.com/daoleno/mewla/daemon/applog"

var logger = applog.Component("watcher")

// changes holds the failures that repeat every pass, so each is logged once
// per change and again when it clears.
var changes applog.Changes
