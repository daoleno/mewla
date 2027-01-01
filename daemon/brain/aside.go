package brain

import (
	"cmp"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/work"
)

// Where a Worker stands is not a message to the person (owner 12-28): the
// state line under Brain's name says how much runs, and the Work's page has
// the words. Brain's chat leaves those messages out.
//
// Only what an app draws changes. The stored rows, their text and order, and
// everything Brain is handed stay as they were, so whoever reads the chat to
// learn something (asks, news, acceptance, settling, memory) reads what it
// always read. An app from before draws every row.
//
// Brain says which of its messages is progress, by the line it ends with
// (asks.Progress); nothing is judged from the words, and no message leaves
// for another's mark. Its tool steps go with its messages: they leave when
// every message of their turn does.
//
// The line alone does not take a message away. It leaves only when all of
// this holds, and in doubt it stays:
//   - it asks, shows, links and names no file (a link to a Work, which Brain
//     opens such a message with, delivers nothing);
//   - it was written in a turn a Work's event opened, whose end is recorded,
//     and the person wrote nothing in that turn (until its end is stored its
//     rows wait, see wait);
//   - the Work went on from it (wentOn): a turn a Work was closed in, or that
//     read of a failure, or that left its Work with no Worker on it, stays;
//   - the Work's page is one the person can open, and lists it, and so does
//     the page of every Work it links (listed).
//
// All of it is read from the stored chat and the records, never from the rows
// an app is sent, so a row has one place on every device and page
// (chatPlaces).

// hostTurns are the turns Brain was handed a Work's event in, oldest first,
// and what was recorded around them. They hold for as long as the turn and
// event tables are the committed ones.
type hostTurns struct {
	valid   bool
	turns   []TurnRecord
	events  []WorkEvent
	resting *restingWorks
	list    []hostTurn
	// byWork are a Work's turns in list, oldest first.
	byWork map[string][]int
	// closed is when any Work was closed, oldest first; failed is when a
	// Work's own Worker failed; on is when Workers were on a Work.
	closed []time.Time
	failed map[string][]time.Time
	on     map[string][]span
}

type hostTurn struct {
	workID string
	// since is when the turn before it on the same Work began.
	since time.Time
	start time.Time
	// end is zero while the turn runs, or when how it ended is not known.
	end time.Time
}

// span is a stretch of time; a zero end is not reached yet.
type span struct{ start, end time.Time }

func (s *Store) hostTurnsLocked() *hostTurns {
	image := &s.presentation
	if known := &s.hostTurns; known.valid && sameTable(known.turns, image.BrainTurns) && sameTable(known.events, image.BrainWorkEvents) && known.resting == image.resting {
		return known
	}
	next := hostTurns{valid: true, turns: image.BrainTurns, events: image.BrainWorkEvents, resting: image.resting,
		byWork: map[string][]int{}, failed: map[string][]time.Time{}, on: map[string][]span{}}
	type session struct{ id, workID string }
	ended := map[session][]time.Time{}
	image.eachEvent(func(workID string, mark eventMark) {
		if mark.says&saysClosed != 0 {
			next.closed = append(next.closed, mark.at)
		}
		if mark.says&saysFailed != 0 {
			next.failed[workID] = append(next.failed[workID], mark.at)
		}
		if mark.says&saysEnded != 0 {
			ended[session{mark.session, workID}] = append(ended[session{mark.session, workID}], mark.at)
		}
	})
	slices.SortFunc(next.closed, time.Time.Compare)
	bySession := map[string][]turnMark{}
	var hosted []turnMark
	image.eachTurn(func(turn turnMark) {
		switch {
		case turn.AcceptedAt.IsZero():
		case turn.HostHandling:
			hosted = append(hosted, turn)
		default:
			bySession[turn.SessionID] = append(bySession[turn.SessionID], turn)
		}
	})
	slices.SortFunc(hosted, func(a, b turnMark) int {
		return cmp.Or(a.AcceptedAt.Compare(b.AcceptedAt), settledTime(a).Compare(settledTime(b)),
			strings.Compare(a.SessionID, b.SessionID), strings.Compare(a.TurnID, b.TurnID))
	})
	next.list = make([]hostTurn, 0, len(hosted))
	for _, turn := range hosted {
		next.list = append(next.list, hostTurn{workID: turn.WorkID, start: turn.AcceptedAt, end: settledTime(turn)})
	}
	before := map[string]time.Time{}
	for index := range next.list {
		one := &next.list[index]
		one.since, before[one.workID] = before[one.workID], one.start
		next.byWork[one.workID] = append(next.byWork[one.workID], index)
	}
	for id, list := range bySession {
		slices.SortFunc(list, func(a, b turnMark) int {
			return cmp.Or(a.AcceptedAt.Compare(b.AcceptedAt), strings.Compare(a.TurnID, b.TurnID))
		})
		for index, turn := range list {
			// The first of these ends it. A Worker's turn is often not settled, or
			// settled late: its report counts then, so that what is known now does
			// not change once it is.
			on := span{start: turn.AcceptedAt}
			ends := func(at time.Time) {
				if !at.Before(on.start) && (on.end.IsZero() || at.Before(on.end)) {
					on.end = at
				}
			}
			if turn.SettledAt != nil {
				ends(*turn.SettledAt)
			}
			if index+1 < len(list) {
				ends(list[index+1].AcceptedAt)
			}
			for _, at := range ended[session{id, turn.WorkID}] {
				ends(at)
			}
			next.on[turn.WorkID] = append(next.on[turn.WorkID], on)
		}
	}
	s.hostTurns = next
	return &s.hostTurns
}

