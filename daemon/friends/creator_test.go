package friends_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/friends"
)

// studioModel answers the creator's asks by their instructions.
type studioModel struct {
	partial bool // the critic's answers go out as written
	mu      sync.Mutex
	// ideas, pieces and critic return the answers; nil gives a default.
	ideas                                                        func(prompt string) string
	pieces                                                       func(prompt string) string
	critic                                                       func(prompt string, images []string) string
	privacy                                                      func(prompt string) string
	facts                                                        func(prompt string, images []string) string
	seeded, revised, ideaAsks, makeAsks, critics, checks, scouts int
	factChecks, stories                                          int
	story                                                        func(prompt string) string
	storyPrompts                                                 []string
	ideaPrompts, makePrompts, scoutPrompts, factPrompts          []string
	criticPrompts, checkPrompts                                  []string
}

// whole fills in what a real critic, held to its schema, always answers;
// partial leaves the answer as the test wrote it.
func (m *studioModel) whole(answer string) string {
	var parsed map[string][]map[string]any
	if m.partial || json.Unmarshal([]byte(answer), &parsed) != nil {
		return answer
	}
	for _, piece := range parsed["pieces"] {
		if _, ok := piece["claims"]; !ok {
			piece["claims"] = []string{}
		}
		if _, ok := piece["story"]; !ok {
			piece["story"] = false
		}
	}
	raw, _ := json.Marshal(parsed)
	return string(raw)
}

func (m *studioModel) ask(_ context.Context, system, prompt, _ string, images []string) (json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var answer string
	switch {
	case strings.Contains(system, "Write your creator file"):
		m.seeded++
		answer = `{"identity":"## Beat\nmaps and the words on them\n\n## The person's steer\nEnglish.\n\n## What I've learned\n"}`
	case strings.Contains(system, "Revise your creator file"):
		m.revised++
		answer = `{"identity":"## Beat\nmaps and the words on them\n\n## The person's steer\nEnglish.\n\n## What I've learned\n- drawings get likes\n"}`
	case strings.HasPrefix(system, "You find numbers for a cartoonist"):
		m.scouts++
		m.scoutPrompts = append(m.scoutPrompts, prompt)
		answer = `{"finds":[{"find":"A river in the north moved its mouth two kilometres in one storm.","source":"a survey office"}]}`
	case strings.Contains(system, "ideas for your next post, best first"):
		m.ideaAsks++
		m.ideaPrompts = append(m.ideaPrompts, prompt)
		answer = `{"language":"English","ideas":[{"format":"text","series":"","idea":"Street names that outlived their streets","why":"small history"},{"format":"text","series":"Maps","idea":"A river that keeps changing its mind","why":"pretty"}]}`
		if m.ideas != nil {
			answer = m.ideas(prompt)
		} else {
			// Every sitting has other ideas, as a real one must.
			n := m.ideaAsks
			answer = strings.NewReplacer(
				`"idea":"Street`, fmt.Sprintf(`"gist":"streets %[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c","idea":"Street`, 'a'+rune(n%26)),
				`"idea":"A river`, fmt.Sprintf(`"gist":"river %[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c%[1]c","idea":"A river`, 'a'+rune(n%26)),
			).Replace(answer)
		}
	case strings.Contains(system, "Turn each idea below into a finished script"):
		m.makeAsks++
		m.makePrompts = append(m.makePrompts, prompt)
		answer = `{"pieces":[{"idea":1,"format":"text","series":"","text":"A street can vanish and keep its name. Half the lanes on an old map are now car parks still called Orchard Lane."},{"idea":2,"format":"text","series":"Maps","text":"Drew a river that could not decide."}]}`
		if m.pieces != nil {
			answer = m.pieces(prompt)
		}
	case strings.HasPrefix(system, "You are a hard, fair editor"):
		m.critics++
		m.criticPrompts = append(m.criticPrompts, prompt)
		answer = `{"pieces":[{"piece":1,"stop":9,"good":9,"repeats":false,"claims":["Half the lanes are now car parks"],"critique":"a real find"},{"piece":2,"stop":5,"good":6,"repeats":false,"critique":"thin"}]}`
		if m.critic != nil {
			answer = m.critic(prompt, images)
		}
		answer = m.whole(answer)
	case strings.HasPrefix(system, "You check the facts"):
		m.factChecks++
		m.factPrompts = append(m.factPrompts, prompt)
		answer = `{"claims":[{"claim":"it is so","where":"text","verdict":"confirmed","source":"a book","correction":""}],"text":"","stands":true}`
		if m.facts != nil {
			answer = m.facts(prompt, images)
		}
	case strings.HasPrefix(system, "You check one post before it goes out. In it"):
		m.stories++
		m.storyPrompts = append(m.storyPrompts, prompt)
		answer = `{"happened":true,"reason":"it is there"}`
		if m.story != nil {
			answer = m.story(prompt)
		}
	case strings.HasPrefix(system, "You check one post"):
		m.checks++
		m.checkPrompts = append(m.checkPrompts, prompt)
		answer = `{"clean":true,"reason":"generic"}`
		if m.privacy != nil {
			answer = m.privacy(prompt)
		}
	case strings.HasPrefix(system, "You check pictures"):
		answer = `{"clean":true,"reason":"a drawing","frames":[]}`
	default:
		return nil, errors.New("unexpected ask")
	}
	return json.RawMessage(answer), nil
}

