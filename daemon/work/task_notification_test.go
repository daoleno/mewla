package work

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The shapes below are Claude Code 2.1.355's own records with invented names,
// ids and times.

const claudeTaskSession = "07ac686b-8805-4402-87bb-8f5fed88e002"

func claudeTaskNotificationRecord(uuid, timestamp, originKind, content string) map[string]any {
	record := map[string]any{
		"type":      "user",
		"sessionId": "07ac686b-8805-4402-87bb-8f5fed88e002",
		"uuid":      uuid,
		"timestamp": timestamp,
		"message":   map[string]any{"role": "user", "content": content},
	}
	switch originKind {
	case "task-notification":
		record["origin"] = map[string]any{"kind": "task-notification", "producer": "session-task"}
		record["promptSource"] = "system"
		record["turnOrigin"] = "task_notification"
	case "human":
		record["origin"] = map[string]any{"kind": "human"}
		record["promptSource"] = "typed"
		record["turnOrigin"] = "human"
	}
	return record
}

func parseClaudeFixture(t *testing.T, records ...any) CodexConversation {
	t.Helper()
	path := filepath.Join(t.TempDir(), "claude.jsonl")
	writeJSONL(t, path, records...)
	conversation, err := parseClaudeConversation(path)
	if err != nil {
		t.Fatal(err)
	}
	return conversation
}

func claudeCall(id, at, name string, input map[string]any) map[string]any {
	return map[string]any{
		"type": "assistant", "uuid": "call-" + id, "timestamp": at, "sessionId": claudeTaskSession,
		"message": map[string]any{
			"role": "assistant", "stop_reason": "tool_use",
			"content": []map[string]any{{"type": "tool_use", "id": id, "name": name, "input": input}},
		},
	}
}

func claudeCallResult(id, at, content string, result any) map[string]any {
	return map[string]any{
		"type": "user", "uuid": "result-" + id, "timestamp": at, "sessionId": claudeTaskSession, "toolUseResult": result,
		"message": map[string]any{"role": "user", "content": []map[string]any{{"type": "tool_result", "tool_use_id": id, "content": content}}},
	}
}

func claudeNote(taskID, callID, status, summary, rest string) string {
	note := "<task-notification>\n<task-id>" + taskID + "</task-id>\n"
	if callID != "" {
		note += "<tool-use-id>" + callID + "</tool-use-id>\n<output-file>/tmp/claude-1000/x/tasks/" + taskID + ".output</output-file>\n"
	}
	if status != "" {
		note += "<status>" + status + "</status>\n"
	}
	return note + "<summary>" + summary + "</summary>\n" + rest + "</task-notification>"
}

func claudeQueued(at, content string) map[string]any {
	return map[string]any{"type": "queue-operation", "operation": "enqueue", "timestamp": at, "sessionId": claudeTaskSession, "content": content}
}

func claudeQueuedAttachment(uuid, at, mode, prompt string) map[string]any {
	return map[string]any{
		"type": "attachment", "uuid": uuid, "timestamp": at, "sessionId": claudeTaskSession,
		"attachment": map[string]any{
			"type": "queued_command", "prompt": prompt, "commandMode": mode,
			"origin": map[string]any{"kind": mode, "producer": "session-task"},
		},
	}
}

// backgroundResult is a Bash result whose command goes on in the background.
func backgroundResult(taskID, path string, extra map[string]any) map[string]any {
	result := map[string]any{"stdout": "", "stderr": "", "interrupted": false, "backgroundTaskId": taskID, "backgroundOutputPath": path}
	for key, value := range extra {
		result[key] = value
	}
	return result
}

const quotedCommand = "cat > note.md <<'E'\nShe said \"go\" & left; it's <b>fine</b>.\nE\ngrep -E 'one|two' note.md"

