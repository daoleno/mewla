package main

import "github.com/daoleno/mewla/daemon/applog"

var (
	logger     = applog.Component("relay")
	turnLogger = applog.Component("turn")
)
