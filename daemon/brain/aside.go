package brain

import (
	"cmp"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/work"
)

// Where a Worker stands is not a message to the person (owner 12-28): the
// state line under Brain's name says how much runs, and the Work's page has
// the words. Brain's chat leaves those rows out.
//
// Only what an app draws changes. The stored rows, their text and order, and
// everything Brain is handed stay as they were, so whoever reads the chat to
// learn something (asks, news, acceptance, settling, memory) reads what it
// always read. An app from before draws every row.
//
// Brain says which of its messages is progress, by the line it ends with
// (asks.Progress); nothing is judged from the words. One decision covers the
// whole turn a Work's event opened: its last message says it. In doubt a row
// stays: one that asks, shows, links or names a file, a turn the person wrote
// in, a Work the person cannot open, a turn whose bounds are not known.

// hostTurns are the turns Brain was handed a Work's event in, oldest first.
// They hold for as long as the turn table is the committed one.
type hostTurns struct {
	valid bool
	turns []TurnRecord
	list  []hostTurn
}

type hostTurn struct {
	workID string
	start  time.Time
	// end is zero while the turn runs, or when how it ended is not known.
	end time.Time
}

func (s *Store) hostTurnsLocked() []hostTurn {
	turns := s.presentation.BrainTurns
	if s.hostTurns.valid && sameTable(s.hostTurns.turns, turns) {
		return s.hostTurns.list
	}
	list := []hostTurn{}
	for _, turn := range turns {
		if !turn.HostHandling || turn.AcceptedAt.IsZero() {
			continue
		}
		next := hostTurn{workID: turn.WorkID, start: turn.AcceptedAt}
		if turn.SettledAt != nil {
			next.end = *turn.SettledAt
		}
		list = append(list, next)
	}
	slices.SortStableFunc(list, func(a, b hostTurn) int { return cmp.Or(a.start.Compare(b.start), a.end.Compare(b.end)) })
	s.hostTurns = hostTurns{valid: true, turns: turns, list: list}
	return list
}

// WithProgressMarks takes the progress line out of an overlay's messages, for
// a conversation that keeps its other closing lines (server's
// brainOverlayEvents): apps know that one only as Nothing.
func WithProgressMarks(events []work.CodexConversationEvent) []work.CodexConversationEvent {
	var out []work.CodexConversationEvent
	for index, event := range events {
		if event.Kind != timelineKindAssistantMessage || !asks.IsProgress(event.Body) {
			continue
		}
		if out == nil {
			out = slices.Clone(events)
		}
		out[index].Progress = true
		if out[index].Body = asks.Shown(event.Body, event.Partial); strings.TrimSpace(out[index].Body) == "" {
			out[index].Body = asks.Nothing
		}
	}
	if out == nil {
		return events
	}
	return out
}

// asideTurn is one of those turns' rows in the chat, up to the person's next
// message: what follows it is theirs.
type asideTurn struct {
	turn hostTurn
	// rows index the messages and steps; last is the last message, -1 without.
	rows []int
	last int
	cut  bool
}

// AnnotateAside marks the rows Brain's chat leaves out. events are in the
// chat's order, with their Work results annotated. running says Brain is at
// work now; the answer is whether that is on a Work's event alone, so that the
// chat does not say Working for it. Its rows wait aside until the turn ends,
// so none is drawn and then taken away.
func (s *Service) AnnotateAside(events []work.CodexConversationEvent, running bool) bool {
	if s == nil || s.store == nil {
		return false
	}
	return s.store.annotateAside(events, running)
}