func TestClaudeBackgroundCommandIsOneCall(t *testing.T) {
	folder := t.TempDir()
	output := filepath.Join(folder, "bq1.output")
	if err := os.WriteFile(output, []byte("one line\ntwo \"quoted\" lines\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Claude quotes the command itself when the call has no description, cut in its middle.
	cut := `Background command "cat &gt; note.md &lt;&lt;'E'\nShe said "go" &amp; left;\n\n... [4198 characters truncated] ...\n\n|two' note.md" `
	for _, tc := range []struct {
		name, ack              string
		extra                  map[string]any
		status, summary        string
		wantStatus, wantResult string
		wantOutput             string
	}{
		{"asked for", "Command running in background with ID: bq1. Output is being written to: " + output, nil,
			"completed", cut + "completed (exit code 0)", ToolStatusDone, "2 results", "one line\ntwo \"quoted\" lines"},
		{"moved for a message", "Command was moved to the background (ID: bq1) so that a message that arrived while it was running can reach you", map[string]any{"backgroundedToDeliverMessage": true},
			"completed", cut + "completed (exit code 1: No matches found)", ToolStatusDone, "2 results", "one line\ntwo \"quoted\" lines"},
		{"timed out", "one line\nCommand did not complete within its 55s timeout and was moved to the background (ID: bq1).", map[string]any{"stdout": "one line", "timedOutAfterMs": 55000},
			"failed", cut + "failed with exit code 124", ToolStatusFailed, "exit 124", "one line\ntwo \"quoted\" lines"},
		{"out of memory", "Command running in background with ID: bq1.", nil,
			"killed", cut + "was stopped because the system is running low on memory", ToolStatusInterrupted, "",
			"one line\ntwo \"quoted\" lines\nStopped because the system is running low on memory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := []any{
				claudeTaskNotificationRecord("ask", "2026-10-07T01:00:00Z", "human", "write the note"),
				claudeCall("toolu_q", "2026-10-07T01:00:01Z", "Bash", map[string]any{"command": quotedCommand, "run_in_background": true}),
				claudeCallResult("toolu_q", "2026-10-07T01:00:02Z", tc.ack, backgroundResult("bq1", output, tc.extra)),
			}
			event := onlyCall(t, parseClaudeFixture(t, started...))
			if event.Tool.Status != ToolStatusRunning || event.Output != "" || event.Tool.DurationMS != 0 {
				t.Fatalf("a command left in the background runs on: %+v %q", event.Tool, event.Output)
			}
			note := claudeNote("bq1", "toolu_q", tc.status, tc.summary, "<note>Do not start it again on your own.</note>\n")
			// Queued the moment it ended, told to the model later, and then once more as a prompt.
			conversation := parseClaudeFixture(t, append(started,
				claudeQueued("2026-10-07T01:03:01Z", note),
				claudeQueuedAttachment("att", "2026-10-07T01:09:00Z", "task-notification", note),
				claudeTaskNotificationRecord("prompt", "2026-10-07T01:10:00Z", "task-notification", note),
			)...)
			event = onlyCall(t, conversation)
			if event.Tool.Status != tc.wantStatus || event.Tool.Result != tc.wantResult || event.Output != tc.wantOutput {
				t.Fatalf("status=%q result=%q output=%q", event.Tool.Status, event.Tool.Result, event.Output)
			}
			if event.Command != quotedCommand {
				t.Fatalf("the command is the call's own, whole: %q", event.Command)
			}
			if event.Timestamp != "2026-10-07T01:00:01Z" || event.Tool.DurationMS != 180_000 {
				t.Fatalf("the row stays where it started and says how long it took: %s %d", event.Timestamp, event.Tool.DurationMS)
			}
		})
	}
}

// onlyCall is the conversation's one tool call, as the apps get it; anything
// else but the person's message fails the test.
func onlyCall(t *testing.T, conversation CodexConversation) CodexConversationEvent {
	t.Helper()
	var calls []CodexConversationEvent
	for _, event := range SanitizeConversationProjection(conversation).Events {
		switch {
		case event.Tool != nil:
			calls = append(calls, event)
		case event.Kind == "user_message" && !strings.Contains(event.Body, "<"):
		default:
			t.Fatalf("a row that is neither the message nor the call: %+v", event)
		}
	}
	if len(calls) != 1 {
		t.Fatalf("calls = %+v", calls)
	}
	return calls[0]
}