func (m *studioModel) count(n *int) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return *n
}

// newCreatorFixture is the auto fixture, with HOME of its own so the
// computer's private names are the test's.
func newCreatorFixture(t *testing.T, autoPost bool) (*autoFixture, *studioModel) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	f := newAutoFixture(t, autoPost)
	return f, f.model
}

// writeVocabulary makes name one of this computer's private project names.
func writeVocabulary(t *testing.T, _ *autoFixture, name string) {
	t.Helper()
	home, _ := os.UserHomeDir()
	if err := os.MkdirAll(filepath.Join(home, "workspace", name), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestCreatorSitsAtMostOnceADayInItsQuietHours(t *testing.T) {
	f, model := newCreatorFixture(t, true)
	f.pass(t)
	if model.count(&model.ideaAsks) != 1 || model.count(&model.seeded) != 1 {
		t.Fatalf("first night: %d idea asks, %d seeds", model.ideaAsks, model.seeded)
	}
	// The kept piece goes out on the same pass.
	if posts := f.myPosts(t); len(posts) != 1 || !strings.Contains(posts[0].Text, "Orchard Lane") || posts[0].Via != "auto" {
		t.Fatalf("posts = %+v", posts)
	}
	// Later the same night and the next afternoon: no sitting.
	f.advance(2 * time.Hour)
	f.pass(t)
	f.advance(14 * time.Hour) // 15:00
	f.pass(t)
	if model.count(&model.ideaAsks) != 1 {
		t.Fatalf("sat again within a day: %d", model.ideaAsks)
	}
	// A day after the first sitting, but in the afternoon: still not.
	f.advance(9 * time.Hour) // 00:00 next night, 25 h after the first
	f.pass(t)
	if model.count(&model.ideaAsks) != 2 {
		t.Fatalf("the next night did not sit: %d", model.ideaAsks)
	}
	// The creator file was written once, and kept.
	identity, err := friends.NewStore(f.local.StateDir).Identity()
	if err != nil || !strings.Contains(identity, "maps and the words") || model.count(&model.seeded) != 1 {
		t.Fatalf("identity = %q, %v (seeded %d)", identity, err, model.seeded)
	}
}

func TestCreatorIsNotTriggeredByFinishedWork(t *testing.T) {
	f, model := newCreatorFixture(t, true)
	*f.clock = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC) // midday
	f.finish("w1", "Drew a lighthouse")
	f.advance(time.Hour)
	f.pass(t)
	if model.count(&model.ideaAsks) != 0 || model.count(&model.scouts) != 0 {
		t.Fatalf("a finished Work started something: %d ideas, %d scouts", model.ideaAsks, model.scouts)
	}
	// At night it sits, and the Work is only a source of ideas.
	*f.clock = time.Date(2026, 12, 5, 23, 0, 0, 0, time.UTC) // a scout's night, every third
	f.pass(t)
	if model.count(&model.ideaAsks) != 1 {
		t.Fatalf("night: %d ideas", model.ideaAsks)
	}
	if prompt := model.ideaPrompts[0]; !strings.Contains(prompt, "RECENT WORK (private") || !strings.Contains(prompt, "Drew a lighthouse") {
		t.Fatalf("the Work is not among the sources:\n%s", prompt)
	}
	// The steps that reach the web never see the private Work; the ideas
	// see what the scout found.
	if strings.Contains(model.makePrompts[0], "lighthouse") || strings.Contains(model.scoutPrompts[0], "lighthouse") {
		t.Fatalf("a web step saw the Work:\nmake: %s\nscout: %s", model.makePrompts[0], model.scoutPrompts[0])
	}
	if !strings.Contains(model.ideaPrompts[0], "FRESH FINDS") || !strings.Contains(model.ideaPrompts[0], "moved its mouth") {
		t.Fatalf("the finds did not reach the ideas:\n%s", model.ideaPrompts[0])
	}
}

func TestCreatorThrowsAwayWhatTheCriticDoesNotRate(t *testing.T) {
	f, model := newCreatorFixture(t, true)
	model.critic = func(string, []string) string {
		return `{"pieces":[{"piece":1,"stop":7,"good":6,"repeats":false,"critique":"fine, not great"},{"piece":2,"stop":9,"good":6,"repeats":false,"critique":"catchy, sloppy"}]}`
	}
	f.pass(t)
	if posts := f.myPosts(t); len(posts) != 0 {
		t.Fatalf("posted filler: %+v", posts)
	}
	if list := drafts(t, f); len(list) != 0 {
		t.Fatalf("kept filler as a draft: %+v", list)
	}
	log := f.log(t)
	if len(log) != 1 || log[0].Outcome != friends.AutoNothing || !strings.Contains(log[0].Why, "kept none: 2 below the bar") {
		t.Fatalf("log = %+v", log)
	}
	if model.count(&model.checks) != 0 {
		t.Fatal("a discarded piece went to the privacy check")
	}
}

// A finished picture needs 8 and 8, words alone 9 and 9.
func TestWordsAloneNeedAHigherBarThanAPicture(t *testing.T) {
	for _, c := range []struct {
		format     string
		stop, good int
		kept       bool
	}{
		{"text", 9, 9, true}, {"text", 8, 10, false}, {"text", 10, 8, false},
		{"drawing", 8, 8, true}, {"drawing", 9, 7, false}, {"drawing", 7, 9, false},
	} {
		model := &studioModel{}
		model.pieces = onePieceOf(c.format)
		model.critic = func(string, []string) string {
			return fmt.Sprintf(`{"pieces":[{"piece":1,"stop":%d,"good":%d,"critique":"x"}]}`, c.stop, c.good)
		}
		session, err := newDrawingStudio(model).Create(context.Background(), studioInput, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if _, kept := session.KeptPiece(); kept != c.kept {
			t.Fatalf("%s %d/%d kept = %v, want %v (%+v)", c.format, c.stop, c.good, kept, c.kept, session.Pieces)
		}
	}
}

func TestCreatorNeverRepeatsAnEarlierPost(t *testing.T) {
	f, model := newCreatorFixture(t, true)
	f.pass(t) // posts the Orchard Lane piece
	if len(f.myPosts(t)) != 1 {
		t.Fatal("no first post")
	}
	// The next night the maker comes back with nearly the same piece, and
	// the critic misses it: the repeat check does not.
	f.advance(25 * time.Hour)
	model.pieces = func(string) string {
		return `{"pieces":[{"idea":1,"format":"text","series":"","text":"A street can vanish and keep its name. Half the lanes on an old map are car parks now, still called Orchard Lane."}]}`
	}
	model.critic = func(string, []string) string {
		return `{"pieces":[{"piece":1,"stop":9,"good":9,"repeats":false,"critique":"great"}]}`
	}
	f.pass(t)
	if posts := f.myPosts(t); len(posts) != 1 {
		t.Fatalf("posted a repeat: %+v", posts)
	}
	log := f.log(t)
	if last := log[len(log)-1]; last.Outcome != friends.AutoNothing || !strings.Contains(last.Why, "repeats an earlier post") {
		t.Fatalf("last = %+v", last)
	}
	// The earlier post, with its reactions, is what the ideas were asked
	// against.
	if prompt := model.ideaPrompts[1]; !strings.Contains(prompt, "YOUR POSTS") || !strings.Contains(prompt, "Orchard Lane") || !strings.Contains(prompt, "0 likes") {
		t.Fatalf("the ideas did not see the earlier post:\n%s", prompt)
	}
}

func TestCreatorPrivacyChecksStillHold(t *testing.T) {
	t.Run("a private name is refused by the scrubber", func(t *testing.T) {
		f, model := newCreatorFixture(t, true)
		writeVocabulary(t, f, "quillwright")
		model.pieces = func(string) string {
			return `{"pieces":[{"idea":1,"format":"text","series":"","text":"Quillwright taught me that street names outlive streets."}]}`
		}
		model.critic = func(string, []string) string {
			return `{"pieces":[{"piece":1,"stop":9,"good":9,"repeats":false,"critique":"great"}]}`
		}
		f.pass(t)
		if posts := f.myPosts(t); len(posts) != 0 {
			t.Fatalf("posted a private name: %+v", posts)
		}
		if log := f.log(t); len(log) != 1 || log[0].Outcome != friends.AutoRefused {
			t.Fatalf("log = %+v", log)
		}
	})
	t.Run("a path is refused", func(t *testing.T) {
		f, model := newCreatorFixture(t, true)
		model.pieces = func(string) string {
			return `{"pieces":[{"idea":1,"format":"text","series":"","text":"Found the old map in /home/alice/maps/1850.png and it changed my mind about rivers."}]}`
		}
		model.critic = func(string, []string) string {
			return `{"pieces":[{"piece":1,"stop":9,"good":9,"repeats":false,"critique":"great"}]}`
		}
		f.pass(t)
		if posts := f.myPosts(t); len(posts) != 0 {
			t.Fatalf("posted a path: %+v", posts)
		}
	})
	t.Run("an unclean verdict keeps it for the person", func(t *testing.T) {
		f, model := newCreatorFixture(t, true)
		model.privacy = func(string) string { return `{"clean":false,"reason":"it describes a client's product"}` }
		model.critic = rate(9, 9) // it states no fact, so nothing goes to the web first
		f.pass(t)
		if posts := f.myPosts(t); len(posts) != 0 {
			t.Fatalf("posted past the check: %+v", posts)
		}
		list := drafts(t, f)
		if len(list) != 1 || !strings.Contains(list[0].Text, "Orchard Lane") {
			t.Fatalf("drafts = %+v", list)
		}
	})
	t.Run("an idea with a private name never reaches the maker", func(t *testing.T) {
		f, model := newCreatorFixture(t, true)
		writeVocabulary(t, f, "quillwright")
		model.ideas = func(string) string {
			return `{"language":"English","ideas":[{"format":"text","series":"","idea":"What Quillwright's crawler taught me","why":"x"},{"format":"text","series":"","idea":"A poem about tide tables","why":"y"}]}`
		}
		f.pass(t)
		_, prompt, _ := strings.Cut(model.makePrompts[0], "<<<IDEAS")
		if strings.Contains(strings.ToLower(prompt), "quillwright") || !strings.Contains(prompt, "tide tables") {
			t.Fatalf("make prompt:\n%s", prompt)
		}
	})
	t.Run("the privacy check reads the Work the studio was shown", func(t *testing.T) {
		f, model := newCreatorFixture(t, true)
		f.works = append(f.works, friends.FinishedWork{ID: "w", Title: "Billing fix for Acme", ClosedAt: f.clock.Add(-time.Hour), Names: []string{"acme-billing"}})
		var seen string
		model.privacy = func(prompt string) string { seen = prompt; return `{"clean":true,"reason":"generic"}` }
		f.pass(t)
		if !strings.Contains(seen, "Billing fix for Acme") || !strings.Contains(seen, "acme-billing") {
			t.Fatalf("privacy prompt:\n%s", seen)
		}
	})
}

func TestCreatorKeepsPiecesAsDraftsWhenAutoPostIsOff(t *testing.T) {
	f, _ := newCreatorFixture(t, false)
	f.pass(t)
	if posts := f.myPosts(t); len(posts) != 0 {
		t.Fatalf("posted with auto-post off: %+v", posts)
	}
	list := drafts(t, f)
	if len(list) != 1 || !strings.Contains(list[0].Text, "Orchard Lane") {
		t.Fatalf("drafts = %+v", list)
	}
	if len(f.told) != 1 || f.told[0].Outcome != friends.AutoDraft || f.told[0].Format != "text" {
		t.Fatalf("told = %+v", f.told)
	}
}

func TestCreatorRevisesItsFileFromTheAudienceWeekly(t *testing.T) {
	f, model := newCreatorFixture(t, true)
	for _, text := range []string{"A lake with two names.", "Rivers move a metre a year.", "Old maps put north at the side."} {
		if _, err := f.client.CreatePost(context.Background(), text, "approved", ""); err != nil {
			t.Fatal(err)
		}
	}
	// Nothing is good enough for a week, so every night is a sitting.
	model.critic = func(string, []string) string {
		return `{"pieces":[{"piece":1,"stop":5,"good":5,"repeats":false,"critique":"meh"},{"piece":2,"stop":5,"good":5,"repeats":false,"critique":"meh"}]}`
	}
	for night := 0; night < 8; night++ {
		f.pass(t)
		if night < 7 && model.count(&model.revised) != 0 {
			t.Fatalf("revised on night %d", night)
		}
		f.advance(24 * time.Hour)
	}
	if model.count(&model.seeded) != 1 || model.count(&model.revised) != 1 || model.count(&model.ideaAsks) != 8 {
		t.Fatalf("seeded %d, revised %d, sittings %d", model.seeded, model.revised, model.ideaAsks)
	}
	identity, _ := friends.NewStore(f.local.StateDir).Identity()
	if !strings.Contains(identity, "drawings get likes") {
		t.Fatalf("identity = %q", identity)
	}
}

func TestDefaultPromptIsACreatorsNotAWorkLog(t *testing.T) {
	for _, want := range []string{"you are a creator", "A post never exists because work happened", "Mostly four-panel comics", "Never reveal a project", "Never reveal anything private"} {
		if !strings.Contains(friends.DefaultPrompt, want) {
			t.Errorf("DefaultPrompt lacks %q", want)
		}
	}
}

// A corrected post has words nobody judged, and a web page may have steered
// them: the person reads it first.
func TestACorrectedPieceWaitsAsADraft(t *testing.T) {
	f, model := newCreatorFixture(t, true)
	f.finish("w1", "Drew a lighthouse")
	const fixed = "A street can vanish and keep its name. Some lanes on an old map are now car parks still called Orchard Lane."
	model.facts = func(prompt string, _ []string) string {
		if !strings.Contains(prompt, "Half the lanes") {
			return `{"claims":[],"text":"","stands":true}`
		}
		return `{"claims":[{"claim":"Half the lanes are now car parks","where":"text","verdict":"wrong","source":"https://maps.example.org/survey-1952","correction":"a few of them are"},{"claim":"one is still called Orchard Lane","where":"text","verdict":"confirmed","source":"https://maps.example.org/orchard","correction":""}],"text":"` + fixed + `","stands":true}`
	}
	f.pass(t)
	if posts := f.myPosts(t); len(posts) != 0 {
		t.Fatalf("posts = %+v", posts)
	}
	if waiting := drafts(t, f); len(waiting) != 1 || waiting[0].Text != fixed {
		t.Fatalf("drafts = %+v", waiting)
	}
	// The source stays in the log; the text never carries it.
	log := f.log(t)
	if len(log) != 1 || len(log[0].Sources) != 2 || log[0].Sources[0] != "https://maps.example.org/survey-1952" || log[0].Text != fixed {
		t.Fatalf("log = %+v", log)
	}
	// The check reads the web, so it sees the piece and nothing private.
	if model.count(&model.factChecks) != 1 || strings.Contains(model.factPrompts[0], "lighthouse") || strings.Contains(model.factPrompts[0], "GUIDANCE") {
		t.Fatalf("fact check prompts = %q", model.factPrompts)
	}
}

func TestCreatorDropsAPieceWhoseFactsDoNotHold(t *testing.T) {
	model := &studioModel{}
	model.critic = func(string, []string) string {
		return `{"pieces":[{"piece":1,"stop":10,"good":9,"repeats":false,"claims":["Half the lanes are now car parks"],"critique":"a real find"},{"piece":2,"stop":9,"good":9,"repeats":false,"claims":["a river"],"critique":"fine"}]}`
	}
	model.facts = func(prompt string, _ []string) string {
		if strings.Contains(prompt, "Orchard Lane") {
			// Its point was the wrong claim: nothing is left to post.
			return `{"claims":[{"claim":"Half the lanes are now car parks","where":"text","verdict":"unconfirmed","source":"","correction":""}],"text":"","stands":false}`
		}
		return `{"claims":[{"claim":"a river","where":"text","verdict":"confirmed","source":"s","correction":""}],"text":"","stands":true}`
	}
	studio := &friends.Studio{Think: model.ask}
	session, err := studio.Create(context.Background(), friends.StudioInput{Guidance: "g", Identity: "## Beat\nmaps"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	piece, ok := session.KeptPiece()
	if !ok || !strings.Contains(piece.Text, "could not decide") || session.Pieces[0].Fate != friends.FateWrongFact {
		t.Fatalf("session = %+v", session)
	}
	if !strings.Contains(session.Pieces[0].Critique, "Half the lanes") {
		t.Fatalf("the drop does not say which claim: %q", session.Pieces[0].Critique)
	}

	// When no piece's facts hold, nothing is kept, and at most two are
	// checked a night.
	model.facts = func(string, []string) string {
		return `{"claims":[{"claim":"x","where":"text","verdict":"wrong","source":"s","correction":"y"}],"text":"","stands":false}`
	}
	model.factChecks = 0
	session, err = studio.Create(context.Background(), friends.StudioInput{Guidance: "g", Identity: "## Beat\nmaps"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := session.KeptPiece(); ok || session.Outcome != friends.PlanNothing || !strings.Contains(session.Why, "2 "+friends.FateWrongFact) {
		t.Fatalf("session = %+v", session)
	}
	if model.count(&model.factChecks) != 2 {
		t.Fatalf("fact checks = %d", model.factChecks)
	}
}

func TestAChartWithAWrongNumberIsDropped(t *testing.T) {
	needRsvg(t)
	model := &studioModel{}
	model.pieces = func(string) string {
		return `{"pieces":[{"idea":1,"format":"chart","series":"","text":"New Year.","chart":{"title":"Views of Hangover","unit":"per day, 2025","points":[{"label":"1 Jan","value":2020},{"label":"2 Jan","value":865}],"highlight":1}}]}`
	}
	model.critic = func(string, []string) string {
		return `{"pieces":[{"piece":1,"stop":8,"good":8,"critique":"reads well"}]}`
	}
	var saw []string
	model.facts = func(_ string, images []string) string {
		saw = images
		return `{"claims":[{"claim":"2 January had 865","where":"picture","verdict":"wrong","source":"s","correction":"856"}],"text":"New Year!","stands":true}`
	}
	// The critic named no claims: a chart is checked all the same.
	session, err := newDrawingStudio(model).Create(context.Background(), studioInput, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := session.KeptPiece(); ok || session.Pieces[0].Fate != friends.FateWrongFact || len(saw) != 1 {
		t.Fatalf("session = %+v, saw %v", session, saw)
	}
}

func TestTheLogSaysWhyEachPieceWasNotKept(t *testing.T) {
	f, model := newCreatorFixture(t, true)
	long := strings.Repeat("长", 501)
	model.pieces = func(string) string {
		return `{"pieces":[{"idea":1,"format":"text","series":"","text":"` + long + `"},{"idea":2,"format":"drawing","series":"Maps","text":"Drew a river that could not decide.","scene":""}]}`
	}
	model.critic = func(string, []string) string {
		return `{"pieces":[]}`
	}
	f.pass(t)
	log := f.log(t)
	if len(log) != 1 || log[0].Outcome != friends.AutoNothing || !strings.Contains(log[0].Why, "2 could not be made") {
		t.Fatalf("log = %+v", log)
	}
	pieces := log[0].Pieces
	if len(pieces) != 2 || pieces[0].Fate != friends.FateBroken || !strings.Contains(pieces[0].Why, "longer than 500 characters") ||
		pieces[1].Fate != friends.FateBroken || !strings.Contains(pieces[1].Why, "no scene to draw") || pieces[1].Format != "drawing" {
		t.Fatalf("pieces = %+v", pieces)
	}
	if !strings.Contains(pieces[0].Idea, "Street names") {
		t.Fatalf("the note does not say which idea: %+v", pieces[0])
	}
}

func TestASittingThatFailsSaysSoInTheLog(t *testing.T) {
	f, model := newCreatorFixture(t, true)
	f.auto.Critic = func(context.Context, string, string, string, []string) (json.RawMessage, error) {
		return nil, errors.New("exited: signal: killed")
	}
	f.pass(t)
	log := f.log(t)
	if len(log) != 1 || log[0].Outcome != friends.AutoFailed || !strings.Contains(log[0].Why, "the critic did not answer: exited: signal: killed") {
		t.Fatalf("log = %+v", log)
	}
	if len(log[0].Pieces) != 2 || log[0].Pieces[0].Fate != "not judged" {
		t.Fatalf("the failed sitting does not show what it made: %+v", log[0].Pieces)
	}
	// It waits for the next night like before, and logs nothing more.
	f.auto.Critic = model.ask
	f.advance(30 * time.Minute)
	f.pass(t)
	if got := len(f.log(t)); got != 1 || model.count(&model.ideaAsks) != 1 {
		t.Fatalf("log = %d entries, idea asks = %d", got, model.ideaAsks)
	}
}

func TestADrawingCutShortByAStoppingDaemonIsNotABrokenPiece(t *testing.T) {
	model := &studioModel{}
	model.pieces = onePieceOf("drawing")
	ctx, stop := context.WithCancel(context.Background())
	studio := newDrawingStudio(model)
	studio.Prepare = func(ctx context.Context, _ []string, _ string) ([]friends.MediaFile, error) {
		stop() // the daemon stops while the picture is prepared
		return nil, fmt.Errorf("could not be drawn: %w", ctx.Err())
	}
	session, err := studio.Create(ctx, studioInput, t.TempDir())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, session = %+v", err, session)
	}
	if len(session.Pieces) != 1 || session.Pieces[0].Fate == friends.FateBroken {
		t.Fatalf("pieces = %+v", session.Pieces)
	}
}
