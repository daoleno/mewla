package feed

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// resultRig has one result waiting, which the writer first takes apart.
func resultRig(t *testing.T) (*rig, *[]From) {
	t.Helper()
	r := newRig(t)
	_ = r.Store.change(func(kept *state) error { kept.Enabled = true; return nil })
	r.write.answer = `{"nothing_new":false,"language":"en","things":[` +
		`{"headline":"Kettle 4 is out","facts":"Boils twice as fast.","url":"https://kettles.example/4","talk":"","published":""},` +
		`{"headline":"Made up","facts":"Nowhere.","url":"https://made.example/up","talk":"","published":""}],` +
		`"cards":[{"find":1,"headline":"Kettle 4 is out","why":"Twice as fast."}]}`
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
	if len(from[0].Dropped) != 1 || from[0].Dropped[0].URL != "https://made.example/up" {
		t.Errorf("an address the result does not have: %+v", from[0].Dropped)
	}
	if strings.Contains(r.find.asked, "Kettles daily") || strings.Contains(r.find.asked, secretName) {
		t.Error("the step with the web was given the result: " + r.find.asked)
	}
	if !r.Unread("i1") || r.Unread("i2") {
		t.Error("unread")
	}
	if err := r.Store.Seen(from[0].ID, noon); err != nil || r.Unread("i1") {
		t.Error("looked at, it is still unread", err)
	}
	if len(rounds) != 2 {
		// The day's own round is made beside it, looked at or not.
		t.Errorf("%d rounds", len(rounds))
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