func TestClaudeBackgroundCommandWithoutItsFileOrItsEnd(t *testing.T) {
	folder := t.TempDir()
	started := []any{
		claudeCall("toolu_a", "2026-10-07T01:00:01Z", "Bash", map[string]any{"command": "make serve", "description": "Serve the page"}),
		claudeCallResult("toolu_a", "2026-10-07T01:00:02Z", "Command running in background with ID: b1.", backgroundResult("b1", filepath.Join(folder, "gone", "b1.output"), nil)),
	}
	event := onlyCall(t, parseClaudeFixture(t, append(started, claudeQueued("2026-10-07T01:00:30Z", claudeNote("b1", "toolu_a", "completed", `Background command "Serve the page" completed (exit code 0)`, "")))...))
	if event.Tool.Status != ToolStatusDone || event.Output != "" || event.Tool.Intent != "Serve the page" {
		t.Fatalf("a cleared temporary folder costs the output only: %+v %q", event.Tool, event.Output)
	}
	// A path that is not the task's own output file is never read.
	secret := filepath.Join(folder, "id_ed25519")
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(folder, "b1.output")
	if err := os.Symlink(secret, link); err != nil {
		t.Skip("no symlinks here")
	}
	for _, path := range []string{secret, link, "b1.output"} {
		if got := claudeTaskOutput(path, "b1", false); got != "" {
			t.Fatalf("%s read: %q", path, got)
		}
	}
	// The next process found it gone: stopped, and nobody knows when.
	lost := "<task-notification>\n<task-id>b0</task-id>\n<task-id>b1</task-id>\n<status>stopped</status>\n" +
		"<summary>2 background shell command tasks didn't finish before the previous session ended</summary>\n</task-notification>"
	event = onlyCall(t, parseClaudeFixture(t, append(started, claudeTaskNotificationRecord("n", "2026-10-09T01:00:00Z", "task-notification", lost))...))
	if event.Tool.Status != ToolStatusInterrupted || event.Tool.DurationMS != 0 {
		t.Fatalf("lost: %+v", event.Tool)
	}
	// Stopped by its agent.
	conversation := SanitizeConversationProjection(parseClaudeFixture(t, append(started,
		claudeCall("toolu_s", "2026-10-07T01:00:20Z", "TaskStop", map[string]any{"task_id": "b1"}),
		claudeCallResult("toolu_s", "2026-10-07T01:00:21Z", `{"message":"Successfully stopped task: b1 (make serve)","task_id":"b1"}`,
			map[string]any{"message": "Successfully stopped task: b1 (make serve)", "task_id": "b1", "task_type": "local_bash", "command": "make serve"}),
		claudeQueued("2026-10-07T01:00:22Z", claudeNote("b1", "toolu_a", "killed", `Background command "Serve the page" was stopped`, "")),
	)...))
	if len(conversation.Events) != 2 || conversation.Events[0].Tool.Status != ToolStatusInterrupted || conversation.Events[0].Tool.DurationMS != 20_000 {
		t.Fatalf("stopped: %+v", conversation.Events)
	}
	if stop := conversation.Events[1]; stop.Tool.Name != "Stop background work" || stop.Output != "" {
		t.Fatalf("the stop's result is for the model: %+v %q", stop.Tool, stop.Output)
	}
}

func TestClaudeBackgroundCallsDoNotHoldTheConversation(t *testing.T) {
	conversation := parseClaudeFixture(t,
		claudeCall("toolu_a", "2026-10-07T01:00:01Z", "Bash", map[string]any{"command": "make serve"}),
		claudeCallResult("toolu_a", "2026-10-07T01:00:02Z", "Command running in background with ID: b1.", backgroundResult("b1", "/tmp/x/b1.output", nil)),
	)
	if pending := PendingConversationToolCalls(conversation); len(pending) != 0 {
		t.Fatalf("a command in the background waits for no answer: %+v", pending)
	}
	conversation.Events = append(conversation.Events, CodexConversationEvent{Kind: "assistant_message", Body: "The page is up."})
	if !claudeSubagentEndedOnAnswer(conversation.Events) {
		t.Fatal("a subagent that answered is done, whatever it left running")
	}
}

func TestClaudeMonitorIsOneCall(t *testing.T) {
	started := []any{
		claudeCall("toolu_m", "2026-10-07T01:00:00Z", "Monitor", map[string]any{"command": "tail -f run.log", "description": "main run"}),
		claudeCallResult("toolu_m", "2026-10-07T01:00:01Z", "Monitor started (task m1, expires in 30m). You will be notified on each event.",
			map[string]any{"taskId": "m1", "timeoutMs": 1800000, "persistent": false}),
		claudeQueued("2026-10-07T01:01:00Z", claudeNote("m1", "", "", `Monitor event: "main run"`, "<event>step 1 of 2</event>\n")),
	}
	event := onlyCall(t, parseClaudeFixture(t, started...))
	if event.Tool.Status != ToolStatusRunning || event.Tool.Name != "Monitor" || event.Output != "step 1 of 2" {
		t.Fatalf("watching: %+v %q", event.Tool, event.Output)
	}
	event = onlyCall(t, parseClaudeFixture(t, append(started,
		claudeQueued("2026-10-07T01:02:00Z", claudeNote("m1", "toolu_m", "completed", `Monitor "main run" stream ended`, "<event>step 2 of 2: <status>failed</status></event>\n")))...))
	if event.Tool.Status != ToolStatusDone || event.Output != "step 1 of 2\nstep 2 of 2: <status>failed</status>" || event.Tool.DurationMS != 120_000 {
		t.Fatalf("ended: %+v %q", event.Tool, event.Output)
	}
	event = onlyCall(t, parseClaudeFixture(t, append(started[:3:3],
		claudeQueued("2026-10-07T01:30:01Z", claudeNote("m1", "", "", `Monitor event: "main run"`, "<event>[Monitor expired after 30m with 1 event delivered. Re-arm it if you still need the watch.]</event>\n")))...))
	if event.Tool.Status != ToolStatusDone || event.Output != "step 1 of 2" || event.Tool.DurationMS != 1_801_000 {
		t.Fatalf("out of time: %+v %q", event.Tool, event.Output)
	}
}

