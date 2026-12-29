package feed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/watch"
)

// retelling is a rig whose find is told at second hand by a blog, and whose
// check calls a page retold when its address is the blog's.
func retelling(t *testing.T) (*rig, *agent) {
	t.Helper()
	r := newRig(t)
	const blog = "https://blog.example/kettle-4"
	filler := strings.Repeat("More about kettles. ", 40)
	r.pages[blog] = Page{Published: "2030-03-06", Text: "The maker says Kettle 4 is out. " + filler, Links: "The maker says <https://kettles.example/4> " + filler}
	r.find.answer = strings.Replace(r.find.answer, "https://kettles.example/4", blog, 1)
	source := &agent{answer: `{"finds":[{"find":1,"urls":["https://kettles.example/4"]}]}`}
	find := r.Find
	r.Find = func(ctx context.Context, system, prompt, schema string) (json.RawMessage, watch.Usage, error) {
		if system == sourceSystem {
			return source.ask(ctx, system, prompt, schema)
		}
		return find(ctx, system, prompt, schema)
	}
	r.Check = func(_ context.Context, _, prompt, _ string) (json.RawMessage, watch.Usage, error) {
		r.check.asked += prompt
		retold := strings.Contains(prompt, "Passages of "+blog)
		first := ""
		if retold && strings.Contains(prompt, "<https://kettles.example/4>") {
			first = "https://kettles.example/4"
		}
		day := "2030-03-05"
		if strings.Contains(prompt, "No day here") {
			day = ""
		}
		return json.RawMessage(fmt.Sprintf(`{"finds":[{"find":1,"holds":%v,"headline":"Kettle 4 is out","facts":"Boils twice as fast.","published":%q,"retold":%v,"first":%q}]}`,
			!strings.Contains(prompt, "Another kettle"), day, retold, first)), watch.Usage{}, nil
	}
	return r, source
}

func TestACardGoesToTheFirstSource(t *testing.T) {
	const blog, maker = "https://blog.example/kettle-4", "https://kettles.example/4"
	noLink := func(r *rig) { page := r.pages[blog]; page.Links = page.Text; r.pages[blog] = page }
	for name, c := range map[string]struct {
		change func(*rig, *agent)
		url    string
		day    string
		looks  int
	}{
		"the page links it":         {func(*rig, *agent) {}, maker, "2030-03-05", 0},
		"the page does not link it": {func(r *rig, _ *agent) { noLink(r) }, maker, "2030-03-05", 1},
		"it does not open":          {func(r *rig, _ *agent) { delete(r.pages, maker) }, blog, "2030-03-06", 1},
		"nobody knows it":           {func(r *rig, s *agent) { noLink(r); s.answer = `{"finds":[]}` }, blog, "2030-03-06", 1},
		"the look fails":            {func(r *rig, s *agent) { noLink(r); s.err = errors.New("no answer") }, blog, "2030-03-06", 1},
		"it is the same site":       {func(r *rig, s *agent) { noLink(r); s.answer = strings.Replace(s.answer, maker, blog+"-2", 1) }, blog, "2030-03-06", 1},
		"it does not say the thing": {func(r *rig, _ *agent) {
			r.pages[maker] = Page{Text: "Another kettle. " + strings.Repeat("Nothing here. ", 60)}
		}, blog, "2030-03-06", 0},
		"it has no day of its own": {func(r *rig, _ *agent) {
			r.pages[maker] = Page{Text: "Kettle 4 is out. No day here. " + strings.Repeat("Help. ", 100)}
		}, maker, "2030-03-06", 0},
		"the one looked for is behind": {func(r *rig, s *agent) {
			noLink(r)
			s.answer = strings.Replace(s.answer, `["`, `["https://closed.example/4","`, 1)
		}, maker, "2030-03-05", 1},
	} {
		r, source := retelling(t)
		c.change(r, source)
		round := r.make(t)
		if len(round.Cards) != 1 {
			t.Errorf("%s: %+v", name, round)
			continue
		}
		card := round.Cards[0]
		if first := c.url == maker; card.URL != c.url || card.Source != siteOf(c.url) || card.Retold == first || (card.Via == blog) != first || card.Published != c.day || source.calls != c.looks {
			t.Errorf("%s: %+v after %d looks", name, card, source.calls)
		}
		if strings.Contains(source.asked, secretName) || strings.Contains(source.asked, "choosing one") {
			t.Errorf("%s: the look was told of the person: %s", name, source.asked)
		}
	}
}

