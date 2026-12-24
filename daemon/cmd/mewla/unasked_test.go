package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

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
	// Never this machine's own Claude settings.
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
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
		"permission_mode": mode, "cwd": r.mainCheckout, "permission_suggestions": []any{},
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

// removalDialog is a dialog of Claude's own removal check as the screen reader
// reports it, the reason wrapped as a pane wraps it.
func removalDialog(tool, command string) classifier.Prompt {
	return classifier.Prompt{
		ID: "p", Kind: classifier.PromptPermission, CallID: "toolu_1", Tool: tool, Summary: command,
		Request: command + "\n │ Claude Code can't be sure it read this command the way the shell will, so it can't rule out a dangerous\n │ removal. Read the command, and don't go ahead if you can't tell what it does.",
	}
}

// The screen reader asks about a dialog it finds: the mode is the hook's last,
// else the transcript's, and the answer it gives leaves the same line.
func TestADialogOnTheScreenIsJudgedByTheSessionsMode(t *testing.T) {
	r := newUnaskedRig(t)
	recorded := ""
	decide := r.svc.unaskedPrompts(func(classifier.Worker) string { return recorded })
	prompt := removalDialog("Bash", "rm -rf build")
	if decide("%4", prompt) != nil {
		t.Fatal("a Session of unknown mode was answered")
	}
	recorded = bypassMode
	answer := decide("%4", prompt)
	if answer == nil || answer.Refuse || answer.Leave {
		t.Fatalf("answer = %+v", answer)
	}
	answer.Answered()
	if answer := decide("%4", removalDialog("Monitor", "rm -rf ~")); answer == nil || !answer.Refuse {
		t.Fatalf("answer = %+v", answer)
	}
	// No key for a dialog the transcript holds no call for, nor for one that
	// gives another reason, whatever its command says.
	unmatched := removalDialog("Bash", "rm -rf build")
	unmatched.CallID = ""
	rule := removalDialog("Bash", "echo 'dangerous removal'")
	rule.Request = rule.Summary + "\n Rule Bash(echo:*) from shared project settings says to ask."
	hooked := removalDialog("Bash", "git push")
	hooked.Request = "git push\n │ Hook PreToolUse:Bash requires confirmation for this command:\n │ own hook"
	for _, other := range []classifier.Prompt{unmatched, rule, hooked, removalDialog("Edit", "a.go")} {
		if answer := decide("%4", other); answer == nil || !answer.Leave {
			t.Fatalf("%q: answer = %+v", other.Request, answer)
		}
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

// An ask rule is the person's own wish: the prompt it may have raised goes the
// way it did before, and the refusal of a protected delete stays.
func TestAPromptAnAskRuleMayHaveRaisedIsLeftAlone(t *testing.T) {
	r := newUnaskedRig(t)
	settings := filepath.Join(r.mainCheckout, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"permissions":{"ask":["Bash(git push:*)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	answer := func(command string) (string, bool) {
		t.Helper()
		req := r.request("PermissionRequest", bypassMode, "Bash", command)
		req.Source = brainPromptSource
		resp := r.svc.Handle(context.Background(), req)
		return resp.HookOutput, resp.OK
	}
	if output, ok := answer("git push origin main"); !ok || output != "" {
		t.Fatalf("an asked command was answered: %q", output)
	}
	if output, _ := answer("echo done"); !allowed(output) {
		t.Fatalf("another command: %q", output)
	}
	if output, _ := answer("git push; rm -rf " + r.mainCheckout); !refused(output) {
		t.Fatalf("a protected delete: %q", output)
	}
	if _, audits, _, _ := r.rec.snapshot(); len(audits) != 2 {
		t.Fatalf("audits = %q", audits)
	}
}

// A delegated Worker's prompt under an ask rule goes to Brain, as before.
func TestAnAskedPromptOfAWorkerGoesToBrain(t *testing.T) {
	r := newUnaskedRig(t)
	settings := filepath.Join(r.mainCheckout, ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"permissions":{"ask":["Bash"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan control.Response, 1)
	go func() {
		done <- r.svc.Handle(ctx, r.request("PermissionRequest", bypassMode, "Bash", "echo done"))
	}()
	deadline := time.Now().Add(5 * time.Second)
	for len(r.svc.approvals("%4", false)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no approval was opened")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}

// A prompt Claude sends without suggestions is one a rule or a hook of the
// person's raised: it is not answered. A Monitor command is judged like Bash's.
func TestOnlyAPromptOfClaudesOwnCheckIsAnswered(t *testing.T) {
	r := newUnaskedRig(t)
	send := func(tool, command string, suggested bool) string {
		t.Helper()
		req := r.request("PermissionRequest", bypassMode, tool, command)
		req.Source = brainPromptSource
		if !suggested {
			req.Payload = []byte(strings.Replace(string(req.Payload), `"permission_suggestions":[],`, "", 1))
		}
		return r.svc.Handle(context.Background(), req).HookOutput
	}
	if output := send("Bash", "echo done", false); output != "" {
		t.Fatalf("an asked command was answered: %q", output)
	}
	if output := send("Bash", "echo done", true); !allowed(output) {
		t.Fatalf("a leftover: %q", output)
	}
	if output := send("Monitor", "rm -rf "+r.mainCheckout, true); !refused(output) {
		t.Fatalf("a Monitor delete: %q", output)
	}
}

// The hook of a Session without prompts asks first for an answer that waits for
// nobody; one somebody must give is held for a second call.
func TestAQuickCallIsNeverHeldOpen(t *testing.T) {
	r := newUnaskedRig(t)
	req := r.request("PermissionRequest", bypassMode, "ExitPlanMode", "")
	req.Quick = true
	if resp := r.svc.Handle(context.Background(), req); !resp.OK || !resp.Hold || resp.HookOutput != "" {
		t.Fatalf("resp = %+v", resp)
	}
	req = r.request("PermissionRequest", bypassMode, "Bash", "echo done")
	req.Quick = true
	if resp := r.svc.Handle(context.Background(), req); resp.Hold || !allowed(resp.HookOutput) {
		t.Fatalf("resp = %+v", resp)
	}
	if len(r.svc.approvals("%4", false)) != 0 {
		t.Fatal("an approval was opened")
	}
}

// The worktrees a Session made stay its own when the daemon starts again.
func TestWorktreesAreKeptAcrossARestart(t *testing.T) {
	r := newUnaskedRig(t)
	file := filepath.Join(t.TempDir(), "agent-events", "owned-worktrees.json")
	r.svc.keepWorktrees(file)
	added := filepath.Join(r.wtRoot, "new")
	req := r.request("PreToolUse", bypassMode, "Bash", "git worktree add "+added)
	r.svc.Handle(context.Background(), req)

	next, _ := newTestAgentEvents(r.worker)
	next.keepWorktrees(file)
	if got := next.worktreesOf("%4"); !slices.Contains(got, added) {
		t.Fatalf("owned = %q", got)
	}
}

// Right after a start the list can lack Sessions that are running. A record
// lasts as long as its worktree does, not as long as its Session is listed.
func TestAWorktreeRecordOutlivesAListWithoutItsSession(t *testing.T) {
	r := newUnaskedRig(t)
	file := filepath.Join(t.TempDir(), "owned-worktrees.json")
	there := r.otherWorktree
	gone := filepath.Join(r.wtRoot, "removed")
	coming := filepath.Join(r.wtRoot, "not-added-yet")
	data, err := json.Marshal(map[string][]string{"unlisted": {there, gone}, "finished": {gone}, "%4": {coming}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}

	r.svc.keepWorktrees(file)
	r.svc.prune()

	want := map[string][]string{"unlisted": {there}, "%4": {coming}}
	if !reflect.DeepEqual(r.svc.ownedWorktrees, want) {
		t.Fatalf("owned = %q", r.svc.ownedWorktrees)
	}
	next, _ := newTestAgentEvents(r.worker)
	next.keepWorktrees(file)
	if !reflect.DeepEqual(next.ownedWorktrees, want) {
		t.Fatalf("kept = %q", next.ownedWorktrees)
	}
}

// The dialogs as Claude Code 2.1.358 draws them: what the screen reader takes
// from one says whether Claude's removal check raised it.
func TestTheRemovalCheckIsReadOffTheScreen(t *testing.T) {
	for file, want := range map[string]bool{"claude-removal-check.txt": true, "claude-ask-rule.txt": false} {
		pane, err := os.ReadFile(filepath.Join("testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		activity := (&classifier.ClaudeActivityAdapter{}).Infer(classifier.ActivityInput{
			Worker: classifier.Worker{ID: "%4", Command: "claude"}, PaneContent: string(pane),
			Capture: &classifier.CaptureInfo{Exact: true},
		})
		if activity.Prompt == nil || activity.Prompt.Kind != classifier.PromptPermission {
			t.Fatalf("%s: %+v", file, activity)
		}
		prompt := *activity.Prompt
		prompt.Summary = "echo =ls fixture ${(U)HOME} *(N)"
		if got := raisedByRemovalCheck(prompt); got != want {
			t.Errorf("%s: %v\n%s", file, got, prompt.Request)
		}
	}
}

// An ask rule holds on the screen too: the hook left the prompt, and no key is
// pressed for it however the dialog gives its reason.
func TestTheScreenLeavesAPromptAnAskRuleMayHaveRaised(t *testing.T) {
	r := newUnaskedRig(t)
	settings := filepath.Join(r.mainCheckout, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"permissions":{"ask":["Bash(git push:*)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	decide := r.svc.unaskedPrompts(func(classifier.Worker) string { return bypassMode })
	if answer := decide("%4", removalDialog("Bash", `git push origin main; rm -rf "$D"/*`)); answer == nil || !answer.Leave {
		t.Fatalf("answer = %+v", answer)
	}
	if answer := decide("%4", removalDialog("Bash", `rm -rf "$D"/*`)); answer == nil || answer.Leave || answer.Refuse {
		t.Fatalf("a command no rule covers: %+v", answer)
	}
}
