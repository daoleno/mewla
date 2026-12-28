package watch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// claudeSays has the claude on PATH answer with a result.
func claudeSays(t *testing.T, result string) *Asker {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\ncat >/dev/null\necho '"+result+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	return NewAsker(AskerOptions{Task: "Feed finding", Workdir: t.TempDir(), Web: true, SearchOnly: true, Strict: true, Preferred: func() string { return "claude" }})
}

func TestAFailedRunSaysWhatItCost(t *testing.T) {
	asker := claudeSays(t, `{"is_error":true,"terminal_reason":"max_budget","result":"over budget","total_cost_usd":2.01,"usage":{"output_tokens":9000},"modelUsage":{"claude-haiku-5-5":{"outputTokens":9000,"costUSD":2.01}}}`)
	_, usage, err := asker.Ask(context.Background(), "s", "p", "{}")
	if err == nil || errors.Is(err, ErrRefused) || usage.CostUSD != 2.01 || usage.OutputTokens != 9000 || usage.ByModel["claude-haiku-5-5"].USD != 2.01 {
		t.Errorf("%+v %v", usage, err)
	}
}

func TestARunRefusedBeforeItBeganIsToldApart(t *testing.T) {
	asker := claudeSays(t, `{"is_error":true,"result":"no access to this model","total_cost_usd":0,"usage":{"output_tokens":0},"modelUsage":{}}`)
	if _, usage, err := asker.Ask(context.Background(), "s", "p", "{}"); !errors.Is(err, ErrRefused) || usage.CostUSD != 0 {
		t.Errorf("%+v %v", usage, err)
	}
}
