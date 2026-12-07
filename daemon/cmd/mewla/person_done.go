package main

import (
	"log/slog"
	"strings"

	"github.com/daoleno/mewla/daemon/applog"
)

// personDoneWithPage wakes a Worker whose page the person was left (a
// captcha, a sign-in) once they say they are done with it in Screen (Give
// back, or Done after bringing it onto the computer's own screen): the agent
// hears it in its Session and carries on. A Worker whose Session closed has
// nobody to wake: its page was handed to the person.
func (a *controlApp) personDoneWithPage(worker, what string) {
	if a.watcher == nil || !a.workerOpen(worker) {
		return
	}
	w := a.watcher.GetWorker(worker)
	if w == nil {
		return
	}
	page := "the page you left for them"
	if what = strings.TrimSpace(what); what != "" {
		page += " (“" + what + "”)"
	}
	text := "The person is done with " + page + ": they handed it back in Mewla's Screen. Read the page again (a snapshot), check what they did, and carry on with your task."
	var err error
	if w.Delegated {
		_, err = a.submitWorkerHandoff(worker, w.Command, text, "", false)
	} else {
		err = a.watcher.SendInputWhenReady(worker, w.Command, text)
	}
	if err != nil {
		displayLogger.Warn("couldn't tell the agent the person is done with its page", applog.Session(worker), applog.Err(err))
		return
	}
	displayLogger.Info("told the agent the person is done with its page", applog.Session(worker), slog.String("page", what))
}
