//go:build ghosttyvt && cgo && (linux || darwin)

package agentupkeep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// waitScript stands in for `mewla codex-server-wait SOCKET`.
func waitScript(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mewla")
	script := "#!/bin/sh\nn=0\nwhile [ ! -S \"$2\" ] && [ $n -lt 150 ]; do sleep 0.1; n=$((n+1)); done\n"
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

// TestRealCodexCheckTellsSlowFromBroken puts a script before the real Codex.
// Being slow is never a verdict on a version.
func TestRealCodexCheckTellsSlowFromBroken(t *testing.T) {
	program := os.Getenv("MEWLA_TEST_CODEX")
	if program == "" {
		t.Skip("set MEWLA_TEST_CODEX to a codex to check")
	}
	check := func(t *testing.T, script string, mode os.FileMode) error {
		dir := t.TempDir()
		wrapped := filepath.Join(dir, "codex")
		if err := os.WriteFile(wrapped, []byte("#!/bin/sh\n"+script+"\nexec "+program+" \"$@\"\n"), mode); err != nil {
			t.Fatal(err)
		}
		_, err := codexCheck{Program: wrapped, Dir: t.TempDir(), PATH: dir + ":" + os.Getenv("PATH"), Mewla: waitScript(t)}.Run(context.Background())
		t.Logf("%.300v", err)
		return err
	}
	const tui = `case " $* " in *" app-server "*|*" debug "*|*" --version "*) ;; *) `
	t.Run("a screen Mewla cannot read", func(t *testing.T) {
		if os.Getenv("MEWLA_TEST_UNREADABLE") == "" {
			t.Skip("set MEWLA_TEST_UNREADABLE=1; it changes how every screen is read")
		}
		inputReady = func(string, string) bool { return false }
		if err := check(t, "", 0o755); err == nil || errors.Is(err, errCheckLate) {
			t.Fatal("not refused")
		}
	})
	for name, c := range map[string]struct {
		script string
		mode   os.FileMode
		want   string
	}{
		"draws after 50 s":            {tui + "sleep 50;; esac", 0o755, "passes"},
		"its server comes after 30 s": {`case " $* " in *" --help "*) ;; *" app-server "*) sleep 30;; esac`, 0o755, "late"},
		"may not be started here":     {"", 0o644, "late"},
		"crashes":                     {`[ "$1" = --version ] && kill -SEGV $$`, 0o755, "refused"},
		"lists no models":             {`[ "$1" = debug ] && { echo '{}'; exit 0; }`, 0o755, "refused"},
		"has no such server":          {`case " $* " in *" app-server "*) echo "error: unexpected argument '--listen' found" >&2; exit 2;; esac`, 0o755, "refused"},
		"ends at start":               {tui + "echo boom; exit 1;; esac", 0o755, "refused"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := "passes"
			if err := check(t, c.script, c.mode); errors.Is(err, errCheckLate) {
				got = "late"
			} else if err != nil {
				got = "refused"
			}
			if got != c.want {
				t.Fatalf("%s, want %s", got, c.want)
			}
		})
	}
}