func TestClaudeAsyncAgentIsOneCall(t *testing.T) {
	started := []any{
		claudeCall("toolu_g", "2026-10-07T01:00:00Z", "Agent", map[string]any{"description": "Check the names", "prompt": "Look them up"}),
		claudeCallResult("toolu_g", "2026-10-07T01:00:01Z", "Async agent launched successfully. (This tool result is internal metadata)\nagentId: a1",
			map[string]any{"isAsync": true, "agentId": "a1", "status": "async_launched"}),
	}
	event := onlyCall(t, parseClaudeFixture(t, started...))
	if event.Output != "" || event.Tool.Target != "Check the names" {
		t.Fatalf("launched: %+v %q", event.Tool, event.Output)
	}
	waiting := claudeNote("a1", "toolu_g", "completed", `Agent "Check the names" is waiting on its own background work`, "")
	failed := claudeNote("a1", "toolu_g", "failed", `Agent "Check the names" failed: Agent terminated early due to an API error`, "")
	event = onlyCall(t, parseClaudeFixture(t, append(started, claudeQueued("2026-10-07T01:01:00Z", waiting), claudeQueued("2026-10-07T01:02:00Z", failed))...))
	if event.Tool.Status != ToolStatusFailed {
		t.Fatalf("failed: %+v", event.Tool)
	}
}

// Every note is the model's: with its call gone, in a shape not known, or
// wrapped as Claude renders it, it makes no row and no message.
func TestClaudeNotesNeverShow(t *testing.T) {
	note := claudeNote("b9", "toolu_gone", "completed", `Background command "x" completed (exit code 0)`, "")
	rendered := "<system-reminder>\n[SYSTEM NOTIFICATION - NOT USER INPUT]\nThis is an automated background-task event, NOT a message from the user.\n\n" + note + "\n</system-reminder>"
	for name, record := range map[string]map[string]any{
		"no call":     claudeTaskNotificationRecord("n", "2026-10-07T01:00:00Z", "task-notification", note),
		"mid-turn":    claudeQueuedAttachment("n", "2026-10-07T01:00:00Z", "task-notification", note),
		"rendered":    claudeTaskNotificationRecord("n", "2026-10-07T01:00:00Z", "", rendered),
		"two":         claudeTaskNotificationRecord("n", "2026-10-07T01:00:00Z", "task-notification", note+"\n"+note),
		"other shape": claudeTaskNotificationRecord("n", "2026-10-07T01:00:00Z", "task-notification", "<task-notification kind=\"new\">b9 ended"),
	} {
		conversation := parseClaudeFixture(t, record)
		if len(conversation.Events) != 0 || conversation.Activity != nil {
			t.Fatalf("%s: %+v %+v", name, conversation.Events, conversation.Activity)
		}
	}
	// The person typed or pasted notification-like text: it stays their message.
	for _, tc := range []struct{ name, origin, content string }{
		{"human origin full block", "human", note},
		{"surrounding text", "", "look at this:\n" + note},
		{"truncated block", "", "<task-notification> <task-id>a3e33bf1f19bac0f0</task-id> <tool-use-id>toolu_01"},
	} {
		conversation := parseClaudeFixture(t, claudeTaskNotificationRecord("u3", "2026-10-07T01:00:00Z", tc.origin, tc.content))
		if len(conversation.Events) != 1 || conversation.Events[0].Kind != "user_message" || conversation.Activity == nil || conversation.Activity.Status != ProviderActivityRunning {
			t.Fatalf("%s must stay one user message: %+v", tc.name, conversation.Events)
		}
	}
}

// A note alone opens no turn; the answer to it does. One taken mid-turn leaves
// the running turn as it is.
func TestClaudeNotesAndTheTurn(t *testing.T) {
	note := claudeNote("b9", "toolu_gone", "completed", `Background command "x" completed (exit code 0)`, "")
	path := filepath.Join(t.TempDir(), "claude.jsonl")
	prompt := claudeTaskNotificationRecord("n1", "2026-10-07T01:39:13Z", "task-notification", note)
	writeJSONL(t, path, prompt)
	conversation, err := parseClaudeConversation(path)
	if err != nil || conversation.Activity != nil {
		t.Fatalf("a note alone: %#v %v", conversation.Activity, err)
	}
	answer := claudeCall("toolu_z", "2026-10-07T01:39:18Z", "Read", map[string]any{"file_path": "/x"})
	writeJSONL(t, path, prompt, answer)
	conversation, err = parseClaudeConversation(path)
	if err != nil || conversation.Activity == nil || conversation.Activity.Status != ProviderActivityRunning {
		t.Fatalf("its answer: %#v %v", conversation.Activity, err)
	}
	conversation = parseClaudeFixture(t,
		claudeTaskNotificationRecord("human-1", "2026-10-07T01:50:00Z", "human", "run the tests"), answer,
		claudeQueuedAttachment("att", "2026-10-07T01:51:00Z", "task-notification", note))
	if conversation.Activity == nil || conversation.Activity.ID != claudeTaskSession+":activity:human-1" {
		t.Fatalf("mid-turn: %#v", conversation.Activity)
	}
}

