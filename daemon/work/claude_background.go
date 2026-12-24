package work

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// A Claude tool call can go on after its result: a command run in the
// background (asked for, moved there when its time was up or when a message
// came), a monitor, a subagent. The result is then a note to the model ("Command
// running in background with ID …"), and a <task-notification> says later how
// it ended. The conversation keeps that as one call: running where it started,
// then ended with its own output. The notes themselves are never shown.
//
//   - the task's id and its output file come from the call's toolUseResult;
//   - the end comes from the note, which Claude queues in the transcript the
//     moment the task ends (a queue-operation record) and hands the model
//     later (a user record or a queued_command attachment). The first counts;
//   - a note whose call is no longer among the builder's events changes
//     nothing, as a late tool result does.

// claudeTask is what a call's toolUseResult says about the work it left going.
type claudeTask struct {
	BackgroundTaskID     string `json:"backgroundTaskId"`
	BackgroundOutputPath string `json:"backgroundOutputPath"`
	// TaskID is a monitor's (and the task TaskStop stopped, as task_id).
	TaskID  string `json:"taskId"`
	Stopped string `json:"task_id"`
	// IsAsync marks a subagent that was started and left to work; its own
	// transcript says what it does and when it is finished (claude_subagents.go).
	IsAsync bool   `json:"isAsync"`
	AgentID string `json:"agentId"`
}

// claudeBackgroundCall is a call whose work goes on after its result.
type claudeBackgroundCall struct {
	callID     string
	outputPath string
}

// claudeModelResults are Claude Code's own tools whose result is written for
// the model ("Async agent launched successfully. (This tool result is internal
// metadata …"): their row is the call, without it.
var claudeModelResults = map[string]bool{
	"CronCreate": true, "CronDelete": true, "EnterWorktree": true, "ExitWorktree": true, "KillShell": true,
	"Monitor": true, "ScheduleWakeup": true, "SendMessage": true, "Skill": true, "TaskStop": true, "Workflow": true,
}

// claudeSilentTools are the model's own bookkeeping: loading a tool's
// definition before it can call it. They make no row.
var claudeSilentTools = map[string]bool{"ToolSearch": true}

// callEvent is the event of a call the builder still holds.
func (b *claudeConversationBuilder) callEvent(callID string) *CodexConversationEvent {
	index, exists := b.eventByCall[strings.TrimSpace(callID)]
	if callID == "" || !exists || index < 0 || index >= len(b.events) {
		return nil
	}
	return &b.events[index]
}

// leaveRunning reads a call's successful result and reports whether its work
// goes on in the background: the call then stays running where it started.
func (b *claudeConversationBuilder) leaveRunning(callID, timestamp string, toolUseResult json.RawMessage) bool {
	event := b.callEvent(callID)
	if event == nil || len(toolUseResult) == 0 || toolUseResult[0] != '{' {
		return false
	}
	var task claudeTask
	if json.Unmarshal(toolUseResult, &task) != nil {
		return false
	}
	id, path := task.BackgroundTaskID, task.BackgroundOutputPath
	switch event.ToolName {
	case "Monitor":
		id = task.TaskID
	case "Agent", "Task":
		if task.IsAsync {
			b.keepTask(task.AgentID, claudeBackgroundCall{callID: strings.TrimSpace(callID)})
		}
		return false
	case "TaskStop", "KillShell":
		b.settleTask(firstNonEmpty(task.Stopped, task.TaskID), TaskNotification{Status: "interrupted"}, timestamp)
		return false
	}
	if id == "" {
		return false
	}
	b.keepTask(id, claudeBackgroundCall{callID: strings.TrimSpace(callID), outputPath: path})
	event.Status = "running"
	event.Background = true
	event.Output = ""
	return true
}

func (b *claudeConversationBuilder) keepTask(id string, call claudeBackgroundCall) {
	if id == "" {
		return
	}
	if b.backgroundCalls == nil {
		b.backgroundCalls = map[string]claudeBackgroundCall{}
	}
	b.backgroundCalls[id] = call
}

// modelResult reports a result written for the model, not the person.
func (b *claudeConversationBuilder) modelResult(callID string, toolUseResult json.RawMessage) bool {
	event := b.callEvent(callID)
	if event == nil {
		return false
	}
	if event.ToolName == "Agent" || event.ToolName == "Task" {
		var task claudeTask
		return len(toolUseResult) > 0 && json.Unmarshal(toolUseResult, &task) == nil && task.IsAsync
	}
	return claudeModelResults[event.ToolName]
}

