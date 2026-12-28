package brain

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// asideDay is a chat with turns Works' events opened. Times are seconds.
type asideDay struct {
	t     *testing.T
	store *Store
}

func newAsideDay(t *testing.T) *asideDay {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store.now = func() time.Time { return daySecond(20_000) } // long after
	store.presentation.BrainWork = []Work{
		{ID: "w1", Title: "Upload limit", Status: WorkRunning}, {ID: "w2", Title: "Header", Status: WorkDone},
		{ID: noOwnerWorkPrefix + "1", Title: "Works with no owner", Status: WorkRunning},
		{ID: "watch", Title: "Trigger: PR loop", Status: WorkRunning},
	}
	store.standingWork.Store(func(id string) bool { return id == "watch" })
	d := &asideDay{t: t, store: store}
	for _, item := range store.presentation.BrainWork {
		d.worker(item.ID, 0, 0)
	}
	return d
}

func (d *asideDay) add(next TurnRecord, start, end int) {
	next.AcceptedAt, next.Status = daySecond(start), watcher.TurnRunning
	if end > 0 {
		at := daySecond(end)
		next.SettledAt, next.Status = &at, watcher.TurnDone
	}
	d.store.presentation.BrainTurns = append(append([]TurnRecord(nil), d.store.presentation.BrainTurns...), next)
}

// worker is a Worker's turn on a Work; end 0 runs still.
func (d *asideDay) worker(workID string, start, end int) {
	d.add(TurnRecord{SessionID: "mh-" + workID, TurnID: fmt.Sprint(workID, start), WorkID: workID}, start, end)
}

// event is one recorded on a Work, by its Worker.
func (d *asideDay) event(workID, kind string, second int) {
	d.store.presentation.BrainWorkEvents = append(append([]WorkEvent(nil), d.store.presentation.BrainWorkEvents...),
		WorkEvent{ID: fmt.Sprint(workID, kind, second), WorkID: workID, Kind: kind, PayloadRef: "session:mh-" + workID, CreatedAt: daySecond(second)})
}

func daySecond(seconds int) time.Time {
	return time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC).Add(time.Duration(seconds) * time.Second)
}

// turn is one Brain was handed an event of a Work in; end 0 runs still.
func (d *asideDay) turn(workID string, start, end int) {
	d.add(TurnRecord{SessionID: "host", TurnID: workID + daySecond(start).String(), WorkID: workID, HostHandling: true}, start, end)
}

// says and the others are rows as Brain's transcript gives them.
func says(id string, second int, body string) work.CodexConversationEvent {
	return work.CodexConversationEvent{ID: id, Timestamp: daySecond(second).Format(time.RFC3339Nano), Kind: timelineKindAssistantMessage, Role: "assistant", Body: body}
}

func step(id string, second int) work.CodexConversationEvent {
	return work.CodexConversationEvent{ID: id, Timestamp: daySecond(second).Format(time.RFC3339Nano), Kind: "command", Command: "mewla work list"}
}

func writes(id string, second int, body string) work.CodexConversationEvent {
	return work.CodexConversationEvent{ID: id, Timestamp: daySecond(second).Format(time.RFC3339Nano), Kind: timelineKindUserMessage, Role: "user", Body: body}
}

// leaves lists the rows the chat leaves out, and whether it says Working.
func (d *asideDay) leaves(running bool, events ...work.CodexConversationEvent) (string, bool) {
	d.t.Helper()
	d.stores("chat", events...)
	return d.shows(running, events...)
}

// stores writes the messages into the chat, as they are before any app is
// sent a part of it. A tool step is never in it.
func (d *asideDay) stores(threadID string, events ...work.CodexConversationEvent) {
	d.t.Helper()
	items := []TimelineItem{}
	for _, event := range withoutStatements(events) {
		if item, ok := timelineItemFromProviderEvent(threadID, "host", event); ok && event.Kind != "command" {
			if event.Kind == timelineKindUserMessage && event.Origin == "" {
				item.Origin = "" // the person's own, as the app sent it
			}
			items = append(items, item)
		}
	}
	d.store.timelineCache = timelineReadCache{valid: true, items: items}
}

