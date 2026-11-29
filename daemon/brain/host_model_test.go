package brain

import (
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/work"
)

// A model and effort picked in Brain's own Session are what Brain's next
// Claude host starts on: Claude keeps such a pick only for the session it was
// made in, so a host started again (its Session gone and resumed, a new chat,
// the executor switched back) ran the executor's own model at Claude's
// default effort (11-29: High fell back after the host was replaced).
func TestBrainHostStartsOnThePickedModelAndEffort(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service := newTestService(t, store, &fakeWatcher{}, work.NewExecutorConfig(map[string]work.Executor{}))
	claude := work.NewWorkerExecutor("claude", work.Executor{Name: "claude", Command: "claude --model claude-opus-5-5"})
	if err := store.SetHostSession("mh-brain", "claude"); err != nil {
		t.Fatal(err)
	}

	// A switch in another Session is not Brain's.
	if err := service.RecordHostModelChoice("mh-worker", "sonnet", "low"); err != nil {
		t.Fatal(err)
	}
	if host, _ := service.hostCommand(claude); strings.Contains(host, "--effort") || !strings.Contains(host, "--model claude-opus-5-5") {
		t.Fatalf("a Worker's switch changed Brain's launch: %q", host)
	}

	if err := service.RecordHostModelChoice("mh-brain", "fable", "high"); err != nil {
		t.Fatal(err)
	}
	fresh, err := service.hostCommand(claude)
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := service.hostLaunchCommand(claude, "b39ea310-d416-44b4-8168-414a8eb042ec")
	if err != nil {
		t.Fatal(err)
	}
	for name, host := range map[string]string{"fresh": fresh, "resumed": resumed} {
		model, effort := work.ClaudeLaunchModel(host)
		if model != "fable" || effort != "high" || strings.Count(host, "--model") != 1 {
			t.Fatalf("%s host = %q: model %q effort %q", name, host, model, effort)
		}
		if !strings.Contains(host, `"defaultMode":"bypassPermissions"`) {
			t.Fatalf("%s host lost its own flags: %q", name, host)
		}
	}
	if !strings.Contains(resumed, "--resume b39ea310-d416-44b4-8168-414a8eb042ec") {
		t.Fatalf("resumed host = %q", resumed)
	}

	// The pick is the executor's: another executor starts on its own.
	other := work.NewWorkerExecutor("claude-work", work.Executor{Name: "claude-work", Command: "claude"})
	if host, _ := service.hostCommand(other); strings.Contains(host, "--effort") || strings.Contains(host, "--model") {
		t.Fatalf("another executor's host = %q", host)
	}

	// A daemon started again reads the same pick.
	reopened, err := NewStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	again := newTestService(t, reopened, &fakeWatcher{}, work.NewExecutorConfig(map[string]work.Executor{}))
	if host, _ := again.hostCommand(claude); !strings.Contains(host, "--effort high") {
		t.Fatalf("after a restart the host = %q", host)
	}
}
