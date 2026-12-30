package feed

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/watch"
)

// resultRig has one result waiting, which the writer first takes apart.
func resultRig(t *testing.T) (*rig, *[]From) {
	t.Helper()
	r := newRig(t)
	_ = r.Store.change(func(kept *state) error { kept.Enabled, kept.Unopened = true, false; return nil })
	r.write.answer = `{"nothing_new":false,"language":"en","things":[` +
		`{"headline":"Kettle 4 is out","facts":"Boils twice as fast.","personal":false,"url":"https://kettles.example/4","talk":"","published":""},` +
		`{"headline":"Made up","facts":"Nowhere.","personal":false,"url":"https://made.example/up","talk":"","published":""},` +
		`{"headline":"Heard on the radio","facts":"A new spout.","personal":false,"url":"","talk":"","published":""}],` +
		`"cards":[{"find":1,"headline":"Kettle 4 is out","why":"Twice as fast."}]}`
	r.write.usage, r.check.usage = watch.Usage{CostUSD: 0.2, OutputTokens: 9}, watch.Usage{CostUSD: 0.1, OutputTokens: 9}
	r.hold.answer = strings.TrimSuffix(r.hold.answer, "}") + `,"addresses":[{"address":1,"is":"page"}]}`
	// Only results: the feed's own round failed twice today.
	_ = r.Store.change(func(kept *state) error { kept.FailedAt, kept.Failures = &noon, 2; return nil })
	given := &[]From{}
	r.Results = func(since time.Time) []Result {
		if !since.Before(noon) {
			t.Error("asked for nothing")
		}
		return []Result{{From: From{Item: "i1", Run: "run1", Title: "Kettles daily"}, Task: "What is new in kettles", Text: "1. Kettle 4 is out: https://kettles.example/4 for the " + secretName + " office", At: noon}}
	}
	r.ToChat = func(from From) error { *given = append(*given, from); return nil }
	return r, given
}

func (r *rig) looks(t *testing.T) []Round {
	t.Helper()
	r.look(t.Context(), func() []time.Time { return nil }, time.UTC)
	kept, err := r.Store.now()
	if err != nil {
		t.Fatal(err)
	}
	return kept.Rounds
}

func TestAResultBecomesCardsOnceAndNothingOfItGoesToTheWeb(t *testing.T) {
	r, given := resultRig(t)
	r.look(t.Context(), func() []time.Time { return nil }, time.UTC)
	rounds := r.looks(t)
	var from []Round
	for _, round := range rounds {
		if round.From != nil {
			from = append(from, round)
		}
	}
	if len(from) != 1 || len(from[0].Cards) != 1 || from[0].Cards[0].URL != "https://kettles.example/4" || from[0].From.Title != "Kettles daily" || len(*given) != 0 {
		t.Fatalf("%+v given back %v", from, *given)
	}
	if len(from[0].Dropped) != 2 || from[0].Dropped[0].URL != "https://made.example/up" || from[0].More != 2 {
		t.Errorf("what has no card is not said: %d, %+v", from[0].More, from[0].Dropped)
	}
	if strings.Contains(r.find.asked, "Kettles daily") || strings.Contains(r.find.asked, secretName) {
		t.Error("the step with the web was given the result: " + r.find.asked)
	}
	if !strings.Contains(r.write.asked, "They ordered all of this") {
		t.Error("feed.md decides what gets a card: " + r.write.asked)
	}
	if !r.Unread("i1") || r.Unread("i2") {
		t.Error("unread")
	}
	if err := r.Store.Seen(from[0].ID, noon); err != nil || r.Unread("i1") {
		t.Error("looked at, it is still unread", err)
	}
}

func TestAResultTheFeedMakesNothingOfGoesToTheChat(t *testing.T) {
	for name, change := range map[string]func(*rig){
		"its pages do not open": func(r *rig) { r.pages = nil },
		"the agent fails":       func(r *rig) { r.write.err = errors.New("no") },
		"the feed is off":       func(r *rig) { _ = r.Store.SetEnabled(false) },
	} {
		t.Run(name, func(t *testing.T) {
			r, given := resultRig(t)
			change(r)
			r.looks(t)
			if len(*given) != 1 || (*given)[0].Run != "run1" {
				t.Errorf("%v", *given)
			}
		})
	}
	r, given := resultRig(t)
	r.write.answer = `{"nothing_new":true,"language":"en","things":[]}`
	r.looks(t)
	if len(*given) != 0 || r.Unread("i1") {
		t.Errorf("nothing new was told: %v", *given)
	}
}

func spent(t *testing.T, r *rig) float64 {
	t.Helper()
	view, err := r.View()
	if err != nil {
		t.Fatal(err)
	}
	if view.Cost == nil {
		return 0
	}
	return math.Round(view.Cost.Days*100) / 100
}

func TestAResultCutShortGoesOnFromWhatWasPaid(t *testing.T) {
	r, given := resultRig(t)
	check := r.Check
	ctx, stop := context.WithCancel(t.Context())
	r.Check = func(ctx context.Context, _, _, _ string) (json.RawMessage, watch.Usage, error) {
		if got := spent(t, r); got != 0.2 {
			t.Errorf("killed here, it says $%v", got)
		}
		stop()
		return nil, watch.Usage{}, ctx.Err()
	}
	r.look(ctx, func() []time.Time { return nil }, time.UTC)
	r.Check = check
	if rounds := r.looks(t); len(rounds) != 1 || len(rounds[0].Cards) != 1 || len(*given) != 0 {
		t.Fatalf("%+v", rounds)
	}
	// Taken apart once, checked twice (the first of unknown cost), written once.
	if r.write.calls != 2 || r.hold.calls != 1 || spent(t, r) != 0.5 {
		t.Errorf("%d written, %d held, $%v", r.write.calls, r.hold.calls, spent(t, r))
	}
	if r.Store.readKept(r.Store.resultPath()) != nil {
		t.Error("the steps are still there")
	}
}

