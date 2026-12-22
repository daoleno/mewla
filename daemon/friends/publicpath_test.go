package friends_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/friends"
)

// The way from private facts to a public post, held closed at each place a
// review (12-22) found it open.

func hidden(word string) func(string) []friends.Finding {
	return (&friends.Scrubber{Vocabulary: &friends.Vocabulary{Terms: []string{word}}}).Check
}

// drawsInto records every prompt sent to the image service.
func drawsInto(studio *friends.Studio) *[]string {
	var prompts []string
	inner := studio.Draw
	studio.Draw = func(ctx context.Context, p string, r friends.Reference, dir string) (string, error) {
		prompts = append(prompts, p)
		return inner(ctx, p, r, dir)
	}
	return &prompts
}

func TestThePrivacyCheckSeesEverythingTheIdeasSaw(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("text"), critic: rate(9, 9)}
	in := studioInput
	for i := range 25 {
		work := friends.FinishedWork{ID: "w", Title: "Work number " + string(rune('A'+i)), Card: "done"}
		for range 12 {
			work.Story = append(work.Story, strings.Repeat("it waited a while ", 11))
		}
		in.Works = append(in.Works, work)
	}
	in.Voice = []string{"a message only the person wrote"}
	if _, err := newDrawingStudio(model).Create(context.Background(), in, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	last := model.checkPrompts[len(model.checkPrompts)-1]
	if !strings.Contains(last, "Work number A") || !strings.Contains(last, "Work number Y") || !strings.Contains(last, "only the person wrote") {
		t.Fatalf("the check saw a part (%d characters)", len(last))
	}
}

func TestNothingIsDrawnBeforeThePrivacyCheckClearsItsScene(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("drawing"), critic: rate(9, 9)}
	studio := newDrawingStudio(model)
	drawn := drawsInto(studio)
	answer, failure := `{"clean":false,"reason":"it tells of a dispute"}`, error(nil)
	studio.Check = func(_ context.Context, _, prompt, _ string, _ []string) (json.RawMessage, error) {
		if !strings.Contains(prompt, "sits on the sun") {
			t.Errorf("the check did not see the scene:\n%s", prompt)
		}
		return json.RawMessage(answer), failure
	}
	session, err := studio.Create(context.Background(), studioInput, t.TempDir())
	if err != nil || len(*drawn) != 0 || session.Pieces[0].Fate != friends.FateHeld || session.Outcome != friends.PlanNothing {
		t.Fatalf("drawn %d, session = %+v, %v", len(*drawn), session, err)
	}
	// No answer, or half of one, is no clearance either.
	failure = errors.New("timed out")
	if _, err := studio.Create(context.Background(), studioInput, t.TempDir()); err == nil || len(*drawn) != 0 {
		t.Fatalf("drawn %d, %v", len(*drawn), err)
	}
	answer, failure = `{}`, nil
	if session, _ := studio.Create(context.Background(), studioInput, t.TempDir()); len(*drawn) != 0 || session.Kept != -1 {
		t.Fatalf("drawn %d", len(*drawn))
	}
}

func TestACriticsPrivateWordsNeverReachTheImageService(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("drawing"), critic: func(_ string, images []string) string {
		if len(images) == 0 {
			return rate(8, 8)("", nil)
		}
		return `{"pieces":[{"piece":1,"stop":5,"good":5,"fix":"draw the Zephyrine office, not a cat","critique":"no"}]}`
	}}
	studio := newDrawingStudio(model)
	studio.Scrub = hidden("Zephyrine")
	drawn := drawsInto(studio)
	if session, err := studio.Create(context.Background(), studioInput, t.TempDir()); err != nil || len(*drawn) != 1 || session.Kept != -1 {
		t.Fatalf("drawn %q, %v", *drawn, err)
	}
}

