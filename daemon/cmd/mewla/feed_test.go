package main

import (
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/calendar"
	"github.com/daoleno/mewla/daemon/feed"
	"github.com/daoleno/mewla/daemon/friends"
)

func TestBrainIsToldOfTheFeedOnlyWhileItIsOn(t *testing.T) {
	stateDir := t.TempDir()
	store := feed.NewStore(stateDir)
	for _, on := range []bool{false, true, false} {
		if err := store.SetEnabled(on); err != nil {
			t.Fatal(err)
		}
		if got := brainTurnContext(stateDir, "")["mewla.feed"]; (got == feed.BrainLine) != on {
			t.Errorf("on=%v: %q", on, got)
		}
	}
}

func TestWhatTheReaderIsGivenOfThePerson(t *testing.T) {
	at := time.Date(2030, 3, 5, 9, 0, 0, 0, time.UTC)
	long := strings.Repeat("字", feedAskedEach+50)
	var words []brain.PersonsWord
	for i := range 100 {
		words = append(words, brain.PersonsWord{At: at.Add(time.Duration(i) * time.Minute), Text: long})
	}
	words = append(words, brain.PersonsWord{At: at.Add(2 * time.Hour), Text: "the last"})
	asked := feedAsked(words)
	if len(asked) != feedAskedRunes/feedAskedEach+1 || asked[len(asked)-1].Text != "the last" || !asked[0].At.Before(asked[1].At) || len([]rune(asked[0].Text)) != feedAskedEach {
		t.Errorf("%d messages, the last %q", len(asked), asked[len(asked)-1].Text)
	}
	soon, far := at.Add(48*time.Hour), at.Add(90*24*time.Hour)
	items := []calendar.Item{
		{Title: "Trip to Kyoto", Kind: calendar.KindEvent, StartAt: &soon},
		{Title: "Next season", Kind: calendar.KindEvent, StartAt: &far},
		{Title: "Cancelled", Kind: calendar.KindEvent, StartAt: &soon, Status: calendar.StatusCancelled},
		{Title: "Agents' job", Kind: calendar.KindScheduledAction, DueAt: &soon},
	}
	if got := feedCalendar(items, at, time.UTC); len(got) != 1 || !strings.Contains(got[0], "Trip to Kyoto") {
		t.Errorf("%q", got)
	}
}

func TestWhatOfATopicIsHeldBack(t *testing.T) {
	scrub := (&friends.Scrubber{Vocabulary: &friends.Vocabulary{Terms: []string{"research-notes"}}}).Check
	maker := newFeedMaker(feed.NewStore(t.TempDir()), "", t.TempDir(), func() string { return "claude" }, scrub)
	names := []string{"Lin", "青禾"}
	for topic, private := range map[string]bool{
		"New electric kettles":                  false,
		"Node.js 30 and what changes in it":     false,
		"Kettles for Lin":                       true,
		"青禾的新功能":                                true,
		"who is anna@kettles.example":           true,
		"kettles sk-abcdefghijklmnop":           true,
		"Linen from Portugal":                   false,
		"AI research notes published this week": false, // a folder's name, which the holder judges
	} {
		if got := maker.Private(topic, names); (len(got) > 0) != private {
			t.Errorf("%q: %v", topic, got)
		}
	}
	if got := maker.Folders("AI research notes published this week"); len(got) != 1 {
		t.Errorf("%v", got)
	}
}
