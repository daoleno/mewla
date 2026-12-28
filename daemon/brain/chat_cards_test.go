package brain

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/work"
)

// newCardDay is an asideDay on which turns were recorded before any result.
func newCardDay(t *testing.T) *asideDay {
	t.Helper()
	d := newAsideDay(t)
	d.turn("w2", 1, 2)
	return d
}

// back is a Worker's result on the Work: its event, and the Work's stored card
// moved to it, as every result does.
func (d *asideDay) back(workID, kind string, second int) {
	d.event(workID, kind, second)
	d.settled(func(event *WorkEvent) { event.Summary = fmt.Sprint(workID, " at ", second) })
}

// settled changes the newest event.
func (d *asideDay) settled(change func(event *WorkEvent)) {
	events := slices.Clone(d.store.presentation.BrainWorkEvents)
	change(&events[len(events)-1])
	d.store.presentation.BrainWorkEvents = events
}

// closes is Brain settling the Work's newest event as its last.
func (d *asideDay) closes(disposition WorkDisposition, second int) {
	d.settled(func(event *WorkEvent) {
		at := daySecond(second)
		event.HandledAt, event.Disposition = &at, disposition
	})
}

// chat is what the thread's chat draws, oldest first: a message by its id, a
// card by its Work and the result it says. The stored cards are each Work's
// newest result.
func (d *asideDay) chat(events ...work.CodexConversationEvent) string {
	d.t.Helper()
	d.stores("chat", events...)
	for _, item := range d.store.presentation.BrainWork {
		var newest *WorkEvent
		for index := range d.store.presentation.BrainWorkEvents {
			if event := &d.store.presentation.BrainWorkEvents[index]; event.WorkID == item.ID && isProjectedWorkResultEvent(event.Kind) {
				newest = event
			}
		}
		if newest != nil {
			card := workCardTimelineItem(item, *newest, true)
			card.ThreadID = "chat"
			d.store.timelineCache.items = append(d.store.timelineCache.items, card)
		}
	}
	return d.drawn()
}

func (d *asideDay) drawn() string {
	d.t.Helper()
	rows, err := d.store.ThreadTimelineView("chat", 0)
	if err != nil {
		d.t.Fatal(err)
	}
	shown := timelineItemsToConversationEvents(rows)
	d.store.annotateAside(shown, false)
	var out []string
	for _, row := range shown {
		switch {
		case row.Aside:
		case row.Source == workResultConversationSource:
			out = append(out, "["+row.Body+"]")
		default:
			out = append(out, row.ID)
		}
	}
	return strings.Join(out, " ")
}

func (d *asideDay) draws(what, want string, events ...work.CodexConversationEvent) {
	d.t.Helper()
	if got := d.chat(events...); got != want {
		d.t.Errorf("%s: the chat draws %q, want %q", what, got, want)
	}
}

func TestAResultSettledWithoutAWordHasNoCard(t *testing.T) {
	for _, kind := range []string{"session.done", "session.needs_input", "session.stale", "session.uncertain", "session.failed"} {
		d := newCardDay(t)
		d.back("w1", kind, 9)
		d.draws(kind+", not handed to Brain", "")
		d.turn("w1", 10, 0)
		d.draws(kind+", Brain is on it", "")
		d.store.presentation.BrainTurns = d.store.presentation.BrainTurns[:len(d.store.presentation.BrainTurns)-1]
		d.turn("w1", 10, 30)
		d.closes(WorkDispositionContinue, 25)
		d.draws(kind+", settled", "")
		d.worker("w1", 20, 0)
		if kind == "session.failed" {
			continue // Its words stay (aside.go), and its card with them.
		}
		d.draws(kind+", settled with progress", "", says("end", 30, "Sent back."+progress))
		// It is stored as it always was, where Find and the unread mark read it.
		rows, err := d.store.ThreadTimeline("chat", 0)
		if err != nil || len(rows) != 2 || rows[0].Body != "w1 at 9" || !rows[0].Unread || rows[0].Aside {
			t.Errorf("%s: stored %+v %v", kind, rows, err)
		}
	}
}

