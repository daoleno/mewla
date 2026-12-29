package feed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/watch"
)

// Somebody who goes away pays for nothing: 31 days of a running computer, with a
// restart every day, bring at most one more round, whatever came of the last.
func TestAMonthAwayCostsAtMostOneRound(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*rig, *time.Time)
		// seen: they looked at what there was before they left.
		seen bool
	}{
		"seen the last round": {seen: true},
		"not seen it":         {},
		"rounds fail":         {seen: true, change: func(r *rig, _ *time.Time) { r.write.err = errors.New("no") }},
		"nothing is found":    {seen: true, change: func(r *rig, _ *time.Time) { r.write.answer = `{"cards":[]}` }},
		"offline": {seen: true, change: func(r *rig, _ *time.Time) {
			for _, a := range []*agent{r.read, r.hold, r.find, r.check, r.write} {
				a.err = errors.New("no network")
			}
		}},
		"the daemon stops in the middle": {seen: true, change: func(r *rig, _ *time.Time) {
			r.Find = func(context.Context, string, string, string) (json.RawMessage, watch.Usage, error) {
				r.find.calls++
				return nil, watch.Usage{}, context.Canceled
			}
		}},
		"an action brings its result each day": {seen: true, change: func(r *rig, now *time.Time) {
			r.Results = func(time.Time) []Result {
				day := now.Truncate(24 * time.Hour)
				return []Result{{From: From{Item: "digest", Run: fmt.Sprint(day.Unix()), Title: "Digest"}, Text: "Kettle 4 is out", At: day}}
			}
			r.ToChat = func(From) error { return nil }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			now := noon
			r.Now = func() time.Time { return now }
			calls := func() int { return r.read.calls + r.hold.calls + r.find.calls + r.check.calls + r.write.calls }
			_ = r.Set(true)
			r.look(t.Context(), nobodyWrote, time.UTC)
			one := calls()
			if one != 5 {
				t.Fatalf("a round is %d questions", one)
			}
			if c.seen {
				kept, _ := r.Store.now()
				_ = r.Store.Seen(kept.Rounds[0].ID, now)
			}
			r.Here() // the last of them
			if c.change != nil {
				c.change(r, &now)
			}
			before := calls()
			for ; now.Before(noon.AddDate(0, 0, 31)); now = now.Add(20 * time.Minute) {
				if now.Hour() == 3 && now.Minute() == 0 {
					// Every night a restart, as after an update.
					again := *r
					again.Maker = &Maker{Store: r.Store, Read: r.Read, Hold: r.Hold, Find: r.Find, Check: r.Check, Write: r.Write, Names: r.Names, Open: r.Open, Input: r.Input, Results: r.Results, ToChat: r.ToChat, Now: r.Now}
					r = &again
				}
				r.Maker.look(t.Context(), nobodyWrote, time.UTC)
			}
			if asked := calls() - before; asked > one {
				t.Errorf("a month away took %d questions, a round is %d", asked, one)
			}

			// Back, they have the next at once, while they look.
			for _, a := range []*agent{r.read, r.hold, r.find, r.check, r.write} {
				a.err = nil
			}
			before = calls()
			now = now.Truncate(24 * time.Hour).Add(5 * time.Hour)
			kept, _ := r.Store.now()
			for _, round := range kept.Rounds {
				_ = r.Seen(round.ID)
			}
			r.Here()
			select {
			case <-r.wake():
			default:
				t.Error("their coming back wakes nobody")
			}
			r.Maker.look(t.Context(), nobodyWrote, time.UTC)
			if calls() == before {
				t.Error("nothing is made when they are back")
			}
		})
	}
}

func TestWhoIsThere(t *testing.T) {
	r := newRig(t)
	now := noon
	r.Now = func() time.Time { return now }
	_ = r.Set(true)
	r.look(t.Context(), nobodyWrote, time.UTC)
	kept, _ := r.Store.now()
	_ = r.Store.Seen(kept.Rounds[0].ID, now) // an app left open on the page says so by itself
	now = now.AddDate(0, 0, 1)
	r.Maker.look(t.Context(), nobodyWrote, time.UTC)
	if r.read.calls != 1 {
		t.Fatal("a page left open is not a person")
	}
	// A message is, also one the app did not see.
	r.Maker.look(t.Context(), func() []time.Time { return []time.Time{noon.Add(time.Hour)} }, time.UTC)
	if r.read.calls != 2 {
		t.Fatal("they wrote, and nothing was made")
	}
	if !r.AwaySince(now) || r.AwaySince(noon) {
		t.Error("when they were last there is not known")
	}

	// A feed from before this rule rests too until they are there.
	_ = r.Store.change(func(kept *state) error {
		kept.Tried, kept.Here, kept.Alone = nil, nil, false
		kept.Rounds[1].SeenAt = &now
		return nil
	})
	now = now.AddDate(0, 0, 1)
	r.Maker.look(t.Context(), nobodyWrote, time.UTC)
	if r.read.calls != 2 {
		t.Error("the update made a round for nobody")
	}
}

func TestASmallRound(t *testing.T) {
	r := newRig(t)
	now := noon.Truncate(24 * time.Hour).Add(7*time.Hour + 30*time.Minute)
	r.Now = func() time.Time { return now }
	r.many(topicsRound)
	_ = r.Set(true)
	r.look(t.Context(), nobodyWrote, time.UTC)
	kept, _ := r.Store.now()
	_ = r.Store.Seen(kept.Rounds[0].ID, now)
	ahead := kept.Ahead
	now = now.Truncate(24 * time.Hour).Add(11*time.Hour + 45*time.Minute)
	r.read.asked, r.find.asked, r.write.asked, r.find.calls = "", "", "", 0
	r.look(t.Context(), nobodyWrote, time.UTC)
	kept, _ = r.Store.now()
	last := kept.Rounds[len(kept.Rounds)-1]
	if len(kept.Rounds) != 2 || !last.Small || len(last.Lines) != smallTopics || r.find.calls != smallTopics/topicsEach || len(last.Cards) == 0 || len(last.Cards) > smallCards {
		t.Fatalf("%d rounds, %d searches, %+v", len(kept.Rounds), r.find.calls, last)
	}
	if kept.Ahead == nil || kept.Ahead.At != ahead.At {
		t.Error("a small round takes the topics kept for a pull")
	}
	for what, asked := range map[string]string{"6 topics at most": r.read.asked, "- Topic 1\n": r.read.asked, "5 cards at most": r.write.asked} {
		if !strings.Contains(asked, what) {
			t.Errorf("not said: %q", what)
		}
	}
	if view, _ := r.View(); view.Cost != nil && view.Cost.Week != view.Cost.Days {
		t.Errorf("%+v", view.Cost)
	}
}
