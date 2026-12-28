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

// FeedCardOpen and FeedCardClose are the lines around a card of the feed the
// person discusses (feed.Card.Discuss): what is between them came from the web.
const FeedCardOpen, FeedCardClose = "\n<mewla_feed_card>\n", "\n</mewla_feed_card>\n"

// AboutFeedCard takes a message about a card of the feed apart: the card's
// headline, and what the person wrote. ok is false for any other message.
func AboutFeedCard(message string) (headline, words string, ok bool) {
	_, card, framed := strings.Cut(message, FeedCardOpen)
	card, words, closed := strings.Cut(card, FeedCardClose)
	if !framed || !closed {
		return "", "", false
	}
	headline, _, _ = strings.Cut(card, "\n")
	return headline, words, true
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