func (s *Store) annotateAside(events []work.CodexConversationEvent, running bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	turns := s.hostTurnsLocked()
	works := s.presentation.BrainWork
	opens := map[string]*Work{}
	// The Work the person can open: its page has what the chat leaves out.
	workOf := func(id string) *Work {
		item, known := opens[id]
		if !known {
			if at := workIndex(works, id); at >= 0 && !s.programWork(works[at]) {
				item = &works[at]
			}
			opens[id] = item
		}
		return item
	}

	var seen []*asideTurn
	byTurn := map[int]*asideTurn{}
	for index := range events {
		event := &events[index]
		if event.Source == workResultConversationSource {
			event.Aside = midwayResult(event, workOf(event.WorkID))
			continue
		}
		at, ok := exactProviderEventTimestamp(*event)
		if !ok {
			continue
		}
		// The newest turn that began by then, if it still ran.
		of := sort.Search(len(turns), func(i int) bool { return turns[i].start.After(at) }) - 1
		if of < 0 {
			continue
		}
		turn := turns[of]
		newest := of == len(turns)-1
		if turn.end.IsZero() && !newest || !turn.end.IsZero() && at.After(turn.end) {
			continue
		}
		part := byTurn[of]
		if part == nil {
			part = &asideTurn{turn: turn, last: -1}
			byTurn[of] = part
			seen = append(seen, part)
		}
		switch {
		case event.Kind == timelineKindUserMessage:
			part.cut = part.cut || event.Origin != work.ConversationOriginProvider && !work.IsDirectWorkEventPresentationInput(event.Body)
		case part.cut:
		case event.Kind == timelineKindAssistantMessage || event.Kind == timelineKindUpdate:
			if event.Body != asks.Nothing {
				part.last = len(part.rows)
			}
			part.rows = append(part.rows, index)
		case stepOfBrain(*event):
			part.rows = append(part.rows, index)
		}
	}

	onEvent := false
	if running && len(turns) > 0 {
		newest := turns[len(turns)-1]
		part := byTurn[len(turns)-1]
		onEvent = newest.end.IsZero() && workOf(newest.workID) != nil && (part == nil || !part.cut)
	}
	for _, part := range seen {
		if workOf(part.turn.workID) == nil {
			continue
		}
		waits := onEvent && part.turn == turns[len(turns)-1]
		quiet := part.last < 0
		progress := !quiet && onlyProgress(events[part.rows[part.last]])
		for _, index := range part.rows {
			event := &events[index]
			switch {
			case staysInChat(*event):
			case waits || quiet || progress, onlyProgress(*event):
				event.Aside = true
			}
		}
	}
	return onEvent
}

// midwayResult says whether a Worker's result is one its Work went on from: a
// finished Work keeps its last one in the chat, and what did not simply come
// back done stays too.
func midwayResult(event *work.CodexConversationEvent, item *Work) bool {
	if item == nil || event.Status != "session.done" {
		return false
	}
	switch event.WorkAttention {
	case "", "none", "done":
	default:
		return false
	}
	return item.Status != WorkDone || !event.WorkResultCurrent
}

// stepOfBrain is a tool call or a thought between Brain's words; any other row
// (a question, a plan, a card, a notice, a failure) is the person's to see.
func stepOfBrain(event work.CodexConversationEvent) bool {
	switch event.Kind {
	case "tool", "tool_call", "tool_result", "command", "patch", "web_search", "reasoning", "commentary":
		return event.Choice == nil
	}
	return false
}

func onlyProgress(event work.CodexConversationEvent) bool {
	return event.Progress && !staysInChat(event)
}

// shownInText is what a message shows or hands over: a block Mewla draws, a
// picture, a link, a file's path.
var shownInText = regexp.MustCompile("(?m)^ {0,3}(?:```+|~~~+)[ \\t]*mewla|\\]\\(|[A-Za-z][A-Za-z0-9+.-]*://|(?:^|[\\s\"'`(\uff08\uff1a:])(?:~/|/[\\w.-]+/|[A-Za-z]:\\\\)[\\w.-]")

func staysInChat(event work.CodexConversationEvent) bool {
	if event.Kind != timelineKindAssistantMessage && event.Kind != timelineKindUpdate {
		return false
	}
	return event.ProviderError != nil || shownInText.MatchString(event.Body)
}
