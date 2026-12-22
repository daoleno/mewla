package friends_test

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/friends"
)

var studioInput = friends.StudioInput{Guidance: "g", Identity: "## Beat\ncats", Pet: "p05"}

func needRsvg(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"rsvg-convert", "fc-list"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
}

// onePieceOf is a maker that comes back with one piece of the format.
func onePieceOf(format string) func(string) string {
	return func(string) string {
		piece := map[string]any{"idea": 1, "format": format, "series": "", "text": "Persistence wins.", "scene": "", "captions": []string{}}
		switch format {
		case "comic":
			piece["scene"], piece["captions"] = "GAG: a cat retries a door.", []string{"Error. Try again", "Trying", "Trying", "Result: stable"}
		case "drawing":
			piece["scene"] = "GAG: a cat sits on the sun."
		}
		raw, _ := json.Marshal(map[string]any{"pieces": []any{piece}})
		return string(raw)
	}
}

// fakeGrid is what an image model returns for a comic: four panels, each its
// own colour, with dark borders and a cream gutter.
func fakeGrid(path string) error {
	img := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{251, 246, 234, 255}), image.Point{}, draw.Src)
	for i, fill := range []color.RGBA{{200, 60, 50, 255}, {60, 140, 80, 255}, {60, 90, 190, 255}, {220, 180, 60, 255}} {
		x, y := 12+(i%2)*506, 12+(i/2)*506
		box := image.Rect(x, y, x+494, y+494)
		draw.Draw(img, box, image.NewUniform(color.RGBA{40, 20, 15, 255}), image.Point{}, draw.Src)
		draw.Draw(img, box.Inset(6), image.NewUniform(fill), image.Point{}, draw.Src)
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return png.Encode(file, img)
}

// newDrawingStudio is a studio whose image model answers with fakeGrid.
func newDrawingStudio(model *studioModel) *friends.Studio {
	return &friends.Studio{
		Think: model.ask, MediaAllowed: true, Now: func() time.Time { return time.Date(2026, 12, 4, 23, 0, 0, 0, time.UTC) },
		Draw: func(_ context.Context, _ string, _ friends.Reference, dir string) (string, error) {
			path := filepath.Join(dir, "drawn.png")
			return path, fakeGrid(path)
		},
	}
}

func rate(stop, good int) func(string, []string) string {
	return func(string, []string) string {
		raw, _ := json.Marshal(map[string]any{"pieces": []any{map[string]any{"piece": 1, "stop": stop, "good": good, "critique": "x"}}})
		return string(raw)
	}
}