func TestACardStandsWithBrainsWordsAboutItsWork(t *testing.T) {
	const link = "[Upload limit](mewla://brain/work/w1)\n"
	for _, one := range []struct {
		what, want string
		rows       []work.CodexConversationEvent
	}{
		{"the reply its turn ended with", "end [w1 at 9]", []work.CodexConversationEvent{says("end", 30, "The upload limit is live."+nothing)}},
		{"its link, before the turn went on", "said later", []work.CodexConversationEvent{says("said", 12, link+"200 MB now."), says("later", 40, "Hi.")}},
		{"an ask for it", "end [w1 at 9]", []work.CodexConversationEvent{says("end", 30, "```mewla-ask work=w1\nMerge it?\n+ Merge\n- Wait\n```")}},
		{"a note between two steps", "note", []work.CodexConversationEvent{says("note", 12, "Reading the review.")}},
		{"words about another Work", "end", []work.CodexConversationEvent{says("end", 30, "[Header](mewla://brain/work/w2)\nIt is live."+nothing)}},
		{"both, a part each", "end", []work.CodexConversationEvent{says("end", 30, "[Header](mewla://brain/work/w2)\nIt is live.\n\n"+link+"Live too."+nothing)}},
		{"words after the turn", "after", []work.CodexConversationEvent{says("after", 40, link+"It runs.")}},
		{"an answer to what the person wrote meanwhile", "mine end", []work.CodexConversationEvent{writes("mine", 15, "And lunch?"), says("end", 30, "At noon."+nothing)}},
		{"and its card in them", "mine end", []work.CodexConversationEvent{writes("mine", 15, "And the limit?"), says("end", 30, link+"Live."+nothing)}},
		{"and its link in a sentence", "mine end [w1 at 9]", []work.CodexConversationEvent{writes("mine", 15, "And the limit?"), says("end", 30, "With [Upload limit](mewla://brain/work/w1) all is well."+nothing)}},
	} {
		d := newCardDay(t)
		d.back("w1", "session.done", 9)
		d.turn("w1", 10, 30)
		d.draws(one.what, one.want, one.rows...)
	}
	d := newCardDay(t)
	d.back("w1", "session.done", 9)
	d.turn("w1", 10, 30)
	d.event("w1", "user.replied", 15)
	d.draws("the person wrote about it in the turn", "mine [w1 at 9]", writes("mine", 15, "Wait with it."))
}

func TestAFinishedWorkHasItsCard(t *testing.T) {
	for _, disposition := range []WorkDisposition{WorkDispositionComplete, WorkDispositionCancel} {
		d := newCardDay(t)
		d.back("w1", "session.done", 9)
		d.closes(disposition, 25)
		d.turn("w1", 10, 0)
		d.draws(string(disposition)+", the turn runs", "")
		d.store.presentation.BrainTurns = d.store.presentation.BrainTurns[:len(d.store.presentation.BrainTurns)-1]
		d.turn("w1", 10, 30)
		d.draws(string(disposition)+", without a word", "before [w1 at 9] after", says("before", 5, "Hi."), says("after", 40, "Hi."))
		d.draws(string(disposition)+", with words", "end [w1 at 9]", says("end", 30, "It is live."+nothing))
	}
	d := newCardDay(t)
	d.back("w1", "session.done", 9)
	d.event("w1", "brain.work_closed", 50)
	d.draws("closed on its page, in no turn", "before [w1 at 9]", says("before", 40, "Hi."))
	d.turn("w2", 45, 60)
	d.draws("closed in another Work's turn", "[w1 at 9]")

	// Its card on Brain's words says it is done.
	words := says("end", 30, "[Upload limit](mewla://brain/work/w1)\nIt is live."+nothing)
	d = newCardDay(t)
	d.back("w1", "session.done", 9)
	d.turn("w1", 10, 30)
	d.event("w1", "brain.work_closed", 50)
	d.draws("closed after words that carry its card", "end", words)
	d.back("w1", "session.done", 60)
	d.event("w1", "brain.work_closed", 70)
	d.draws("closed on a newer result", "end [w1 at 60]", words)
}