// settledTime is when a Turn settled, zero when it has not.
func settledTime(turn turnMark) time.Time {
	if turn.SettledAt == nil {
		return time.Time{}
	}
	return *turn.SettledAt
}

// wentOn says whether the Work simply went on from this turn: no Work was
// closed in it, the news was no failure, and at its end a Worker was on the
// Work. It looks at nothing later, so a row in the chat does not leave it.
func (h *hostTurns) wentOn(turn hostTurn) bool {
	within := func(at, start time.Time) bool {
		return !at.Before(start) && (turn.end.IsZero() || !at.After(turn.end))
	}
	if next := sort.Search(len(h.closed), func(i int) bool { return !h.closed[i].Before(turn.start) }); next < len(h.closed) && within(h.closed[next], turn.start) {
		return false
	}
	if slices.ContainsFunc(h.failed[turn.workID], func(at time.Time) bool { return within(at, turn.since) }) {
		return false
	}
	return slices.ContainsFunc(h.on[turn.workID], func(on span) bool {
		return within(on.start, time.Time{}) && (on.end.IsZero() || !turn.end.IsZero() && on.end.After(turn.end))
	})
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

// chatSaid is when who wrote in the chat, over the whole stored timeline. It
// goes with the timeline cache it was read from.
type chatSaid struct {
	// person is when the person wrote, oldest first.
	person []time.Time
	// brain are the positions of Brain's messages, oldest first.
	brain []int
}

func (s *Store) chatSaidLocked() (*chatSaid, error) {
	if err := s.loadTimelineCacheLocked(); err != nil {
		return nil, err
	}
	if said := s.timelineCache.said; said != nil {
		return said, nil
	}
	said := &chatSaid{}
	items := s.timelineCache.items
	for index := range items {
		item := &items[index]
		switch {
		case item.Kind == timelineKindAssistantMessage:
			said.brain = append(said.brain, index)
		case item.Kind == timelineKindUserMessage && item.Origin != TimelineOriginProvider && !work.IsDirectWorkEventPresentationInput(item.Body):
			said.person = append(said.person, item.CreatedAt)
		}
	}
	slices.SortFunc(said.person, time.Time.Compare)
	slices.SortStableFunc(said.brain, func(a, b int) int { return items[a].CreatedAt.Compare(items[b].CreatedAt) })
	s.timelineCache.said = said
	return said, nil
}

// chatPlaces says where the chat's rows are: in the chat, or only on their
// Work's page. It holds under s.mu.
type chatPlaces struct {
	s     *Store
	known *hostTurns
	said  *chatSaid
	// opens are the Works the person can open, by id; nil for one they cannot.
	opens map[string]*Work
	// goes says, per turn, whether its marked messages may leave.
	goes map[int]bool
	// waiting is the turn whose rows wait for its end; -1 without.
	waiting int
}

func (s *Store) chatPlacesLocked() (*chatPlaces, error) {
	said, err := s.chatSaidLocked()
	if err != nil {
		return nil, err
	}
	return &chatPlaces{s: s, known: s.hostTurnsLocked(), said: said, opens: map[string]*Work{}, goes: map[int]bool{}, waiting: -1}, nil
}

func (p *chatPlaces) opened(workID string) *Work {
	item, known := p.opens[workID]
	if !known {
		works := p.s.presentation.BrainWork
		if at := workIndex(works, workID); at >= 0 && !p.s.programWork(works[at]) {
			item = &works[at]
		}
		p.opens[workID] = item
	}
	return item
}

// turnAt is the newest turn that began by then, if it still ran; -1 without.
func (p *chatPlaces) turnAt(at time.Time) int {
	turns := p.known.list
	of := sort.Search(len(turns), func(i int) bool { return turns[i].start.After(at) }) - 1
	if of >= 0 && !turns[of].end.IsZero() && at.After(turns[of].end) {
		return -1
	}
	return of
}

// personWrote says whether the person wrote from start to end; a zero end is
// not reached yet.
func (p *chatPlaces) personWrote(start, end time.Time) bool {
	next := sort.Search(len(p.said.person), func(i int) bool { return !p.said.person[i].Before(start) })
	return next < len(p.said.person) && (end.IsZero() || !p.said.person[next].After(end))
}

// quiet says whether a turn was a Work's event alone: over, its Work one the
// person can open, and not a word of theirs in it.
func (p *chatPlaces) quiet(of int) bool {
	turn := p.known.list[of]
	return !turn.end.IsZero() && p.opened(turn.workID) != nil && !p.personWrote(turn.start, turn.end)
}

// leaves says whether a message of Brain's, written in the turn, is only on
// its Work's page.
func (p *chatPlaces) leaves(item *TimelineItem, of int) bool {
	if !item.Progress || item.Kind != timelineKindAssistantMessage || shows(item.Body, true) {
		return false
	}
	goes, known := p.goes[of]
	if !known {
		goes = p.quiet(of) && p.known.wentOn(p.known.list[of])
		p.goes[of] = goes
	}
	return goes && p.listed(item, of)
}

// listed says whether the page of the turn's Work has the message, whole, and
// so does the page of every Work it links.
func (p *chatPlaces) listed(item *TimelineItem, of int) bool {
	turn := p.known.list[of]
	pages := []*Work{p.opened(turn.workID)}
	for _, link := range mewlaWorkLink.FindAllStringSubmatch(item.Body, -1) {
		pages = append(pages, p.linked(link[1]))
	}
	for _, page := range pages {
		if page == nil {
			return false
		}
		rows := brainRowsAboutWork([]TimelineItem{*item}, []hostTurn{turn}, *page, map[string]bool{page.ID: true})
		if len(rows) != 1 || utf8.RuneCountInString(asks.Readable(rows[0].Body)) > workThreadTextLimit {
			return false
		}
	}
	return true
}

// linked is the Work a link's id names, when the person can open it.
func (p *chatPlaces) linked(id string) *Work {
	for _, item := range p.s.presentation.BrainWork {
		if linksWork(id, item.ID) {
			return p.opened(item.ID)
		}
	}
	return nil
}

// messages are the stored messages of Brain's in the turn.
func (p *chatPlaces) messages(of int, each func(item *TimelineItem) bool) {
	turn, items := p.known.list[of], p.s.timelineCache.items
	from := sort.Search(len(p.said.brain), func(i int) bool { return !items[p.said.brain[i]].CreatedAt.Before(turn.start) })
	for _, index := range p.said.brain[from:] {
		if !turn.end.IsZero() && items[index].CreatedAt.After(turn.end) || !each(&items[index]) {
			return
		}
	}
}

// stepsLeave says whether the turn's tool steps leave: the person wrote nothing
// in it and no message of it stays. A Trigger's turn, or another of a Work with
// no page, keeps its messages and, only with one, its steps.
func (p *chatPlaces) stepsLeave(of int) bool {
	if turn := p.known.list[of]; turn.end.IsZero() || p.personWrote(turn.start, turn.end) {
		return false
	}
	leave := true
	p.messages(of, func(item *TimelineItem) bool {
		leave = p.leaves(item, of)
		return leave
	})
	return leave
}

// looseStepsLeave says the same of steps in no turn Brain was handed. What it
// goes on with by itself after one (a command it had left running came back)
// is still about that turn's Work: until it says something, or the person
// writes, its steps leave. ended is when replies that are only Brain's closing
// line ended a turn, oldest first.
func (p *chatPlaces) looseStepsLeave(at time.Time, ended []time.Time) bool {
	turns := p.known.list
	of := sort.Search(len(turns), func(i int) bool { return turns[i].start.After(at) }) - 1
	if of < 0 || turns[of].end.IsZero() || p.personWrote(turns[of].end, at) {
		return false
	}
	var until time.Time
	if of+1 < len(turns) {
		until = turns[of+1].start
	}
	if next := sort.Search(len(ended), func(i int) bool { return !ended[i].Before(at) }); next < len(ended) && (until.IsZero() || ended[next].Before(until)) {
		until = ended[next]
	}
	items, brain := p.s.timelineCache.items, p.said.brain
	next := sort.Search(len(brain), func(i int) bool { return items[brain[i]].CreatedAt.After(turns[of].end) })
	return next == len(brain) || !until.IsZero() && items[brain[next]].CreatedAt.After(until)
}

// AnnotateAside marks the rows Brain's chat leaves out of its current thread.
// running says Brain is at work now; the answer is whether that is on a Work's
// event alone, so that the chat does not say Working for it. Its rows wait
// aside until the turn's end is stored, so none is drawn and then taken away.
func (s *Service) AnnotateAside(events []work.CodexConversationEvent, running bool) bool {
	if s == nil || s.store == nil {
		return false
	}
	return s.store.annotateAside(events, running)
}

// AnnotatePageAside marks the same rows in another part of the chat: a page of
// its history, an earlier thread.
func (s *Service) AnnotatePageAside(events []work.CodexConversationEvent) {
	if s != nil && s.store != nil {
		s.store.annotatePageAside(events)
	}
}

func (s *Store) annotateAside(events []work.CodexConversationEvent, running bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	places, err := s.chatPlacesLocked()
	if err != nil {
		return false
	}
	if s.brainRuns = running; running {
		s.brainRan = s.nowUTC()
	}
	places.wait()
	places.annotate(events)
	return running && places.waiting >= 0
}

func (s *Store) annotatePageAside(events []work.CodexConversationEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if places, err := s.chatPlacesLocked(); err == nil {
		places.wait()
		places.annotate(events)
	}
}

// endHold is how long a turn's rows wait for its end to be stored after Brain
// stopped. That takes up to about 2 s; an end that is lost brings them back.
const endHold = 10 * time.Second

// HoldsEndedTurn says whether the chat still waits for a stopped turn's end.
// When it no longer does, the chat has changed with nothing written.
func (s *Service) HoldsEndedTurn() bool {
	return s != nil && s.store != nil && s.store.nowUTC().UnixNano() < s.store.asideUntil.Load()
}

// wait finds the turn whose rows wait: the newest, for a Work's event alone,
// while Brain is on it and until its end is stored.
func (p *chatPlaces) wait() {
	var until time.Time
	defer func() {
		if p.waiting < 0 || p.s.brainRuns {
			p.s.asideUntil.Store(0)
		} else {
			p.s.asideUntil.Store(until.UnixNano())
		}
	}()
	of := len(p.known.list) - 1
	if of < 0 || !p.known.list[of].end.IsZero() {
		return
	}
	turn := p.known.list[of]
	if p.s.brainRuns {
		if !p.personWrote(turn.start, time.Time{}) {
			p.waiting = of
		}
		return
	}
	// It ran until then at least; what the person wrote later is not in it.
	ran := turn.start
	if p.s.brainRan.After(ran) {
		ran = p.s.brainRan
	}
	p.messages(of, func(item *TimelineItem) bool {
		if item.CreatedAt.After(ran) {
			ran = item.CreatedAt
		}
		return true
	})
	if until = ran.Add(endHold); p.s.nowUTC().Before(until) && !p.personWrote(turn.start, ran) {
		p.waiting = of
	}
}

func (p *chatPlaces) annotate(events []work.CodexConversationEvent) {
	steps := map[int]bool{}
	var ended []time.Time
	for index := range events {
		if event := &events[index]; bareEnd(*event) {
			if at, ok := exactProviderEventTimestamp(*event); ok {
				ended = append(ended, at)
			}
		}
	}
	slices.SortFunc(ended, time.Time.Compare)
	for index := range events {
		event := &events[index]
		// A turn's bare end is no row, and goes with its steps.
		bare := bareEnd(*event)
		message := !bare && (event.Kind == timelineKindAssistantMessage || event.Kind == timelineKindUpdate)
		if !message && !bare && !stepOfBrain(*event) {
			continue
		}
		at, ok := exactProviderEventTimestamp(*event)
		if !ok {
			continue
		}
		of := p.turnAt(at)
		switch {
		case of < 0:
			event.Aside = !message && p.looseStepsLeave(at, ended)
		case of == p.waiting:
			event.Aside = !staysInChat(*event)
		case message && !p.quiet(of):
		case message:
			id := strings.TrimSpace(event.ID)
			p.messages(of, func(item *TimelineItem) bool {
				if item.ID != id {
					return true
				}
				event.Aside = p.leaves(item, of) && !staysInChat(*event)
				return false
			})
		default:
			leave, known := steps[of]
			if !known {
				leave = p.stepsLeave(of)
				steps[of] = leave
			}
			event.Aside = leave
		}
	}
}

// unseen says whether the person had surely not been shown a message of
// Brain's when they wrote: it is only on its Work's page, or it still waited
// for the end of its turn, in which they had not written before. In doubt they
// had seen it, as a question they answered must reach the judge.
func (s *Store) unseen(item TimelineItem, wrote time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	places, err := s.chatPlacesLocked()
	if err != nil {
		return false
	}
	of := places.turnAt(item.CreatedAt)
	if of < 0 {
		return false
	}
	if places.leaves(&item, of) {
		return true
	}
	turn := places.known.list[of]
	return !turn.end.IsZero() && !wrote.After(turn.end) && !places.personWrote(turn.start, wrote.Add(-1)) &&
		places.opened(turn.workID) != nil && !shows(item.Body, item.Progress)
}

// bareEnd is a reply that is only Brain's closing line.
func bareEnd(event work.CodexConversationEvent) bool {
	return event.Kind == timelineKindAssistantMessage && event.ProviderError == nil && strings.TrimSpace(event.Body) != "" && strings.TrimSpace(asks.Shown(event.Body, event.Partial)) == ""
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

// workLink is a link to a Work's page, in Markdown (its words are kept) or
// bare.
var workLink = regexp.MustCompile(`\[((?:[^\[\]\n]|\[[^\[\]\n]*\])*)\]\(<?mewla://brain/work/[0-9A-Za-z:_.-]+/?>?\)|mewla://brain/work/[0-9A-Za-z:_.-]+/?`)

// shows says whether a message's words show or hand over something. Brain opens
// what it says about a Work with that Work's link, so in a message it marked as
// progress a link to a Work is only its words.
func shows(words string, progress bool) bool {
	if progress {
		words = workLink.ReplaceAllString(words, " $1 ")
	}
	return shownInText.MatchString(words)
}

// shownInText is what a message shows or hands over: a block Mewla draws, a
// picture, a link, a file's path.
var shownInText = regexp.MustCompile("(?m)^ {0,3}(?:```+|~~~+)[ \\t]*mewla|\\]\\(|[A-Za-z][A-Za-z0-9+.-]*://|(?:^|[\\s\"'`(\uff08\uff1a:])(?:~/|/[\\w.-]+/|[A-Za-z]:\\\\)[\\w.-]")

func staysInChat(event work.CodexConversationEvent) bool {
	if event.Kind != timelineKindAssistantMessage && event.Kind != timelineKindUpdate {
		return false
	}
	return event.ProviderError != nil || shows(event.Body, event.Progress)
}