func TestAComicIsDrawnLetteredByUsAndJudgedAsAReaderSeesIt(t *testing.T) {
	needRsvg(t)
	model := &studioModel{pieces: onePieceOf("comic")}
	var asked, looked []string
	model.critic = func(prompt string, images []string) string {
		asked, looked = append(asked, prompt), images
		return rate(8, 8)("", nil)
	}
	studio := newDrawingStudio(model)
	inner := studio.Draw
	var prompt string
	var reference friends.Reference
	studio.Draw = func(ctx context.Context, p string, r friends.Reference, dir string) (string, error) {
		prompt, reference = p, r
		return inner(ctx, p, r, dir)
	}
	session, err := studio.Create(context.Background(), studioInput, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	piece, ok := session.KeptPiece()
	if !ok || session.Outcome != friends.PlanPost || len(piece.Media) != 1 || session.Drawn != 1 {
		t.Fatalf("session = %+v", session)
	}
	// The image model is shown the pet's fixed sheet and told to write nothing;
	// it never hears the captions.
	if len(reference.Data) == 0 || !strings.HasPrefix(reference.Key, "p05-") || !strings.Contains(prompt, "NO text") || !strings.Contains(prompt, "2x2") || strings.Contains(prompt, "stable") {
		t.Fatalf("prompt = %s, reference = %s", prompt, reference.Key)
	}
	// Read as a script first, then looked at with the captions in the picture.
	if len(asked) != 2 || !strings.Contains(asked[0], "caption under panel 4: Result: stable") || strings.Contains(asked[1], "Result: stable") || len(looked) != 1 {
		t.Fatalf("asked = %q, looked = %v", asked, looked)
	}
	file, err := os.Open(looked[0])
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	img, _, err := image.Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(looked[0], ".jpg") {
		t.Errorf("%s has transparent edges", looked[0])
	}
	// Four panels in reading order, with dark lettering on paper under each.
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	for i, want := range []color.RGBA{{200, 60, 50, 255}, {60, 140, 80, 255}, {60, 90, 190, 255}, {220, 180, 60, 255}} {
		x, y := w*(28+251+(i%2)*521)/1080, h*(28+251+(i/2)*618)/1280
		r, g, b, _ := img.At(x, y).RGBA()
		if near(r>>8, want.R) || near(g>>8, want.G) || near(b>>8, want.B) {
			t.Errorf("panel %d is %d,%d,%d, want %v", i+1, r>>8, g>>8, b>>8, want)
		}
		dark := 0
		for dx := -w / 8; dx < w/8; dx++ {
			for dy := h / 40; dy < h/14; dy++ {
				if r, _, _, _ := img.At(x+dx, y+w*251/1080+dy).RGBA(); r>>8 < 110 {
					dark++
				}
			}
		}
		if dark < 100 {
			t.Errorf("panel %d has no caption under it (%d dark pixels)", i+1, dark)
		}
	}
}

func near(got uint32, want uint8) bool { return got+12 < uint32(want) || got > uint32(want)+12 }

func TestOnlyTheBestScriptsAreDrawn(t *testing.T) {
	model := &studioModel{}
	model.pieces = func(string) string {
		var pieces []any
		for i, scene := range []string{"one", "two", "three", "four"} {
			pieces = append(pieces, map[string]any{"idea": i + 1, "format": "drawing", "text": "Line " + scene, "scene": scene})
		}
		raw, _ := json.Marshal(map[string]any{"pieces": pieces})
		return string(raw)
	}
	model.critic = func(prompt string, images []string) string {
		if len(images) == 0 {
			return `{"pieces":[{"piece":1,"stop":7,"good":7},{"piece":2,"stop":9,"good":8},{"piece":3,"stop":5,"good":8},{"piece":4,"stop":8,"good":8}]}`
		}
		return `{"pieces":[{"piece":2,"stop":6,"good":6,"critique":"flat"},{"piece":4,"stop":8,"good":8,"critique":"lands"}]}`
	}
	session, err := newDrawingStudio(model).Create(context.Background(), studioInput, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if session.Drawn != 2 || session.Kept != 3 {
		t.Fatalf("drawn %d, kept %d: %+v", session.Drawn, session.Kept, session.Pieces)
	}
	want := []string{friends.FateNotDrawn, friends.FateBelowBar, friends.FateBelowBar, friends.FateKept}
	for i, piece := range session.Pieces {
		if piece.Fate != want[i] {
			t.Errorf("piece %d: %s, want %s", i+1, piece.Fate, want[i])
		}
	}
}

func TestAGoodScriptWithABadDrawingIsDrawnOnceMore(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("drawing")}
	looks := 0
	model.critic = func(_ string, images []string) string {
		if len(images) == 0 {
			return rate(8, 8)("", nil)
		}
		if looks++; looks == 1 {
			return `{"pieces":[{"piece":1,"stop":5,"good":5,"fix":"one body, not two","critique":"two bodies"}]}`
		}
		return rate(8, 8)("", nil)
	}
	studio := newDrawingStudio(model)
	inner := studio.Draw
	var prompts []string
	studio.Draw = func(ctx context.Context, p string, r friends.Reference, dir string) (string, error) {
		prompts = append(prompts, p)
		return inner(ctx, p, r, dir)
	}
	session, err := studio.Create(context.Background(), studioInput, t.TempDir())
	if err != nil || session.Kept != 0 || session.Drawn != 2 {
		t.Fatalf("session = %+v, %v", session, err)
	}
	if len(prompts) != 2 || strings.Contains(prompts[0], "one body, not two") || !strings.Contains(prompts[1], "one body, not two") {
		t.Fatalf("prompts = %q", prompts)
	}
	// Only once: a second bad drawing ends it.
	looks, model.critic = 0, func(_ string, images []string) string {
		if len(images) == 0 {
			return rate(8, 8)("", nil)
		}
		return `{"pieces":[{"piece":1,"stop":5,"good":5,"fix":"again","critique":"no"}]}`
	}
	if session, err = studio.Create(context.Background(), studioInput, t.TempDir()); err != nil || session.Kept != -1 || session.Drawn != 2 {
		t.Fatalf("session = %+v, %v", session, err)
	}
}

func TestNoImageConnectionMeansNoDrawingNeverAnotherKindOfOne(t *testing.T) {
	model := &studioModel{}
	model.ideas = func(prompt string) string {
		if !strings.Contains(prompt, "no comics and no drawings") {
			t.Error("the ideas were not told there is no image model")
		}
		return `{"language":"English","ideas":[{"format":"comic","idea":"A door in a field"},{"format":"text","idea":"The longest wait for the shortest word"}]}`
	}
	model.pieces = func(prompt string) string {
		if strings.Contains(prompt, "A door in a field") {
			t.Error("a comic went to the maker")
		}
		return onePieceOf("text")("")
	}
	model.critic = rate(9, 9)
	studio := newDrawingStudio(model)
	studio.CanDraw = func(context.Context) (int, error) { return 0, errors.New("connect Onlora in Extensions") }
	studio.Draw = func(context.Context, string, friends.Reference, string) (string, error) {
		t.Error("asked for a picture")
		return "", errors.New("no")
	}
	session, err := studio.Create(context.Background(), studioInput, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	piece, ok := session.KeptPiece()
	if !ok || len(piece.Media) != 0 || len(session.Troubles) != 1 || !strings.Contains(session.Troubles[0], "connect Onlora") {
		t.Fatalf("session = %+v", session)
	}
}

func TestAnImageServiceThatFailsIsAFailedSittingWithItsCause(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("drawing"), critic: rate(8, 8)}
	studio := newDrawingStudio(model)
	studio.Draw = func(context.Context, string, friends.Reference, string) (string, error) {
		return "", errors.New("Onlora refused generate_image: out of quota")
	}
	session, err := studio.Create(context.Background(), studioInput, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "out of quota") || session.Pieces[0].Fate != friends.FateBroken {
		t.Fatalf("session = %+v, %v", session, err)
	}
}

func TestAPrivateNameInASceneIsNeverSentToBeDrawn(t *testing.T) {
	model := &studioModel{critic: rate(9, 9)}
	private := func(string) string {
		return `{"pieces":[{"idea":1,"format":"drawing","text":"Waiting.","scene":"The cat waits outside the Quillwright office."}]}`
	}
	studio := newDrawingStudio(model)
	studio.Scrub = func(text string) []friends.Finding {
		if len(text) > 500 {
			return []friends.Finding{{Kind: "length", Reason: "too long"}}
		}
		if strings.Contains(text, "Quillwright") {
			return []friends.Finding{{Reason: "a private project name"}}
		}
		return nil
	}
	var drawn atomic.Int32
	studio.Draw = func(context.Context, string, friends.Reference, string) (string, error) {
		drawn.Add(1)
		return "", errors.New("no")
	}
	// A scene longer than a post is no reason: it is not one.
	model.pieces = func(string) string {
		return `{"pieces":[{"idea":1,"format":"drawing","text":"Waiting.","scene":"The cat waits. ` + strings.Repeat("It rains. ", 80) + `"}]}`
	}
	if session, err := studio.Create(context.Background(), studioInput, t.TempDir()); err == nil || drawn.Load() != 1 {
		t.Fatalf("a long scene was not drawn: %+v, %v", session, err)
	}
	drawn.Store(0)
	model.pieces = private
	studio.Private = []string{"bubble", "Quillwright-api"}
	session, err := studio.Create(context.Background(), studioInput, t.TempDir())
	if err != nil || drawn.Load() != 0 || session.Pieces[0].Fate != friends.FateBroken || !strings.Contains(session.Pieces[0].Critique, "not sent to be drawn") {
		t.Fatalf("drawn %d, session = %+v, %v", drawn.Load(), session, err)
	}
	// Private names that are everyday words are said up front, no others.
	if prompt := model.makePrompts[len(model.makePrompts)-1]; !strings.Contains(prompt, "bubble") || strings.Contains(prompt, "Quillwright-api") {
		t.Fatalf("make prompt:\n%s", prompt)
	}
}

func TestAFactAnyoneCouldPostIsNotKeptHoweverWellItScores(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("text")}
	model.critic = func(string, []string) string {
		return `{"pieces":[{"piece":1,"stop":9,"good":9,"anyones":true,"claims":["reindeer eyes turn blue"],"critique":"a well told fact"}]}`
	}
	session, err := newDrawingStudio(model).Create(context.Background(), studioInput, t.TempDir())
	if err != nil || session.Kept != -1 || session.Pieces[0].Fate != friends.FateAnyones || model.count(&model.factChecks) != 0 {
		t.Fatalf("session = %+v, %v", session, err)
	}
}

