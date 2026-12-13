package modelprofiles

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/codexctl"
)

// liveLane is a Session launched in live control: the launch's own compiled
// `codex app-server` runs on its control socket, and the daemon's native
// monitor reads the thread's settings from it as in production.
type liveLane struct {
	*realRoute
	socket string
}

func startLiveLane(t *testing.T, preset string, upstream []string, opts realRouteOptions) *liveLane {
	t.Helper()
	// Unix socket paths are short; the control dir is not under t.TempDir().
	dir, err := os.MkdirTemp("", "cc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	opts.ControlDir = dir
	r := startRealRoute(t, preset, upstream, opts)
	lane := &liveLane{realRoute: r, socket: r.plan.State.Binding.CodexControlSocket}
	if lane.socket == "" || !strings.HasPrefix(r.plan.Command, "set +m; ") {
		t.Fatalf("not a live-control launch: %s", r.plan.Command)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, "sh", "-c", "exec "+lane.appServerHalf(t)+quietCodexFlags)
	cmd.Env = r.env()
	cmd.Dir = r.work
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	logFile, _ := os.Create(filepath.Join(r.home, "app-server.log"))
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		cancel()
		_ = cmd.Wait()
		_ = logFile.Close()
	})
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(lane.socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			raw, _ := os.ReadFile(filepath.Join(r.home, "app-server.log"))
			t.Fatalf("app-server socket never appeared: %s", raw)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return lane
}

// remoteExec runs a real `codex exec` turn as a client of the Session's
// app-server, as the attached TUI is; extra goes after `exec` (e.g. resume).
func (l *liveLane) remoteExec(t *testing.T, extra, prompt string) execResult {
	t.Helper()
	// A remote client takes no config overrides: the app-server holds the
	// Session's configuration.
	script := "exec " + l.codex + " exec " + extra + " --remote unix://" + l.socket + " --json --skip-git-repo-check '" + prompt + "' < /dev/null"
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	cmd.Env = l.env()
	cmd.Dir = l.work
	out, err := cmd.CombinedOutput()
	res := execResult{Err: err, Fallback: strings.Contains(string(out), "fallback metadata")}
	for _, line := range strings.Split(string(out), "\n") {
		var ev struct {
			Type     string `json:"type"`
			ThreadID string `json:"thread_id"`
		}
		if json.Unmarshal([]byte(line), &ev) == nil && ev.Type == "thread.started" && ev.ThreadID != "" {
			res.Thread = ev.ThreadID
		}
	}
	text := strings.Join(strings.Fields(string(out)), " ")
	if len(text) > 900 {
		text = text[len(text)-900:]
	}
	res.Output = text
	return res
}

// turn sends one message on an attached control client and waits until the
// upstream answered it and Codex completed the turn.
func (l *liveLane) turn(t *testing.T, client *codexctl.Client, thread, text string) {
	t.Helper()
	before := len(l.upstream())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := client.StartTurn(ctx, thread, "", text); err != nil {
		t.Fatalf("turn/start: %v", err)
	}
	for {
		select {
		case n := <-client.Notifications():
			if n.Method == "turn/completed" && len(l.upstream()) > before {
				return
			}
		case <-ctx.Done():
			t.Fatalf("turn %q did not complete (upstream %v)", text, l.upstream())
		}
	}
}

// picker is what Mewla's Session model sheet shows: the route's runtime.
func (l *liveLane) picker(t *testing.T) upstreamTurn {
	t.Helper()
	sel, ok := l.owner.ThreadRuntime(l.session)
	if !ok {
		t.Fatalf("no thread runtime for %s", l.session)
	}
	return upstreamTurn{Model: sel.ModelID, Effort: sel.ReasoningEffort}
}

type laneStep struct {
	Name     string
	Upstream upstreamTurn
	Picker   upstreamTurn
	Native   codexctl.NativeSettings
}

