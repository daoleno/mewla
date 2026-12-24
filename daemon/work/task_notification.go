package work

import (
	"html"
	"strconv"
	"strings"

	"github.com/daoleno/mewla/daemon/lazyre"
)

const (
	taskNotificationOpen        = "<task-notification>"
	taskNotificationClose       = "</task-notification>"
	taskNotificationReminder    = "<system-reminder>"
	taskNotificationReminderEnd = "</system-reminder>"
	taskNotificationPreamble    = "[SYSTEM NOTIFICATION - NOT USER INPUT]"
)

// TaskNotification is the note Claude Code gives its model when something that
// ran in the background ended or had news: a command, a subagent, a monitor. It
// is addressed to the model and never shown; it settles the call that started
// the task (claude_background.go).
type TaskNotification struct {
	// TaskIDs is usually one; Claude names several commands a restart lost in
	// a single note.
	TaskIDs   []string
	ToolUseID string
	Status    string
	Summary   string
	Body      string
}

// ParseTaskNotifications decodes text consisting only of one or more
// <task-notification> blocks, optionally inside one <system-reminder> wrapper
// with the provider's system-notification preamble. Any other surrounding
// text fails closed so user-authored messages never become cards.
func ParseTaskNotifications(value string) ([]TaskNotification, bool) {
	rest := unwrapTaskNotificationReminder(value)
	if !strings.HasPrefix(rest, taskNotificationOpen) {
		return nil, false
	}
	var notifications []TaskNotification
	for rest != "" {
		if !strings.HasPrefix(rest, taskNotificationOpen) {
			return nil, false
		}
		end := strings.Index(rest, taskNotificationClose)
		if end < 0 {
			return nil, false
		}
		notification, ok := parseTaskNotificationBlock(rest[len(taskNotificationOpen):end])
		if !ok {
			return nil, false
		}
		notifications = append(notifications, notification)
		rest = strings.TrimSpace(rest[end+len(taskNotificationClose):])
	}
	return notifications, len(notifications) > 0
}

func unwrapTaskNotificationReminder(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, taskNotificationReminder) && strings.HasSuffix(value, taskNotificationReminderEnd) {
		value = strings.TrimSpace(value[len(taskNotificationReminder) : len(value)-len(taskNotificationReminderEnd)])
	}
	if strings.HasPrefix(value, taskNotificationPreamble) {
		// Claude follows the marker with model-directed prose; the block that
		// follows it is the only displayable part.
		if start := strings.Index(value, taskNotificationOpen); start >= 0 {
			return value[start:]
		}
	}
	return value
}

func parseTaskNotificationBlock(block string) (TaskNotification, bool) {
	// The ids, the status and the summary come before the free-form result or
	// event, whose text may hold look-alike tags.
	head := block
	for _, open := range []string{"<result>", "<event>"} {
		if index := strings.Index(head, open); index >= 0 {
			head = head[:index]
		}
	}
	notification := TaskNotification{
		TaskIDs:   taskNotificationIDs(head),
		ToolUseID: taskNotificationField(head, "tool-use-id", false),
		Status:    normalizeTaskNotificationStatus(taskNotificationField(head, "status", false)),
		// Claude XML-escapes summaries and events (a command's "&&" arrives
		// as "&amp;&amp;"). Results are Markdown, where entities already render.
		Summary: html.UnescapeString(taskNotificationField(head, "summary", false)),
		// Result and event payloads are free-form provider text; their close tag
		// is the last one so nested look-alike tags stay inside the body.
		Body: firstNonEmpty(
			taskNotificationField(block, "result", true),
			html.UnescapeString(taskNotificationField(block, "event", true)),
		),
	}
	// A monitor whose time is up says so in an event of its own, to the model.
	if start := monitorExpiredPattern.FindStringIndex(notification.Body); start != nil && notification.Status == "" {
		notification.Status = "done"
		notification.Body = strings.TrimSpace(notification.Body[:start[0]])
	}
	return notification, notification.Summary != "" || notification.Body != ""
}

func taskNotificationIDs(head string) []string {
	var ids []string
	for {
		_, rest, found := strings.Cut(head, "<task-id>")
		if !found {
			return ids
		}
		id, after, closed := strings.Cut(rest, "</task-id>")
		if !closed {
			return ids
		}
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
		head = after
	}
}

func taskNotificationField(block, tag string, lastClose bool) string {
	open, close := "<"+tag+">", "</"+tag+">"
	start := strings.Index(block, open)
	if start < 0 {
		return ""
	}
	start += len(open)
	var end int
	if lastClose {
		end = strings.LastIndex(block, close)
	} else if end = strings.Index(block[start:], close); end >= 0 {
		end += start
	}
	if end < start {
		return ""
	}
	return strings.TrimSpace(block[start:end])
}

// normalizeTaskNotificationStatus gives a note's status in the words of a tool
// call's (Event.Status). An absent one (a monitor's event) stays empty: the
// task goes on.
func normalizeTaskNotificationStatus(status string) string {
	switch status = strings.ToLower(strings.TrimSpace(status)); status {
	case "completed", "complete", "success", "succeeded", "done":
		return "done"
	case "failed", "failure", "error":
		return "failed"
	case "killed", "stopped", "cancelled", "canceled", "interrupted":
		return "interrupted"
	default:
		return status
	}
}

var (
	monitorExpiredPattern = lazyre.New(`\[Monitor expired after [^\]]*\]$`)
	taskExitCodePattern   = lazyre.New(`(?:exit code |\(exit )(\d+)\)?$`)
	taskStopReasonPattern = lazyre.New(`(?s)" was stopped (because .+)$`)
)

// exitCode is the exit code a failed task's summary ends on, 1 when it names
// none.
func (n TaskNotification) exitCode() int {
	if match := taskExitCodePattern.FindStringSubmatch(n.Summary); match != nil {
		if code, err := strconv.Atoi(match[1]); err == nil && code != 0 {
			return code
		}
	}
	return 1
}

// stopReason is why Claude stopped a task by itself ("because the system is
// running low on memory"), empty when the summary gives no reason.
func (n TaskNotification) stopReason() string {
	if match := taskStopReasonPattern.FindStringSubmatch(n.Summary); match != nil {
		return "Stopped " + strings.TrimSpace(match[1])
	}
	return ""
}

// goesOn reports a note that is news of a task still at work: a monitor's
// event, or a subagent waiting for background work of its own.
func (n TaskNotification) goesOn() bool {
	return n.Status == "" || strings.HasSuffix(n.Summary, "is waiting on its own background work")
}

// lost reports a task whose end Claude never saw: it was gone when the next
// process looked, so when it ended is unknown.
func (n TaskNotification) lost() bool {
	return strings.HasSuffix(n.Summary, "before the previous session ended")
}
