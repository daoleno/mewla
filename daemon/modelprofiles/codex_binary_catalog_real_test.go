package modelprofiles

import (
	"os/exec"
	"testing"
)

// The reader parses what a real Codex prints. A Codex that answers with
// something else (the "not json" fake of the failure test) is a fault of that
// binary, not of the reader; this pins that the installed one is not it.
func TestInstalledCodexCatalogParsesTheRealBinary(t *testing.T) {
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("no codex on PATH")
	}
	catalog, err := InstalledCodexCatalog()()
	if err != nil {
		t.Fatalf("the installed codex's catalog did not parse: %v", err)
	}
	if len(catalog.IDs) == 0 {
		t.Fatal("the installed codex lists no model")
	}
}