func TestHeldBackDraftsReachNoStepThatWritesForOutside(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("text"), critic: rate(9, 9)}
	studio := newDrawingStudio(model)
	studio.Scout = model.ask
	studio.Now = func() time.Time { return time.Date(2026, 12, 5, 23, 0, 0, 0, time.UTC) } // a scout's night
	in := studioInput
	in.Past = []friends.PastPost{{Text: "a public heron"}, {Text: "a secret draft", Waiting: true}, {Text: "a withdrawn post", Deleted: true}}
	if _, err := studio.Create(context.Background(), in, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	for name, prompt := range map[string]string{"scout": model.scoutPrompts[0], "make": model.makePrompts[0], "critic": model.criticPrompts[0]} {
		if !strings.Contains(prompt, "a public heron") || strings.Contains(prompt, "secret draft") || strings.Contains(prompt, "withdrawn post") {
			t.Errorf("%s was shown:\n%s", name, prompt)
		}
	}
}

func TestAPrivateNameIsFoundInsideAChineseSentenceAndInDisguise(t *testing.T) {
	check := (&friends.Scrubber{Vocabulary: &friends.Vocabulary{Terms: []string{"Zephyrine", "青藤计划"}}}).Check
	for _, text := range []string{
		"给Zephyrine画图", "今天Zephyrine又挂了", "我们的青藤计划今天上线", "two Zephyrines met", "Zéphyrine waits", "Zерhуrіne waits", "𝐙𝐞𝐩𝐡𝐲𝐫𝐢𝐧𝐞 waits", "Ｚephyrine等一下",
	} {
		if findings := check(text); len(findings) == 0 {
			t.Errorf("passed: %s", text)
		}
	}
	for _, text := range []string{"青藤爬上了墙，计划赶不上变化", "a zephyr in the reeds", "猫说这是最后一版"} {
		if findings := check(text); len(findings) != 0 {
			t.Errorf("refused %s: %+v", text, findings)
		}
	}
}

func TestAVerdictOnAPieceNotAskedAboutIsIgnored(t *testing.T) {
	// A redraw is judged alone, and the critic numbers its one answer 1: it
	// must not lift the words the critic had turned down.
	model := &studioModel{}
	model.pieces = func(string) string {
		return `{"pieces":[{"idea":1,"format":"text","text":"The moon is 3 km away."},{"idea":2,"format":"drawing","text":"A cat.","scene":"a cat"}]}`
	}
	looks := 0
	model.critic = func(_ string, images []string) string {
		if len(images) == 0 {
			return `{"pieces":[{"piece":2,"stop":8,"good":8,"critique":"draw it"}]}`
		}
		if looks++; looks == 1 {
			return `{"pieces":[{"piece":1,"stop":4,"good":4,"claims":["the moon is 3 km away"],"critique":"false"},{"piece":2,"stop":5,"good":5,"fix":"one tail","critique":"two tails"}]}`
		}
		return `{"pieces":[{"piece":1,"stop":10,"good":10,"critique":"lovely"}]}`
	}
	session, err := newDrawingStudio(model).Create(context.Background(), studioInput, t.TempDir())
	if err != nil || session.Kept != -1 {
		t.Fatalf("session = %+v, %v", session, err)
	}
}

func TestSilenceAboutClaimsIsNotAPass(t *testing.T) {
	for _, facts := range []string{`{}`, `{"claims":[],"text":"","stands":true}`, `{"claims":[],"text":"","stands":false}`, `{"claims":[{"claim":"x","where":"text","verdict":"confirmed"}],"text":"","stands":false}`} {
		model := &studioModel{pieces: onePieceOf("text"), facts: func(string, []string) string { return facts }}
		model.critic = func(string, []string) string {
			return `{"pieces":[{"piece":1,"stop":9,"good":9,"claims":["x"],"critique":"good"}]}`
		}
		if session, err := newDrawingStudio(model).Create(context.Background(), studioInput, t.TempDir()); err != nil || session.Kept != -1 {
			t.Errorf("%s: kept %d, %v", facts, session.Kept, err)
		}
	}
	// A critic that leaves out whether there are claims fails the sitting.
	model := &studioModel{partial: true, pieces: onePieceOf("text"), critic: rate(9, 9)}
	if session, err := newDrawingStudio(model).Create(context.Background(), studioInput, t.TempDir()); err == nil || session.Outcome == friends.PlanPost {
		t.Errorf("session = %+v, %v", session, err)
	}
}

