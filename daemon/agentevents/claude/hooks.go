// Package claude adapts Claude Code's hooks to the normalized agent events.
//
// Mewla launches each delegated Claude with --settings pointing at a hook file
// whose commands run `mewla agent-event claude`. Claude calls them with a JSON
// payload on stdin for the events below; Map turns one payload into the
// normalized events, and PermissionRequest is answered through Decision.
package claude

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/work"
)

// HookEvents are the hooks Mewla registers. Only these fire a process, so the
// list is the whole cost of watching a Claude Worker.
var HookEvents = []string{
	"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Stop", "StopFailure", "SessionEnd",
}

// Payload is the part of a hook payload Mewla reads. Prompt text is hashed
// and then dropped; it is never stored.
type Payload struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	// Cwd is Claude's working directory when the hook fired.
	Cwd       string `json:"cwd"`
	HookEvent string `json:"hook_event_name"`
	PromptID  string `json:"prompt_id"`
	// AgentID names the sub-agent a hook fired for; the Worker's own agent has none.
	AgentID   string          `json:"agent_id"`
	Prompt    string          `json:"prompt"`
	Source    string          `json:"source"`
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
	// PermissionMode is the mode the Session is in when the hook fires
	// ("bypassPermissions", "default", "plan"…); not every event has it.
	PermissionMode string `json:"permission_mode"`
	// Suggestions is a PermissionRequest's permission_suggestions. Claude
	// sends it, empty or not, with a prompt of its own checks, and leaves it
	// out of one an ask rule or a hook's "ask" raised (seen on 2.1.358).
	Suggestions  []json.RawMessage `json:"permission_suggestions"`
	Error        string            `json:"error"`
	ErrorDetails string            `json:"error_details"`
}

// Parse decodes a hook payload.
func Parse(raw []byte) (Payload, error) {
	var p Payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return Payload{}, fmt.Errorf("claude hook payload: %w", err)
	}
	if strings.TrimSpace(p.HookEvent) == "" {
		return Payload{}, fmt.Errorf("claude hook payload has no hook_event_name")
	}
	return p, nil
}

// Map turns one hook payload into the normalized events it carries for the
// Worker. PermissionRequest yields none here: it is a question, answered
// through Decision.
func Map(workerID string, p Payload, now time.Time) []agentevents.Event {
	event := func(kind agentevents.EventKind) agentevents.Event {
		return agentevents.Event{WorkerID: workerID, Kind: kind, At: now, TurnID: p.PromptID, AgentID: p.AgentID}
	}
	switch p.HookEvent {
	case "SessionStart":
		bound := event(agentevents.KindBound)
		bound.TurnID = ""
		bound.Binding = &agentevents.Binding{ConversationID: p.SessionID, Ref: p.TranscriptPath, By: "agent"}
		return []agentevents.Event{bound}
	case "UserPromptSubmit":
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(p.Prompt)))
		unwrapped := digest
		// Mewla's delegated brief arrives typed-prefix plus one paste envelope;
		// its submitted digest is the brief's own.
		if brief, delegated := work.UnwrapClaudeDelegatedInput(p.Prompt); delegated {
			unwrapped = fmt.Sprintf("%x", sha256.Sum256([]byte(brief)))
		} else if brief, typed := work.ClaudeTypedBrief(p.Prompt); typed {
			unwrapped = fmt.Sprintf("%x", sha256.Sum256([]byte(brief)))
		}
		msg := event(agentevents.KindUserMessage)
		msg.ID = p.PromptID
		msg.InputSHA256, msg.InputUnwrappedSHA256 = digest, unwrapped
		started := event(agentevents.KindTurnStarted)
		started.Status = agentevents.TurnRunning
		return []agentevents.Event{msg, started}
	case "PreToolUse":
		line := ToolActivity(p.ToolName, p.ToolInput)
		if line == "" {
			return nil
		}
		started := event(agentevents.KindActivity)
		started.Activity = line
		started.ActivityTool = strings.TrimSpace(p.ToolName)
		if summary := strings.TrimSpace(summarizeToolInput(started.ActivityTool, p.ToolInput)); summary != started.ActivityTool {
			started.ActivitySummary = summary
		}
		return []agentevents.Event{started}
	case "PostToolUse":
		return []agentevents.Event{event(agentevents.KindProgress)}
	case "Stop":
		done := event(agentevents.KindTurnFinished)
		done.Status = agentevents.TurnCompleted
		return []agentevents.Event{done}
	case "StopFailure":
		done := event(agentevents.KindTurnFinished)
		done.Status = agentevents.TurnFailed
		done.Error = ErrorFromStopFailure(p.Error, p.ErrorDetails)
		return []agentevents.Event{done}
	case "SessionEnd":
		return []agentevents.Event{event(agentevents.KindExit)}
	}
	return nil
}

