package brain

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/work"
)

func TestHeadlessJudgeReachesOnlyTheModelRoute(t *testing.T) {
	bin := t.TempDir()
	record := filepath.Join(t.TempDir(), "env")
	t.Setenv("RECORD", record)
	claude := filepath.Join(bin, "claude")
	script := "#!/bin/sh\necho \"$CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC $*\" > \"$RECORD\"\necho done\n"
	if err := os.WriteFile(claude, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	judge := NewHeadlessJudge(func() work.WorkerExecutor { return work.WorkerExecutor{Command: claude} }, t.TempDir())
	_, _ = judge.Judge(context.Background(), "brief")
	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	// The gateway is in the user's settings (--setting-sources user); nothing else is sent.
	if !strings.HasPrefix(string(raw), "1 ") || !strings.Contains(string(raw), "--setting-sources user") {
		t.Fatalf("claude ran with: %s", raw)
	}
}
