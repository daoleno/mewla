package watcher

import (
	"os"
	"strings"
	"testing"
)

// Re-check N5: a Worker another computer starts here carries that computer's
// mark into its Session (opts.Env), so what it runs is refused what only the
// person does and reaches no further computer. A mark the daemon itself
// inherited reaches no Session.
func TestALentWorkersSessionKeepsItsCallersMark(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, inherited := range []string{"", "computer:the-daemons-own"} {
		t.Run("inherited="+inherited, func(t *testing.T) {
			t.Setenv("MEWLA_CALLER", inherited)
			w := New(0)
			backend := useFakeSessionBackend(w, newFakeSessionBackend())
			create := func(env map[string]string) string {
				t.Helper()
				before := len(backend.created)
				if _, err := w.CreateSession("", CreateSessionOptions{Cwd: cwd, Command: "codex", Name: "lent", Detached: true, Env: env}); err != nil {
					t.Fatal(err)
				}
				if len(backend.created) != before+1 {
					t.Fatalf("created = %+v", backend.created)
				}
				return strings.Join(backend.created[before].env, "\n")
			}
			lent := create(map[string]string{"MEWLA_CALLER": "computer:linux"})
			if !strings.Contains(lent, "MEWLA_CALLER=computer:linux") || strings.Count(lent, "MEWLA_CALLER=") != 1 {
				t.Fatalf("the lent Worker's Session lost or doubled its caller's mark:\n%s", lent)
			}
			own := create(nil)
			if strings.Contains(own, "MEWLA_CALLER=") {
				t.Fatalf("a Session of this computer's own carries a caller's mark:\n%s", own)
			}
		})
	}
}