// The stored card is the newest result. The chat's stays where the Work was
// news, with the result it was news for, whatever came back since.
func TestAQuietResultMovesNoCard(t *testing.T) {
	d := newCardDay(t)
	said := []work.CodexConversationEvent{says("said", 30, "The preview is up."+nothing), says("chat1", 35, "Hi."), says("chat2", 65, "Hi.")}
	d.back("w1", "session.done", 9)
	d.turn("w1", 10, 30)
	d.draws("news", "said [w1 at 9] chat1 chat2", said...)
	d.back("w1", "session.done", 40)
	d.draws("a newer result", "said [w1 at 9] chat1 chat2", said...)
	d.turn("w1", 41, 50)
	d.draws("settled without a word", "said [w1 at 9] chat1 chat2", said...)
	d.back("w1", "session.done", 55)
	d.turn("w1", 56, 60)
	d.draws("news again: one card, the newest", "said chat1 end [w1 at 55] chat2", append(slices.Clone(said), says("end", 60, "It is live."+nothing))...)

	// Whatever page of the thread an app reads, the card is on the one that
	// holds its place.
	rows, err := d.store.ThreadTimelineView("chat", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		page, err := d.store.ThreadTimelinePage("chat", row.ID, 0, 0)
		if err != nil || len(page.Items) != 1 || page.Items[0].Aside != row.Aside || !page.Items[0].CreatedAt.Equal(row.CreatedAt) {
			t.Errorf("page at %s: %+v %v", row.ID, page.Items, err)
		}
	}
}

func TestAWorksQuestionKeepsItsCard(t *testing.T) {
	d := newCardDay(t)
	d.back("w1", "session.needs_input", 9)
	d.turn("w1", 10, 30)
	at := daySecond(20)
	d.store.presentation.BrainWork = slices.Clone(d.store.presentation.BrainWork)
	d.store.presentation.BrainWork[0].Question, d.store.presentation.BrainWork[0].QuestionAt = "Merge it?", &at
	d.draws("asked", "[w1 at 9]")
	d.store.presentation.BrainWork = slices.Clone(d.store.presentation.BrainWork)
	d.store.presentation.BrainWork[0] = applyWorkQuestion(d.store.presentation.BrainWork[0], new(string), nil, nil, daySecond(60))
	d.draws("no longer asked", "[w1 at 9]")
	d.store.presentation.BrainWork = slices.Clone(d.store.presentation.BrainWork)
	d.store.presentation.BrainWork[0].QuestionAt = nil // as cleared before 0.5.31
	d.event("w1", "user.replied", 80)
	d.settled(func(event *WorkEvent) { event.DetailsJSON = `{"question":"Merge it?"}` })
	d.turn("w1", 81, 90)
	d.draws("answered", "[w1 at 9] later", says("later", 70, "Hi."))
}

// In doubt a card stays: nothing else would say what came back.
func TestACardTheRecordsSayNothingOfStays(t *testing.T) {
	d := newAsideDay(t)
	d.back("w1", "session.done", 9)
	d.draws("no turn was recorded", "[w1 at 9]")
	d.turn("w2", 20, 30)
	d.draws("before the first turn recorded", "[w1 at 9]")
	for _, id := range []string{"watch", noOwnerWorkPrefix + "1"} {
		d := newAsideDay(t)
		d.back(id, "session.done", 9)
		d.turn(id, 10, 30)
		d.draws(id+", which has no page", "["+id+" at 9]")
	}
	d = newCardDay(t)
	d.back("w1", "session.done", 9)
	d.turn("w1", 10, 30)
	if got := d.chat(); got != "" {
		t.Fatalf("drew %q", got)
	}
	d.store.presentation.BrainWork = d.store.presentation.BrainWork[1:]
	if got := d.drawn(); got != "[w1 at 9]" {
		t.Errorf("its Work is gone: %q", got)
	}
}

