package work

import "strings"

// conversationActionTextMax bounds one call's text: a path or a folder is named in its first words.
const conversationActionTextMax = 4096

// ConversationAction is the words of one call that did something where it ran.
type ConversationAction struct {
	// Text is a command's line and its input (which carries a Codex call's workdir), or the
	// files an edit changed.
	Text string
	// Edit: the call wrote files; otherwise it ran a command.
	Edit bool
}

// ConversationActions are, newest first, the calls that did something where they ran: a command
// or an edit. Reading a file is not here; the folders a Worker is working in are the ones it
// runs commands and writes in, whichever agent it is. A subagent's steps count as the Worker's
// own.
func ConversationActions(conversation CodexConversation) []ConversationAction {
	var texts []ConversationAction
	var add func(event CodexConversationEvent)
	add = func(event CodexConversationEvent) {
		if event.Subagent != nil {
			for index := len(event.Subagent.Steps) - 1; index >= 0; index-- {
				add(event.Subagent.Steps[index])
			}
		}
		tool, ok := conversationToolOf(event)
		if !ok || (tool.Kind != ToolKindCommand && tool.Kind != ToolKindEdit) {
			return
		}
		parts := []string{event.Command, event.Input}
		parts = append(parts, event.Files...)
		text := strings.TrimSpace(strings.Join(parts, "\n"))
		if text == "" {
			return
		}
		texts = append(texts, ConversationAction{Text: truncateRunes(text, conversationActionTextMax), Edit: tool.Kind == ToolKindEdit})
	}
	for index := len(conversation.Events) - 1; index >= 0; index-- {
		add(conversation.Events[index])
	}
	return texts
}
