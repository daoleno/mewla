package main

import (
	"errors"
	"log/slog"
	"strings"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/watcher"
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
	// Typed text is sent, not left as a draft in the agent's prompt, only when it ends in a newline.
	typed := ensureTrailingNewline(text)
	var err error
	// A delegated Worker gets a turn of its own, as worker send gives it (one lent by another computer's Brain is
	// admitted in that computer's Work ledger). When the ledger refuses it outright (no Brain Work owns the Session,
	// as for a Worker spawned by hand), the input definitely did not reach the pane, and it is typed there instead.
	if w.Delegated {
		_, err = a.submitWorkerHandoff(worker, w.Command, text, "", false)
		var refused *watcher.InputSubmissionError
		if errors.As(err, &refused) && refused.Result.Outcome == watcher.InputNotSubmitted {
			displayLogger.Info("no turn for the person's done, typing it to the agent", applog.Session(worker), applog.Err(err))
			err = a.watcher.SendInputWhenReady(worker, w.Command, typed)
		}
	} else {
		err = a.watcher.SendInputWhenReady(worker, w.Command, typed)
	}
	if err != nil {
		displayLogger.Warn("couldn't tell the agent the person is done with its page", applog.Session(worker), applog.Err(err))
		return
	}
	displayLogger.Info("told the agent the person is done with its page", applog.Session(worker), slog.String("page", what))
}