// A turn whose end was lost is over when the next begins; its reply is only
// what names the Work.
func TestATurnWithoutAStoredEnd(t *testing.T) {
	d := newCardDay(t)
	d.back("w1", "session.done", 9)
	d.turn("w1", 10, 0)
	rows := []work.CodexConversationEvent{says("said", 20, "See [Upload limit](mewla://brain/work/w1), it is live."), says("other", 30, "Hi.")}
	d.draws("it runs", "said other", rows...)
	d.turn("w2", 40, 50)
	d.draws("another began", "said [w1 at 9] other", rows...)
	d.draws("and it said nothing of the Work", "other", rows[1])
}

func TestStepsOfATurnWithoutWordsLeave(t *testing.T) {
	for _, workID := range []string{"w1", "watch", "resource-pressure:1", "gone"} {
		d := newAsideDay(t)
		d.turn(workID, 10, 30)
		d.expect(workID, "s", false, step("s", 12), says("bare", 30, asks.Nothing))
		d.expect(workID+", the person wrote", "", false, step("s", 12), writes("mine", 15, "Hi"))
	}
	// What Brain goes on with after such a turn, by itself.
	d := newAsideDay(t)
	d.turn("w1", 10, 30)
	d.turn("w1", 80, 90)
	d.expect("a command came back", "s1 s2", false, step("s1", 40), step("s2", 41), says("bare", 42, asks.Nothing))
	d.expect("still running", "s1", false, step("s1", 40))
	d.expect("and it had words", "", false, step("s1", 40), says("words", 42, "The site is slow."))
	// The live rows still hold the closing line of a reply that is nothing else.
	rows := []work.CodexConversationEvent{step("s1", 40), says("bare", 42, asks.Nothing), step("s2", 50), says("words", 52, "The site is slow.")}
	d.stores("chat", rows...)
	d.store.annotateAside(rows, false)
	if !rows[0].Aside || rows[2].Aside {
		t.Errorf("one without words, one with: aside %v and %v", rows[0].Aside, rows[2].Aside)
	}
	d.expect("its words are the next turn's", "s1", false, step("s1", 40), says("words", 85, "The site is slow."))
	d.expect("the person wrote", "", false, writes("mine", 35, "Hi"), step("s1", 40), says("bare", 42, asks.Nothing))
	d.expect("before any turn", "", false, step("s1", 5))
}

// Words that carry a Work's card are its result, too: seen, it is read.
func TestTheWordsThatCarryTheCardReadIt(t *testing.T) {
	for _, one := range []struct {
		what   string
		newer  int
		unread bool
	}{{"the words' own", 0, false}, {"one that came after the words", 40, true}} {
		d := newCardDay(t)
		d.back("w1", "session.done", 9)
		d.turn("w1", 10, 30)
		if one.newer > 0 {
			d.back("w1", "session.failed", one.newer)
		}
		d.chat(says("end", 30, "[Upload limit](mewla://brain/work/w1)\nIt is live."+nothing))
		d.store.told = &toldFile{Unseen: map[string][]Told{"w1": {{At: daySecond(30), MessageID: "end"}}}, Read: map[string]time.Time{}}
		unread := func() bool {
			cards, err := d.store.readTimelineWorkCardsLocked()
			if err != nil || len(cards) != 1 {
				t.Fatal(cards, err)
			}
			return cards[0].Unread
		}
		if !unread() {
			t.Fatal(one.what, "is read before the words are seen")
		}
		if changed, err := (&Service{store: d.store}).SeenTold(map[string][]string{"w1": {"end"}}); err != nil || !changed || unread() != one.unread {
			t.Errorf("%s: changed %v %v, unread %v", one.what, changed, err, unread())
		}
	}
}

// An event that moves no card copies no thread.
func TestTheChatsViewIsKeptWhileNoCardMoves(t *testing.T) {
	d := newCardDay(t)
	d.back("w1", "session.done", 9)
	d.closes(WorkDispositionComplete, 25)
	d.turn("w1", 10, 30)
	d.chat()
	view := func() *timelineThreadView {
		view, err := d.store.chatViewLocked("chat")
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	first := view()
	d.event("w1", "progress.judged", 40)
	if view() != first {
		t.Error("copied for nothing")
	}
	d.event("w1", "brain.work_closed", 50)
	if view() == first {
		t.Error("the card did not move")
	}
}
