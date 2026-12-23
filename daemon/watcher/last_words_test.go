package watcher

import (
	"testing"

	"github.com/daoleno/mewla/daemon/classifier"
)

// A Worker's line under a running turn is its last words; under a question or a
// failure those would read as the question or the failure, so it is empty.
func TestTheLineKeepsLastWordsOnlyWhileTheTurnGoesOn(t *testing.T) {
	for status, want := range map[TurnStatus]string{TurnRunning: "Proving the fix", TurnBlocked: "", TurnFailed: ""} {
		worker := &classifier.Worker{}
		turn := TurnSnapshot{Status: status, Said: "Proving the fix"}
		if status == TurnRunning {
			turn.Summary = "Turn ended without a progress report; waiting for the Worker's report"
		}
		state, summary := projectDelegatedTurn(worker, turn)
		worker.SetSummary(summary, lastWords(state, turn))
		if worker.Summary != want || worker.Note == "" {
			t.Errorf("%s: line %q, note %q", status, worker.Summary, worker.Note)
		}
	}
}
