package brain

import (
	"regexp"
	"slices"
	"strings"

	"github.com/daoleno/mewla/daemon/asks"
)

// What the person answers, or puts an emoji on, is one piece of a message
// (owner 12-28). Brain hears which asks stand in that piece and where each is,
// never one of another piece, or one its Work asks elsewhere. What the answer
// means is Brain's to judge.

var (
	pieceCode = regexp.MustCompile("(?s)```.*?(?:```|$)|`[^`\n]*`")
	pieceLink = regexp.MustCompile(`\]\([^)]*\)|https?://\S+`)
	pieceMark = strings.NewReplacer("*", "", "_", "", "`", "")
	asksMark  = regexp.MustCompile(`？|[?؟](?:[\s*_"'”’)\]」』]|$)`)
)

// pieceLine is text on one line without its marks, as the words are compared.
func pieceLine(text string) string {
	return strings.Join(strings.Fields(pieceMark.Replace(text)), " ")
}

// askingLine is the same without what is no sentence: code and addresses.
func askingLine(text string) string {
	return pieceLine(pieceLink.ReplaceAllString(pieceCode.ReplaceAllString(text, " "), " "))
}

// asksInPiece is the ids of the asks written in a piece, in the order they
// stand in it, and whether its other words ask something too.
func (s *Service) asksInPiece(messageID, workID, text string) (ids []string, others bool) {
	type found struct {
		id string
		at int
	}
	line, rest := pieceLine(text), askingLine(text)
	var here []found
	take := func(id, question string) {
		question = strings.TrimSpace(question)
		at := strings.Index(line, pieceLine(question))
		if question == "" || pieceLine(question) == "" || at < 0 {
			return
		}
		here = append(here, found{id, at})
		// Its place is kept, so the others stand where they stood.
		blank := func(in, words string) string {
			if words == "" {
				return in
			}
			return strings.Replace(in, words, strings.Repeat("\x00", len(words)), 1)
		}
		line, rest = blank(line, pieceLine(question)), blank(rest, askingLine(question))
	}
	if s.store.asks != nil {
		written := s.store.asks.All()
		// A question that holds another is looked for first.
		slices.SortStableFunc(written, func(a, b asks.Ask) int { return len(b.Question) - len(a.Question) })
		for _, ask := range written {
			if slices.ContainsFunc(ask.Places, func(place asks.Place) bool { return place.MessageID == messageID }) {
				take(ask.ID, ask.Question)
			}
		}
	}
	if workID != "" {
		if about, err := s.store.Work(workID); err == nil && about.Status != WorkDone && about.Status != WorkCancelled {
			take(workAskID(about.ID), about.Question)
		}
	}
	slices.SortFunc(here, func(a, b found) int { return a.at - b.at })
	for _, one := range here {
		ids = append(ids, one.id)
	}
	return ids, asksMark.MatchString(rest)
}

// askStands is where an ask is now, as Brain reads it beside the ask's id.
func (s *Service) askStands(id, workID string) (words string, open bool) {
	if s.store.asks != nil {
		if ask, err := s.store.asks.Get(id); err == nil {
			said := ""
			if answer := pieceLine(ask.Answer); answer != "" {
				said = ": \"" + answer + "\""
			}
			switch ask.State {
			case asks.Open:
				return "still open", true
			case asks.Dismissed:
				return "they set it aside", false
			case asks.Answered:
				return "already answered" + said, false
			}
			return "already settled" + said, false
		}
	}
	if workID != "" {
		if about, err := s.store.Work(workID); err == nil && workAskID(about.ID) == id && about.Status != WorkDone && about.Status != WorkCancelled && strings.TrimSpace(about.Question) != "" {
			return "still open", true
		}
	}
	return "closed", false
}

// asksMarks names a piece's asks after its words: " (ask a2, still open)".
func (s *Service) asksMarks(ids []string, workID string) string {
	if len(ids) == 0 {
		return ""
	}
	marks := make([]string, 0, len(ids))
	for _, id := range ids {
		stands, _ := s.askStands(id, workID)
		marks = append(marks, "ask "+id+", "+stands)
	}
	return " (" + strings.Join(marks, "; ") + ")"
}

// pieceSaidHead and pieceSaidTail bound, in runes, how much of a long piece
// Brain is given again: how it opens, and its end, where a question stands.
const (
	pieceSaidHead = 200
	pieceSaidTail = 400
)

// pieceSaid is the piece in Brain's own words on one line; words when the app
// sent no more than those.
func pieceSaid(text, words string) string {
	said := []rune(strings.Join(strings.Fields(text), " "))
	if len(said) == 0 {
		return words
	}
	if len(said) <= pieceSaidHead+pieceSaidTail {
		return string(said)
	}
	return strings.TrimSpace(string(said[:pieceSaidHead])) + " … " + strings.TrimSpace(string(said[len(said)-pieceSaidTail:]))
}
