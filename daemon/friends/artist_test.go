package friends

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeOnlora struct {
	calls   []string
	allowed map[string]bool
	left    int
	ends    time.Time
	picture string
	slow    int // get_job answers before the picture is there
	fail    string
	flaky   int // orders the engine fails first, refunded
	billed  string
	deaf    int // get_job calls that time out first
}

func (o *fakeOnlora) call(_ context.Context, _ string, tool string, args map[string]any) (json.RawMessage, error) {
	o.calls = append(o.calls, tool)
	answer := func(v any) (json.RawMessage, error) {
		raw, err := json.Marshal(map[string]any{"structuredContent": v})
		return raw, err
	}
	job := func(status string) map[string]any {
		return map[string]any{"assets": []any{}, "jobs": []any{map[string]any{"id": "job_1", "status": status}}}
	}
	done := map[string]any{"assets": []any{map[string]any{"id": "img_9", "url": o.picture}}, "jobs": []any{map[string]any{"id": "job_1", "status": "succeeded"}}}
	switch tool {
	case "get_quota":
		return answer(map[string]any{"left": o.left, "periodEnd": o.ends})
	case "create_project":
		return answer(map[string]any{"id": "prj_1", "title": "Mewla Friends"})
	case "add_asset":
		if args["project_id"] != "prj_1" || args["base64"] == "" {
			return nil, errors.New("bad add_asset")
		}
		return answer(map[string]any{"asset": map[string]any{"id": "img_sheet"}})
	case "generate_image":
		if o.fail != "" {
			return json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"` + o.fail + `"}]}`), nil
		}
		item := args["items"].([]map[string]any)[0]
		if refs := item["references"].([]string); len(refs) != 1 || refs[0] != "img_sheet" {
			return nil, errors.New("drawn without the sheet")
		}
		if o.flaky > 0 {
			o.flaky--
			return answer(map[string]any{"assets": []any{}, "jobs": []any{map[string]any{"id": "job_1", "status": "failed", "error": map[string]any{"code": "engine", "message": "fetch failed", "retryable": true, "billed": o.billed}}}})
		}
		if o.slow > 0 {
			return answer(job("running"))
		}
		return answer(done)
	case "get_job":
		if o.deaf > 0 {
			o.deaf--
			return nil, errors.New("Onlora did not answer within 2m0s")
		}
		if o.slow--; o.slow > 0 {
			return answer(job("running"))
		}
		return answer(done)
	}
	return nil, errors.New("unexpected tool " + tool)
}

func newFakeArtist(t *testing.T) (*Artist, *fakeOnlora) {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		img := image.NewRGBA(image.Rect(0, 0, 8, 8))
		img.Set(1, 1, color.Black)
		_ = png.Encode(w, img)
	}))
	t.Cleanup(server.Close)
	onlora := &fakeOnlora{left: 60, picture: server.URL + "/a.png", allowed: map[string]bool{"create_project": true, "add_asset": true, "generate_image": true, "get_job": true, "get_quota": true}}
	return &Artist{
		Accounts: func(context.Context) ([]ArtistAccount, error) {
			return []ArtistAccount{{ID: "a1", Allowed: onlora.allowed}}, nil
		},
		Call:      onlora.call,
		StatePath: filepath.Join(t.TempDir(), "artist.json"), HTTP: server.Client(),
	}, onlora
}

func TestArtistDrawsWithOneFixedSheetUploadedOnce(t *testing.T) {
	artist, onlora := newFakeArtist(t)
	sheet, err := PetReference("p05")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		path, err := artist.Draw(context.Background(), "a cat", sheet, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if raw, _ := os.ReadFile(path); sniff(raw) != "png" {
			t.Fatalf("%s is no picture", path)
		}
	}
	if got := strings.Join(onlora.calls, " "); got != "create_project add_asset generate_image generate_image" {
		t.Fatalf("calls = %s", got)
	}
	// A picture that takes longer is waited for.
	onlora.calls, onlora.slow = nil, 2
	if _, err := artist.Draw(context.Background(), "a cat", sheet, t.TempDir()); err != nil || strings.Join(onlora.calls, " ") != "generate_image get_job get_job" {
		t.Fatalf("calls = %v, %v", onlora.calls, err)
	}
	// A refused prompt keeps the project.
	onlora.fail = "the prompt was refused"
	if _, err := artist.Draw(context.Background(), "a cat", sheet, t.TempDir()); err == nil {
		t.Fatal("a refused prompt drew")
	}
	onlora.calls, onlora.fail = nil, ""
	if _, err := artist.Draw(context.Background(), "a cat", sheet, t.TempDir()); err != nil || onlora.calls[0] != "generate_image" {
		t.Fatalf("calls = %v, %v", onlora.calls, err)
	}
	// One that is gone says so, and the next picture starts from a new one.
	onlora.fail = "the project is archived"
	if _, err := artist.Draw(context.Background(), "a cat", sheet, t.TempDir()); err == nil || !strings.Contains(err.Error(), "the project is archived") {
		t.Fatalf("err = %v", err)
	}
	onlora.calls, onlora.fail = nil, ""
	if _, err := artist.Draw(context.Background(), "a cat", sheet, t.TempDir()); err != nil || onlora.calls[0] != "create_project" {
		t.Fatalf("calls = %v, %v", onlora.calls, err)
	}
}

func TestArtistSaysWhyItCannotDraw(t *testing.T) {
	artist, onlora := newFakeArtist(t)
	if _, err := artist.Ready(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Two a night while the images last to the period's end, else one.
	for _, c := range []struct{ left, days, want int }{{60, 0, 2}, {60, 20, 2}, {38, 20, 1}, {artistReserve + 1, 0, 1}} {
		onlora.left, onlora.ends = c.left, time.Now().Add(time.Duration(c.days)*24*time.Hour)
		if n, err := artist.Ready(context.Background()); err != nil || n != c.want {
			t.Fatalf("%d left for %d days: %d, %v", c.left, c.days, n, err)
		}
	}
	onlora.left = artistReserve
	if _, err := artist.Ready(context.Background()); err == nil || !strings.Contains(err.Error(), "kept for the person") {
		t.Fatalf("low quota: %v", err)
	}
	onlora.allowed["generate_image"] = false
	if _, err := artist.Ready(context.Background()); err == nil || !strings.Contains(err.Error(), "generate_image") {
		t.Fatalf("a tool switched off: %v", err)
	}
	artist.Accounts = func(context.Context) ([]ArtistAccount, error) { return nil, nil }
	if _, err := artist.Ready(context.Background()); err == nil || !strings.Contains(err.Error(), "no image connection") {
		t.Fatalf("no account: %v", err)
	}
}

func TestEveryPetHasItsOwnSheet(t *testing.T) {
	seen := map[string]bool{}
	for pet := range petLooks {
		sheet, err := PetReference(pet)
		if err != nil || seen[sheet.Key] || len(sheet.Data) == 0 {
			t.Fatalf("%s: %v", pet, err)
		}
		seen[sheet.Key] = true
	}
	if sheet, err := PetReference("unknown"); err != nil || !strings.HasPrefix(sheet.Key, defaultPet) {
		t.Fatalf("an unknown pet: %s, %v", sheet.Key, err)
	}
}

func TestCaptionsNeedAFontThatHasThem(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fc-list")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := lookFcList
	defer func() { lookFcList = old }()
	lookFcList = func() (string, error) { return script, nil }
	// No font here has the characters: an error with the cause, never boxes.
	if err := checkFonts(context.Background(), "重试中"); err == nil || !strings.Contains(err.Error(), "no font on this computer") {
		t.Fatalf("err = %v", err)
	}
	if err := checkFonts(context.Background(), "Trying again"); err != nil {
		t.Fatalf("plain letters need no check: %v", err)
	}
	lookFcList = func() (string, error) { return "", errors.New("missing") }
	if err := checkFonts(context.Background(), "重试中"); err == nil {
		t.Fatal("no fc-list, and the captions were trusted")
	}
}

func TestArtistFetchesAPaidPictureAgain(t *testing.T) {
	artist, onlora := newFakeArtist(t)
	old := artistFetchPause
	artistFetchPause = time.Millisecond
	defer func() { artistFetchPause = old }()
	sheet, err := PetReference("p05")
	if err != nil {
		t.Fatal(err)
	}
	broken, tries := 2, 0
	good := artist.HTTP.Transport
	artist.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if tries++; tries <= broken {
			return nil, errors.New("connection reset by peer")
		}
		return good.RoundTrip(r)
	})}
	if _, err := artist.Draw(context.Background(), "a cat", sheet, t.TempDir()); err != nil || tries != 3 {
		t.Fatalf("tries = %d, %v", tries, err)
	}
	if n := strings.Count(strings.Join(onlora.calls, " "), "generate_image"); n != 1 {
		t.Fatalf("paid for %d pictures", n)
	}
	// Looking at the job may time out; the order is not sent again.
	onlora.calls, onlora.slow, onlora.deaf, tries = nil, 1, 2, broken
	if _, err := artist.Draw(context.Background(), "a cat", sheet, t.TempDir()); err != nil || strings.Join(onlora.calls, " ") != "generate_image get_job get_job get_job" {
		t.Fatalf("calls = %v, %v", onlora.calls, err)
	}
	// An order the engine failed and refunded is sent again, a paid one never.
	onlora.calls, onlora.slow, onlora.flaky, onlora.billed, tries = nil, 0, 2, "refunded", broken
	if _, err := artist.Draw(context.Background(), "a cat", sheet, t.TempDir()); err != nil || len(onlora.calls) != 3 {
		t.Fatalf("calls = %v, %v", onlora.calls, err)
	}
	onlora.calls, onlora.flaky, onlora.billed = nil, 1, "yes"
	if _, err := artist.Draw(context.Background(), "a cat", sheet, t.TempDir()); err == nil || len(onlora.calls) != 1 {
		t.Fatalf("calls = %v, %v", onlora.calls, err)
	}
	// One that never comes names its cause, never the signed link.
	broken, tries = 1000, 0
	_, err = artist.Draw(context.Background(), "a cat", sheet, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "connection reset by peer") || strings.Contains(err.Error(), "https://") {
		t.Fatalf("err = %v", err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAnEverydayWordThatIsAPrivateNameIsCutFromTheScene(t *testing.T) {
	got := withoutWords("The cat, content and round, hugs a Bubble. Contented bubbles float.", []string{"content", "bubble"})
	if want := "The cat, and round, hugs a. Contented bubbles float."; got != want {
		t.Fatalf("got %q", got)
	}
	if got := withoutWords("A cat.", nil); got != "A cat." {
		t.Fatalf("got %q", got)
	}
}

func TestAGoodIdeaThatWasNotDrawnMayComeBack(t *testing.T) {
	log := []AutoEntry{{Pieces: []PieceNote{{Idea: "kept", Fate: FateKept}, {Idea: "queue", Fate: FateNotDrawn}, {Idea: "well", Fate: FateBroken}, {Idea: "dull", Fate: FateBelowBar}}}}
	if got := TriedIdeas(log); len(got) != 1 || got[0] != "dull" {
		t.Fatalf("tried = %v", got)
	}
}

func TestAnOffCentreGutterIsFoundUnderAPaleSky(t *testing.T) {
	// Four panels with dark borders, pale at the top and dark below, and the
	// rows' gutter well above the middle, as an image model once drew it.
	img := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	fill := func(r image.Rectangle, c color.Color) {
		draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
	}
	cream, dark, soil := color.RGBA{253, 246, 233, 255}, color.RGBA{60, 35, 30, 255}, color.RGBA{110, 60, 40, 255}
	fill(img.Bounds(), color.RGBA{250, 236, 220, 255})
	for _, r := range []image.Rectangle{image.Rect(12, 12, 506, 470), image.Rect(518, 12, 1012, 470), image.Rect(12, 482, 506, 1012), image.Rect(518, 482, 1012, 1012)} {
		fill(r, dark)
		fill(r.Inset(6), cream)
		fill(image.Rect(r.Min.X+6, r.Min.Y+170, r.Max.X-6, r.Max.Y-6), soil)
	}
	boxes := panelBoxes(img)
	if got := []int{boxes[0].Max.X, boxes[1].Min.X, boxes[0].Max.Y, boxes[2].Min.Y}; got[0] != 506 || got[1] != 518 || got[2] != 470 || got[3] != 482 {
		t.Fatalf("gutters = %v", got)
	}
}
