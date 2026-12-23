package classifier

import "strings"

// runtimeNotes start the sentences Mewla writes itself about a Worker's turn
// (admitted, running, ended without a report, lost). They are for Brain and
// the logs; no person reads them.
var runtimeNotes = []string{
	"Delegated input ", "Delegated provider ", "Delegated Session ", "Delegated turn ",
	"Provider admitted the delegated input", "Turn ended without a progress report",
	"Worker's turn ended without a progress report", "Worker stopped without a terminal progress report",
	"Session outcome is unknown", "session.", "worker_stalled",
}

// RuntimeNote reports whether summary is Mewla's own lifecycle sentence, not
// words of a Worker.
func RuntimeNote(summary string) bool {
	summary = strings.TrimSpace(summary)
	for _, note := range runtimeNotes {
		if strings.HasPrefix(summary, note) {
			return true
		}
	}
	return false
}

// PersonWords is summary when a person may read it: a Worker's own words, or
// "" for a runtime note.
func PersonWords(summary string) string {
	if summary = strings.TrimSpace(summary); RuntimeNote(summary) {
		return ""
	}
	return summary
}

// SetSummary writes what a Worker's line says. A runtime note goes to Note,
// for Brain, and the line keeps said, the last words of the Worker ("" when it
// has said nothing).
func (w *Worker) SetSummary(summary, said string) {
	w.Summary, w.Note = summary, ""
	if RuntimeNote(summary) {
		w.Summary, w.Note = PersonWords(said), summary
	}
}

// BrainSummary is the line as Brain reads it: the runtime note when there is one.
func (w *Worker) BrainSummary() string {
	if w.Note != "" {
		return w.Note
	}
	return w.Summary
}
