package doctor

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/addressbook"
)

// What runs out of the probe budget (a cold program, a busy server) says it
// did not answer in time and is asked again; it never becomes a verdict.
func TestChecksThatRunOutOfTimeAreNotVerdicts(t *testing.T) {
	// Programs and servers that answer nothing until their budget is gone.
	silentCommand := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		<-ctx.Done()
		return nil, errors.New("killed")
	}
	silentHTTP := func(ctx context.Context, url string) (int, []byte, error) {
		<-ctx.Done()
		return 0, nil, ctx.Err()
	}
	refusedHTTP := func(ctx context.Context, url string) (int, []byte, error) {
		return 0, nil, errors.New("connection refused")
	}
	inUse := func(network, address string) (io.Closer, error) { return nil, errors.New("address in use") }
	found := func(file string) (string, error) { return "/usr/bin/" + file, nil }

	t.Run("ffmpeg", func(t *testing.T) {
		check := newEnv(Options{GOOS: "linux", LookPath: found, RunCommand: silentCommand, ProbeTimeout: 50 * time.Millisecond}).checkScreen()
		if len(check.Missing) != 0 || len(check.Late) != 1 || check.Status != StatusWarn || !strings.Contains(check.Summary, "did not answer in time") || strings.Contains(check.Summary, "H.264") {
			t.Fatalf("late ffmpeg = %+v", check)
		}
	})

	t.Run("the address Mewla listens on", func(t *testing.T) {
		late := newEnv(Options{Addr: "127.0.0.1:9876", HTTPGet: silentHTTP, Listen: inUse, ProbeTimeout: 50 * time.Millisecond}).checkListen(t.TempDir())
		if late.Status != StatusWarn || late.Remediation != "" || strings.Contains(late.Summary, "non-Mewla") || !strings.Contains(late.Summary, "did not answer in time") {
			t.Fatalf("late listen = %+v", late)
		}
		// A refusal is an answer: the address is someone else's.
		other := newEnv(Options{Addr: "127.0.0.1:9876", HTTPGet: refusedHTTP, Listen: inUse, ProbeTimeout: 50 * time.Millisecond}).checkListen(t.TempDir())
		if other.Status != StatusFail || other.Remediation != RemediationPortInUse {
			t.Fatalf("refused listen = %+v", other)
		}
	})

	t.Run("a saved address", func(t *testing.T) {
		stateDir := t.TempDir()
		book, err := addressbook.New(stateDir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := book.Add("https://mewla.example", addressbook.SourceManual); err != nil {
			t.Fatal(err)
		}
		checks := newEnv(Options{HTTPGet: silentHTTP, ProbeTimeout: 50 * time.Millisecond}).checkAddresses(stateDir)
		if len(checks) != 1 || checks[0].Reachable || strings.Contains(checks[0].Summary, "unreachable") || !strings.Contains(checks[0].Summary, "did not answer in time") {
			t.Fatalf("late address = %+v", checks)
		}
	})

	t.Run("OpenCode models and service", func(t *testing.T) {
		item := ExecutorCheck{}
		newEnv(Options{RunCommand: silentCommand, ProbeTimeout: 50 * time.Millisecond}).probeOpenCodeRuntime("/usr/bin/opencode", &item)
		summary := appendOpenCodeProbeSummary("opencode ready", item.ModelsStatus, item.ServiceStatus, item.LateChecks)
		if item.ModelsStatus != StatusUnknown || item.ServiceStatus != StatusUnknown || len(item.LateChecks) != 2 ||
			strings.Contains(summary, "failed") || strings.Contains(summary, "not running") || strings.Count(summary, "did not answer in time") != 2 {
			t.Fatalf("late OpenCode runtime = %+v; %q", item, summary)
		}
	})
}
