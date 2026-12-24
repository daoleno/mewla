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

// Seen in Chat is that reply only; opened, or shown under New, is all of the
// thing. It outlives the daemon, and an old chat is no news to a new one.
func TestNewsIsSeenOnce(t *testing.T) {
	store, _, _, threadID := newUserActionService(t)
	clock := store.now()
	store.now = func() time.Time { return clock }
	sail := mustWorkIn(t, store, "sail", ThingRef{Name: "The boat"})
	thing := mustThings(t, store)[0]
	mast := mustWorkIn(t, store, "mast", ThingRef{ID: thing.ID})
	other := mustWorkIn(t, store, "lamp", ThingRef{Name: "The lamp"})
	say := func(id string, items ...Work) string {
		clock = clock.Add(time.Minute)
		body := ""
		for _, item := range items {
			body += link(item.Title, item) + "\nIt holds.\n\n"
		}
		brainSays(t, store, threadID, id, body)
		told, err := store.Told()
		if err != nil {
			t.Fatal(err)
		}
		return told[items[0].ID].MessageID
	}
	seen := func(want bool, message string, items ...Work) {
		t.Helper()
		ids := []string{}
		for _, item := range items {
			ids = append(ids, item.ID)
		}
		if changed, err := store.SeenTold(ids, message); err != nil || changed != want {
			t.Fatalf("seen %v: changed=%v err=%v", ids, changed, err)
		}
	}
	first := say("m1", sail)
	second := say("m2", sail, mast, other)
	seen(false, first, sail) // a later reply is still news
	seen(true, second, sail)
	if got := toldIDs(t, store); len(got) != 2 {
		t.Fatalf("after one part: %v", got)
	}
	again, err := NewStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	if got := toldIDs(t, again); len(got) != 2 {
		t.Fatalf("after a restart: %v", got)
	}
	seen(true, "", sail) // the boat was opened: the mast's news with it
	if got := toldIDs(t, store); !slices.Equal(got, []string{other.ID}) {
		t.Fatalf("after opening the boat: %v", got)
	}
	seen(false, "", sail)

	clock = clock.Add(toldKept + time.Hour)
	brainSays(t, store, threadID, "m3", "Nothing to add.")
	if got := toldIDs(t, store); len(got) != 0 {
		t.Fatalf("a month later: %v", got)
	}
}