// claudeRefusal is what a refused or cut-off call's row says when opened.
// Claude Code's text for it tells the model what to do next; the person needs
// why a rule refused it, which is its first sentence, what
// they said if they said something, and nothing for a bare refusal of their own
// or a call a restart cut off.
func claudeRefusal(kind, output string) string {
	if _, said, ok := strings.Cut(output, "the user said:"); ok {
		return strings.TrimSpace(said)
	}
	if kind != "permission-rule" {
		return ""
	}
	line := firstLine(strings.TrimSpace(output))
	if index := strings.Index(line, ". "); index >= 0 {
		line = line[:index+1]
	}
	return line
}

// settleNotification gives the notes' news to the calls that started the
// tasks they name.
func (b *claudeConversationBuilder) settleNotification(notification TaskNotification, timestamp string) {
	for _, id := range notification.TaskIDs {
		b.settleTask(id, notification, timestamp)
	}
}

func (b *claudeConversationBuilder) settleTask(id string, notification TaskNotification, timestamp string) {
	task, known := b.backgroundCalls[id]
	if !known {
		return
	}
	event := b.callEvent(task.callID)
	if event == nil {
		delete(b.backgroundCalls, id)
		return
	}
	if notification.Body != "" {
		// A monitor's news, line by line; the newest is what matters.
		event.Output = tailRunes(strings.TrimSpace(event.Output+"\n"+cleanConversationText(notification.Body)), maxCodexConversationBody)
	}
	if notification.goesOn() {
		return
	}
	delete(b.backgroundCalls, id)
	event.Background = false
	event.Status = notification.Status
	if event.Kind == "command" {
		event.Output = claudeTaskOutput(task.outputPath, id, notification.Status == "failed")
	}
	switch notification.Status {
	case "done", "failed":
		code := 0
		if notification.Status == "failed" {
			code = notification.exitCode()
		}
		event.ExitCode = &code
	default:
		if reason := notification.stopReason(); reason != "" {
			event.Output = strings.TrimSpace(event.Output + "\n" + reason)
		}
	}
	if !notification.lost() {
		// The row stays where the call started.
		event.endTool(timestamp)
	}
}

// claudeTaskOutput reads what a background command printed from the file its
// call named, <task id>.output: the start of it, or the end when the command
// failed. Empty when the file is gone (it lives in the temporary folder).
func claudeTaskOutput(path, id string, end bool) string {
	if !filepath.IsAbs(path) || filepath.Base(path) != id+".output" {
		return ""
	}
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	const limit = maxCodexConversationBody * utf8.UTFMax
	if info, err := file.Stat(); end && err == nil && info.Size() > limit {
		if _, err := file.Seek(-limit, io.SeekEnd); err != nil {
			return ""
		}
	}
	data, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil {
		return ""
	}
	text := cleanConversationText(strings.ToValidUTF8(string(data), ""))
	if end {
		return tailRunes(text, maxCodexConversationBody)
	}
	return truncateRunes(text, maxCodexConversationBody)
}

// tailRunes is the last limit runes of value.
func tailRunes(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return "…" + string(runes[len(runes)-limit+1:])
}

// consumePersonCommand reads a command the person ran themselves with "!" in
// Claude Code: one user record holds the command, the next what it printed.
// They are one command row, not two messages. Claude records no exit code.
func (b *claudeConversationBuilder) consumePersonCommand(lineNumber int, recordID, timestamp string, raw json.RawMessage) bool {
	text, plain := claudeUserPlainText(raw)
	text = strings.TrimSpace(text)
	if !plain || !strings.HasPrefix(text, "<bash-") {
		return false
	}
	if command, ok := wholeTag(text, "bash-input"); ok {
		b.personCommand = b.eventID(recordID, "person-command", 0)
		event := CodexConversationEvent{
			ID: b.personCommand, Seq: claudeEventSeq(lineNumber, 0), Timestamp: timestamp, Kind: "command",
			Command: command, Body: command, CallID: b.personCommand, Status: "running", Source: claudeConversationSource,
		}
		if b.addEvent(event) {
			b.eventByCall[b.personCommand] = len(b.events) - 1
		}
		return true
	}
	stdout, rest, ok := strings.Cut(strings.TrimPrefix(text, "<bash-stdout>"), "</bash-stdout>")
	if !ok || !strings.HasPrefix(text, "<bash-stdout>") {
		return false
	}
	stderr, _ := wholeTag(strings.TrimSpace(rest), "bash-stderr")
	if event := b.callEvent(b.personCommand); event != nil {
		event.Status = "done"
		event.Output = truncateConversationBody(strings.TrimSpace(strings.TrimSpace(stdout) + "\n" + strings.TrimSpace(stderr)))
		event.endTool(timestamp)
	}
	b.personCommand = ""
	return true
}

// wholeTag is the inside of text that is one <tag>…</tag> and nothing else.
func wholeTag(text, tag string) (string, bool) {
	inside, opened := strings.CutPrefix(text, "<"+tag+">")
	inside, closed := strings.CutSuffix(inside, "</"+tag+">")
	return strings.TrimSpace(inside), opened && closed
}
