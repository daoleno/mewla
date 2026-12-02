package brain

import (
	"errors"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/work"
)

func overrideService(t *testing.T) (*Service, *fakeWatcher) {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	restore := SetHostLookPath(func(name string) (string, error) { return "/usr/bin/" + name, nil })
	t.Cleanup(restore)
	fw := &fakeWatcher{}
	service := newTestService(t, store, fw, work.NewExecutorConfig(map[string]work.Executor{
		"claude": {Command: "claude", Kind: "claude"},
		"codex":  {Command: "codex", Kind: "codex"},
	}))
	return service, fw
}

// An override that names no configured executor (the removed Cursor "agent")
// used to fall through to the first installed agent, so a test copy that was
// meant to run nothing ran a real Claude with bypassed permissions.
func TestUnknownHostOverrideNeverFallsBackToARealAgent(t *testing.T) {
	service, fw := overrideService(t)
	t.Setenv("MEWLA_BRAIN_HOST_EXECUTOR", "agent")

	if got := service.hostExecutor(); got.ID != "agent" || strings.TrimSpace(got.Command) != "" {
		t.Fatalf("host executor = %+v, want the named placeholder with no command", got)
	}
	if _, err := service.EnsureHostSnapshot(); err == nil || !errors.Is(err, ErrHostNotRunnable) {
		t.Fatalf("EnsureHostSnapshot err = %v, want ErrHostNotRunnable", err)
	}
	if len(fw.created) != 0 {
		t.Fatalf("an unknown override started a Session: %#v", fw.created)
	}
	if service.HostRecoveryDue() {
		t.Fatal("an unknown override made a host recovery due")
	}
	if _, err := service.NewChat(); err == nil || len(fw.created) != 0 {
		t.Fatalf("NewChat err = %v created %#v", err, fw.created)
	}
	if err := CheckHostExecutorOverride(service.execs); err == nil || !strings.Contains(err.Error(), `"agent"`) || !strings.Contains(err.Error(), "none") {
		t.Fatalf("startup check = %v, want it to name agent and none", err)
	}
}

func TestHostOverrideNoneRunsNoBrainHost(t *testing.T) {
	service, fw := overrideService(t)
	t.Setenv("MEWLA_BRAIN_HOST_EXECUTOR", HostExecutorNone)

	if err := CheckHostExecutorOverride(service.execs); err != nil {
		t.Fatalf("none must pass the startup check: %v", err)
	}
	snapshot, err := service.EnsureHostSnapshot()
	if err != nil {
		t.Fatalf("EnsureHostSnapshot: %v", err)
	}
	if snapshot.HostWorker != nil || len(fw.created) != 0 {
		t.Fatalf("host = %#v created %#v, want none", snapshot.HostWorker, fw.created)
	}
	if snapshot.HostProblem == nil || snapshot.HostProblem.Code != "off" || snapshot.HostProblem.SuggestExecutor != "" {
		t.Fatalf("host problem = %#v, want code off with no suggested agent", snapshot.HostProblem)
	}
	if service.HostRecoveryDue() {
		t.Fatal("no Brain host is due for recovery")
	}
	changed, err := service.ReconcileHostContinuity()
	if err != nil || changed || len(fw.created) != 0 {
		t.Fatalf("ReconcileHostContinuity = %v, %v, created %#v", changed, err, fw.created)
	}
	if _, err := service.NewChat(); err == nil || len(fw.created) != 0 {
		t.Fatalf("NewChat err = %v created %#v", err, fw.created)
	}
	if _, err := service.SetHostExecutor("claude"); !errors.Is(err, ErrExecutorLockedByEnv) {
		t.Fatalf("SetHostExecutor err = %v, want locked by env", err)
	}
	if got := service.HostExecutor(); strings.TrimSpace(got.Command) != "" {
		t.Fatalf("host executor %+v has a command to run", got)
	}
	if service.healImplicitHost() {
		t.Fatal("self-heal moved an off Brain to an installed agent")
	}
}

func TestHostOverrideCheckAcceptsConfiguredAndUnset(t *testing.T) {
	service, _ := overrideService(t)
	for _, value := range []string{"", "claude", "codex"} {
		t.Setenv("MEWLA_BRAIN_HOST_EXECUTOR", value)
		if err := CheckHostExecutorOverride(service.execs); err != nil {
			t.Fatalf("override %q: %v", value, err)
		}
	}
}
