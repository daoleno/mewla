package watcher

import (
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug b909364b1: Claude runs its bundled ripgrep as its own executable under
// the name rg (on Windows claude.exe with `rg --files …`); the watcher took
// that child for the agent, so a new Session's identity changed under its
// first prompt. Property: a Claude process whose command line runs rg (any
// directory, quoting, case or .exe, any arguments) is never a Worker, while
// the same executable running Claude is one.
func TestPropClaudesBundledRipgrepIsNeverTheAgent(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		comm := rapid.SampledFrom([]string{"claude", "claude-code"}).Draw(t, "comm")
		dir := rapid.SampledFrom([]string{"", `C:\Users\me\AppData\Local\claude\`, "/usr/lib/claude/vendor/", "./"}).Draw(t, "dir")
		name := rapid.SampledFrom([]string{"rg", "RG", "rg.exe", "Rg.EXE"}).Draw(t, "rg name")
		quote := rapid.SampledFrom([]string{"", `"`, `'`}).Draw(t, "quote")
		args := rapid.SliceOfN(rapid.StringMatching(`[-a-zA-Z0-9_./*=]{1,10}`), 0, 5).Draw(t, "args")
		line := strings.TrimSpace(quote + dir + name + quote + " " + strings.Join(args, " "))
		if got := workerCommandFromProcess(processInfo{pid: 20, ppid: 10, comm: comm, args: line}); got != "" {
			t.Fatalf("%s running %q was taken for the agent: %q", comm, line, got)
		}
		agent := strings.TrimSpace(comm + " " + strings.Join(args, " "))
		if got := workerCommandFromProcess(processInfo{pid: 10, ppid: 1, comm: comm, args: agent}); got == "" {
			t.Fatalf("%s running %q is not taken for the agent", comm, agent)
		}
	})
}
