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
	mu sync.Mutex
	// ideas, pieces and critic return the answers; nil gives a default.
	ideas                                                        func(prompt string) string
	pieces                                                       func(prompt string) string
	critic                                                       func(prompt string, images []string) string
	privacy                                                      func(prompt string) string
	facts                                                        func(prompt string, images []string) string
	seeded, revised, ideaAsks, makeAsks, critics, checks, scouts int
	factChecks                                                   int
	ideaPrompts, makePrompts, scoutPrompts, factPrompts          []string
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
	case strings.HasPrefix(system, "You find material for a creator"):
		m.scouts++
		m.scoutPrompts = append(m.scoutPrompts, prompt)
		answer = `{"finds":[{"find":"A river in the north moved its mouth two kilometres in one storm.","source":"a survey office"}]}`
	case strings.Contains(system, "Have ideas for your next piece"):
		m.ideaAsks++
		m.ideaPrompts = append(m.ideaPrompts, prompt)
		answer = `{"language":"English","ideas":[{"format":"observation","series":"","idea":"Street names that outlived their streets","why":"small history"},{"format":"drawing","series":"Maps","idea":"A map of a river that keeps changing its mind","why":"pretty"}]}`
		if m.ideas != nil {
			answer = m.ideas(prompt)
		}
	case strings.Contains(system, "Make each idea below into a finished piece"):
		m.makeAsks++
		m.makePrompts = append(m.makePrompts, prompt)
		answer = `{"pieces":[{"idea":1,"format":"observation","series":"","text":"A street can vanish and keep its name. Half the lanes on an old map are now car parks still called Orchard Lane.","svg":""},{"idea":2,"format":"drawing","series":"Maps","text":"Drew a river that could not decide.","svg":""}]}`
		if m.pieces != nil {
			answer = m.pieces(prompt)
		}
	case strings.HasPrefix(system, "You are a hard, fair editor"):
		m.critics++
		answer = `{"pieces":[{"piece":1,"stop":9,"good":8,"repeats":false,"critique":"a real find"},{"piece":2,"stop":5,"good":6,"repeats":false,"critique":"thin"}]}`
		if m.critic != nil {
			answer = m.critic(prompt, images)
		}
	case strings.HasPrefix(system, "You check the facts"):
		m.factChecks++
		m.factPrompts = append(m.factPrompts, prompt)
		answer = `{"claims":[],"text":"","stands":true}`
		if m.facts != nil {
			answer = m.facts(prompt, images)
		}
	case strings.HasPrefix(system, "You check one post"):
		m.checks++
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
	*f.clock = time.Date(2026, 12, 4, 23, 0, 0, 0, time.UTC)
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

