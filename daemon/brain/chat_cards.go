package brain

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/lifecycle"
)

// A Work's card in Brain's chat is news to the person, not a log of
// hand-overs (owner 12-29: a night of Workers' turns, settled without a word,
// filled the screen with cards). A Work has one card in its chat, or none, and
// it stands where the Work last was news:
//   - in a turn Brain was handed the Work's event in and said something about
//     the Work that the chat keeps (aside.go), right after those words, or in
//     which the person wrote about the Work. Words that open with the Work's
//     link carry its card themselves;
//   - where the Work was completed or cancelled;
//   - where it asked the person something.
//
// A result Brain was never handed, or settled without a word, moves nothing:
// it is in the stored chat and on the Work's page. A turn counts once it is
// over, so a card comes with what makes it news, and what made it news stays
// true: it moves on to newer news, and is never drawn and then taken away.
//
// All of it is read from the records, for old turns as for new ones. The
// stored card is the Work's newest result, which Find, the unread mark and
// everyone but the chat read; where the news is an older result, the card says
// that one, from its event. What the records do not tell (a Work that is gone
// or that has no page, a result from before turns were recorded) stays.

// chatView is a thread as its chat has it: the stored rows, each Work's card
// at its place, the others aside. It holds for the tables it was read from.
type chatView struct {
	of     *timelineThreadView
	turns  []TurnRecord
	events []WorkEvent
	works  []Work
	// resting are the Works whose events and Turns are not in those.
	resting *restingWorks
	cards   []placedCard
	view    *timelineThreadView
}

// placedCard is a stored card, by its row, as the chat has it; -1 is one read
// from an older result's event.
type placedCard struct {
	row   int
	aside bool
	at    time.Time
	id    string
}

// chatViewLocked is the thread's view for an app.
func (s *Store) chatViewLocked(threadID string) (*timelineThreadView, error) {
	stored, err := s.timelineThreadViewLocked(threadID)
	if err != nil {
		return nil, err
	}
	now := &s.presentation
	if last := s.chatViews[threadID]; last != nil && last.of == stored &&
		sameTable(last.turns, now.BrainTurns) && sameTable(last.events, now.BrainWorkEvents) && sameTable(last.works, now.BrainWork) && last.resting == now.resting {
		return last.view, nil
	}
	places, err := s.chatPlacesLocked()
	if err != nil {
		return nil, err
	}
	next := &chatView{of: stored, turns: now.BrainTurns, events: now.BrainWorkEvents, works: now.BrainWork, resting: now.resting}
	var older []TimelineItem
	next.cards, older = places.placeCards(stored)
	// Most events move no card: the thread, thousands of rows, is copied only
	// when one does.
	if last := s.chatViews[threadID]; last != nil && last.of == stored && slices.Equal(last.cards, next.cards) {
		next.view = last.view
	} else {
		next.view = withCards(stored, next.cards, older)
	}
	if s.chatViews == nil || s.chatViews[threadID] == nil && len(s.chatViews) >= 4 {
		s.chatViews = map[string]*chatView{}
	}
	s.chatViews[threadID] = next
	return next.view, nil
}

// cardFacts is what the records say of a Work with a card in the chat.
type cardFacts struct {
	work   *Work
	thread string
	// cards are its rows in the thread, results when its results came back, and
	// events those of them in memory.
	cards   []int
	results []time.Time
	events  []int
	// closed is when it was closed, wrote when the person wrote about it, and
	// answered when that answered what it asked.
	closed, wrote, answered []time.Time
}

// placeCards is where each card of the thread stands, and the cards of older
// results, whose rows the thread does not have.
func (p *chatPlaces) placeCards(stored *timelineThreadView) (cards []placedCard, older []TimelineItem) {
	facts := map[string]*cardFacts{}
	for index := range stored.rows {
		row := &stored.rows[index]
		if row.Kind != timelineKindWorkCard {
			continue
		}
		about, known := facts[row.WorkID]
		if !known {
			if item := p.opened(row.WorkID); item != nil {
				about = &cardFacts{work: item, thread: row.ThreadID}
			}
			facts[row.WorkID] = about
		}
		if about != nil {
			about.cards = append(about.cards, index)
		}
	}
	p.readCardFacts(facts)
	rows := stored.rows
	for _, about := range facts {
		if about == nil {
			continue
		}
		newest := slices.MaxFunc(about.cards, func(a, b int) int { return rows[a].CreatedAt.Compare(rows[b].CreatedAt) })
		news, has := p.newsOf(about)
		if came := rows[newest].CreatedAt; !has && (len(p.known.list) == 0 || came.Before(p.known.list[0].start)) {
			news, has = cardNews{at: came, until: came}, true
		}
		has = has && !news.headed
		shown := -1
		for _, index := range about.cards {
			if has && !rows[index].CreatedAt.After(news.until) && (shown < 0 || rows[index].CreatedAt.After(rows[shown].CreatedAt)) {
				shown = index
			}
		}
		for _, index := range about.cards {
			card := placedCard{row: index, aside: index != shown, at: rows[index].CreatedAt}
			if index == shown {
				card.at = news.at
			}
			cards = append(cards, card)
		}
		if !has || shown >= 0 {
			continue
		}
		if card, ok := p.resultCard(about, news.until); ok && !stored.ids[card.ID] {
			card.ThreadID, card.CreatedAt = about.thread, news.at
			cards = append(cards, placedCard{row: -1, at: news.at, id: card.ID})
			older = append(older, card)
		}
	}
	slices.SortFunc(cards, func(a, b placedCard) int { return cmp.Or(cmp.Compare(a.row, b.row), strings.Compare(a.id, b.id)) })
	return cards, older
}

