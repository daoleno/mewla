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
	// Text typed into a prompt the pane shows (a permission, a plan) would answer it by accident, as worker send
	// refuses to: the agent hears the hand back with its next browser call instead.
	if open := a.openPrompt(worker, w); open != nil {
		displayLogger.Info("didn't tell the agent the person is done with its page: it waits on a prompt", applog.Session(worker), slog.String("prompt", open.ID))
		return
	}
	page := "the page you left for them"
	if what = strings.TrimSpace(what); what != "" {
		page += " (“" + what + "”)"
	}
	text := "The person is done with " + page + ": they handed it back in Mewla's Screen. Read the page again (a snapshot), check what they did, and carry on with your task."
	var err error
	// A delegated Worker that a Brain Work owns gets a turn of its own, as worker send gives it; one lent by another
	// computer's Brain is admitted in that computer's Work ledger (the computers ledger router). A Worker no Work owns
	// (spawned by hand) has no turn to open: the text goes to its pane as typed input.
	if w.Delegated && a.ownedByWork(worker, w.LentTo) {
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

// ownedByWork says whether a Brain Work owns the delegated Session: here, or on
// the computer that lent it (whose ledger the watcher's router asks).
func (a *controlApp) ownedByWork(worker, lentTo string) bool {
	if lentTo != "" {
		return true
	}
	if a.brainService == nil {
		return false
	}
	_, ok := a.brainService.ActiveWorkOfSession(worker)
	return ok
}
