package brain

import (
	"maps"
	"slices"
	"testing"
	"time"
)

func toldIDs(t *testing.T, store *Store) []string {
	t.Helper()
	told, err := store.Told()
	if err != nil {
		t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(told))
}

func link(title string, item Work) string {
	return "[" + title + "](mewla://brain/work/" + item.ID + ")"
}

// News is a reply that links a Work and says something of it: not what the
// turn it was written in happened to handle, not a question, not a Work named
// in another one's part, and not the word that one was just handed out.
func TestAReplyThatLinksAWorkIsNewsOfIt(t *testing.T) {
	store, _, _, threadID := newUserActionService(t)
	clock := store.now()
	store.now = func() time.Time { return clock }
	later := func() { clock = clock.Add(10 * time.Minute) }
	kite, lamp := mustWorkIn(t, store, "kite", ThingRef{Name: "The kite"}), mustWorkIn(t, store, "lamp", ThingRef{Name: "The lamp"})
	says := func(id, body string, want ...string) {
		t.Helper()
		later()
		brainSays(t, store, threadID, id, body)
		slices.Sort(want)
		if got := toldIDs(t, store); !slices.Equal(got, want) {
			t.Fatalf("%s: news of %v, want %v", id, got, want)
		}
	}
	says("m1", "Looking at the string now.")
	says("m2", link("The kite", kite)+"\n\n```mewla-ask work="+kite.ID+"\nRed or blue?\n+ Red\n- Blue\n```")
	says("m3", link("The lamp", lamp)+"\nThe shade is glued; it dries next to "+link("the kite", kite)+".", lamp.ID)
	says("m4", "It flies: two hours without a tear.\n\n"+link("The kite", kite), kite.ID, lamp.ID)

	later()
	fresh := mustWorkIn(t, store, "boat", ThingRef{Name: "The boat"})
	says("m5", "Started on it.\n\n"+link("The boat", fresh), kite.ID, lamp.ID, fresh.ID)
}

// The word that a Work was handed out answers the message that asked for it.
func TestAWorkJustHandedOutIsNoNews(t *testing.T) {
	store, _, _, threadID := newUserActionService(t)
	clock := store.now()
	store.now = func() time.Time { return clock }
	brainSays(t, store, threadID, "m0", "Hello.")
	clock = clock.Add(time.Minute)
	item := mustWorkIn(t, store, "boat", ThingRef{Name: "The boat"})
	row := TimelineItem{ID: "r", ThreadID: threadID, Kind: timelineKindAssistantMessage, Role: "assistant", CreatedAt: clock.Add(time.Second), Body: "Started.\n\n" + link("The boat", item)}
	if got := store.toldOf(row); len(got) != 0 {
		t.Fatalf("handed out: news of %v", got)
	}
	done := WorkDone
	if _, err := store.UpdateWork(item.ID, WorkUpdate{Status: &done}); err != nil {
		t.Fatal(err)
	}
	if got := store.toldOf(row); !slices.Equal(got, []string{item.ID}) {
		t.Fatalf("done in the same turn: news of %v", got)
	}
}

// news is the replies about a Work that are new.
func news(t *testing.T, store *Store, item Work) []string {
	t.Helper()
	told, err := store.Told()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, reply := range told[item.ID] {
		ids = append(ids, reply.MessageID)
	}
	return ids
}

func wantNews(t *testing.T, store *Store, when string, item Work, want int) []string {
	t.Helper()
	got := news(t, store, item)
	if len(got) != want {
		t.Fatalf("%s: %d replies about %s are new (%v), want %d", when, len(got), item.Title, got, want)
	}
	return got
}

// A Work is new until every reply about it is seen, whichever is seen first,
// and only by what was in front of the person: another Work of its thing is
// not. It outlives the daemon, and lasts a month.
func TestNewsIsSeenOnce(t *testing.T) {
	store, _, _, threadID := newUserActionService(t)
	clock := store.now()
	store.now = func() time.Time { return clock }
	sail := mustWorkIn(t, store, "sail", ThingRef{Name: "The boat"})
	mast := mustWorkIn(t, store, "mast", ThingRef{ID: mustThings(t, store)[0].ID})
	say := func(id string, items ...Work) {
		clock = clock.Add(time.Minute)
		body := ""
		for _, item := range items {
			body += link(item.Title, item) + "\nIt holds.\n\n"
		}
		brainSays(t, store, threadID, id, body)
	}
	seen := func(want bool, item Work, messages ...string) {
		t.Helper()
		if changed, err := store.SeenTold(map[string][]string{item.ID: messages}); err != nil || changed != want {
			t.Fatalf("%s seen in %v: changed=%v err=%v", item.Title, messages, changed, err)
		}
	}
	say("m1", sail)
	say("m2", sail, mast)
	replies := wantNews(t, store, "told twice", sail, 2)

	seen(true, sail, replies[1]) // the later one leaves the result before it
	if left := wantNews(t, store, "the later one seen", sail, 1); left[0] != replies[0] {
		t.Fatalf("left %v, want the first", left)
	}
	again, err := NewStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	wantNews(t, again, "after a restart", sail, 1)
	seen(true, sail, replies[0])
	wantNews(t, store, "both seen", sail, 0)
	wantNews(t, store, "the sail seen", mast, 1)
	seen(false, sail, replies...)

	clock = clock.Add(toldKept + time.Hour)
	say("m3", sail)
	wantNews(t, store, "a month later", mast, 0)
	wantNews(t, store, "told today", sail, 1)
}

// A rewrite of the timeline gives old replies new rows. What was read for
// news before, seen, unseen or from before the daemon knew news, stays as it is.
func TestARewrittenTimelineBringsNoNewsBack(t *testing.T) {
	store, _, _, threadID := newUserActionService(t)
	clock := store.now()
	store.now = func() time.Time { return clock }
	lamp, kite, boat := mustWorkIn(t, store, "lamp", ThingRef{Name: "The lamp"}), mustWorkIn(t, store, "kite", ThingRef{Name: "The kite"}), mustWorkIn(t, store, "boat", ThingRef{Name: "The boat"})
	say := func(id string, item Work) {
		clock = clock.Add(time.Minute)
		brainSays(t, store, threadID, id, link(item.Title, item)+"\nIt holds.")
	}
	say("m0", boat)
	// The first start with news in a chat there already is.
	store.toldMu.Lock()
	store.told = &toldFile{ReadTo: -1, Unseen: map[string][]Told{}, Read: map[string]time.Time{}}
	store.toldMu.Unlock()
	store.readTold()
	say("m1", lamp)
	say("m2", kite)
	if _, err := store.SeenTold(map[string][]string{lamp.ID: news(t, store, lamp)}); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	items, err := store.readAllTimelineItemsLocked()
	if err == nil {
		items = cloneTimelineItems(items)
		items[0].ID += "-again"
		err = store.rewriteTimelineLocked(items)
	}
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	store.readTold()
	wantNews(t, store, "rewritten", boat, 0)
	wantNews(t, store, "rewritten", lamp, 0)
	wantNews(t, store, "rewritten", kite, 1)
	say("m3", lamp)
	wantNews(t, store, "told again", lamp, 1)
}
