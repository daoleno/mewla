package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
)

// 12-07: Done in Screen typed the agent its wake-up line without a newline, so it sat in Claude's prompt as a draft
// and the agent never went on. A plain Worker is typed to; so is a delegated one whose turn no Brain Work admits (a
// Worker spawned by hand), which the ledger refuses outright.
func TestPersonDoneIsSentToTheAgentNotLeftAsADraft(t *testing.T) {
	for _, delegated := range []bool{false, true} {
		fw := newFakeControlWatcher()
		fw.workers["w1"] = &classifier.Worker{ID: "w1", Command: "claude", Delegated: delegated}
		if delegated {
			fw.delegatedErr = &watcher.InputSubmissionError{
				Result: watcher.InputResult{Outcome: watcher.InputNotSubmitted},
				Cause:  errors.New("no active Brain Work owns delegated Session w1; input was not submitted"),
			}
		}
		store := newControlBrainStore(t)
		app := &controlApp{watcher: fw, brainStore: store, brainService: brain.NewService(store, fw, nil)}
		app.personDoneWithPage("w1", "Testers form")
		if len(fw.ready) != 1 {
			t.Fatalf("delegated=%v: want the line typed once, got ready=%#v submitted=%#v", delegated, fw.ready, fw.submitted)
		}
		text := fw.ready[0].text
		if !strings.HasSuffix(text, "\n") || !strings.Contains(text, "“Testers form”") {
			t.Fatalf("delegated=%v: typed %q, want the page named and a newline to send it", delegated, text)
		}
	}
}
