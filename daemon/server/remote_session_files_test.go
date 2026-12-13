package server

import (
	"os"
	"path/filepath"
	"testing"
)

// A file fetched from another computer is read under its own path there: its
// text reads whole, not "changed while reading" (computers round 3: every
// remote Markdown preview failed so), and a copy that changes after the open
// still says so.
func TestARemoteFilesCopyReadsUnderItsOwnPath(t *testing.T) {
	dir := t.TempDir()
	copyPath := filepath.Join(dir, "GATE.md")
	if err := os.WriteFile(copyPath, []byte("# Gate on mini 1\n\nM1-ONLY the last line.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	resolved, err := openSessionFile(dir, "GATE.md")
	if err != nil {
		t.Fatal(err)
	}
	adoptRemotePath(resolved, "/srv/lab/GATE.md", "/srv/lab")
	if resolved.canonicalPath != "/srv/lab/GATE.md" || resolved.relativePath != "GATE.md" {
		t.Fatalf("named %q (%q)", resolved.canonicalPath, resolved.relativePath)
	}
	text, err := readSessionFileText(resolved, resolved.generation)
	if err != nil || text.Content != "# Gate on mini 1\n\nM1-ONLY the last line.\n" {
		t.Fatalf("text = %+v, %v", text, err)
	}

	again, err := openSessionFile(dir, "GATE.md")
	if err != nil {
		t.Fatal(err)
	}
	adoptRemotePath(again, "/srv/lab/GATE.md", "")
	generation := again.generation
	if err := os.WriteFile(copyPath, []byte("# replaced while open, longer than before\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSessionFileText(again, generation); err == nil {
		t.Fatal("a copy that changed after the open read as if it had not")
	}
}
