package feed

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/watch"
)

// Four searches with five finds each, every one on a page of its own.
func plenty(r *rig) {
	r.many(topicsRound)
	answer := r.Find
	searches := 0
	r.Find = func(ctx context.Context, system, prompt, schema string) (json.RawMessage, watch.Usage, error) {
		_, usage, err := answer(ctx, system, prompt, schema)
		r.find.mu.Lock()
		defer r.find.mu.Unlock()
		searches++
		var finds []string
		for i := range 5 {
			address := fmt.Sprintf("https://kettles.example/s%d-%d", searches, i)
			r.pages[address] = r.pages["https://kettles.example/4"]
			finds = append(finds, fmt.Sprintf(`{"topic":1,"headline":"Find %d-%d","facts":"F","url":%q,"published":"2030-03-05"}`, searches, i, address))
		}
		return json.RawMessage(`{"finds":[` + strings.Join(finds, ",") + `]}`), usage, err
	}
	r.Check = func(_ context.Context, _, prompt, _ string) (json.RawMessage, watch.Usage, error) {
		r.check.mu.Lock()
		defer r.check.mu.Unlock()
		r.check.calls++
		var out []string
		for i, part := range strings.Split(prompt, "\nHeadline: ")[1:] {
			headline, _, _ := strings.Cut(part, "\n")
			out = append(out, fmt.Sprintf(`{"find":%d,"holds":%v,"headline":%q,"facts":"F","published":"2030-03-05"}`, i+1, !strings.HasSuffix(headline, "-4"), headline))
		}
		if len(out) > checkEach {
			return nil, watch.Usage{}, fmt.Errorf("%d finds at once", len(out))
		}
		return json.RawMessage(`{"finds":[` + strings.Join(out, ",") + `]}`), watch.Usage{}, nil
	}
}

func TestFindsAreCheckedAFewAtATimeAndWrittenAtOnce(t *testing.T) {
	r := newRig(t)
	plenty(r)
	round := r.make(t)
	if r.check.calls != 8 || r.write.calls != 1 {
		t.Errorf("%d checks, the writer asked %d times", r.check.calls, r.write.calls)
	}
	for search := 1; search <= 4; search++ {
		for i := range 5 {
			told := strings.Contains(r.write.asked, fmt.Sprintf(". Find %d-%d\n", search, i))
			if told != (i != 4) {
				t.Errorf("find %d-%d: the writer has it: %v", search, i, told)
			}
		}
	}
	if len(round.Dropped) < 4 {
		t.Errorf("what does not hold is dropped: %+v", round.Dropped)
	}
}

func TestSomebodyWhoWaitsHasTheFirstCardsBeforeTheOthersAreWritten(t *testing.T) {
	r := newRig(t)
	plenty(r)
	if err := r.Set(true); err != nil { // turned on without a round, one is asked for
		t.Fatal(err)
	}
	r.look(t.Context(), func() []time.Time { return nil }, time.UTC)
	if r.write.calls < 2 || r.write.calls > 3 {
		t.Errorf("the writer was asked %d times: for the first, and for the others", r.write.calls)
	}
}

func TestWhatWasACardIsNotChosenFromAListAgain(t *testing.T) {
	r := newRig(t)
	r.pages["https://paper.example/front"] = Page{Text: strings.Repeat("The front page. ", 60), Links: "Old one <https://a.example/old?utm_source=x> New one <https://a.example/new>"}
	lists := r.lists(t.Context(), []Line{{Topic: "T", Page: "https://paper.example/front"}}, map[string][]string{sameAddress("https://a.example/old"): {"2030-03-01"}})
	if lists[0] != "Old one (shown before) New one <https://a.example/new>" {
		t.Errorf("%q", lists[0])
	}
}

func TestTheNextRoundIsExpectedToCostWhatTheLastOnesDid(t *testing.T) {
	var kept state
	for i := range 12 {
		usd := 1.1
		if i >= 12-hourOf {
			usd = 0.5
		}
		kept.Rounds = append(kept.Rounds, Round{MadeAt: noon.AddDate(0, 0, i-12), Cost: Cost{USD: usd}})
	}
	if hours := kept.hours(usualElse); math.Abs(hours[0].USD-0.5) > 0.001 {
		t.Errorf("a round is expected to take %v", hours[0].USD)
	}
}
