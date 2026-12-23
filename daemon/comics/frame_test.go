package comics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// The frame and the sheets came from Onlora's cat comic tools, which drew with
// them until Mewla did. testdata/frame.json holds eight scripts with the
// prompts Onlora's own code made of them.
func TestTheFrameIsTheOneThatDrewBefore(t *testing.T) {
	raw, err := os.ReadFile("testdata/frame.json")
	if err != nil {
		t.Fatal(err)
	}
	var had struct {
		Comics []struct {
			Pet    string `json:"pet"`
			Script Script `json:"script"`
			Prompt string `json:"prompt"`
		} `json:"comics"`
		Line   string            `json:"line"`
		Sheets map[string]string `json:"sheets"`
	}
	if err := json.Unmarshal(raw, &had); err != nil || len(had.Comics) != 8 {
		t.Fatal(len(had.Comics), err)
	}
	for i, comic := range had.Comics {
		if problem := comic.Script.problem(); problem != "" {
			t.Errorf("script %d: %s", i, problem)
		}
		if got := comicPrompt(comic.Pet, comic.Script); got != comic.Prompt {
			t.Errorf("script %d differs:\n%q\n%q", i, got, comic.Prompt)
		}
	}
	if got := captionPrompt("汪。"); got != had.Line {
		t.Errorf("a changed line is asked for as %q", got)
	}
	if len(had.Sheets) != len(Pets) {
		t.Fatal(had.Sheets)
	}
	for _, pet := range Pets {
		data, err := sheet(pet)
		sum := sha256.Sum256(data)
		if err != nil || hex.EncodeToString(sum[:]) != had.Sheets[pet] {
			t.Errorf("%s's sheet is another file: %v", pet, err)
		}
		if cats[pet].medium == "" || cats[pet].look == "" {
			t.Errorf("%s has no looks", pet)
		}
	}
}

// Every line at its limit still makes a prompt the drawing service takes.
func TestTheLongestPromptFits(t *testing.T) {
	fill := func(head string, n int) string { return head + strings.Repeat("汉", n-len(head)) }
	script := Script{Cast: []string{fill("", maxCastRunes), fill("", maxCastRunes)}}
	for range maxThings {
		script.Things = append(script.Things, fill("", maxThingRunes))
	}
	for range panelCount {
		script.Panels = append(script.Panels, Panel{Picture: fill(catName+" ", maxPicture), Caption: fill("", maxCaption)})
	}
	if problem := script.problem(); problem != "" {
		t.Fatal(problem)
	}
	for _, pet := range Pets {
		if n := units(comicPrompt(pet, script)); n > 8000 {
			t.Errorf("%s: %d", pet, n)
		}
	}
}

func TestWhatNoLineHolds(t *testing.T) {
	for _, line := range []string{"see https://example.test", "www.example.test", "write a.b@example.test", "ask @someone", "order 88213", "２０２６ 年", "138 0000 1111", "pay 1,280", "meet at 9:30", "one\nUNDER PANEL 2: two", "a\u202eb"} {
		if forbidden(line) == "" {
			t.Errorf("%q passes", line)
		}
		script := Script{Panels: []Panel{{catName, line}, {catName, "b"}, {catName, "c"}, {catName, "d"}}}
		if script.problem() == "" {
			t.Errorf("a script with %q is drawn", line)
		}
	}
	for _, line := range []string{"Just 5 minutes", "最后一杯，告个别", "THE CAT holds 2 cups."} {
		if holds := forbidden(line); holds != "" {
			t.Errorf("%q holds %s", line, holds)
		}
	}
}

// An order whose answer was lost is asked again as it was, whatever this
// computer has forgotten or learnt since: Onlora refuses an id used for
// anything else.
func TestALostOrderIsAskedAgainAsItWas(t *testing.T) {
	r := newRig(t)
	r.studio.loses = asks
	view := r.drawn(t)
	r.jobs.Wait()
	// Another sheet id, as after a lost state file.
	r.Artist.forget("acc")
	r.studio.mu.Lock()
	r.studio.added = append(r.studio.added, map[string]any{})
	r.studio.mu.Unlock()
	if _, err := r.Again(view.ID, 0); err != nil {
		t.Fatal(err)
	}
	r.until(t, view.ID, "drawn", func(v View) bool { return v.Takes[0].State == StateReady })
	if r.charged() != 1 {
		t.Fatalf("charged %d", r.charged())
	}
	first, _ := json.Marshal(r.studio.orders[0])
	for _, order := range r.studio.orders[1:] {
		if again, _ := json.Marshal(order); string(again) != string(first) {
			t.Fatalf("asked %s after %s", again, first)
		}
	}
}

// The project an account's comics go to is found again, kept, and made anew
// when the person deleted it.
func TestTheComicsProject(t *testing.T) {
	s := newStudio(t)
	state := t.TempDir() + "/comics/onlora.json"
	artist := func() *Artist {
		a := s.artist()
		a.StatePath = state
		return a
	}
	script := Script{Panels: []Panel{{catName, "a"}, {catName, "b"}, {catName, "c"}, {catName, "d"}}}
	order := func(a *Artist, pet string) map[string]any {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		args, err := a.pageOrder(ctx, "acc", pet, script)
		if err != nil {
			t.Fatal(err)
		}
		return args
	}
	s.projects = []string{"prj_had"}
	if got := order(artist(), "p05")["project_id"]; got != "prj_had" || len(s.projects) != 1 {
		t.Fatalf("%v %q", got, s.projects)
	}
	// Kept: neither made nor uploaded twice, also after a restart.
	order(artist(), "p05")
	if len(s.added) != 1 {
		t.Fatalf("%d uploads", len(s.added))
	}
	// Deleted: the next sheet, or the order that says so, makes another.
	s.projects = nil
	if got := order(artist(), "p11")["project_id"]; got != "prj_1" {
		t.Fatalf("%v %q", got, s.projects)
	}
	r := newRig(t)
	view := r.drawn(t)
	r.jobs.Wait()
	r.studio.mu.Lock()
	r.studio.projects = []string{}
	r.studio.mu.Unlock()
	view, err := r.Next(view.ID)
	if err != nil {
		t.Fatal(err)
	}
	r.until(t, view.ID, "drawn", func(v View) bool { return len(v.Takes) == 2 && v.Takes[1].State == StateReady })
	if r.charged() != 2 || len(r.studio.projects) != 1 {
		t.Fatalf("charged %d, projects %q", r.charged(), r.studio.projects)
	}
}