// ErrorFromStopFailure maps Claude's StopFailure error enum onto the closed
// set of error classes. Anything it does not know is "unknown".
func ErrorFromStopFailure(code, details string) *agentevents.TurnError {
	class := agentevents.ErrorUnknown
	switch strings.TrimSpace(code) {
	case "rate_limit":
		class = agentevents.ErrorRateLimit
	case "overloaded":
		class = agentevents.ErrorOverloaded
	case "authentication_failed", "oauth_org_not_allowed", "cloud_credential_error":
		class = agentevents.ErrorAuth
	case "billing_error", "account_on_hold":
		class = agentevents.ErrorBilling
	case "invalid_request", "model_not_found":
		class = agentevents.ErrorInvalidRequest
	case "max_output_tokens":
		class = agentevents.ErrorContext
	case "server_error":
		class = agentevents.ErrorServer
	}
	return &agentevents.TurnError{Class: class, Code: strings.TrimSpace(code), Message: strings.TrimSpace(details)}
}

// Approval builds the approval request a PermissionRequest hook stands for.
// Claude's hook has no request id of its own, so Mewla supplies id.
func Approval(id string, p Payload) agentevents.Approval {
	return agentevents.Approval{
		ID:             id,
		ConversationID: p.SessionID,
		AgentID:        p.AgentID,
		Kind:           "permission",
		Tool:           p.ToolName,
		Summary:        summarizeToolInput(p.ToolName, p.ToolInput),
		Does:           describedAs(p.ToolInput),
		Options: []agentevents.ApprovalOption{
			{ID: "allow", Label: "Allow", Scope: "once"},
			{ID: "deny", Label: "Deny", Scope: "deny"},
		},
	}
}

// BashCommand is the command of a Bash tool call's input, "" when it has none.
func BashCommand(input json.RawMessage) string {
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(input, &in) != nil || strings.TrimSpace(in.Command) == "" {
		return ""
	}
	return in.Command
}

// describedAs is the line Claude gives a tool call to say what it is for
// (Bash's and Task's description), "" when the call has none.
func describedAs(input json.RawMessage) string {
	var in struct {
		Description string `json:"description"`
	}
	_ = json.Unmarshal(input, &in)
	return strings.TrimSpace(in.Description)
}

// PromptContext is the UserPromptSubmit hook output that adds text to the
// prompt Claude is about to send, as context beside the person's words.
func PromptContext(text string) string {
	raw, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":     "UserPromptSubmit",
		"additionalContext": text,
	}})
	return string(raw)
}

// TurnEnd is what a Stop hook knows of the turn that ends.
type TurnEnd struct {
	HookEvent   string `json:"hook_event_name"`
	AgentID     string `json:"agent_id"`
	LastMessage string `json:"last_assistant_message"`
	// SentBack: a Stop hook already sent this turn back.
	SentBack bool `json:"stop_hook_active"`
}

// ParseTurnEnd reads a Stop hook's payload; ok is false for any other.
func ParseTurnEnd(raw []byte) (end TurnEnd, ok bool) {
	return end, json.Unmarshal(raw, &end) == nil && end.HookEvent == "Stop"
}

// SendTurnBack is the Stop hook output that lets the turn go on: Claude reads
// reason and writes again after the reply it already gave.
func SendTurnBack(reason string) string {
	raw, _ := json.Marshal(map[string]any{"decision": "block", "reason": reason})
	return string(raw)
}

// DenyPrompt is the PermissionRequest hook output that refuses a prompt nobody
// is there to answer, so a delegated Worker is told why and moves on instead
// of waiting at a terminal prompt.
func DenyPrompt(message string) string {
	raw, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PermissionRequest",
		"decision":      map[string]any{"behavior": "deny", "message": message},
	}})
	return string(raw)
}

// Decision is the hook output that answers a PermissionRequest with the
// option the user chose; ok is false for an option Claude's hook cannot carry.
func Decision(optionID string) (output string, ok bool) {
	var behavior string
	switch optionID {
	case "allow":
		behavior = "allow"
	case "deny":
		behavior = "deny"
	default:
		return "", false
	}
	raw, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "PermissionRequest",
		"decision":      map[string]any{"behavior": behavior},
	}})
	return string(raw), true
}

// ToolActivity is the line a tool call is shown as while it runs: the tool's
// name and, when the call has one, its command or file ("Bash curl -sI
// https://example.org"). It is the approval's own wording, so a request and
// the activity before it read alike.
func ToolActivity(tool string, input json.RawMessage) string {
	tool = strings.TrimSpace(tool)
	if tool == "" {
		return ""
	}
	if line := strings.TrimSpace(summarizeToolInput(tool, input)); line != "" && line != tool {
		return tool + " " + line
	}
	return tool
}

func summarizeToolInput(tool string, input json.RawMessage) string {
	return work.ClaudeToolSummary(tool, input)
}
