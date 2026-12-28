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

// chatReadings is what everything that reads Brain's chat to learn something
// makes of it: by reader, for these Works, at these times.
func chatReadings(t *testing.T, store *Store, works []Work, times []time.Time) map[string]string {
	t.Helper()
	service := NewService(store, nil, nil)
	read := map[string]*strings.Builder{}
	add := func(reader string, value any) {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if read[reader] == nil {
			read[reader] = &strings.Builder{}
		}
		read[reader].Write(append(raw, '\n'))
	}
	strip := func(rows []TimelineItem) []TimelineItem {
		rows = slices.Clone(rows)
		for index := range rows {
			rows[index].Progress = false
		}
		return rows
	}
	rows, err := store.db.Query(`SELECT seq, body FROM timeline ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	var told []TimelineItem
	if err := eachReply(rows, func(seq int64, item TimelineItem) {
		if blocks := asks.Blocks(item.Body); len(blocks) > 0 {
			add("asks", []any{seq, item.ID, blocks})
		}
		told = append(told, item)
	}); err != nil {
		t.Fatal(err)
	}
	for _, reply := range told {
		if ids := store.toldOf(reply); len(ids) > 0 {
			slices.Sort(ids)
			add("news", []any{reply.ID, ids})
		}
		add("a reply says more than its asks", saysMoreThanAsks(reply.Body))
	}
	for _, source := range store.ChatSources() {
		for after := int64(0); ; {
			page, err := store.ChatRows(source, after, 1000)
			if err != nil {
				t.Fatal(err)
			}
			if len(page) == 0 {
				break
			}
			for _, row := range page {
				after = row.Seq
				var item TimelineItem
				if err := json.Unmarshal(row.Body, &item); err != nil {
					t.Fatal(err)
				}
				add("memory search", []any{row.Seq, item.ID, item.Role, item.Kind, item.Origin, item.Body})
			}
		}
	}
	add("the next Brain's handoff", service.hostConversationHandoff())
	usage, err := store.UsageAttribution()
	if err != nil {
		t.Fatal(err)
	}
	add("usage", usage.Person)
	waiting, more, _, err := store.unprojectedBrainInputAdmissionsLocked(100)
	add("the person's messages on their way", []any{waiting, more, err})
	cards, err := store.readTimelineWorkCardsLocked()
	add("Work cards", []any{cards, err})
	database := store.readPresentationLocked()
	for _, at := range times {
		claims, err := store.acceptanceClaims(at)
		if err != nil {
			t.Fatal(err)
		}
		slices.SortFunc(claims, func(a, b acceptanceClaim) int {
			return slices.Compare([]string{a.Key, a.WorkID}, []string{b.Key, b.WorkID})
		})
		for index := range claims {
			claims[index].Replies = strip(claims[index].Replies)
		}
		add("acceptance", claims)
	}
	for _, item := range works {
		ids := map[string]bool{item.ID: true}
		add("a Work's page", strip(brainRowsAboutWork(store.timelineCache.items, database.BrainTurns, item, ids)))
		add("the closure judge", service.settleBrief(item))
		add("finished Works", service.finishedWork(item, item.UpdatedAt))
		messages, readTo := store.personMessagesFor(item, store.nowUTC())
		add("the progress judge's words of the person", []any{fmt.Sprintf("%+v", messages), readTo})
	}
	out := map[string]string{}
	for reader, text := range read {
		out[reader] = text.String()
	}
	return out
}

func sameReadings(t *testing.T, was, is map[string]string) {
	t.Helper()
	if len(was) != len(is) {
		t.Errorf("%d readers, were %d", len(is), len(was))
	}
	for reader, before := range was {
		if is[reader] != before {
			t.Errorf("%s reads otherwise:\n%.2000s\nwas\n%.2000s", reader, is[reader], before)
		}
	}
}

// The same day, once with progress ended as progress and once as before there
// was that line: nothing that reads the chat reads another word. What the
// chat shows, and so what the person was shown, is the one difference.
func TestWhoeverReadsTheChatReadsTheSame(t *testing.T) {
	day := func(progress string) (*Store, []Work) {
		store, _, _, threadID := newUserActionService(t)
		store.now = func() time.Time { return daySecond(20_000) }
		var works []Work
		for index, title := range []string{"Upload limit", "Header"} {
			item, err := store.CreateWork(Work{ID: fmt.Sprintf("work-%08d", index+1), Title: title, Objective: title, CompletionPolicy: CompletionBounded, SourceThreadID: threadID})
			if err != nil {
				t.Fatal(err)
			}
			works = append(works, item)
		}
		done := WorkDone
		if _, err := store.UpdateWork(works[1].ID, WorkUpdate{Status: &done}); err != nil {
			t.Fatal(err)
		}
		link := func(item Work) string { return "[" + item.Title + "](mewla://brain/work/" + item.ID + ")\n" }
		events := []work.CodexConversationEvent{
			writes("u1", 1, "Raise the upload limit, and look at the header."), says("r1", 2, "Two Workers are on it."+nothing),
			says("p1", 110, "Sent back for the missing test."+progress), says("p2", 210, link(works[0])+"The reviewer has it."+progress),
			says("f1", 310, link(works[1])+"The header is live."+nothing), says("a1", 410, "Reviewed.\n\n```mewla-ask work="+works[0].ID+"\nMerge it?\n+ Merge\n- Wait\n```"+progress),
			writes("u2", 500, "Merge"), says("r2", 501, "```mewla-ask a1 settled\nMerge\n```\nMerging."+progress),
		}
		if err := store.MaterializeProviderConversation(threadID, work.CodexConversation{Available: true, SessionID: "provider-1", Events: events}); err != nil {
			t.Fatal(err)
		}
		database, err := store.loadPresentationLocked()
		if err != nil {
			t.Fatal(err)
		}
		for index := range database.BrainWork {
			database.BrainWork[index].CreatedAt = daySecond(2)
		}
		for index, at := range []int{100, 200, 300, 400} {
			item, end, back := works[index/3%2], daySecond(at+15), daySecond(at+80)
			if index == 2 {
				item = works[1]
			}
			database.NextEventSequence++
			database.BrainWorkEvents = append(database.BrainWorkEvents, WorkEvent{ID: fmt.Sprint("e", index), WorkID: item.ID, Kind: "turn_done", DedupeKey: fmt.Sprint("e", index),
				PayloadRef: "session:mh-a", SourceName: "mh-a", Summary: "Round done", CreatedAt: daySecond(at - 1), Sequence: database.NextEventSequence, WorkRevision: 1})
			database.BrainTurns = append(database.BrainTurns, TurnRecord{SessionID: "host", TurnID: fmt.Sprint("t", index), WorkID: item.ID, HostHandling: true, Status: watcher.TurnDone, AcceptedAt: daySecond(at), SettledAt: &end, UpdatedAt: end},
				TurnRecord{SessionID: "mh-a", TurnID: fmt.Sprint("w", index), WorkID: item.ID, Status: watcher.TurnDone, AcceptedAt: daySecond(at + 12), SettledAt: &back, UpdatedAt: end})
		}
		if err := store.persistPresentationLocked(database); err != nil {
			t.Fatal(err)
		}
		for index := range works {
			works[index], _ = store.Work(works[index].ID)
			works[index].UpdatedAt = daySecond(300)
		}
		return store, works
	}
	var times []time.Time
	for second := 0; second < 20_000; second += 200 {
		times = append(times, daySecond(second))
	}
	before, works := day(nothing)
	after, _ := day(progress)
	was, is := chatReadings(t, before, works, times), chatReadings(t, after, works, times)
	for reader, has := range map[string]string{"asks": "Merge it?", "news": "work-00000002", "acceptance": "relay:", "memory search": "Sent back", "a Work's page": "Sent back", "the next Brain's handoff": "Sent back", "the closure judge": "The reviewer has it"} {
		if !strings.Contains(was[reader], has) {
			t.Fatalf("the day gives %s nothing to read: %q", reader, was[reader])
		}
	}
	// One reader asks what the person was shown: a message they were not is
	// not what they answer.
	const answered = "the progress judge's words of the person"
	if !strings.Contains(was[answered], "The reviewer has it") || strings.Contains(is[answered], "The reviewer has it") || !strings.Contains(is[answered], "The header is live") {
		t.Fatalf("what the person answered:\n%s\nwas\n%s", is[answered], was[answered])
	}
	delete(was, answered)
	delete(is, answered)
	sameReadings(t, was, is)
	aside := func(store *Store) (n int) {
		items, _ := store.ThreadTimeline("thread-user-action", 0)
		events := TimelineItemsToConversationEvents(items)
		store.annotateAside(events, false)
		for _, event := range events {
			if event.Aside {
				n++
			}
		}
		return n
	}
	if was, is := aside(before), aside(after); was != 0 || is != 2 {
		t.Fatalf("%d rows leave the chat, were %d; two are only progress, one of them under its Work's link", is, was)
	}
}