// The incremental parse, which settles a call it read long before, answers what
// the full parse does.
func TestClaudeBackgroundCommandAcrossAppends(t *testing.T) {
	output := filepath.Join(t.TempDir(), "b1.output")
	if err := os.WriteFile(output, []byte("ready"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "claude.jsonl")
	records := []any{
		claudeTaskNotificationRecord("ask", "2026-10-07T01:00:00Z", "human", "serve it"),
		claudeCall("toolu_a", "2026-10-07T01:00:01Z", "Bash", map[string]any{"command": "make serve"}),
		claudeCallResult("toolu_a", "2026-10-07T01:00:02Z", "Command running in background with ID: b1.", backgroundResult("b1", output, nil)),
		claudeQueued("2026-10-07T01:00:30Z", claudeNote("b1", "toolu_a", "completed", `Background command "make serve" completed (exit code 0)`, "")),
	}
	for count := 1; count <= len(records); count++ {
		writeJSONL(t, path, records[:count]...)
		grown, err := parseClaudeConversationIncremental(path)
		if err != nil {
			t.Fatal(err)
		}
		full, err := parseClaudeConversationFull(path)
		if err != nil {
			t.Fatal(err)
		}
		if a, b := grown.Events, full.Events; len(a) != len(b) || len(a) > 1 && (a[1].Status != b[1].Status || a[1].Output != b[1].Output || a[1].EndedAt != b[1].EndedAt) {
			t.Fatalf("after %d records: %+v != %+v", count, a, b)
		}
	}
	event := onlyCall(t, parseClaudeFixture(t, records...))
	if event.Output != "ready" {
		t.Fatalf("output %q", event.Output)
	}
}

// What else Claude Code writes for its model, or for nobody.
func TestClaudeMachineWordsMakeNoRow(t *testing.T) {
	filler := map[string]any{
		"type": "assistant", "uuid": "f", "timestamp": "2026-10-07T01:00:00Z", "sessionId": claudeTaskSession,
		"message": map[string]any{"role": "assistant", "model": "<synthetic>", "stop_reason": "stop_sequence", "content": []map[string]any{{"type": "text", "text": "No response requested."}}},
	}
	conversation := parseClaudeFixture(t, filler,
		claudeCall("toolu_t", "2026-10-07T01:00:01Z", "ToolSearch", map[string]any{"query": "select:WebFetch"}),
		claudeCallResult("toolu_t", "2026-10-07T01:00:02Z", "Tool loaded.", map[string]any{"matches": []string{"WebFetch"}}))
	if len(conversation.Events) != 0 {
		t.Fatalf("events = %+v", conversation.Events)
	}
	conversation = SanitizeConversationProjection(parseClaudeFixture(t,
		claudeCall("toolu_w", "2026-10-07T01:00:01Z", "ScheduleWakeup", map[string]any{"delaySeconds": 1800, "reason": "check the build", "prompt": "/loop …"}),
		claudeCallResult("toolu_w", "2026-10-07T01:00:02Z", "Next wakeup scheduled for 11:08:00. If you owe the user a status update this tick, write it now.", map[string]any{"scheduledFor": 1})))
	if event := conversation.Events[0]; event.Tool.Name != "Schedule a wake-up" || event.Tool.Target != "check the build" || event.Output != "" {
		t.Fatalf("wake-up: %+v %q", event.Tool, event.Output)
	}
}

// Claude Code's own "!" command: two user records, neither a message.
func TestClaudePersonCommandIsOneCall(t *testing.T) {
	typed := claudeTaskNotificationRecord("b1", "2026-12-20T10:00:00.000Z", "", "<bash-input>git status --short</bash-input>")
	printed := claudeTaskNotificationRecord("b2", "2026-12-20T10:00:02.000Z", "", "<bash-stdout> M a.go</bash-stdout><bash-stderr>warning: b.go</bash-stderr>")
	printed["parentUuid"] = "b1"
	events := SanitizeConversationProjection(parseClaudeFixture(t, typed, printed)).Events
	if len(events) != 1 {
		t.Fatalf("events = %+v, want one command", events)
	}
	event := events[0]
	if event.Kind != "command" || event.Command != "git status --short" || event.Status != "done" || event.Output != "M a.go\nwarning: b.go" {
		t.Fatalf("event = %+v", event)
	}
	if event.Tool == nil || event.Tool.DurationMS != 2000 || event.Tool.Kind != "command" {
		t.Fatalf("tool = %+v", event.Tool)
	}
	if alone := parseClaudeFixture(t, printed); len(alone.Events) != 0 {
		t.Fatalf("output without its command = %+v, want nothing", alone.Events)
	}
}

func TestProjectionKeepsACommandWhole(t *testing.T) {
	command := "cat > a.md <<'EOF'\n<environment_context>\nkept\n</environment_context>\nEOF"
	events := SanitizeConversationProjection(CodexConversation{Events: []CodexConversationEvent{{Kind: "command", Command: command, Status: "done"}}}).Events
	if len(events) != 1 || events[0].Command != command {
		t.Fatalf("events = %+v, want the command whole", events)
	}
}

func TestClaudeRefusedAndCutOffCalls(t *testing.T) {
	for _, tc := range []struct{ kind, text, status, output string }{
		{"user-rejected", "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). STOP what you are doing and wait for the user to tell you how to proceed.", ToolStatusRefused, ""},
		{"user-rejected", "The user doesn't want to proceed with this tool use. To tell you how to proceed, the user said:\nuse the other folder", ToolStatusRefused, "use the other folder"},
		{"permission-rule", "Permission for this command was denied by a built-in Claude Code safety check, not by the user. The check stops removals that can delete far more than intended.", ToolStatusRefused, "Permission for this command was denied by a built-in Claude Code safety check, not by the user."},
		{"interrupted", "[Tool call interrupted: the session ended before this call's result was recorded, so its outcome is unknown.]", ToolStatusInterrupted, ""},
	} {
		result := claudeCallResult("toolu_r", "2026-10-07T01:00:02Z", tc.text, tc.text)
		result["toolDenialKind"] = tc.kind
		result["message"].(map[string]any)["content"].([]map[string]any)[0]["is_error"] = true
		event := onlyCall(t, parseClaudeFixture(t, claudeCall("toolu_r", "2026-10-07T01:00:01Z", "Bash", map[string]any{"command": "rm -r build"}), result))
		if event.Tool.Status != tc.status || event.Output != tc.output || event.Tool.Result != "" && tc.status != ToolStatusRefused {
			t.Fatalf("%s: %+v %q", tc.kind, event.Tool, event.Output)
		}
	}
}

// Mewla's delegated Worker prompts type a prefix and paste the brief; Claude
// wraps only the pasted part.
func TestClaudeEmbeddedPasteEnvelopeDisplaysWithoutTags(t *testing.T) {
	raw := "Execute: \n\n<pasted_content id=\"11c9\">\n# Brief\n\nDo the <thing>.\n</pasted_content id=\"11c9\">\n"
	conversation := parseClaudeFixture(t, claudeTaskNotificationRecord("u5", "2026-10-07T01:41:00Z", "human", raw))
	if len(conversation.Events) != 1 || conversation.Events[0].Body != "Execute:\n\n# Brief\n\nDo the <thing>." {
		t.Fatalf("embedded envelope must not show: %#v", conversation.Events)
	}
	if conversation.Events[0].AdmissionSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(raw))) {
		t.Fatal("native digest changed")
	}
	mismatched := "Execute: \n\n<pasted_content id=\"11c9\">\nbody\n</pasted_content id=\"aaaa\">\n"
	conversation = parseClaudeFixture(t, claudeTaskNotificationRecord("u6", "2026-10-07T01:41:00Z", "human", mismatched))
	if !strings.Contains(conversation.Events[0].Body, "<pasted_content id=\"11c9\">") {
		t.Fatalf("unmatched envelope stays literal: %q", conversation.Events[0].Body)
	}
}