func TestAThingShownFromItsFirstSourceDoesNotComeBackRetold(t *testing.T) {
	for _, again := range []string{"https://blog.example/kettle-4", "https://other.example/kettle"} {
		r, _ := retelling(t)
		if err := r.Store.Keep(r.make(t)); err != nil {
			t.Fatal(err)
		}
		r.pages[again] = r.pages["https://blog.example/kettle-4"]
		r.find.answer = strings.Replace(r.find.answer, "https://blog.example/kettle-4", again, 1)
		check := r.Check
		r.Check = func(ctx context.Context, system, prompt, schema string) (json.RawMessage, watch.Usage, error) {
			return check(ctx, system, strings.ReplaceAll(prompt, again, "https://blog.example/kettle-4"), schema)
		}
		if round := r.make(t); len(round.Cards) != 0 || len(round.Dropped) != 1 || round.Dropped[0].Why != shownBefore {
			t.Errorf("%s: %+v", again, round)
		}
	}
}

func TestWhatIsToldAtSecondHandStandsLast(t *testing.T) {
	r := newRig(t)
	round := Round{}
	u := &unfinished{Wrote: true, Written: []written{{Find: 1, Headline: "retold"}, {Find: 2, Headline: "one"}, {Find: 3, Headline: "two"}}, Plan: &plan{}}
	page := Page{Text: "read"}
	finds := []Find{{URL: "https://a.example/1", Retold: true, page: page}, {URL: "https://b.example/1", page: page}, {URL: "https://c.example/1", page: page}}
	if err := r.Maker.write(t.Context(), u, &round, finds, state{}, noon); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, card := range round.Cards {
		got = append(got, card.Headline)
	}
	if strings.Join(got, " ") != "one two retold" {
		t.Error(got)
	}
	if asked := writerPrompt(finds, nil, "", false, state{}, "en", noon); strings.Count(asked, "Told at second hand") != 1 {
		t.Error(asked)
	}
}

func TestTheLinksOfAPageToOthers(t *testing.T) {
	links := "Home <https://blog.example/> about us <https://www.blog.example/about> \nShare <https://social.example/?u=https://blog.example/x> " +
		"the shop <https://shop.example/> \nAs the maker writes in the notes of Kettle 4 <https://kettles.example/4#top> and again <https://kettles.example/4> "
	got := linksOut(links, "https://blog.example/x", "Kettle 4 is out")
	if len(got) != 2 || !strings.Contains(got[0], "<https://kettles.example/4#top>") || !strings.Contains(got[1], "shop.example") {
		t.Errorf("%q", got)
	}
}

func TestAPaperIsReadByItsNumber(t *testing.T) {
	for address, want := range map[string]string{
		"https://www.pnas.org/doi/abs/10.1073/pnas.2535644123?af=R":          "10.1073/pnas.2535644123",
		"http://dx.doi.org/10.1038/s41586-025-09431-y":                       "10.1038/s41586-025-09431-y",
		"https://www.nature.com/articles/s41586-025-09431-y":                 "10.1038/s41586-025-09431-y",
		"https://www.medrxiv.org/content/10.1101/2025.07.22.25332021v2.full": "10.1101/2025.07.22.25332021",
		"https://www.nature.com/news":                                        "",
		"https://kettles.example/10.1/x":                                     "",
	} {
		if got := doiOf(address); got != want {
			t.Errorf("%s: %q", address, got)
		}
	}
	page, err := paperPage([]byte(`{"message":{"title":["Kettles and tea"],"container-title":["Journal of Tea"],"abstract":"<jats:p>Tea is <jats:italic>better</jats:italic>.</jats:p>","published":{"date-parts":[[2030,3,5]]},"resource":{"primary":{"URL":"https://tea.example/1"}}}}`))
	if err != nil || page.Published != "2030-03-05" || page.At != "https://tea.example/1" || !strings.Contains(page.Text, "Journal of Tea") || !strings.Contains(page.Text, "Tea is better") {
		t.Errorf("%+v %v", page, err)
	}
	if page, err := paperPage([]byte(`{"message":{"title":["No abstract"],"published":{"date-parts":[[2030,3]]}}}`)); err == nil {
		t.Errorf("%+v", page)
	}
}

func TestPassagesGoByTheWordsThatAreRareOnThePage(t *testing.T) {
	common := strings.Repeat("Claude Code warning startup lines. "+strings.Repeat("Other changes of the release. ", 16)+"\n", 40)
	page := common + "Notes over 25KB now give a notice.\n" + common
	if got := passages(page, "Claude Code warning startup lines 25KB", 2000); !strings.Contains(got, "over 25KB") {
		t.Error(got)
	}
}
