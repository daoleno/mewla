//go:build ghosttyvt && cgo && (linux || darwin)

package agentupkeep

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// waitScript stands in for `mewla codex-server-wait SOCKET`.
func waitScript(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mewla")
	script := "#!/bin/sh\nn=0\nwhile [ ! -S \"$2\" ] && [ $n -lt 300 ]; do sleep 0.1; n=$((n+1)); done\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestRealCodexPassesTheCheck runs the check on an installed Codex. It uses no
// account and no tokens:
//
//	MEWLA_TEST_CODEX=/path/to/codex go test -tags ghosttyvt ./agentupkeep -run TestRealCodexPasses
func TestRealCodexPassesTheCheck(t *testing.T) {
	program := os.Getenv("MEWLA_TEST_CODEX")
	if program == "" {
		t.Skip("set MEWLA_TEST_CODEX to a codex to check")
	}
	started := time.Now()
	version, err := codexCheck{Program: program, Dir: t.TempDir(), PATH: filepath.Dir(program) + ":" + os.Getenv("PATH"), Mewla: waitScript(t)}.Run(context.Background())
	if err != nil {
		t.Fatalf("Codex %s: %v", version, err)
	}
	t.Logf("Codex %s passed in %s", version, time.Since(started).Round(100*time.Millisecond))
}