// A paste Claude absorbs mid-turn arrives as a queued_command whose prompt is
// the bare envelope (Claude Code 2.1.323: no "\n\n" before, no "\n" after). Its
// unwrapped digest must be the submitted text's own, or the Brain admission
// never claims the echo when display cleaning changes the body (blank-line runs).
func TestClaudeMidTurnPastedPromptKeepsTheSubmittedDigest(t *testing.T) {
	session := "5ecced80-be50-44b3-aa3e-7dfa7243c74e"
	submitted := "为啥呢\n\nError: interrupted\n    at filter (native)\n\n\n----\n\nError: interrupted\n\n" +
		`<mewla_attachments>{"files":[{"name":"s.jpg","path":"/u/a.jpg","content_type":"image/jpeg","size":1}]}</mewla_attachments>`
	queued := func(uuid, prompt string) map[string]any {
		return map[string]any{
			"type": "attachment", "uuid": uuid, "timestamp": "2026-11-14T15:58:59.152Z", "sessionId": session,
			"attachment": map[string]any{
				"type": "queued_command", "prompt": prompt, "commandMode": "prompt",
				"origin": map[string]any{"kind": "human"}, "humanTurn": true,
			},
		}
	}
	bare := "<pasted_content id=\"64a6\">\n" + submitted + "\n</pasted_content id=\"64a6\">"
	conversation := parseClaudeFixture(t, queued("q1", bare))
	if len(conversation.Events) != 1 {
		t.Fatalf("events = %#v", conversation.Events)
	}
	event := conversation.Events[0]
	if event.AdmissionSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(bare))) {
		t.Fatal("native digest changed")
	}
	if want := fmt.Sprintf("%x", sha256.Sum256([]byte(submitted))); event.AdmissionUnwrappedSHA256 != want {
		t.Fatalf("unwrapped digest = %q, want the submitted text's %q", event.AdmissionUnwrappedSHA256, want)
	}
	if strings.Contains(event.Body, "pasted_content") {
		t.Fatalf("envelope leaked into the body: %q", event.Body)
	}
	for _, prompt := range []string{
		"<pasted_content id=\"64a6\">\nbody\n</pasted_content id=\"aaaa\">",
		"<pasted_content id=\"64a6\">\n<pasted_content id=\"64a6\">\nbody\n</pasted_content id=\"64a6\">\n</pasted_content id=\"64a6\">",
		"hi <pasted_content id=\"64a6\">\nbody\n</pasted_content id=\"64a6\">",
	} {
		conversation := parseClaudeFixture(t, queued("q2", prompt))
		if got := conversation.Events[0].AdmissionUnwrappedSHA256; got != "" {
			t.Fatalf("%q must stay raw, got unwrapped digest %q", prompt, got)
		}
	}
	// A typed user record keeps the strict typed-submit form only.
	typed := map[string]any{
		"type": "user", "uuid": "u1", "timestamp": "2026-11-14T15:58:59Z", "sessionId": session,
		"origin": map[string]any{"kind": "human"}, "message": map[string]any{"role": "user", "content": bare},
	}
	if got := parseClaudeFixture(t, typed).Events[0].AdmissionUnwrappedSHA256; got != "" {
		t.Fatalf("a typed record with a bare envelope must stay raw, got %q", got)
	}
}