// shows is what an app is sent of these rows of the chat.
func (d *asideDay) shows(running bool, events ...work.CodexConversationEvent) (string, bool) {
	d.t.Helper()
	events = withoutStatements(events)
	onEvent := d.store.annotateAside(events, running)
	var out []string
	for _, event := range events {
		if event.Aside {
			out = append(out, event.ID)
		}
	}
	return strings.Join(out, " "), onEvent
}

func (d *asideDay) expect(what, want string, running bool, events ...work.CodexConversationEvent) {
	d.t.Helper()
	if got, _ := d.leaves(running, events...); got != want {
		d.t.Errorf("%s: %q leaves the chat, want %q", what, got, want)
	}
}

const (
	nothing  = "\n\n" + asks.Nothing
	progress = "\n\n" + asks.Progress
)

func TestATurnThatOnlySaysWhereAWorkerStandsLeavesTheChat(t *testing.T) {
	d := newAsideDay(t)
	d.turn("w1", 10, 30)
	note, tool, tool2 := says("note", 12, "Reading the review."), step("s1", 14), step("s2", 16)
	d.expect("progress", "s1 s2 end", false, tool, tool2, says("end", 30, "Sent back to the Worker for the missing test."+progress))
	d.expect("each marked", "note s1 end", false, says("note", 12, "Reading the review."+progress), tool, says("end", 30, "Sent back."+progress))
	// The mark is a message's own: one without it stays, and its steps with it.
	d.expect("a note before it", "end", false, note, tool, tool2, says("end", 30, "Sent back to the Worker for the missing test."+progress))
	d.expect("a result before it", "end", false, says("live", 12, "The upload limit is live: 200 MB now."), says("end", 30, "Next step handed on."+progress))
	d.expect("a failure before it", "end", false, says("lost", 12, "The backup lost 3 days of photos."+nothing), tool, says("end", 30, "Next step handed on."+progress))
	d.expect("a delivery", "", false, note, tool, tool2, says("end", 30, "The upload limit is live."+nothing))
	d.expect("not said", "", false, note, tool, tool2, says("end", 30, "The upload limit is live."))
	d.expect("without words", "s1 s2", false, tool, tool2)
	d.expect("a note Brain marked itself, before a delivery", "note", false, says("note", 12, "Reading the review."+progress), tool, says("end", 30, "The upload limit is live."+nothing))
	// After it, and in no turn at all: the person's own conversation.
	d.expect("outside the turn", "", false, says("before", 5, "Sure."+progress), says("after", 40, "Sure."+progress), step("s3", 41))
}

// Whatever Brain ends it with, these are for the person.
func TestWhatIsForThePersonNeverLeavesTheChat(t *testing.T) {
	d := newAsideDay(t)
	d.turn("w1", 10, 30)
	for what, body := range map[string]string{
		"an ask":           "Reviewed.\n\n```mewla-ask\nMerge it?\n+ Merge\n- Wait\n```",
		"a card":           "```mewla-ui\n<b>pick</b>\n```",
		"a picture":        "Here it is.\n![before](before.png)",
		"a page":           "Live at https://example.com/x",
		"a file":           "The report: /home/me/out/report.html",
		"a file at home":   "看 `~/out/report.pdf`",
		"a file, Chinese":  "报告：/home/me/out/report.html",
		"a file, Windows":  `Saved as C:\Users\me\report.pdf`,
		"a link in a list": "- [the page](page.html)",
	} {
		d.expect(what, "", false, step("s", 12), says("end", 30, body+progress))
		d.expect(what+", mid-turn", "end", false, says("shown", 12, body+progress), step("s2", 13), says("end", 30, "Handed on."+progress))
	}
	for _, body := range []string{"3/4 checks passed.", "and/or later", "Half of it (2/3) is done; a < b"} {
		d.expect(body, "end", false, says("end", 30, body+progress))
	}
	failed := says("end", 30, "API Error: 401"+progress)
	failed.ProviderError = &work.ProviderActivityError{Code: "authentication_error"}
	d.expect("a provider's refusal", "", false, failed)
	question := step("question", 14)
	question.Choice = &work.ConversationChoice{}
	d.expect("a question", "end", false, question, says("end", 30, "Waiting."+progress))
	for _, kind := range []string{"status", "plan", "permission"} {
		row := step("row", 14)
		row.Kind = kind
		d.expect(kind, "end", false, row, says("end", 30, "Handed on."+progress))
	}
}