func withCards(stored *timelineThreadView, cards []placedCard, older []TimelineItem) *timelineThreadView {
	view := &timelineThreadView{rows: append(slices.Clone(stored.rows), older...), ids: stored.ids}
	for _, card := range cards {
		if card.row >= 0 {
			view.rows[card.row].Aside, view.rows[card.row].CreatedAt = card.aside, card.at
		}
	}
	if len(older) > 0 {
		view.ids = maps.Clone(stored.ids)
		for index := range older {
			view.ids[older[index].ID] = true
		}
	}
	return view
}

func (p *chatPlaces) readCardFacts(facts map[string]*cardFacts) {
	p.s.presentation.eachEvent(func(workID string, mark eventMark) {
		about := facts[workID]
		if about == nil {
			return
		}
		if mark.says&saysClosed != 0 {
			about.closed = append(about.closed, mark.at)
		}
		if mark.says&saysWrote != 0 {
			about.wrote = append(about.wrote, mark.at)
		}
		if mark.says&saysAnswered != 0 {
			about.answered = append(about.answered, mark.at)
		}
		if mark.says&saysResult != 0 {
			about.results = append(about.results, mark.at)
		}
		if mark.settled != nil {
			about.closed = append(about.closed, *mark.settled)
		}
	})
	for index := range p.s.presentation.BrainWorkEvents {
		event := &p.s.presentation.BrainWorkEvents[index]
		if about := facts[event.WorkID]; about != nil && isWorkResultRow(event.Kind) {
			about.events = append(about.events, index)
		}
	}
	if p.s.fsm == nil {
		return
	}
	for id, about := range facts {
		if about == nil || about.work.Status != WorkDone && about.work.Status != WorkCancelled {
			continue
		}
		if at := p.s.fsm.ClosedAt(lifecycle.WorkID(id)); !at.IsZero() {
			about.closed = append(about.closed, at)
		}
	}
}

// cardNews is where a Work was news: at is its card's place, until when the
// result the card says had come back. headed: Brain's words there open the
// Work's part with its link, which the chat draws as the Work's card, with its
// name and where it stands now (reply_parts.go). A second one would say it
// twice.
type cardNews struct {
	at, until time.Time
	headed    bool
}

// newsOf is where the Work last was news.
func (p *chatPlaces) newsOf(about *cardFacts) (news cardNews, ok bool) {
	take := func(next cardNews) {
		if !ok || next.at.After(news.at) {
			news, ok = next, true
		}
	}
	turns := p.known.byWork[about.work.ID]
	for index := len(turns) - 1; index >= 0 && !ok; index-- {
		if next, spoke := p.spokeOf(about, turns[index]); spoke {
			take(next)
		}
	}
	// In a turn, the card stands where the turn's own would.
	mark := func(when time.Time) {
		of := p.turnAt(when)
		if of < 0 {
			take(cardNews{at: when, until: when})
			return
		}
		if end, over := p.over(of); over {
			next, said := p.lastWords(about, of)
			if !said {
				next.at = end.Add(time.Millisecond)
			}
			next.until = when
			take(next)
		}
	}
	told, headed := news.until, news.headed
	for _, when := range about.closed {
		// Closed with nothing new since words that head it: the card on those
		// words says so.
		if headed && !p.resultSince(about, told, when) {
			continue
		}
		mark(when)
	}
	if about.work.QuestionAt != nil {
		mark(*about.work.QuestionAt)
		return news, ok
	}
	for _, when := range about.answered {
		// Before 0.5.31 an answer took QuestionAt away: it was asked in the turn
		// before the answer.
		for index := len(turns) - 1; index >= 0; index-- {
			if start := p.known.list[turns[index]].start; !start.After(when) {
				mark(start)
				break
			}
		}
	}
	return news, ok
}

func (p *chatPlaces) resultSince(about *cardFacts, since, until time.Time) bool {
	return slices.ContainsFunc(about.results, func(at time.Time) bool { return at.After(since) && !at.After(until) })
}

