package brain

import (
	"slices"
	"strings"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/lazyre"
	"github.com/daoleno/mewla/daemon/work"
)

// workQuestionID opens the message id of a quote of a Work's own question,
// which stands in no row of the thread: a tap on it opens the Work.
const workQuestionID = "work-question:"

// A message that answers what Brain asked, an ask or a Work's own question,
// reaches Brain with the question over the answer. The person's bubble is the
// answer alone, with the question quoted over it as a reply quotes a piece
// (ConversationReplyTo). Both are read from the framing the message was sent
// with, so a message from before shows the same way, and a question asked
// again or answered again keeps each message's own words.

// askAnswered splits an ask's answer as it was sent (answerHead).
func askAnswered(body, askID string) (question, answer string, ok bool) {
	head, answer, found := strings.Cut(body, "\n")
	question, prefixed := strings.CutPrefix(head, "Re: ")
	question, suffixed := strings.CutSuffix(question, " (ask "+askID+")")
	if !found || !prefixed || !suffixed {
		return "", "", false
	}
	return question, strings.TrimSpace(answer), true
}

// workFramed splits a message framed with a Work (WorkReplyBody): the question
// the Work asked then, "" when it asked none, and the words after the framing.
// wrote is the person's words where they are on record: they are taken off
// first, so a line of theirs never reads as the question. Without them a
// question of several lines is read as its first.
func workFramed(body, wrote string) (question, text string) {
	// Files go in a tag of their own, after the words or in their place.
	message, err := attachment.Split(body)
	if err == nil {
		body = message.Text
	}
	_, rest, _ := strings.Cut(body, "\n")
	wrote = strings.TrimSpace(wrote)
	framing, known := strings.CutSuffix(rest, "\n"+wrote)
	switch {
	case wrote != "" && rest == wrote:
		return "", wrote
	case wrote != "" && known:
		rest, text = framing, wrote
	default:
		// Only files: all that is left is framing.
		known = wrote == "" && len(message.Files) > 0
	}
	// Mewla's own notes stand between the head and the question.
	for strings.HasPrefix(rest, "(") {
		_, rest, _ = strings.Cut(rest, "\n")
	}
	asked, ok := strings.CutPrefix(rest, "> ")
	switch {
	case !ok && text != "":
		return "", text
	case !ok:
		return "", rest
	case known:
		return asked, text
	}
	question, text, _ = strings.Cut(asked, "\n")
	return question, text
}

var questionLink = lazyre.New(`\[([^\]]+)\]\([^)]*\)`)

// plainQuestion is a question's words on one line, without its links'
// addresses and marks, as the apps read an ask's title.
func plainQuestion(text string) string {
	text = questionLink.ReplaceAllString(text, "$1")
	return strings.Join(strings.Fields(strings.NewReplacer("**", "", "`", "").Replace(text)), " ")
}

// questionQuoted is the quote over an answer: the question's words, one line.
func questionQuoted(messageID, question string) *work.ConversationReplyTo {
	return CleanReplyTo(&work.ConversationReplyTo{MessageID: messageID, From: "brain", Words: plainQuestion(question)})
}

// askQuoted is the quote over an ask's answer. Its tap goes to the card that
// was answered (askedIn), else to the newest reply that asks it.
func askQuoted(askID, question, askedIn string, ask asks.Ask) *work.ConversationReplyTo {
	messageID := "ask:" + askID
	if askedIn != "" {
		messageID = askedIn
	} else if len(ask.Places) > 0 {
		messageID = ask.Places[len(ask.Places)-1].MessageID
	}
	to := questionQuoted(messageID, question)
	if to != nil {
		to.AskID = askID
	}
	return to
}

// changeAnswer keeps an answer the person gave again, edited and sent quoting
// its ask, so the ask's card says what they say now. An ask asked again in
// other words since is another question and keeps its own.
func (s *Service) changeAnswer(admission BrainInputAdmission) {
	to := admission.ReplyTo
	if s.store.asks == nil || to == nil || to.AskID == "" || admission.AskID != "" || admission.Emoji || strings.TrimSpace(admission.PersonText) == "" {
		return
	}
	ask, err := s.store.asks.Get(to.AskID)
	if err != nil || ask.State != asks.Answered || !strings.HasPrefix(plainQuestion(ask.Question), strings.TrimSuffix(plainQuestion(to.Words), "…")) {
		return
	}
	if err := s.store.asks.Change(ask.ID, admission.PersonText, s.nowUTC()); err != nil {
		logger.Warn("could not keep the changed answer to an ask", applog.Err(err))
		return
	}
	s.store.broadcastWorkChange("")
}

// showAnswers gives each answer among ids its own words and the question over
// them. shown holds what is already known of the messages about a Work or an
// ask; works is every Work by id. A reply the person made to a piece of the
// thread keeps its own quote.
func (s *Store) showAnswers(shown map[string]workInputShown, ids map[string]bool, admissions []BrainInputAdmission, works map[string]Work) {
	book := map[string]asks.Ask{}
	if s.asks != nil && slices.ContainsFunc(admissions, func(a BrainInputAdmission) bool { return ids[a.RequestID] && (a.AskID != "" || a.ReplyTo != nil) }) {
		for _, ask := range s.asks.All() {
			book[ask.ID] = ask
		}
	}
	for _, admission := range admissions {
		receipt := admission.RequestID
		if !ids[receipt] || admission.Emoji {
			continue
		}
		about, known := shown[receipt]
		if admission.AskID != "" {
			question, answer, ok := askAnswered(admission.DisplayBody, admission.AskID)
			if !ok {
				continue
			}
			about.text = answer
			about.reply = askQuoted(admission.AskID, question, admission.AskedIn, book[admission.AskID])
		} else {
			// The head's id, unless the admission names the Work: a title may hold "(work …)" too.
			workID := workRepliedOn(admission.DisplayBody)
			if workID != "" && admission.WorkID != "" {
				workID = admission.WorkID
			}
			if _, exists := works[workID]; workID == "" || !known && !exists {
				// Words that only look like the framing are the person's own.
				continue
			}
			question, text := workFramed(admission.DisplayBody, about.text)
			if !known {
				about = workInputShown{workID: workID, title: workDisplayTitle(works[workID]), text: text}
			}
			if question != "" && about.reply == nil {
				about.reply = questionQuoted(workQuestionID+workID, question)
			}
		}
		shown[receipt] = about
	}
	// Whose question it is: the Work an ask belongs to, as its card says.
	for receipt, about := range shown {
		if about.reply == nil || about.reply.AskID == "" {
			continue
		}
		if item, ok := works[book[about.reply.AskID].WorkID]; ok {
			to := *about.reply
			to.WorkID, to.Title = item.ID, workDisplayTitle(item)
			about.reply = &to
			shown[receipt] = about
		}
	}
}
