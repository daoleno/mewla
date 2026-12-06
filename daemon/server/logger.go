package server

import "github.com/daoleno/mewla/daemon/applog"

var (
	logger       = applog.Component("server")
	wsLogger     = applog.Component("websocket")
	pushLogger   = applog.Component("push")
	clientLogger = applog.Component("client")
	screenLogger = applog.Component("screen")
	phoneLogger  = applog.Component("phone")
)