func TestAStoryAboutItselfMustHaveHappened(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("text")}
	model.critic = func(string, []string) string {
		return `{"pieces":[{"piece":1,"stop":9,"good":9,"story":true,"critique":"true and funny"}]}`
	}
	in := studioInput
	in.Works = []friends.FinishedWork{{ID: "w", Title: "Fix the lamp", Story: []string{"12-04 10:00 asked whether to start", "12-04 10:14 told to start"}}}
	session, err := newDrawingStudio(model).Create(context.Background(), in, t.TempDir())
	if err != nil || session.Kept != 0 {
		t.Fatalf("session = %+v, %v", session, err)
	}
	// The records it is held to are the Work's, and no web is asked.
	if len(model.storyPrompts) != 1 || !strings.Contains(model.storyPrompts[0], "10:14 told to start") || model.count(&model.factChecks) != 0 {
		t.Fatalf("prompts = %q", model.storyPrompts)
	}
	model.story = func(string) string { return `{"happened":false,"reason":"nobody waited 40 minutes"}` }
	session, err = newDrawingStudio(model).Create(context.Background(), in, t.TempDir())
	if err != nil || session.Kept != -1 || session.Pieces[0].Fate != friends.FateUntrue {
		t.Fatalf("session = %+v, %v", session, err)
	}
}