// Brain opens what it says about a Work with that Work's link (owner, 12-28).
// The link delivers nothing: a marked message with no more than that leaves.
func TestALinkToTheWorkDoesNotKeepProgressInTheChat(t *testing.T) {
	d := newAsideDay(t)
	d.turn("w1", 10, 30)
	tool := step("s", 12)
	const link = "[Upload limit](mewla://brain/work/w1)"
	const status = link + "\nThe reviewer sent it back for the missing test.\nThe same Worker is on it now."
	for what, body := range map[string]string{
		"the link's line and two status lines": status,
		"a bold link line":                     "**" + link + "**\nSent back.\nThe same Worker is on it.",
		"the link in a sentence":               "Sent " + link + " back to the Worker.",
		"a bare link":                          "Sent back: mewla://brain/work/w1",
		"two Works, a part each":               status + "\n\n[Header](mewla://brain/work/w2)\nBeing checked.",
	} {
		d.expect(what, "s end", false, tool, says("end", 30, body+progress))
	}
	// An unmarked message is never touched.
	d.expect("unmarked", "", false, tool, says("end", 30, status+nothing))
	d.expect("not said", "", false, tool, says("end", 30, status))
	d.expect("unmarked before a marked one", "end", false, says("shown", 12, status), step("s2", 14), says("end", 30, "Handed on."+progress))
	// What a message delivers, asks or tells of still keeps it, beside the link.
	for what, more := range map[string]string{
		"a page":               "Live at https://example.com/x",
		"a picture":            "![before](before.png)",
		"a file":               "The report: /home/me/out/report.html",
		"a link to a file":     "[the report](report.html)",
		"a file as link words": "[/home/me/out/report.html](mewla://brain/work/w1)",
		"past the Work's page": "[the log](mewla://brain/work/w1/log.txt)",
		"another Mewla page":   "Connect it in mewla://plugins",
		"an ask":               "```mewla-ask\nMerge it?\n+ Merge\n- Wait\n```",
		"a card":               "```mewla-ui\n<b>pick</b>\n```",
	} {
		d.expect("with "+what, "", false, tool, says("end", 30, status+"\n"+more+progress))
	}
	failed := says("end", 30, status+progress)
	failed.ProviderError = &work.ProviderActivityError{Code: "authentication_error"}
	d.expect("a provider's refusal", "", false, failed)
	// Every Work it links has a page that lists it, the turn's own among them.
	for what, body := range map[string]string{
		"another Work's alone":       "[Header](mewla://brain/work/w2)\nBack to the Worker.",
		"a Work with no page":        "[Trigger](mewla://brain/work/watch)\nNothing new.",
		"a part with no page":        status + "\n\n[Trigger](mewla://brain/work/watch)\nNothing new.",
		"a part for no Work we have": status + "\n\n[Gone](mewla://brain/work/deadbeef)\nSent back.",
	} {
		d.expect(what, "", false, tool, says("end", 30, body+progress))
	}
}

// While Brain is on a Work's event its rows wait. A marked message with its
// Work's link waits with them; an unmarked one is drawn as it was.
func TestALinkToTheWorkWaitsOnlyWhenMarked(t *testing.T) {
	d := newAsideDay(t)
	d.turn("w1", 10, 0)
	const status = "[Upload limit](mewla://brain/work/w1)\nSent back to the Worker."
	d.expect("unmarked", "s", true, step("s", 12), says("end", 14, status+nothing))
	d.expect("marked", "s end", true, step("s", 12), says("end", 14, status+progress))
}