func TestAChatThatCannotTakeAResultCostsNothingMore(t *testing.T) {
	for name, change := range map[string]func(*rig){
		"no thing in it":  func(r *rig) { r.write.answer = `{"nothing_new":false,"language":"en","things":[]}` },
		"the check fails": func(r *rig) { r.check.err = errors.New("no") },
	} {
		t.Run(name, func(t *testing.T) {
			r, given := resultRig(t)
			change(r)
			take := r.ToChat
			r.ToChat = func(From) error { return errors.New("disk") }
			for range 3 {
				r.looks(t)
			}
			was := spent(t, r)
			r.ToChat = take
			r.Results = once(r.Results, given)
			r.looks(t)
			r.looks(t)
			if r.write.calls != 1 || r.check.calls > 1 || was == 0 || spent(t, r) != was || len(*given) != 1 {
				t.Errorf("asked %d and %d times, $%v then $%v, given %d", r.write.calls, r.check.calls, was, spent(t, r), len(*given))
			}
		})
	}
}

// once is the calendar, which has a result no more once the chat took it.
func once(results func(time.Time) []Result, given *[]From) func(time.Time) []Result {
	return func(since time.Time) []Result {
		if len(*given) > 0 {
			return nil
		}
		return results(since)
	}
}

func TestSwitchedOffTheFeedGivesBackWhatWasNotLookedAt(t *testing.T) {
	for _, seen := range []bool{false, true} {
		r, given := resultRig(t)
		round := r.looks(t)[0]
		if seen {
			_ = r.Store.Seen(round.ID, noon)
		}
		_ = r.Set(false)
		was := spent(t, r)
		rounds := r.looks(t)
		if want := map[bool]int{false: 1, true: 0}[seen]; len(*given) != want || len(rounds) != 1-want {
			t.Errorf("seen %v: given %d, %d rounds", seen, len(*given), len(rounds))
		}
		_ = r.Store.SetEnabled(true)
		if got := spent(t, r); got != 0.5 {
			t.Errorf("seen %v: $%v, then $%v", seen, was, got)
		}
	}
}

func TestAnOldResultGoesToTheChatUnread(t *testing.T) {
	r, given := resultRig(t)
	all := r.Results
	r.Results = func(since time.Time) []Result {
		out := all(since)
		out[0].At = noon.Add(-resultGood - time.Hour)
		return out
	}
	if r.looks(t); len(*given) != 1 || r.write.calls != 0 {
		t.Errorf("%v, asked %d", *given, r.write.calls)
	}
}

// The person's own mail can be in a result: nothing of it is opened that may
// act, and one thing about them alone sends it all to the chat.
func TestNothingThatActsIsOpened(t *testing.T) {
	booking := `{"headline":"Your booking waits","facts":"Confirm it.","personal":%s,"url":"https://pension.example/stay/12","talk":"","published":""}`
	for name, one := range map[string]struct{ personal, is string }{"the taker says so": {"true", "page"}, "the address does": {"false", "personal"}} {
		t.Run(name, func(t *testing.T) {
			r, given := resultRig(t)
			r.write.answer = `{"nothing_new":false,"language":"en","things":[` + strings.Replace(booking, "%s", one.personal, 1) + `]}`
			r.hold.answer = `{"addresses":[{"address":1,"is":"` + one.is + `"}]}`
			r.Results = func(time.Time) []Result {
				return []Result{{From: From{Item: "i1", Run: "run1"}, Text: "https://pension.example/stay/12", At: noon}}
			}
			r.Open = func(_ context.Context, address string) (Page, error) {
				t.Error("opened " + address)
				return Page{}, errors.New("no")
			}
			if r.looks(t); len(*given) != 1 {
				t.Errorf("%v", *given)
			}
		})
	}
	for address, plain := range map[string]bool{
		"https://news.ycombinator.com/item?id=46412345":                         true,
		"https://www.reddit.com/r/PostgreSQL/comments/1ptabcd/slow_queries/":    true,
		"https://twitter.com/somebody/status/2137276318526148657":               true,
		"https://github.com/golang/go/issues/77001":                             true,
		"https://example.com/2026/12/how-to-cancel-a-subscription?utm_source=x": true,
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ":                           true,
		"https://pension.example.net/bookings/confirm?code=K7Q2-11":             false,
		"https://pension.example.net/confirm/77":                                false,
		"https://letters.example.com/unsubscribe?u=8821&token=9f3c1a":           false,
		"https://letters.example.com/unsubscribe.php?id=8821":                   false,
		"https://click.letters.example.com/a/b":                                 false,
		"https://accounts.example.com/x":                                        false,
		"https://app.example.com/i/9f3c1a7be2d04c55a1b2c3d4":                    false,
		"https://app.example.com/i/0f8fad5b-d9cb-469f-a165-70867728950e":        false,
		"https://user:pass@example.com/":                                        false,
		"https://example.com:8443/":                                             false,
		"mailto:somebody@example.com":                                           false,
	} {
		if plainAddress(address) != plain {
			t.Errorf("%s: plain is %v", address, !plain)
		}
	}
}
