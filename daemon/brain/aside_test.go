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
	d.expect("progress", "note s1 s2 end", false, note, tool, tool2, says("end", 30, "Sent back to the Worker for the missing test."+progress))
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
		"a Work it tells":  "[Upload limit](mewla://brain/work/w1)\nBack to the Worker.",
		"a file":           "The report: /home/me/out/report.html",
		"a file at home":   "看 `~/out/report.pdf`",
		"a file, Chinese":  "报告：/home/me/out/report.html",
		"a file, Windows":  `Saved as C:\Users\me\report.pdf`,
		"a link in a list": "- [the page](page.html)",
	} {
		d.expect(what, "", false, step("s", 12), says("end", 30, body+progress))
		d.expect(what+", mid-turn", "s2 end", false, says("shown", 12, body), step("s2", 13), says("end", 30, "Handed on."+progress))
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

// Progress is what a Work goes on from. A result Brain ended as progress by
// mistake has no link or file to keep it in the chat; the records do.
func TestAResultEndedAsProgressStays(t *testing.T) {
	rows := []work.CodexConversationEvent{says("note", 12, "Reading the review."), says("mid", 14, "Checked."+progress), says("end", 30, "The upload limit is live."+progress)}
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
	d.expect("closed in a turn whose end is not known", "", false, rows...)
}

func TestATurnThePersonWroteInIsTheirs(t *testing.T) {
	d := newAsideDay(t)
	d.turn("w1", 10, 60)
	d.expect("after their message", "a", false, says("a", 12, "Sent back."+progress), writes("mine", 20, "And the header?"), step("s", 22), says("b", 60, "It is running."+progress))
	other := writes("theirs", 20, "summary")
	other.Origin = work.ConversationOriginProvider
	d.expect("the agent's own record is not the person", "s b", false, other, step("s", 22), says("b", 60, "Handed on."+progress))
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
	d.turn("w2", 1, 5)
	d.turn("w1", 10, 0)
	rows := []work.CodexConversationEvent{says("old", 5, "The header is live."+nothing), says("note", 12, "Reading."), step("s", 14)}
	if got, onEvent := d.leaves(true, rows...); got != "note s" || !onEvent {
		t.Errorf("running: %q aside, on an event %v", got, onEvent)
	}
	ask := says("ask", 15, "```mewla-ask\nMerge it?\n+ Merge\n- Wait\n```")
	d.expect("an ask at once", "note s", true, append(rows, ask)...)
	mine := append(rows, writes("mine", 16, "How is it going?"), step("s2", 17))
	if got, onEvent := d.leaves(true, mine...); got != "" || onEvent {
		t.Errorf("the person wrote: %q aside, on an event %v", got, onEvent)
	}
	// It stopped without its end being known: nothing said it is progress.
	if got, onEvent := d.leaves(false, rows...); got != "" || onEvent {
		t.Errorf("stopped: %q aside, on an event %v", got, onEvent)
	}
	d.expect("stopped after its last word", "note s end", false, append(rows, says("end", 20, "Handed on."+progress))...)
	d.turn("w1", 100, 110)
	d.expect("an older turn whose end is not known", "", false, append(rows, says("end", 20, "Handed on."+progress))...)
}

func TestAResultItsWorkWentOnFromLeavesTheChat(t *testing.T) {
	d := newAsideDay(t)
	card := func(id, workID, status, attention string, current bool) work.CodexConversationEvent {
		return work.CodexConversationEvent{ID: id, Timestamp: daySecond(9).Format(time.RFC3339Nano), Kind: "status", Source: workResultConversationSource,
			WorkID: workID, Status: status, WorkAttention: attention, WorkResultCurrent: current}
	}
	d.expect("results", "midway unreviewed earlier", false,
		card("midway", "w1", "session.done", "done", false), card("unreviewed", "w1", "session.done", "", true),
		card("earlier", "w2", "session.done", "none", false), card("finished", "w2", "session.done", "done", true),
		card("failed", "w1", "session.failed", "failed", true), card("not delivered", "w1", "session.done", "failed", true),
		card("asks", "w1", "session.needs_input", "", true), card("unsure", "w1", "session.uncertain", "", true),
		card("unknown", "gone", "session.done", "done", true))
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
