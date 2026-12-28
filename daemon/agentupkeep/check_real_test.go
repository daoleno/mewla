//go:build ghosttyvt && cgo && (linux || darwin)

package agentupkeep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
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

// TestRealAgentsPassTheCheck runs the checks on installed agents. It uses no
// account, no tokens and no network. OLD is the version before, to go on from:
//
//	MEWLA_TEST_CODEX=/path/to/codex [MEWLA_TEST_CODEX_OLD=/path] go test -tags ghosttyvt ./agentupkeep -run TestRealAgentsPass
//
// and the same with GROK, PI, OPENCODE and CLAUDE.
func TestRealAgentsPassTheCheck(t *testing.T) {
	for _, k := range kinds(waitScript(t)) {
		name := "MEWLA_TEST_" + strings.ToUpper(k.id)
		program := os.Getenv(name)
		if program == "" {
			continue
		}
		t.Run(k.id, func(t *testing.T) {
			started := time.Now()
			passed, err := k.check(context.Background(), trial{Program: program, Old: os.Getenv(name + "_OLD"), Dir: t.TempDir(), PATH: filepath.Dir(program) + ":" + os.Getenv("PATH")})
			if err != nil {
				t.Fatalf("%s %+v: %v", k.name, passed, err)
			}
			if k.id == "agy" && passed.Resumes {
				t.Fatal("ACP initialize did not prove a signed-in resume")
			}
			if k.id != "agy" && os.Getenv(name+"_OLD") != "" && !passed.Resumes {
				t.Fatalf("%s %+v does not go on", k.name, passed)
			}
			t.Logf("%s passed in %s: %+v", k.name, time.Since(started).Round(100*time.Millisecond), passed)
		})
	}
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
		_, err := checkCodex(context.Background(), trial{Program: wrapped, Dir: t.TempDir(), PATH: dir + ":" + os.Getenv("PATH")}, waitScript(t))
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