// runLiveLane runs: a natural first message through the app-server, a second
// turn, a switch to switchModel at high effort and a turn, an effort-only
// change to medium and a turn, then `codex exec resume` of the thread.
func runLiveLane(t *testing.T, lane *liveLane, switchModel string) ([]laneStep, []string) {
	t.Helper()
	var steps []laneStep
	record := func(name string, native codexctl.NativeSettings) {
		got := lane.upstream()
		step := laneStep{Name: name, Picker: lane.picker(t), Native: native}
		if len(got) > 0 {
			step.Upstream = got[len(got)-1]
		}
		steps = append(steps, step)
		live, liveOK := lane.owner.nativeSettingsForRoute(lane.plan.State.Binding.RouteID)
		t.Logf("%-14s upstream=%-30s picker=%-30s native=%s/%s monitor=%v:%s/%s", name, step.Upstream, step.Picker, native.Model, native.Effort, liveOK, live.Model, live.Effort)
	}
	first := lane.remoteExec(t, "", "first message")
	if first.Err != nil || first.Thread == "" || first.Fallback {
		t.Fatalf("first message: exit=%v thread=%q fallback=%v: %s", first.Err, first.Thread, first.Fallback, first.Output)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client, err := codexctl.Open(ctx, lane.socket, codexctl.DialOptions{ClientName: "mewla-proof"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	native, err := client.ResumeThread(ctx, first.Thread)
	if err != nil {
		t.Fatal(err)
	}
	record("first", native)

	models, err := client.ListModels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	for _, m := range models {
		rows = append(rows, m.ID+"["+m.DefaultEffort+":"+strings.Join(m.Efforts, ",")+"]")
	}
	t.Logf("model/list: %v", rows)

	lane.turn(t, client, first.Thread, "second message")
	record("second", native)

	high, medium := "high", "medium"
	if _, err := client.ApplySettings(ctx, first.Thread, switchModel, &high, codexctl.Settings{}, codexctl.DefaultAckTimeout); err != nil {
		t.Fatalf("switch: %v", err)
	}
	lane.turn(t, client, first.Thread, "after the switch")
	record("switched", codexctl.NativeSettings{Model: switchModel, Effort: high})

	if _, err := client.ApplySettings(ctx, first.Thread, switchModel, &medium, codexctl.Settings{}, codexctl.DefaultAckTimeout); err != nil {
		t.Fatalf("effort: %v", err)
	}
	lane.turn(t, client, first.Thread, "after the effort change")
	record("effort", codexctl.NativeSettings{Model: switchModel, Effort: medium})

	client.Close()
	resumed := lane.remoteExec(t, "resume "+first.Thread, "after resume")
	if resumed.Err != nil || resumed.Fallback {
		t.Fatalf("resume: exit=%v fallback=%v: %s", resumed.Err, resumed.Fallback, resumed.Output)
	}
	record("resumed", codexctl.NativeSettings{})
	return steps, rows
}

func checkLane(t *testing.T, steps []laneStep, want []upstreamTurn) {
	t.Helper()
	if len(steps) != len(want) {
		t.Fatalf("steps %d, want %d", len(steps), len(want))
	}
	for i, step := range steps {
		if step.Upstream.Model != want[i].Model || (want[i].Effort != "*" && step.Upstream.Effort != want[i].Effort) {
			t.Errorf("%s: upstream received %v, want %v", step.Name, step.Upstream, want[i])
		}
		// Mewla's sheet shows the model the upstream was asked for.
		if step.Picker.Model != step.Upstream.Model {
			t.Errorf("%s: Mewla shows %v while the upstream received %v", step.Name, step.Picker, step.Upstream)
		}
	}
}

func astraRows(rows []string) []string {
	var out []string
	for _, row := range rows {
		if strings.Contains(row, "gpt-6.3-astra") {
			out = append(out, row)
		}
	}
	return out
}

func TestRealCodexLiveSessionOnOpenRouterNatural(t *testing.T) {
	lane := startLiveLane(t, ProviderPresetOpenRouter, openRouterListing, realRouteOptions{})
	steps, rows := runLiveLane(t, lane, "openai/gpt-5.5")
	if got := astraRows(rows); len(got) != 1 || !strings.HasPrefix(got[0], "openai/gpt-6.3-astra[") {
		t.Errorf("Codex's own list offers Astra as %v, want once as openai/gpt-6.3-astra", got)
	}
	checkLane(t, steps, []upstreamTurn{
		{"openai/gpt-6.3-astra", "*"}, {"openai/gpt-6.3-astra", "*"},
		{"openai/gpt-5.5", "high"}, {"openai/gpt-5.5", "medium"}, {"openai/gpt-5.5", "*"},
	})
}

func TestRealCodexLiveSessionOnOpenRouterConfigBareName(t *testing.T) {
	lane := startLiveLane(t, ProviderPresetOpenRouter, openRouterListing, realRouteOptions{UserConfig: userLikeCodexConfig})
	steps, rows := runLiveLane(t, lane, "openai/gpt-5.5")
	if got := astraRows(rows); len(got) != 1 || !strings.HasPrefix(got[0], "openai/gpt-6.3-astra[") {
		t.Errorf("Codex's own list offers Astra as %v, want once as openai/gpt-6.3-astra", got)
	}
	checkLane(t, steps, []upstreamTurn{
		{"openai/gpt-6.3-astra", "xhigh"}, {"openai/gpt-6.3-astra", "xhigh"},
		{"openai/gpt-5.5", "high"}, {"openai/gpt-5.5", "medium"}, {"openai/gpt-5.5", "*"},
	})
}

func TestRealCodexLiveSessionOnOpenRouterWithoutAstra(t *testing.T) {
	lane := startLiveLane(t, ProviderPresetOpenRouter, []string{"anthropic/claude-sonnet-4.6", "openai/gpt-5", "openai/gpt-5.5"}, realRouteOptions{})
	steps, rows := runLiveLane(t, lane, "openai/gpt-5.5")
	if got := astraRows(rows); len(got) != 0 {
		t.Errorf("Codex's own list offers an Astra the connection lacks: %v", got)
	}
	checkLane(t, steps, []upstreamTurn{
		{"anthropic/claude-sonnet-4.6", "*"}, {"anthropic/claude-sonnet-4.6", "*"},
		{"openai/gpt-5.5", "high"}, {"openai/gpt-5.5", "medium"}, {"openai/gpt-5.5", "*"},
	})
}

func TestRealCodexLiveSessionOnOpenAINatural(t *testing.T) {
	lane := startLiveLane(t, ProviderPresetOpenAI, openAIListing, realRouteOptions{})
	steps, rows := runLiveLane(t, lane, "gpt-5.5")
	if got := astraRows(rows); len(got) != 1 || !strings.HasPrefix(got[0], "gpt-6.3-astra[") {
		t.Errorf("Codex's own list offers Astra as %v", got)
	}
	checkLane(t, steps, []upstreamTurn{
		{"gpt-6.3-astra", "*"}, {"gpt-6.3-astra", "*"},
		{"gpt-5.5", "high"}, {"gpt-5.5", "medium"}, {"gpt-5.5", "*"},
	})
}