func TestAChartsLabelsAreScrubbedBeforeTheWebStepSeesThem(t *testing.T) {
	needRsvg(t)
	model := &studioModel{critic: rate(9, 9)}
	model.pieces = func(string) string {
		return `{"pieces":[{"idea":1,"format":"chart","text":"Numbers.","chart":{"title":"Zephyrine by month","unit":"n","points":[{"label":"a","value":1},{"label":"b","value":2}],"highlight":1}}]}`
	}
	studio := newDrawingStudio(model)
	studio.Scrub = hidden("Zephyrine")
	session, err := studio.Create(context.Background(), studioInput, t.TempDir())
	if err != nil || model.count(&model.factChecks) != 0 || session.Outcome != friends.PlanRefused {
		t.Fatalf("fact checks %d, session = %+v, %v", model.factChecks, session, err)
	}
}

func TestTurningFriendsOffDuringASittingPostsNothing(t *testing.T) {
	for _, back := range []bool{false, true} {
		f, _ := newCreatorFixture(t, true)
		f.onePiece("A heron stood still.")
		inner := f.model.critic
		f.model.critic = func(prompt string, images []string) string {
			if err := f.local.Disable(); err != nil {
				t.Error(err)
			}
			if back {
				f.enableOn(t)
			}
			return inner(prompt, images)
		}
		f.pass(t)
		if !back {
			f.enableOn(t)
		}
		f.model.critic = rate(1, 1)
		f.advance(time.Hour)
		f.pass(t)
		if posts := f.myPosts(t); len(posts) != 0 {
			t.Fatalf("back on = %v: posts = %+v", back, posts)
		}
	}
}

// Only what the checks cleared goes out: the same words and the same bytes,
// under the rules of today.
func TestWhatWaitsGoesOutOnlyAsItWasCleared(t *testing.T) {
	queue := func(t *testing.T) (*autoFixture, string) {
		f, _ := newCreatorFixture(t, true)
		if err := f.client.Do(context.Background(), "PUT", "/me/auto-post", map[string]any{"media": true}, nil); err != nil {
			t.Fatal(err)
		}
		f.model.pieces, f.model.critic = onePieceOf("drawing"), rate(9, 9)
		f.auto.Draw = newDrawingStudio(f.model).Draw
		path := filepath.Join(f.local.StateDir, "friends", "auto.json")
		// The last post went out a minute ago, so this one waits.
		change(t, path, func(l map[string]any) { l["last_post_at"] = f.clock.Add(-time.Minute) })
		f.pass(t)
		if posts := f.myPosts(t); len(posts) != 0 {
			t.Fatalf("it did not wait: %+v", posts)
		}
		f.model.critic = rate(1, 1)
		return f, path
	}
	waiting := func(l map[string]any) map[string]any { return l["waiting"].([]any)[0].(map[string]any) }
	t.Run("as cleared", func(t *testing.T) {
		f, _ := queue(t)
		f.advance(21 * time.Hour)
		f.pass(t)
		if posts := f.myPosts(t); len(posts) != 1 || len(posts[0].Media) != 1 {
			t.Fatalf("posts = %+v, log = %+v", posts, f.log(t))
		}
	})
	for name, spoil := range map[string]func(map[string]any){
		"an older version's": func(l map[string]any) { delete(waiting(l), "cleared") },
		"older rules":        func(l map[string]any) { waiting(l)["cleared"].(map[string]any)["rules"] = 1 },
		"other words":        func(l map[string]any) { waiting(l)["text"] = "Something else." },
		"another picture": func(l map[string]any) {
			cleared := waiting(l)["cleared"].(map[string]any)
			file := cleared["files"].([]any)[0].(map[string]any)["file"].(string)
			if err := fakeGrid(filepath.Join(cleared["dir"].(string), file)); err != nil {
				t.Error(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, path := queue(t)
			change(t, path, spoil)
			f.advance(21 * time.Hour)
			f.pass(t)
			if posts := f.myPosts(t); len(posts) != 0 {
				t.Fatalf("posts = %+v", posts)
			}
			if kept := drafts(t, f); len(kept) != 1 {
				t.Fatalf("drafts = %+v, log = %+v", kept, f.log(t))
			}
		})
	}
}

func TestADeletionDuringASittingIsKept(t *testing.T) {
	f, _ := newCreatorFixture(t, true)
	f.onePiece("A heron stood still.")
	f.pass(t)
	post := f.myPosts(t)[0]
	f.advance(25 * time.Hour)
	f.model.critic = func(string, []string) string {
		if _, found, err := friends.NewStore(f.local.StateDir).NoteDeleted(post.ID); err != nil || !found {
			t.Errorf("found %v, %v", found, err)
		}
		return rate(1, 1)("", nil)
	}
	f.pass(t)
	if log := f.log(t); log[0].DeletedAt == nil {
		t.Fatalf("the sitting undid it: %+v", log)
	}
}

func change(t *testing.T, path string, edit func(map[string]any)) {
	t.Helper()
	ledger := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &ledger); err != nil {
			t.Fatal(err)
		}
	}
	edit(ledger)
	raw, _ := json.Marshal(ledger)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// The upload takes a while: Friends turned off by then posts nothing.
