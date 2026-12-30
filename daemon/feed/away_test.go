package feed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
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

// The feed is on by itself. Who never opens it pays for one round at most, however
// much they do with their agent; a computer nobody writes on pays for none.
func TestAnInstallLeftAloneForAMonth(t *testing.T) {
	daily := func(now time.Time) []time.Time {
		var wrote []time.Time
		for day := noon.AddDate(0, 0, -5); !day.After(now); day = day.AddDate(0, 0, 1) {
			wrote = append(wrote, day.Add(-3*time.Hour))
		}
		return wrote
	}
	for name, c := range map[string]struct {
		wrote  func(time.Time) []time.Time
		change func(*rig)
		// most is how many questions are asked, 5 being a round.
		most, rounds int
	}{
		"nobody writes":        {wrote: func(time.Time) []time.Time { return nil }},
		"tried once and left":  {wrote: func(time.Time) []time.Time { return []time.Time{noon.AddDate(0, 0, -1), noon.Add(-time.Hour)} }},
		"writes every day":     {wrote: daily, most: 5, rounds: 1},
		"no agent that can":    {wrote: daily, change: func(r *rig) { r.Ready = func() error { return Plain("no web") } }},
		"the round fails":      {wrote: daily, most: 5, change: func(r *rig) { r.write.err = errors.New("no") }},
		"nothing is found":     {wrote: daily, most: 5, rounds: 1, change: func(r *rig) { r.write.answer = `{"cards":[]}` }},
		"the agent is offline": {wrote: daily, most: 5, change: func(r *rig) { r.read.err = errors.New("no network") }},
		"the daemon stops in the middle": {wrote: daily, most: 5, change: func(r *rig) {
			r.Find = func(context.Context, string, string, string) (json.RawMessage, watch.Usage, error) {
				r.find.calls++
				return nil, watch.Usage{}, context.Canceled
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			now := noon
			r.Now = func() time.Time { return now }
			wrote := func() []time.Time { return c.wrote(now) }
			calls := func() int { return r.read.calls + r.hold.calls + r.find.calls + r.check.calls + r.write.calls }
			// A task of theirs that brings its result to the feed every day has it in the chat.
			told := map[string]bool{}
			r.Results = func(time.Time) []Result {
				var out []Result
				for day := noon.Add(-2 * time.Hour); day.Before(now); day = day.AddDate(0, 0, 1) {
					if run := fmt.Sprint(day.Unix()); !told[run] {
						out = append(out, Result{From: From{Item: "digest", Run: run, Title: "Digest"}, Text: "Kettle 4 is out", At: day})
					}
				}
				return out
			}
			r.ToChat = func(from From) error { told[from.Run] = true; return nil }
			if c.change != nil {
				c.change(r)
			}
			if !r.Store.Enabled() {
				t.Fatal("it is off when nobody touched it")
			}
			for ; now.Before(noon.AddDate(0, 0, 31)); now = now.Add(20 * time.Minute) {
				if now.Hour() == 3 && now.Minute() == 0 {
					again := *r
					again.Maker = &Maker{Store: r.Store, Read: r.Read, Hold: r.Hold, Find: r.Find, Check: r.Check, Write: r.Write, Names: r.Names, Open: r.Open, Input: r.Input, Ready: r.Ready, Results: r.Results, ToChat: r.ToChat, Now: r.Now}
					r = &again
				}
				if c.most > 0 && now.Hour() == 9 {
					r.Here() // they use the app, and not the feed
				}
				r.Maker.look(t.Context(), wrote, time.UTC)
			}
			kept, _ := r.Store.now()
			if calls() > c.most || len(kept.Rounds) != c.rounds {
				t.Errorf("a month cost %d questions and brought %d rounds, not %d and %d", calls(), len(kept.Rounds), c.most, c.rounds)
			}

			if len(told) != 32 {
				t.Errorf("%d of 32 results are in the chat", len(told))
			}

			// Opened, it is theirs: the next comes as for anybody.
			r.Results = nil
			r.Ready = nil
			for _, a := range []*agent{r.read, r.write} {
				a.err = nil
			}
			before := calls()
			if c.rounds > 0 {
				_ = r.Seen(kept.Rounds[0].ID)
			} else {
				_ = r.Again()
			}
			r.Here()
			now = now.Add(24 * time.Hour)
			r.Maker.look(t.Context(), wrote, time.UTC)
			if calls() == before {
				t.Error("nothing is made once they opened it")
			}
		})
	}
}

// Who turned it off keeps it off, also from before it was on by itself.
func TestTheSwitchIsTheirs(t *testing.T) {
	r := newRig(t)
	if err := r.Set(false); err != nil || r.Store.Enabled() {
		t.Fatal("turned off, it is on", err)
	}
	for name, c := range map[string]struct {
		file string
		on   bool
	}{
		"turned off before":            {`{"enabled":false}`, false},
		"turned off, with rounds":      {`{"enabled":false,"reads":true,"rounds":[{"id":"a","made_at":"2030-03-05T07:30:00Z","cards":[]}]}`, false},
		"turned on before":             {`{"enabled":true,"reads":true}`, true},
		"on by itself, somebody there": {`{"enabled":true,"unopened":true,"reads":true,"here":"2030-03-05T07:30:00Z"}`, true},
	} {
		if err := os.WriteFile(r.Store.path(), []byte(c.file), 0o600); err != nil {
			t.Fatal(err)
		}
		if r.Store.Enabled() != c.on {
			t.Errorf("%s: enabled is %v", name, !c.on)
		}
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
