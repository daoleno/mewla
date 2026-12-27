package brain

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// notThePersons are the openings of what Mewla or Brain's agent types into
// Brain's own conversation. An attachment's tag is not among them: the person
// sent it.
var notThePersons = []string{
	"<mewla_work_event>",
	"<mewla_calendar_result>",
	"<mewla_watch ",
	"<mewla_agent_message ",
	"<task-notification>",
	watcher.TurnContinuationPrompt,
}

// PersonsMessage says whether a prompt of Brain's is the person's own, not one
// Mewla, an outside agent or Brain's own agent wrote: a Work event, Watch, an
// activation, a continuation, a background task that ended.
func PersonsMessage(prompt string) bool {
	prompt = work.SubmittedText(prompt)
	for _, opening := range notThePersons {
		if strings.HasPrefix(prompt, opening) {
			return false
		}
	}
	return prompt != "" && !work.IsPrivateHostPrompt(prompt)
}

// MessageKey names a message by its text, the same whether it is read as it is
// sent or later in the agent's transcript.
func MessageKey(text string) string {
	text = work.SubmittedText(text)
	if message, err := attachment.Split(text); err == nil {
		text = message.Text
	}
	sum := sha256.Sum256([]byte(strings.Join(strings.Fields(text), " ")))
	return hex.EncodeToString(sum[:8])
}
