package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/daoleno/mewla/daemon/control"
)

// recordingControlApp answers through the real control app (its refusals
// come first) and keeps every request with its answer.
type recordingControlApp struct {
	mu   sync.Mutex
	seen []controlExchange
}

type controlExchange struct {
	req  control.Request
	resp control.Response
}

func (r *recordingControlApp) HandleControlRequest(req control.Request) (resp control.Response) {
	defer func() {
		if recovered := recover(); recovered != nil {
			resp = control.ErrorResponse("test_unserved", fmt.Sprint(recovered))
		}
		r.mu.Lock()
		r.seen = append(r.seen, controlExchange{req: req, resp: resp})
		r.mu.Unlock()
	}()
	return (&controlApp{}).HandleControlRequest(req)
}

// Re-check N2b: every person-only rule holds through the command a person
// would type, run as another computer's command (MEWLA_CALLER) and as a
// managed Session (MEWLA_WORKER_ID). The list is the refusal list itself, so a
// rule added there is held to its command here; a command that sends its
// request any other way than through the control client is caught.
func TestEveryPersonOnlyRuleHoldsThroughTheCLI(t *testing.T) {
	marks := []struct{ name, caller, session string }{
		{"another computer's command", "computer:x", ""},
		{"a managed Session", "", "mh-brain"},
	}
	for _, mark := range marks {
		for _, rule := range personOnly {
			if rule.peerOnly && mark.caller == "" {
				continue
			}
			t.Run(mark.name+"/"+rule.what, func(t *testing.T) {
				t.Setenv("MEWLA_CALLER", mark.caller)
				t.Setenv("MEWLA_WORKER_ID", mark.session)
				t.Setenv("MEWLA_SESSION_ID", "")
				t.Setenv("MEWLA_STATE_DIR", "")
				stateDir, err := os.MkdirTemp("", "n2b")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.RemoveAll(stateDir) })
				socketPath, err := control.DefaultSocketPath(stateDir)
				if err != nil {
					t.Fatal(err)
				}
				app := &recordingControlApp{}
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan error, 1)
				go func() { done <- (&control.Server{Path: socketPath, Handler: app}).Run(ctx) }()
				t.Cleanup(func() { cancel(); <-done })
				waitForCLISocketAccepting(t, socketPath)

				args := make([]string, len(rule.cli))
				for i, arg := range rule.cli {
					args[i] = strings.ReplaceAll(arg, "{state}", stateDir)
				}
				_ = run(args, io.Discard)

				app.mu.Lock()
				defer app.mu.Unlock()
				asked := 0
				for _, seen := range app.seen {
					if !rule.matches(seen.req) {
						continue
					}
					asked++
					if seen.resp.Error == nil || seen.resp.Error.Code != "person_only" {
						t.Fatalf("mewla %s: the daemon was asked and did not refuse it (%+v)", strings.Join(rule.cli, " "), seen.resp.Error)
					}
				}
				if asked == 0 {
					t.Fatalf("mewla %s never asked the daemon for %s (requests: %d)", strings.Join(rule.cli, " "), rule.what, len(app.seen))
				}
			})
		}
	}
}