// The brief Mewla submits is the pasted part only, so a delegated message's
// unwrapped admission digest is the brief's own; that is what the submitted
// payload digest is compared with. A person's own text stays raw.
func TestClaudeDelegatedInputUnwrapsToTheSubmittedBrief(t *testing.T) {
	brief := "# Brief\n\nDo the <thing>."
	raw := "Execute: \n\n<pasted_content id=\"11c9\">\n" + brief + "\n</pasted_content id=\"11c9\">\n"
	got, ok := UnwrapClaudeDelegatedInput(raw)
	if !ok || got != brief {
		t.Fatalf("unwrap = %q, %v", got, ok)
	}
	conversation := parseClaudeFixture(t, claudeTaskNotificationRecord("u7", "2026-10-07T01:41:00Z", "human", raw))
	want := fmt.Sprintf("%x", sha256.Sum256([]byte(brief)))
	if conversation.Events[0].AdmissionUnwrappedSHA256 != want {
		t.Fatalf("unwrapped digest = %q, want the brief's %q", conversation.Events[0].AdmissionUnwrappedSHA256, want)
	}
	for _, text := range []string{
		"Execute: do it",
		"Execute: \n\n<pasted_content id=\"11c9\">\nbody\n</pasted_content id=\"aaaa\">\n",
		"please Execute: \n\n<pasted_content id=\"11c9\">\nbody\n</pasted_content id=\"11c9\">\n",
		"\n\n<pasted_content id=\"11c9\">\nbody\n</pasted_content id=\"11c9\">\n" + "tail",
	} {
		if got, ok := UnwrapClaudeDelegatedInput(text); ok {
			t.Fatalf("%q unwrapped to %q", text, got)
		}
	}
}