func TestAFactCheckThatCouldNotSearchFailsTheSittingNotThePiece(t *testing.T) {
	f, model := newCreatorFixture(t, true)
	f.auto.Facts = func(context.Context, string, string, string, []string) (json.RawMessage, error) {
		return nil, errors.New(`claude: exited: 403 "the group of this API key is disabled"`)
	}
	f.pass(t)
	log := f.log(t)
	if len(log) != 1 || log[0].Outcome != friends.AutoFailed || !strings.Contains(log[0].Why, "the fact check did not answer") || !strings.Contains(log[0].Why, "403") {
		t.Fatalf("log = %+v", log)
	}
	for _, piece := range log[0].Pieces {
		if piece.Fate == friends.FateWrongFact {
			t.Fatalf("a check that could not look judged the piece: %+v", piece)
		}
	}
	// The one privacy check is what the web step waits for.
	if len(f.myPosts(t)) != 0 || len(drafts(t, f)) != 0 || model.count(&model.checks) != 1 {
		t.Fatal("something went on to be posted")
	}
}

func TestASittingsFolderStaysForAWeekAndIdeasDoNotComeBack(t *testing.T) {
	f, model := newCreatorFixture(t, true)
	model.critic = func(string, []string) string {
		return `{"pieces":[{"piece":1,"stop":5,"good":5,"critique":"meh"},{"piece":2,"stop":5,"good":5,"critique":"meh"}]}`
	}
	f.pass(t)
	log := f.log(t)
	raw, err := os.ReadFile(filepath.Join(log[0].Dir, "session.json"))
	if err != nil || !strings.Contains(string(raw), "Orchard Lane") {
		t.Fatalf("the sitting left nothing to look at: %v", err)
	}
	f.advance(25 * time.Hour)
	f.pass(t)
	if prompt := model.ideaPrompts[1]; !strings.Contains(prompt, "none may come back") || !strings.Contains(prompt, "streets bbbb") {
		t.Fatalf("the ideas did not hear what was tried:\n%s", prompt)
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(log[0].Dir, old, old); err != nil {
		t.Fatal(err)
	}
	*f.clock = time.Date(2026, 12, 6, 23, 30, 0, 0, time.UTC).AddDate(0, 0, 30)
	f.pass(t)
	if _, err := os.Stat(log[0].Dir); !os.IsNotExist(err) {
		t.Fatalf("an old sitting's folder is still there: %v", err)
	}
}

func TestAPictureThatCameOutBrokenIsNeverKept(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("drawing"), critic: func(_ string, images []string) string {
		if len(images) == 0 {
			return rate(8, 8)("", nil)
		}
		return `{"pieces":[{"piece":1,"stop":9,"good":9,"faulty":true,"critique":"its head is cut off"}]}`
	}}
	studio := newDrawingStudio(model)
	inner := studio.Draw
	var prompts []string
	studio.Draw = func(ctx context.Context, p string, r friends.Reference, dir string) (string, error) {
		prompts = append(prompts, p)
		return inner(ctx, p, r, dir)
	}
	session, err := studio.Create(context.Background(), studioInput, t.TempDir())
	if err != nil || session.Kept != -1 || session.Pieces[0].Fate != friends.FateFaulty {
		t.Fatalf("session = %+v, %v", session, err)
	}
	// It is drawn once more, told what was wrong.
	if len(prompts) != 2 || !strings.Contains(prompts[1], "its head is cut off") {
		t.Fatalf("prompts = %q", prompts)
	}
}

