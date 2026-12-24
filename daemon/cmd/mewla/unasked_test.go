package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/control"
)

const scratchTestUnit = "mewla-worker-test-abc.scope"

type unaskedRig struct {
	svc                                 *agentEventService
	rec                                 *gateRecorder
	worker                              *classifier.Worker
	home, scratch, otherScratch         string
	wtRoot, otherWorktree, mainCheckout string
	env                                 map[string]string
}

func newUnaskedRig(t *testing.T) *unaskedRig {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the delete check reads POSIX shell commands")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &unaskedRig{home: home}
	state := filepath.Join(home, ".mewla")
	r.scratch = filepath.Join(state, "t", "Mine01")
	r.otherScratch = filepath.Join(state, "t", "Other2")
	r.wtRoot = filepath.Join(state, "worktrees")
	r.otherWorktree = filepath.Join(r.wtRoot, "theirs")
	r.mainCheckout = filepath.Join(home, "workspace", "mewla")
	for _, dir := range []string{r.scratch, r.otherScratch, r.otherWorktree, filepath.Join(r.mainCheckout, ".git")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		filepath.Join(r.scratch, scratchMarkerName):      scratchTestUnit + "\n",
		filepath.Join(r.otherScratch, scratchMarkerName): "mewla-worker-test-other.scope\n",
		filepath.Join(r.otherWorktree, ".git"):           "gitdir: x\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.worker = &classifier.Worker{ID: "%4", Command: "claude --session-id s-1", Cwd: r.mainCheckout}
	s, _ := newTestAgentEvents(r.worker)
	r.rec = &gateRecorder{}
	s.gate = r.rec.gate(true)
	s.home, s.stateRoot = home, state
	s.scratchRoot, s.worktreeRoot = filepath.Join(state, "t"), r.wtRoot
	r.svc = s
	r.env = map[string]string{scratchUnitEnv: scratchTestUnit, scratchDirEnv: r.scratch, "TMPDIR": r.scratch}
	return r
}

func (r *unaskedRig) request(event, mode, tool, command string) control.AgentEventRequest {
	input, _ := json.Marshal(map[string]string{"command": command})
	raw, _ := json.Marshal(map[string]any{
		"hook_event_name": event, "session_id": "s-1", "tool_name": tool, "tool_input": json.RawMessage(input),
		"permission_mode": mode, "cwd": r.mainCheckout,
	})
	req := hook("claude", "%4", string(raw))
	req.Env = r.env
	return req
}

// answered sends a prompt and returns what the hook is told at once.
func (r *unaskedRig) answered(t *testing.T, mode, tool, command string) string {
	t.Helper()
	resp := r.svc.Handle(context.Background(), r.request("PermissionRequest", mode, tool, command))
	if !resp.OK {
		t.Fatalf("resp = %+v", resp)
	}
	return resp.HookOutput
}

func allowed(output string) bool { return strings.Contains(output, `"behavior":"allow"`) }
func refused(output string) bool { return strings.Contains(output, `"behavior":"deny"`) }

// A Session that runs without permission prompts is answered at once, whoever
// it belongs to: nothing is held, nothing raised, and the Work has the command.
func TestAPromptOfAnUnaskedSessionIsAnsweredAtOnce(t *testing.T) {
	for name, delegated := range map[string]bool{"a delegated Worker": true, "a person's own Session or Brain's host": false} {
		r := newUnaskedRig(t)
		r.svc.gate = r.rec.gate(delegated)
		output := r.answered(t, bypassMode, "Bash", "cd /x && rm -rf \"$UNSET\"/*\n  echo done")
		if !allowed(output) {
			t.Fatalf("%s: output = %q", name, output)
		}
		told, audits, resumed, _ := r.rec.snapshot()
		if len(told) != 0 || len(resumed) != 0 || len(r.svc.approvals("%4", false)) != 0 {
			t.Fatalf("%s: told=%q resumed=%q", name, told, resumed)
		}
		if len(audits) != 1 || audits[0] != `auto_allowed: Allowed without asking: Bash cd /x && rm -rf "$UNSET"/* echo done` {
			t.Fatalf("%s: audits = %q", name, audits)
		}
	}
	// Any tool's prompt, not only a command's.
	r := newUnaskedRig(t)
	if output := r.answered(t, bypassMode, "Write", "x"); !allowed(output) {
		t.Fatalf("output = %q", output)
	}
}

func TestADeleteOfAProtectedPlaceIsRefusedAtOnce(t *testing.T) {
	r := newUnaskedRig(t)
	for _, command := range []string{
		`rm -rf ~`, `rm -rf ~/workspace`, `rm -rf .`, `rm -rf "$TMPDIR/.."`, `rm -rf ` + r.otherScratch, `rm -rf ` + r.otherWorktree,
	} {
		output := r.answered(t, bypassMode, "Bash", command)
		if !refused(output) || !strings.Contains(output, "Nobody was asked") {
			t.Fatalf("%s: output = %q", command, output)
		}
	}
	told, audits, _, _ := r.rec.snapshot()
	if len(told) != 0 || len(audits) != 6 || !strings.HasPrefix(audits[0], "refused: Refused a delete of a protected place: Bash rm -rf ~") {
		t.Fatalf("told=%q audits=%q", told, audits)
	}
}

// A question and a plan are the person's, and a Session in a mode that asks
// goes to Brain as before.
func TestQuestionsPlansAndAskingModesStillReachSomeone(t *testing.T) {
	r := newUnaskedRig(t)
	if output := r.answered(t, bypassMode, "AskUserQuestion", ""); output != "" {
		t.Fatalf("a question was answered: %q", output)
	}
	for _, c := range []struct{ mode, tool string }{{bypassMode, "ExitPlanMode"}, {"default", "Bash"}, {"acceptEdits", "Bash"}, {"plan", "Bash"}, {"", "Bash"}} {
		done := make(chan control.Response, 1)
		go func() {
			done <- r.svc.Handle(context.Background(), r.request("PermissionRequest", c.mode, c.tool, "rm -rf x"))
		}()
		held := pending(t, r.svc, false, 1)[0]
		if resp := r.svc.decide("%4", held.ID, "deny", answeredByOperator, ""); !resp.OK {
			t.Fatalf("deny: %+v", resp)
		}
		<-done
	}
}

func TestASessionsOwnScratchAndWorktreesAreItsToDelete(t *testing.T) {
	r := newUnaskedRig(t)
	mine := filepath.Join(r.wtRoot, "mine")
	remove := `git worktree remove --force ` + mine
	if err := os.MkdirAll(mine, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, ".git"), []byte("gitdir: x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !refused(r.answered(t, bypassMode, "Bash", remove)) {
		t.Fatal("a worktree this Session never made was its own")
	}
	if !allowed(r.answered(t, bypassMode, "Bash", `rm -rf $TMPDIR "$TMPDIR"/*`)) {
		t.Fatal("its own scratch was not its own")
	}
	// Its own `git worktree add`, seen before it runs, makes it the Session's.
	if err := os.RemoveAll(mine); err != nil {
		t.Fatal(err)
	}
	r.svc.Handle(context.Background(), r.request("PreToolUse", bypassMode, "Bash", `git worktree add -b mine `+mine+` main`))
	if !allowed(r.answered(t, bypassMode, "Bash", remove)) {
		t.Fatal("the worktree it added was not its own")
	}
	// Adding one that is already there claims nothing.
	r.svc.Handle(context.Background(), r.request("PreToolUse", bypassMode, "Bash", `git worktree add `+r.otherWorktree))
	if !refused(r.answered(t, bypassMode, "Bash", `rm -rf `+r.otherWorktree)) {
		t.Fatal("another Session's worktree was allowed")
	}
	// The one it was started in.
	r2 := newUnaskedRig(t)
	r2.worker.Cwd = r2.otherWorktree
	if !allowed(r2.answered(t, bypassMode, "Bash", `rm -rf `+r2.otherWorktree)) {
		t.Fatal("the worktree it was started in was not its own")
	}
	// A scratch the daemon did not make for this unit is not its own.
	r3 := newUnaskedRig(t)
	r3.env[scratchDirEnv] = r3.otherScratch
	if !refused(r3.answered(t, bypassMode, "Bash", `rm -rf `+r3.otherScratch)) {
		t.Fatal("another unit's scratch was its own")
	}
}

func TestHookEnvForwardsOnlyWhatTheDeleteCheckReads(t *testing.T) {
	values := map[string]string{
		scratchUnitEnv: " u.scope ", scratchDirEnv: "/d", "TMPDIR": "/d", "ANTHROPIC_API_KEY": "secret", "HOME": "/home/x",
	}
	got := hookEnv(func(name string) string { return values[name] })
	if len(got) != 3 || got[scratchUnitEnv] != "u.scope" || got[scratchDirEnv] != "/d" || got["TMPDIR"] != "/d" {
		t.Fatalf("env = %v", got)
	}
	if got := hookEnv(func(string) string { return "" }); len(got) != 0 {
		t.Fatalf("env = %v", got)
	}
}

// Antigravity and OpenCode ask over their own links; launched without prompts
// they are answered the same way, launched to ask they are not.
func TestOtherAgentsLaunchedWithoutPromptsAreAnswered(t *testing.T) {
	r := newUnaskedRig(t)
	approval := agentevents.Approval{ID: "p-1", Tool: "Command", Summary: "rm -rf build"}
	if _, handled := r.svc.unaskedRequest("%4", antigravityUnaskedFlag, approval, "rm -rf build"); handled {
		t.Fatal("a Session launched to ask was answered")
	}
	r.worker.Command = "mewla agy-session --dangerously-skip-permissions"
	if refused, handled := r.svc.unaskedRequest("%4", antigravityUnaskedFlag, approval, "rm -rf build"); refused || !handled {
		t.Fatalf("refused=%v handled=%v", refused, handled)
	}
	if refused, handled := r.svc.unaskedRequest("%4", antigravityUnaskedFlag, approval, "rm -rf ~"); !refused || !handled {
		t.Fatalf("refused=%v handled=%v", refused, handled)
	}
	r.worker.Command = "opencode --auto"
	if _, handled := r.svc.unaskedRequest("%4", openCodeUnaskedFlag, approval, ""); !handled {
		t.Fatal("OpenCode --auto was not answered")
	}
	_, audits, _, _ := r.rec.snapshot()
	if len(audits) != 3 || !strings.HasPrefix(audits[1], "refused: ") {
		t.Fatalf("audits = %q", audits)
	}
}

// The screen reader asks about a dialog it finds: the mode is the hook's last,
// else the transcript's, and the answer it gives leaves the same line.
func TestADialogOnTheScreenIsJudgedByTheSessionsMode(t *testing.T) {
	r := newUnaskedRig(t)
	recorded := ""
	decide := r.svc.unaskedPrompts(func(classifier.Worker) string { return recorded })
	prompt := classifier.Prompt{ID: "p", Kind: classifier.PromptPermission, Request: "rm -rf build"}
	if decide("%4", prompt) != nil {
		t.Fatal("a Session of unknown mode was answered")
	}
	recorded = bypassMode
	answer := decide("%4", prompt)
	if answer == nil || answer.Refuse {
		t.Fatalf("answer = %+v", answer)
	}
	answer.Answered()
	prompt.Tool, prompt.Summary = "Bash", "rm -rf ~"
	if answer := decide("%4", prompt); answer == nil || !answer.Refuse {
		t.Fatalf("answer = %+v", answer)
	}
	// Shift+Tab out of bypass: the hook says so, and the person is asked.
	r.svc.noteHook("%4", "default", nil)
	if decide("%4", prompt) != nil {
		t.Fatal("a Session that asks was answered")
	}
	_, audits, _, _ := r.rec.snapshot()
	if len(audits) != 1 || audits[0] != "auto_allowed: Allowed without asking, on its screen: Bash rm -rf build" {
		t.Fatalf("audits = %q", audits)
	}
}

// Brain's host asks through its own hook (`agent-event brain`): in bypass it is
// answered like any other, and in a mode that asks it keeps its prompt.
func TestAPromptOfBrainsHostIsAnsweredThroughItsOwnHook(t *testing.T) {
	r := newUnaskedRig(t)
	r.worker.Hidden = true
	ask := func(mode, command string) string {
		t.Helper()
		req := r.request("PermissionRequest", mode, "Bash", command)
		req.Source = brainPromptSource
		resp := r.svc.Handle(context.Background(), req)
		if !resp.OK {
			t.Fatalf("resp = %+v", resp)
		}
		return resp.HookOutput
	}
	if output := ask(bypassMode, "echo done"); !allowed(output) {
		t.Fatalf("output = %q", output)
	}
	if output := ask(bypassMode, "rm -rf "+r.mainCheckout); !refused(output) {
		t.Fatalf("output = %q", output)
	}
	if output := ask("default", "echo done"); output != "" {
		t.Fatalf("a host that asks was answered: %q", output)
	}
	if _, audits, _, _ := r.rec.snapshot(); len(audits) != 2 {
		t.Fatalf("audits = %q", audits)
	}
}