func TestTurningFriendsOffDuringTheUploadPostsNothing(t *testing.T) {
	f, _ := newCreatorFixture(t, true)
	if err := f.client.Do(context.Background(), "PUT", "/me/auto-post", map[string]any{"media": true}, nil); err != nil {
		t.Fatal(err)
	}
	f.model.pieces, f.model.critic = onePieceOf("drawing"), rate(9, 9)
	f.auto.Draw = newDrawingStudio(f.model).Draw
	f.onUpload = func() {
		if err := f.local.Disable(); err != nil {
			t.Error(err)
		}
	}
	f.pass(t)
	if f.uploads == 0 {
		t.Fatal("nothing was uploaded, so nothing was tried")
	}
	f.onUpload = nil
	f.enableOn(t)
	f.model.critic = rate(1, 1)
	f.advance(time.Hour)
	f.pass(t)
	if posts := f.myPosts(t); len(posts) != 0 {
		t.Fatalf("posts = %+v", posts)
	}
}

// A redraw's instructions leave for the image service like the scene did.
func TestARedrawPassesThePrivacyCheckFirst(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("drawing"), critic: func(_ string, images []string) string {
		if len(images) == 0 {
			return rate(8, 8)("", nil)
		}
		return `{"pieces":[{"piece":1,"stop":5,"good":5,"fix":"the landlord who refused the lease","critique":"no"}]}`
	}}
	model.privacy = func(prompt string) string {
		if strings.Contains(prompt, "landlord") {
			return `{"clean":false,"reason":"a dispute"}`
		}
		return `{"clean":true,"reason":"generic"}`
	}
	studio := newDrawingStudio(model)
	drawn := drawsInto(studio)
	if _, err := studio.Create(context.Background(), studioInput, t.TempDir()); err != nil || len(*drawn) != 1 {
		t.Fatalf("drawn %q, %v", *drawn, err)
	}
}

func TestTheWebStepSeesNothingThePrivacyCheckWouldHold(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("text"), privacy: func(string) string { return `{"clean":false,"reason":"a dispute"}` }}
	model.critic = func(string, []string) string {
		return `{"pieces":[{"piece":1,"stop":9,"good":9,"claims":["x"],"critique":"good"}]}`
	}
	session, err := newDrawingStudio(model).Create(context.Background(), studioInput, t.TempDir())
	if err != nil || model.count(&model.factChecks) != 0 || session.Pieces[0].Fate != friends.FateHeld {
		t.Fatalf("fact checks %d, session = %+v, %v", model.factChecks, session, err)
	}
}

func TestTheCriticHearsOfNoIdeaHeldBack(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("text"), critic: rate(9, 9)}
	in := studioInput
	in.Tried = []friends.IdeaNote{{Gist: "the heron and the clock"}, {Gist: "the landlord and the lease", Held: true}}
	if _, err := newDrawingStudio(model).Create(context.Background(), in, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if critic := model.criticPrompts[0]; !strings.Contains(critic, "heron and the clock") || strings.Contains(critic, "landlord") {
		t.Fatalf("the critic was shown:\n%s", critic)
	}
	if !strings.Contains(model.ideaPrompts[0], "landlord and the lease") {
		t.Fatal("the ideas step did not hear that it was had")
	}
}