// Progress is what a Work goes on from. A result Brain ended as progress by
// mistake has no link or file to keep it in the chat; the records do.
func TestAResultEndedAsProgressStays(t *testing.T) {
	rows := []work.CodexConversationEvent{says("note", 12, "Reading the review."+progress), says("mid", 14, "Checked."+progress), says("end", 30, "The upload limit is live."+progress)}
	for _, day := range []struct {
		what, leaves string
		with         func(d *asideDay)
	}{
		{"its Worker is still on it", "note mid end", func(d *asideDay) {}},
		{"handed on in the turn", "note mid end", func(d *asideDay) { d.event("w1", "session.done", 9); d.worker("w1", 20, 0) }},
		{"handed on, and done with since", "note mid end", func(d *asideDay) {
			d.event("w1", "session.done", 9)
			d.worker("w1", 20, 50)
			d.event("w1", "session.done", 50)
			d.event("w1", "brain.work_closed", 60)
		}},
		{"its Work is closed", "", func(d *asideDay) { d.event("w1", "brain.work_closed", 25) }},
		{"another Work is closed", "", func(d *asideDay) { d.event("w2", "brain.work_closed", 25) }},
		{"one was closed before", "note mid end", func(d *asideDay) { d.event("w2", "brain.work_closed", 9) }},
		{"its Worker failed, and another went on", "", func(d *asideDay) { d.event("w1", "session.failed", 9); d.worker("w1", 20, 0) }},
		{"it failed while Brain was on it", "", func(d *asideDay) { d.event("w1", "turn_failed", 12); d.worker("w1", 20, 0) }},
		{"it failed a turn earlier", "note mid end", func(d *asideDay) { d.event("w1", "session.failed", 3); d.turn("w1", 4, 6); d.worker("w1", 7, 0) }},
		{"another Work's Worker failed", "note mid end", func(d *asideDay) { d.event("w2", "session.failed", 9) }},
		{"nobody is on it, by its report", "", func(d *asideDay) { d.event("w1", "session.done", 9) }},
		{"it reported, and its turn is settled later", "", func(d *asideDay) { d.worker("w1", 5, 50); d.event("w1", "session.done", 9) }},
		{"nobody is on it, by its turn", "", func(d *asideDay) { d.worker("w1", 5, 9) }},
		{"its Worker went to another Work", "", func(d *asideDay) { d.add(TurnRecord{SessionID: "mh-w1", TurnID: "t", WorkID: "w2"}, 9, 0) }},
		{"a Worker came only later", "", func(d *asideDay) { d.event("w1", "session.done", 9); d.worker("w1", 40, 0) }},
	} {
		d := newAsideDay(t)
		d.turn("w1", 10, 30)
		d.expect("before "+day.what, "note mid end", false, rows...)
		day.with(d)
		d.expect(day.what, day.leaves, false, rows...)
	}
	// While the turn runs its rows wait whatever has happened in it.
	d := newAsideDay(t)
	d.turn("w1", 10, 0)
	d.event("w1", "brain.work_closed", 12)
	d.expect("closed in a turn that runs", "note mid end", true, rows...)
	d.store.now = func() time.Time { return daySecond(20_000).Add(endHold) }
	d.expect("closed in a turn whose end is not known", "", false, rows...)
}

func TestATurnThePersonWroteInIsTheirs(t *testing.T) {
	d := newAsideDay(t)
	d.turn("w1", 10, 60)
	rows := []work.CodexConversationEvent{says("a", 12, "Sent back."+progress), writes("mine", 20, "And the header?"), step("s", 22), says("b", 60, "It is running."+progress)}
	d.expect("they wrote in it", "", false, rows...)
	// A row's place is the chat's, not that of the part an app was sent.
	for from := range rows {
		for to := from + 1; to <= len(rows); to++ {
			if got, _ := d.shows(false, rows[from:to]...); got != "" {
				t.Errorf("rows %d to %d alone: %q leaves the chat", from, to, got)
			}
		}
	}
	other := writes("theirs", 20, "summary")
	other.Origin = work.ConversationOriginProvider
	d.expect("the agent's own record is not the person", "s b", false, other, step("s", 22), says("b", 60, "Handed on."+progress))
	other.Origin, other.Body = "", "<mewla_work_event>"
	d.expect("they wrote before it, and after", "b", false, writes("before", 5, "Hi"), says("b", 60, "Handed on."+progress), writes("after", 70, "And?"))
}

