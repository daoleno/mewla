package classifier

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Every sentence the turn ledger writes itself is known as a runtime note, so
// a new one cannot reach a person's screen unnoticed (12-23: "Turn ended
// without a progress report; …" stood in the Work list).
func TestLedgerSentencesAreRuntimeNotes(t *testing.T) {
	seen := 0
	for _, name := range []string{"../brain/turn_ledger.go", "../watcher/watcher.go", "../watcher/turn_ledger.go", "../watcher/turn_recovery.go", "../brain/service.go"} {
		file, err := parser.ParseFile(token.NewFileSet(), filepath.FromSlash(name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			text, _ := strconv.Unquote(literal.Value)
			if !strings.HasPrefix(text, "Delegated ") && !strings.HasPrefix(text, "Turn ended ") && !strings.HasPrefix(text, "Worker's turn ended ") && !strings.HasPrefix(text, "Worker stopped ") {
				return true
			}
			seen++
			if !RuntimeNote(text) {
				t.Errorf("%s: %q would be shown as a Worker's words", name, text)
			}
			return true
		})
	}
	if seen < 20 {
		t.Fatalf("read only %d sentences: the ledger moved", seen)
	}
}

func TestSetSummaryKeepsTheWorkersLastWords(t *testing.T) {
	const note = "Turn ended without a progress report; waiting for the Worker's report"
	worker := &Worker{}
	worker.SetSummary(note, "Proving the fix")
	if worker.Summary != "Proving the fix" || worker.BrainSummary() != note {
		t.Fatalf("line %q, Brain reads %q", worker.Summary, worker.BrainSummary())
	}
	worker.SetSummary(note, "")
	if worker.Summary != "" {
		t.Fatalf("a Worker that said nothing has the line %q", worker.Summary)
	}
	// A Worker's own sentence is its own, even about delegating.
	worker.SetSummary("Delegated the review to a second Worker", "Proving the fix")
	if worker.Summary != "Delegated the review to a second Worker" || worker.BrainSummary() != worker.Summary {
		t.Fatalf("line %q", worker.Summary)
	}
}