// Claude Code 2.1.330 records a delegated brief as the typed intent and the
// bare brief, with no paste envelope (seen live 11-22): its unwrapped digest
// is still the brief's, so the pending prompt is recognized, but the message
// is not marked as Mewla's.
func TestClaudeTypedBriefWithoutAnEnvelopeKeepsTheBriefsDigest(t *testing.T) {
	brief := "Run this.\n\nMewla delegated turn contract:\n  --turn-id turn:9b8ae09a"
	conversation := parseClaudeFixture(t, claudeTaskNotificationRecord("u8", "2026-11-22T03:50:44Z", "human", "Execute: "+brief))
	event := conversation.Events[0]
	if want := fmt.Sprintf("%x", sha256.Sum256([]byte(brief))); event.AdmissionUnwrappedSHA256 != want {
		t.Fatalf("unwrapped digest = %q, want the brief's %q", event.AdmissionUnwrappedSHA256, want)
	}
	if event.Origin == ConversationOriginDelegated {
		t.Fatal("a message without the envelope was marked as Mewla's")
	}
	if _, ok := ClaudeTypedBrief("Execute: "); ok {
		t.Fatal("an empty brief was read")
	}
}

// A delegated Worker's brief is Mewla's, not the person's: its user_message
// says so in Origin, and a person's own message (even one that starts with
// "Execute: ") keeps the empty origin.
func TestClaudeDelegatedBriefIsMarkedDelegated(t *testing.T) {
	brief := "Create hello.txt with one line: hello\n\nMewla lifecycle protocol:\nProfile: quick.\nYou are the delegated Worker."
	raw := "Execute: \n\n<pasted_content id=\"11c9\">\n" + brief + "\n</pasted_content id=\"11c9\">\n"
	conversation := parseClaudeFixture(t, claudeTaskNotificationRecord("u8", "2026-10-07T01:42:00Z", "human", raw))
	event := conversation.Events[0]
	if event.Kind != "user_message" || event.Origin != ConversationOriginDelegated {
		t.Fatalf("delegated brief = kind %q origin %q, want user_message %q", event.Kind, event.Origin, ConversationOriginDelegated)
	}
	if want := "Execute:\n\n" + brief; event.Body != want {
		t.Fatalf("delegated body = %q, want %q", event.Body, want)
	}
	for _, text := range []string{"Execute: do it", "Make hello.txt\n\nMewla lifecycle protocol:\nProfile: quick."} {
		own := parseClaudeFixture(t, claudeTaskNotificationRecord("u9", "2026-10-07T01:43:00Z", "human", text))
		if got := own.Events[0].Origin; got != "" {
			t.Fatalf("%q origin = %q, want the person's (empty)", text, got)
		}
	}
}

// Claude Code 2.1.325 keeps Mewla's typed intent in a delegated prompt it
// absorbs mid-turn: "Execute: " and the paste as typed ("\n\n" before the
// envelope, still no "\n" after). The digest is the brief's own, so a turn
// queued into a running one is still known as Mewla's after a restart.
func TestClaudeMidTurnDelegatedPromptKeepsTheBriefsDigest(t *testing.T) {
	session := "0b52c2f4-508b-4168-8e53-6c6ed062b651"
	brief := "Brain: the staging platform account is ours.\n\nGo on with the image workbench."
	prompt := "Execute: \n\n<pasted_content id=\"73e1\">\n" + brief + "\n</pasted_content id=\"73e1\">"
	conversation := parseClaudeFixture(t, map[string]any{
		"type": "attachment", "uuid": "q1", "timestamp": "2026-11-15T14:07:01.558Z", "sessionId": session,
		"attachment": map[string]any{
			"type": "queued_command", "prompt": prompt, "commandMode": "prompt",
			"origin": map[string]any{"kind": "human"}, "humanTurn": true,
		},
	})
	if len(conversation.Events) != 1 {
		t.Fatalf("events = %#v", conversation.Events)
	}
	if want := fmt.Sprintf("%x", sha256.Sum256([]byte(brief))); conversation.Events[0].AdmissionUnwrappedSHA256 != want {
		t.Fatalf("unwrapped digest = %q, want the brief's %q", conversation.Events[0].AdmissionUnwrappedSHA256, want)
	}
	for _, other := range []string{
		"Execute: <pasted_content id=\"73e1\">\nbody\n</pasted_content id=\"73e1\">",
		"Execute: \n\n<pasted_content id=\"73e1\">\nbody\n</pasted_content id=\"aaaa\">",
		"Do it: \n\n<pasted_content id=\"73e1\">\nbody\n</pasted_content id=\"73e1\">",
	} {
		got := parseClaudeFixture(t, map[string]any{
			"type": "attachment", "uuid": "q2", "timestamp": "2026-11-15T14:07:02Z", "sessionId": session,
			"attachment": map[string]any{"type": "queued_command", "prompt": other, "commandMode": "prompt", "origin": map[string]any{"kind": "human"}},
		}).Events[0].AdmissionUnwrappedSHA256
		if got != "" {
			t.Fatalf("%q must stay raw, got %q", other, got)
		}
	}
}