// Whatever part of the chat an app is sent, a row in it has the one place.
func TestARowsPlaceIsTheSameInEveryPart(t *testing.T) {
	d := newAsideDay(t)
	d.turn("w1", 10, 30)
	d.turn("w1", 40, 60)
	rows := []work.CodexConversationEvent{says("live", 12, "The upload limit is live."), step("s1", 14), says("a", 30, "Handed on."+progress), step("s2", 45), says("b", 60, "Sent back."+progress)}
	d.stores("chat", rows...)
	want := map[string]bool{"a": true, "s2": true, "b": true}
	for from := range rows {
		for to := from + 1; to <= len(rows); to++ {
			out, _ := d.shows(false, rows[from:to]...)
			for _, row := range rows[from:to] {
				if got := slices.Contains(strings.Fields(out), row.ID); got != want[row.ID] {
					t.Errorf("rows %d to %d: %s aside %v", from, to, row.ID, got)
				}
			}
		}
	}
}

// After New chat Brain writes about the Work where its page does not look:
// what the page does not list stays in the chat.
func TestARowLeavesOnlyForAPageThatListsIt(t *testing.T) {
	d := newAsideDay(t)
	d.turn("w1", 10, 30)
	end := says("end", 30, "Handed on."+progress)
	for _, one := range []struct{ what, work, wrote, leaves string }{
		{"the chat the Work began in", "chat", "chat", "end"}, {"a new chat", "chat", "chat 2", ""}, {"a Work from before chats were named", "", "chat 2", "end"},
	} {
		d.store.presentation.BrainWork[0].SourceThreadID = one.work
		d.stores(one.wrote, end)
		if got, _ := d.shows(false, end); got != one.leaves {
			t.Errorf("%s: %q leaves the chat, want %q", one.what, got, one.leaves)
		}
		listed := brainRowsAboutWork(d.store.timelineCache.items, d.store.presentation.BrainTurns, d.store.presentation.BrainWork[0], map[string]bool{"w1": true})
		if (len(listed) == 1) != (one.leaves != "") {
			t.Errorf("%s: the page lists %d rows", one.what, len(listed))
		}
	}
	d.store.presentation.BrainWork[0].SourceThreadID = ""
	d.expect("longer than the page shows", "", false, says("end", 30, strings.Repeat("word ", workThreadTextLimit/4)+progress))
	d.store.presentation.BrainWork[0].CreatedAt = daySecond(40)
	d.expect("written before the Work", "", false, end)
}

// A Work without a page of its own keeps its rows in the chat: they would be
// nowhere else.
func TestAWorkThePersonCannotOpenKeepsItsRows(t *testing.T) {
	for _, workID := range []string{noOwnerWorkPrefix + "1", "watch", "resource-pressure:1", "gone"} {
		d := newAsideDay(t)
		d.turn(workID, 10, 30)
		d.expect(workID, "", false, step("s", 12), says("end", 30, "Nothing new."+progress))
		if _, onEvent := d.leaves(true, step("s", 12)); onEvent {
			t.Errorf("%s: the chat does not say Working", workID)
		}
	}
}