// over says whether the turn is, and when it was at the latest: an end that
// was never stored is the next turn's start.
func (p *chatPlaces) over(of int) (time.Time, bool) {
	if end := p.known.list[of].end; !end.IsZero() {
		return end, true
	}
	if of+1 < len(p.known.list) {
		return p.known.list[of+1].start, true
	}
	return time.Time{}, false
}

// spokeOf says whether the turn made the Work news by what was written in it,
// and where.
func (p *chatPlaces) spokeOf(about *cardFacts, of int) (cardNews, bool) {
	end, over := p.over(of)
	if !over {
		return cardNews{}, false
	}
	start := p.known.list[of].start
	if news, said := p.lastWords(about, of); said {
		news.until = start
		return news, true
	}
	wrote := slices.ContainsFunc(about.wrote, func(at time.Time) bool { return !at.Before(start) && !at.After(end) })
	return cardNews{at: end.Add(time.Millisecond), until: start}, wrote
}

// lastWords is the place right after Brain's last words about the Work in the
// turn that the chat keeps: words that link it, or the reply a turn of its own
// ended with. A note between two steps that names no Work is about none, and
// so is a reply to what the person wrote meanwhile.
func (p *chatPlaces) lastWords(about *cardFacts, of int) (news cardNews, said bool) {
	end, _ := p.over(of)
	turn := p.known.list[of]
	own := turn.workID == about.work.ID && !turn.end.IsZero() && !p.personWrote(turn.start, turn.end)
	ids := map[string]bool{about.work.ID: true}
	p.messages(of, func(item *TimelineItem) bool {
		if item.CreatedAt.After(end) {
			return false
		}
		if _, ours := replyFor(item.Body, ids, own && !item.CreatedAt.Before(turn.end), nil); ours && !p.leaves(item, of) {
			said = true
			news.at = item.CreatedAt.Add(time.Millisecond)
			news.headed = strings.TrimSpace(item.ThreadID) == about.thread && slices.ContainsFunc(cutReply(item.Body).headings, func(heading replyHeading) bool {
				return linksWork(heading.workID, about.work.ID)
			})
		}
		return true
	})
	return news, said
}

// resultCard is the Work's card as it was when its newest result by then had
// come back.
func (p *chatPlaces) resultCard(about *cardFacts, until time.Time) (TimelineItem, bool) {
	event, ok := p.resultEvent(about, until)
	if !ok {
		return TimelineItem{}, false
	}
	item := *about.work
	item.Review = nil // of the newest result
	return workCardTimelineItem(item, event, false), true
}

// restingCards are the results of resting Works that cards say, so that the
// chat reads each from the database once. They hold while the same Works rest.
type restingCards struct {
	resting *restingWorks
	events  map[restingCard]WorkEvent
}

type restingCard struct {
	workID string
	until  time.Time
}

func (p *chatPlaces) resultEvent(about *cardFacts, until time.Time) (WorkEvent, bool) {
	resting := p.s.presentation.resting
	rests := resting.of(about.work.ID) != nil
	if rests {
		if p.s.restingCards.resting != resting {
			p.s.restingCards = restingCards{resting: resting, events: map[restingCard]WorkEvent{}}
		}
		if event, known := p.s.restingCards.events[restingCard{about.work.ID, until}]; known {
			return event, event.ID != ""
		}
	}
	own := presentationDatabase{}
	for _, index := range about.events {
		if event := &p.s.presentation.BrainWorkEvents[index]; !event.CreatedAt.After(until) {
			own.BrainWorkEvents = append(own.BrainWorkEvents, *event)
		}
	}
	if rests {
		image, err := p.s.workImageLocked(about.work.ID)
		if err != nil {
			logger.Warn("could not read a Work's results for its card", applog.Work(about.work.ID), applog.Err(err))
			return WorkEvent{}, false
		}
		own.BrainWorkEvents = slices.DeleteFunc(image.BrainWorkEvents, func(event WorkEvent) bool {
			return !isWorkResultRow(event.Kind) || event.CreatedAt.After(until)
		})
	}
	// Of one result's events the review's own is last: the card has its id.
	slices.SortStableFunc(own.BrainWorkEvents, func(a, b WorkEvent) int {
		if order := a.CreatedAt.Compare(b.CreatedAt); order != 0 {
			return order
		}
		if strings.HasPrefix(a.Kind, "turn_") != strings.HasPrefix(b.Kind, "turn_") {
			if strings.HasPrefix(a.Kind, "turn_") {
				return 1
			}
			return -1
		}
		return 0
	})
	var found WorkEvent
	for index := len(own.BrainWorkEvents) - 1; index >= 0; index-- {
		if event := cardEventForCanonicalReview(own, own.BrainWorkEvents[index]); isProjectedWorkResultEvent(event.Kind) {
			found = event
			break
		}
	}
	if rests {
		p.s.restingCards.events[restingCard{about.work.ID, until}] = found
	}
	return found, found.ID != ""
}
