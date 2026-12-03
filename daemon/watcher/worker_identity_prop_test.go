package watcher

import (
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug 678d31112: a process was taken for Claude when any argument named
// claude, so Cursor running `--model claude-opus-…` read as a Claude Worker.
// Property: for any interpreter-run program and any arguments, option values
// naming claude included, the process is Claude exactly when the program it
// runs is claude.
func TestPropWorkerIdentityComesFromTheExecutableNotItsArguments(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		comm := rapid.SampledFrom([]string{"node", "MainThread", "bun"}).Draw(t, "comm")
		program := rapid.SampledFrom([]string{"cursor-agent", "codex", "server.js", "index.js", "claude"}).Draw(t, "program")
		dir := rapid.SampledFrom([]string{"", "/opt/bin/", "/home/me/.local/bin/"}).Draw(t, "dir")
		model := "claude-" + rapid.StringMatching(`[a-z0-9-]{1,12}`).Draw(t, "model")
		interpreter := rapid.SampledFrom([]string{"node", "/usr/bin/node", "bun"}).Draw(t, "interpreter")
		args := []string{interpreter, dir + program}
		for _, extra := range rapid.SliceOfN(rapid.SampledFrom([]string{"--model " + model, "--force", "--use-system-ca", "--prompt claude", "-m=" + model}), 1, 4).Draw(t, "args") {
			args = append(args, extra)
		}
		line := strings.Join(args, " ")
		got := workerCommandFromProcess(processInfo{pid: 20, ppid: 10, comm: comm, args: line})
		if isClaude := got == "claude" || strings.HasPrefix(got, "claude "); isClaude != (program == "claude") {
			t.Fatalf("%s %q is read as %q", comm, line, got)
		}
	})
}