// While the turn runs its rows wait, so none is drawn and then taken away; an
// ask is there at once. When it ends, what it ended with decides.
func TestARunningTurnWaitsAside(t *testing.T) {
	d := newAsideDay(t)
	now := daySecond(20)
	d.store.now = func() time.Time { return now }
	d.turn("w2", 1, 5)
	d.turn("w1", 10, 0)
	rows := []work.CodexConversationEvent{says("old", 5, "The header is live."+nothing), says("note", 12, "Reading."), step("s", 14)}
	if got, onEvent := d.leaves(true, rows...); got != "note s" || !onEvent {
		t.Errorf("running: %q aside, on an event %v", got, onEvent)
	}
	// A page of its history says the same meanwhile, and after.
	page := func(rows []work.CodexConversationEvent) (out string) {
		rows = withoutStatements(slices.Clone(rows))
		d.store.annotatePageAside(rows)
		for _, row := range rows {
			if row.Aside {
				out += row.ID
			}
		}
		return out
	}
	if got := page(rows[1:]); got != "notes" {
		t.Errorf("running, on a page: %q aside", got)
	}
	now = now.Add(endHold)
	if d.leaves(false, rows...); page(rows[1:]) != "" {
		t.Error("stopped, on a page: still aside")
	}
	now = daySecond(20)
	ask := says("ask", 15, "```mewla-ask\nMerge it?\n+ Merge\n- Wait\n```")
	d.expect("an ask at once", "note s", true, append(slices.Clone(rows), ask)...)
	mine := append(slices.Clone(rows), writes("mine", 16, "How is it going?"), step("s2", 17))
	if got, onEvent := d.leaves(true, mine...); got != "" || onEvent {
		t.Errorf("the person wrote: %q aside, on an event %v", got, onEvent)
	}
	// It stopped without its end being known: nothing said it is progress.
	now = now.Add(endHold)
	if got, onEvent := d.leaves(false, rows...); got != "" || onEvent {
		t.Errorf("stopped: %q aside, on an event %v", got, onEvent)
	}
	d.expect("stopped after its last word", "", false, append(slices.Clone(rows), says("end", 20, "Handed on."+progress))...)
	d.turn("w1", 100, 110)
	d.expect("an older turn whose end is not known", "", false, append(slices.Clone(rows), says("end", 20, "Handed on."+progress))...)
}

// Between "Brain stopped" and its turn's end being stored, the turn's rows still
// wait: progress is never drawn for that moment. An end that never comes brings
// them back, and the chat is told to read again.
func TestAStoppedTurnWaitsForItsEnd(t *testing.T) {
	rows := []work.CodexConversationEvent{step("s", 12), says("p", 13, "Sent back."+progress)}
	start := func() (*asideDay, *time.Time) {
		d, now := newAsideDay(t), daySecond(14)
		d.store.now = func() time.Time { return now }
		d.turn("w1", 10, 0)
		return d, &now
	}
	service := func(d *asideDay) *Service { return &Service{store: d.store} }

	d, now := start()
	d.expect("running", "s p", true, rows...)
	*now = daySecond(20) // it went on a while after its last word
	d.expect("running still", "s p", true, rows...)
	*now = now.Add(2 * time.Second)
	if got, onEvent := d.leaves(false, rows...); got != "s p" || onEvent {
		t.Errorf("stopped, its end not stored: %q aside, says it is on the event %v", got, onEvent)
	}
	if !service(d).HoldsEndedTurn() {
		t.Error("nothing says the rows are held")
	}
	page := withoutStatements(slices.Clone(rows))
	if d.store.annotatePageAside(page); !page[0].Aside || !page[1].Aside {
		t.Error("a page of its history shows them meanwhile")
	}
	// What the person writes now is after the turn.
	d.expect("the person writes after it stopped", "s p", false, append(slices.Clone(rows), writes("mine", 21, "Thanks."))...)
	d.store.presentation.BrainTurns = d.store.presentation.BrainTurns[:len(d.store.presentation.BrainTurns)-1]
	d.turn("w1", 10, 20)
	d.expect("its end is stored", "s p", false, rows...)
	if service(d).HoldsEndedTurn() {
		t.Error("held after its end is stored")
	}

	d, now = start()
	d.expect("an app that opens in between", "s p", false, rows...)
	*now = daySecond(13).Add(endHold)
	if service(d).HoldsEndedTurn() {
		t.Error("the limit passed and the chat is not told")
	}
	d.expect("an end that never came", "", false, rows...)

	d, _ = start()
	d.expect("the person wrote in it", "", false, append([]work.CodexConversationEvent{writes("mine", 11, "And?")}, rows...)...)
}

