package work

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClaudePermissionModeIsTheLastRecorded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.jsonl")
	lines := `{"type":"permission-mode","permissionMode":"bypassPermissions","sessionId":"s"}
{"type":"user","permissionMode":"default","message":{"content":"x"}}
{"type":"assistant","message":{"content":"the permissionMode is \"permissionMode\":\"plan\""}}
`
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ClaudePermissionMode(path); got != "default" {
		t.Fatalf("mode = %q", got)
	}
	if got := ClaudePermissionMode(filepath.Join(t.TempDir(), "none")); got != "" {
		t.Fatalf("mode = %q", got)
	}
}
