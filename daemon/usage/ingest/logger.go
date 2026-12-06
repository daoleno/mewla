package ingest

import "github.com/daoleno/mewla/daemon/applog"

var logger = applog.Component("usage")

// storeChanges keeps a failing store from logging on every request.
var storeChanges applog.Changes