// A Worker's result has no mark of Brain's: its card is in the chat whatever
// its Work does next.
func TestAWorkersResultNeverLeavesTheChat(t *testing.T) {
	for _, status := range []WorkStatus{WorkOpen, WorkRunning, WorkWaiting, WorkNeedsInput, WorkDone, WorkCancelled} {
		for _, current := range []bool{true, false} {
			d := newAsideDay(t)
			d.store.presentation.BrainWork[0].Status = status
			d.turn("w1", 5, 0)
			card := work.CodexConversationEvent{ID: "card", Timestamp: daySecond(9).Format(time.RFC3339Nano), Kind: "status", Source: workResultConversationSource,
				WorkID: "w1", Status: "session.done", WorkAttention: "done", WorkResultCurrent: current}
			for _, running := range []bool{true, false} {
				d.expect(fmt.Sprint(status, current, running), "", running, card)
			}
		}
	}
}

// What the person's "ok" answers is a message they had seen.
func TestTheJudgeHearsOnlyWhatThePersonHadSeen(t *testing.T) {
	store, _, _, threadID := newUserActionService(t)
	store.now = func() time.Time { return daySecond(20_000) }
	item, err := store.CreateWork(Work{ID: "work-00000001", Title: "Upload limit", Objective: "raise it", CompletionPolicy: CompletionBounded, SourceThreadID: threadID})
	if err != nil {
		t.Fatal(err)
	}
	events := []work.CodexConversationEvent{
		writes("first", 4, "Raise the upload limit."), says("asked", 5, "Shall the limit be 200 MB?"+nothing), says("p1", 25, "Sent back for the missing test."+progress), writes("ok1", 60, "ok"),
		says("mid", 110, "The header moved."), writes("ok2", 115, "ok"), says("end", 120, "The header is fixed."+nothing), writes("ok3", 130, "ok"),
	}
	if err := store.MaterializeProviderConversation(threadID, work.CodexConversation{Available: true, SessionID: "provider-1", Events: events}); err != nil {
		t.Fatal(err)
	}
	database, err := store.loadPresentationLocked()
	if err != nil {
		t.Fatal(err)
	}
	database.BrainWork[0].CreatedAt = daySecond(2)
	for index, at := range []int{20, 100} {
		end, back := daySecond(at+22), daySecond(at+30)
		database.BrainTurns = append(database.BrainTurns,
			TurnRecord{SessionID: "host", TurnID: fmt.Sprint("t", index), WorkID: item.ID, HostHandling: true, Status: watcher.TurnDone, AcceptedAt: daySecond(at), SettledAt: &end, UpdatedAt: end},
			TurnRecord{SessionID: "mh-a", TurnID: fmt.Sprint("w", index), WorkID: item.ID, Status: watcher.TurnDone, AcceptedAt: daySecond(at + 12), SettledAt: &back, UpdatedAt: back})
	}
	if err := store.persistPresentationLocked(database); err != nil {
		t.Fatal(err)
	}
	var rows []string
	found, err := store.db.Query(`SELECT seq FROM timeline WHERE json_extract(body, '$.body') = 'ok' ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	var seqs []int64
	for found.Next() {
		var seq int64
		if err := found.Scan(&seq); err != nil {
			t.Fatal(err)
		}
		seqs = append(seqs, seq)
	}
	_ = found.Close()
	for _, seq := range seqs {
		said, _ := store.brainSaidBefore(seq, 0, item.ID)
		rows = append(rows, said)
	}
	// The first was sent after a message only the Work's page has, the second
	// while Brain was still on the event it wrote "The header moved." for.
	want := []string{"Shall the limit be 200 MB?", "Shall the limit be 200 MB?", "The header is fixed."}
	if !slices.Equal(rows, want) {
		t.Errorf("before each ok the judge hears\n%q\nwant\n%q", rows, want)
	}
}

// In doubt the person had seen it: a question they answered must reach the
// judge.
func TestInDoubtThePersonHadSeenIt(t *testing.T) {
	question := says("q", 20, "Shall I delete the old backups?")
	for name, c := range map[string]struct {
		turns [][2]int
		mine  int // when they first wrote; 0 only when they answer
		said  work.CodexConversationEvent
		wrote int
		want  bool
	}{
		"they answer while it waits for the turn's end": {[][2]int{{10, 40}}, 0, question, 30, true},
		"they had written in the turn":                  {[][2]int{{10, 40}}, 15, question, 30, false},
		"they had written after it, in the turn":        {[][2]int{{10, 40}}, 25, question, 30, false},
		"after the turn":                                {[][2]int{{10, 40}}, 0, question, 50, false},
		"an end that is not known":                      {[][2]int{{10, 0}}, 0, question, 30, false},
		"an end that is not known, a later turn":        {[][2]int{{10, 0}, {100, 110}}, 0, question, 30, false},
		"it left the chat":                              {[][2]int{{10, 40}}, 0, says("p", 20, "Sent back."+progress), 300, true},
	} {
		d := newAsideDay(t)
		for _, turn := range c.turns {
			d.turn("w1", turn[0], turn[1])
		}
		rows := []work.CodexConversationEvent{c.said, writes("ok", c.wrote, "ok")}
		if c.mine > 0 {
			rows = append(rows, writes("mine", c.mine, "How is it going?"))
		}
		d.stores("chat", rows...)
		if got := d.store.unseen(d.store.timelineCache.items[0], daySecond(c.wrote)); got != c.want {
			t.Errorf("%s: unseen %v", name, got)
		}
	}
}

// The stored row is, byte for byte, the row of the same message ended with
// Nothing, but for the one field the chat reads.
func TestProgressIsStoredBesideTheText(t *testing.T) {
	stored := func(end string) TimelineItem {
		store, _, _, threadID := newUserActionService(t)
		brainSays(t, store, threadID, "m1", "Sent back to the Worker."+end)
		items, err := store.ThreadTimeline(threadID, 0)
		if err != nil {
			t.Fatal(err)
		}
		at := slices.IndexFunc(items, func(item TimelineItem) bool { return item.Kind == timelineKindAssistantMessage })
		if at < 0 {
			t.Fatalf("no reply in %+v", items)
		}
		item := items[at]
		item.CreatedAt, item.ThreadID = time.Time{}, ""
		return item
	}
	was, is := stored(nothing), stored(progress)
	if !is.Progress || was.Progress {
		t.Fatalf("progress: %v, was %v", is.Progress, was.Progress)
	}
	if event, _ := timelineItemToConversationEvent(is, 1); !event.Progress || event.Body != "Sent back to the Worker." {
		t.Fatalf("the chat reads %+v", event)
	}
	is.Progress = false
	a, _ := json.Marshal(was)
	b, _ := json.Marshal(is)
	if string(a) != string(b) {
		t.Fatalf("stored\n%s\nwant\n%s", b, a)
	}
}

func TestAnOverlayKeepsOnlyTheLineOldAppsKnow(t *testing.T) {
	got := WithProgressMarks([]work.CodexConversationEvent{says("a", 1, "Handed on."+progress), says("b", 2, asks.Progress), says("c", 3, "Live."+nothing), writes("d", 4, asks.Progress)})
	for index, want := range []string{"Handed on.", asks.Nothing, "Live." + nothing, asks.Progress} {
		if got[index].Body != want {
			t.Errorf("row %d reads %q, want %q", index, got[index].Body, want)
		}
	}
	if !got[0].Progress || got[2].Progress {
		t.Errorf("progress marks: %v, %v", got[0].Progress, got[2].Progress)
	}
}