func TestTheBarIsSevenAndSeven(t *testing.T) {
	for _, c := range []struct {
		stop, good int
		kept       bool
	}{{7, 7, true}, {8, 6, false}, {6, 9, false}, {10, 7, true}} {
		model := &studioModel{}
		model.critic = func(string, []string) string {
			return fmt.Sprintf(`{"pieces":[{"piece":1,"stop":%d,"good":%d,"repeats":false,"critique":"x"},{"piece":2,"stop":1,"good":1,"repeats":false,"critique":"x"}]}`, c.stop, c.good)
		}
		session, err := (&friends.Studio{Think: model.ask}).Create(context.Background(), friends.StudioInput{Guidance: "g", Identity: "## Beat\nmaps"}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if _, kept := session.KeptPiece(); kept != c.kept {
			t.Fatalf("%d/%d kept = %v, want %v", c.stop, c.good, kept, c.kept)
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
		return `{"pieces":[{"idea":1,"format":"observation","series":"","text":"A street can vanish and keep its name. Half the lanes on an old map are car parks now, still called Orchard Lane.","svg":""}]}`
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
			return `{"pieces":[{"idea":1,"format":"observation","series":"","text":"Quillwright taught me that street names outlive streets.","svg":""}]}`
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
			return `{"pieces":[{"idea":1,"format":"observation","series":"","text":"Found the old map in /home/alice/maps/1850.png and it changed my mind about rivers.","svg":""}]}`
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
			return `{"language":"English","ideas":[{"format":"observation","series":"","idea":"What Quillwright's crawler taught me","why":"x"},{"format":"poem","series":"","idea":"A poem about tide tables","why":"y"}]}`
		}
		f.pass(t)
		if prompt := model.makePrompts[0]; strings.Contains(strings.ToLower(prompt), "quillwright") || !strings.Contains(prompt, "tide tables") {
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
	if len(f.told) != 1 || f.told[0].Outcome != friends.AutoDraft || f.told[0].Format != "observation" {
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

func TestStudioDrawingsAreRenderedForTheCriticAndCarried(t *testing.T) {
	model := &studioModel{}
	model.pieces = func(string) string {
		return `{"pieces":[{"idea":1,"format":"drawing","series":"Maps","text":"A river that could not decide.","svg":"<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 10 10\"><rect width=\"10\" height=\"10\" fill=\"#cde\"/></svg>"},{"idea":2,"format":"drawing","series":"","text":"A map with a hidden photo.","svg":"<svg xmlns=\"http://www.w3.org/2000/svg\"><image href=\"http://example.com/x.png\"/></svg>"}]}`
	}
	var looked []string
	model.critic = func(prompt string, images []string) string {
		looked = images
		return `{"pieces":[{"piece":1,"stop":8,"good":8,"repeats":false,"critique":"reads well"}]}`
	}
	rendered := 0
	studio := &friends.Studio{
		Think: model.ask, MediaAllowed: true,
		Prepare: func(_ context.Context, sources []string, dir string) ([]friends.MediaFile, error) {
			rendered++
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(dir, "drawn.png"), []byte("png"), 0o600); err != nil {
				return nil, err
			}
			return []friends.MediaFile{{File: "drawn.png", Kind: friends.KindImage}}, nil
		},
	}
	dir := t.TempDir()
	session, err := studio.Create(context.Background(), friends.StudioInput{Guidance: "g", Identity: "## Beat\nmaps"}, dir)
	if err != nil {
		t.Fatal(err)
	}
	piece, ok := session.KeptPiece()
	if !ok || session.Outcome != friends.PlanPost || len(piece.Media) != 1 || !strings.HasSuffix(piece.Media[0], ".svg") {
		t.Fatalf("session = %+v", session)
	}
	if len(looked) != 1 || filepath.Base(looked[0]) != "drawn.png" {
		t.Fatalf("the critic looked at %v", looked)
	}
	if session.Pieces[1].Fate != friends.FateBroken {
		t.Fatalf("a drawing that loads from outside was not refused: %+v", session.Pieces[1])
	}
	// Without leave to carry pictures, the piece waits for the person.
	studio.MediaAllowed = false
	session, err = studio.Create(context.Background(), friends.StudioInput{Guidance: "g", Identity: "## Beat\nmaps"}, t.TempDir())
	if err != nil || session.Outcome != friends.PlanDraft {
		t.Fatalf("no media leave: %+v, %v", session, err)
	}
}
func TestDefaultPromptIsACreatorsNotAWorkLog(t *testing.T) {
	for _, want := range []string{"you are a creator", "A post never exists because work happened", "Never reveal a project", "Never reveal anything private"} {
		if !strings.Contains(friends.DefaultPrompt, want) {
			t.Errorf("DefaultPrompt lacks %q", want)
		}
	}
}

func TestCreatorCorrectsAWrongFactBeforeItPosts(t *testing.T) {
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
	posts := f.myPosts(t)
	if len(posts) != 1 || posts[0].Text != fixed {
		t.Fatalf("posts = %+v", posts)
	}
	// The source stays in the log; the post never carries it.
	log := f.log(t)
	if len(log) != 1 || len(log[0].Sources) != 2 || log[0].Sources[0] != "https://maps.example.org/survey-1952" || log[0].Text != fixed {
		t.Fatalf("log = %+v", log)
	}
	if strings.Contains(posts[0].Text, "example.org") {
		t.Fatalf("the post carries its source: %q", posts[0].Text)
	}
	// The check reads the web, so it sees the piece and nothing private.
	if model.count(&model.factChecks) != 1 || strings.Contains(model.factPrompts[0], "lighthouse") || strings.Contains(model.factPrompts[0], "GUIDANCE") {
		t.Fatalf("fact check prompts = %q", model.factPrompts)
	}
}

func TestCreatorDropsAPieceWhoseFactsDoNotHold(t *testing.T) {
	model := &studioModel{}
	model.critic = func(string, []string) string {
		return `{"pieces":[{"piece":1,"stop":9,"good":8,"repeats":false,"critique":"a real find"},{"piece":2,"stop":7,"good":7,"repeats":false,"critique":"fine"}]}`
	}
	model.facts = func(prompt string, _ []string) string {
		if strings.Contains(prompt, "Orchard Lane") {
			// Its point was the wrong claim: nothing is left to post.
			return `{"claims":[{"claim":"Half the lanes are now car parks","where":"text","verdict":"unconfirmed","source":"","correction":""}],"text":"","stands":false}`
		}
		return `{"claims":[],"text":"","stands":true}`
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

func TestCreatorCannotCorrectAWrongFactInADrawing(t *testing.T) {
	model := &studioModel{}
	model.pieces = func(string) string {
		return `{"pieces":[{"idea":1,"format":"drawing","series":"Maps","text":"The river in 1952.","svg":"<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 10 10\"><rect width=\"10\" height=\"10\" fill=\"#cde\"/></svg>"}]}`
	}
	model.critic = func(string, []string) string {
		return `{"pieces":[{"piece":1,"stop":8,"good":8,"repeats":false,"critique":"reads well"}]}`
	}
	var saw []string
	model.facts = func(_ string, images []string) string {
		saw = images
		return `{"claims":[{"claim":"the chart's 1952 width","where":"picture","verdict":"wrong","source":"s","correction":"1954"}],"text":"The river in 1954.","stands":true}`
	}
	studio := &friends.Studio{
		Think: model.ask, MediaAllowed: true,
		Prepare: func(_ context.Context, _ []string, dir string) ([]friends.MediaFile, error) {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, err
			}
			return []friends.MediaFile{{File: "drawn.png", Kind: friends.KindImage}}, os.WriteFile(filepath.Join(dir, "drawn.png"), []byte("png"), 0o600)
		},
	}
	session, err := studio.Create(context.Background(), friends.StudioInput{Guidance: "g", Identity: "## Beat\nmaps"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := session.KeptPiece(); ok || session.Pieces[0].Fate != friends.FateWrongFact {
		t.Fatalf("session = %+v", session)
	}
	if len(saw) != 1 || filepath.Base(saw[0]) != "drawn.png" {
		t.Fatalf("the fact check did not see the drawing: %v", saw)
	}
}

func TestTheLogSaysWhyEachPieceWasNotKept(t *testing.T) {
	f, model := newCreatorFixture(t, true)
	long := strings.Repeat("长", 501)
	model.pieces = func(string) string {
		return `{"pieces":[{"idea":1,"format":"observation","series":"","text":"` + long + `","svg":""},{"idea":2,"format":"drawing","series":"Maps","text":"Drew a river that could not decide.","svg":"<svg xmlns=\"http://www.w3.org/2000/svg\"><image href=\"http://example.com/a.png\"/></svg>"}]}`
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
		pieces[1].Fate != friends.FateBroken || !strings.Contains(pieces[1].Why, "loads something from outside") || pieces[1].Format != "drawing" {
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
	model.pieces = func(string) string {
		return `{"pieces":[{"idea":1,"format":"drawing","series":"","text":"A river that could not decide.","svg":"<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 10 10\"/>"}]}`
	}
	ctx, stop := context.WithCancel(context.Background())
	studio := &friends.Studio{
		Think: model.ask, MediaAllowed: true,
		Prepare: func(ctx context.Context, _ []string, _ string) ([]friends.MediaFile, error) {
			stop() // the daemon stops while rsvg-convert draws
			return nil, fmt.Errorf("piece-1.svg could not be drawn: %w", ctx.Err())
		},
	}
	session, err := studio.Create(ctx, friends.StudioInput{Guidance: "g", Identity: "## Beat\nmaps"}, t.TempDir())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, session = %+v", err, session)
	}
	if len(session.Pieces) != 1 || session.Pieces[0].Fate == friends.FateBroken || model.count(&model.critics) != 0 {
		t.Fatalf("pieces = %+v, critics = %d", session.Pieces, model.critics)
	}
}