func TestWithNoRecentWorkNoMomentIsInvented(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("drawing"), critic: rate(8, 8)}
	in := studioInput
	in.Works = nil
	if _, err := newDrawingStudio(model).Create(context.Background(), in, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if prompt := model.ideaPrompts[0]; !strings.Contains(prompt, "never invent a moment") {
		t.Fatalf("the ideas were not told there is no Work:\n%s", prompt)
	}
}

// The mice's housing problem: an idea in nearly the same words is dropped
// before it is written, the same one in other words is shown to the critic,
// and after sixty days it may come again.
func TestAnIdeaDoesNotComeBackForSixtyDays(t *testing.T) {
	f, model := newCreatorFixture(t, true)
	model.critic = func(string, []string) string {
		return `{"pieces":[{"piece":1,"stop":5,"good":5,"critique":"meh"}]}`
	}
	gist := "the cat builds the mice a house of their own"
	model.ideas = func(string) string {
		return `{"language":"English","ideas":[{"format":"text","gist":"` + gist + `","idea":"A cat is asked to deal with the mice.","why":"warm"}]}`
	}
	var judged []string
	model.critic = func(prompt string, _ []string) string {
		judged = append(judged, prompt)
		return `{"pieces":[{"piece":1,"stop":5,"good":5,"critique":"meh"}]}`
	}
	f.pass(t)
	made := model.makeAsks
	f.advance(25 * time.Hour)
	gist = "The cat builds the mice a house of their own."
	f.pass(t)
	if log := f.log(t); model.makeAsks != made || !strings.Contains(log[len(log)-1].Why, "no idea was new") {
		t.Fatalf("made again: %+v", log)
	}
	f.advance(25 * time.Hour)
	gist = "mice rehoused by order of a landlord with whiskers"
	f.pass(t)
	if n := len(judged); model.makeAsks != made+1 || !strings.Contains(judged[n-1], "builds the mice a house") {
		t.Fatalf("the critic did not hear of the earlier idea: %q", judged)
	}
	f.advance(59 * 24 * time.Hour)
	gist = "the cat builds the mice a house of their own"
	f.pass(t)
	if model.makeAsks != made+2 {
		t.Fatal("sixty days later it may come again")
	}
}

// A night without something that good posts nothing.
func TestAGoodEnoughPictureIsNotGoodEnough(t *testing.T) {
	model := &studioModel{pieces: onePieceOf("drawing"), critic: rate(8, 7)}
	session, err := newDrawingStudio(model).Create(context.Background(), studioInput, t.TempDir())
	if err != nil || session.Kept != -1 || session.Outcome != friends.PlanNothing || session.Pieces[0].Fate != friends.FateBelowBar {
		t.Fatalf("session = %+v, %v", session, err)
	}
}
