package account

import "github.com/daoleno/mewla/daemon/applog"

var logger = applog.Component("account")

// pollChanges keeps an identity provider that is down from logging once per
// poll of every waiting login.
var pollChanges applog.Changes
