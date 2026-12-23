package comics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// studio is a fake Onlora: it remembers every order as it arrived, answers the
// same ref with the same job (and refuses it for another request), keeps the
// projects and files it was given, and can lose an answer after taking an order
// or fail a job.
type studio struct {
	mu      sync.Mutex
	orders  []map[string]any
	tools   []string
	jobs    map[string]string // ref -> job
	asked   map[string]string // ref -> the request
	charged int
	// projects are the account's, files what was added to them.
	projects []string
	added    []map[string]any
	// loses is how many answers to an order get lost after it was taken,
	// fails how many jobs fail.
	loses, fails int
	hold         chan struct{}
	server       *httptest.Server
}

func newStudio(t *testing.T) *studio {
	s := &studio{jobs: map[string]string{}, asked: map[string]string{}}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		var out bytes.Buffer
		_ = png.Encode(&out, image.NewGray(image.Rect(0, 0, 200, 300)))
		_, _ = w.Write(out.Bytes())
	}))
	t.Cleanup(s.server.Close)
	return s
}

func (s *studio) artist() *Artist {
	return &Artist{
		HTTP: s.server.Client(), Pause: time.Millisecond,
		Accounts: func(context.Context) ([]Account, error) {
			return []Account{{ID: "acc", Tools: allowedTools()}}, nil
		},
		Call: func(_ context.Context, _, tool string, args map[string]any) (json.RawMessage, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			answer := func(v any) (json.RawMessage, error) {
				raw, _ := json.Marshal(map[string]any{"structuredContent": v})
				return raw, nil
			}
			if tool == toolJob {
				job := args["job_ids"].([]string)[0]
				if s.hold != nil {
					select {
					case <-s.hold:
					default:
						return answer(map[string]any{"jobs": []any{map[string]any{"id": job, "status": "running"}}})
					}
				}
				if strings.HasPrefix(job, "bad") {
					return answer(map[string]any{"jobs": []any{map[string]any{"id": job, "status": "failed", "error": map[string]any{"message": "the engine is busy"}}}})
				}
				return answer(map[string]any{"jobs": []any{map[string]any{"id": job, "status": "succeeded"}}, "assets": []any{map[string]any{"id": "img_" + strings.ReplaceAll(job, ".", ""), "url": s.server.URL}}})
			}
			switch tool {
			case toolList:
				listed := []any{}
				for _, id := range s.projects {
					listed = append(listed, map[string]any{"id": id, "title": projectTitle})
				}
				return answer(map[string]any{"projects": listed})
			case toolProject:
				id := fmt.Sprintf("prj_%d", len(s.projects)+1)
				s.projects = append(s.projects, id)
				return answer(map[string]any{"id": id})
			case toolSheet:
				if !slices.Contains(s.projects, args["project_id"].(string)) {
					return refusal(notFound), nil
				}
				s.added = append(s.added, args)
				return answer(map[string]any{"asset": map[string]any{"id": fmt.Sprintf("img_sheet%d", len(s.added))}})
			}
			ref := args["ref"].(string)
			request, _ := json.Marshal(args)
			if had, used := s.asked[ref]; used && had != string(request) {
				return refusal(conflict), nil
			}
			if _, used := s.asked[ref]; !used && !slices.Contains(s.projects, args["project_id"].(string)) {
				return refusal(notFound), nil
			}
			s.asked[ref] = string(request)
			s.tools, s.orders = append(s.tools, tool), append(s.orders, args)
			job, known := s.jobs[ref]
			if !known {
				job = "job" + ref
				if s.fails > 0 {
					s.fails--
					job = "bad" + ref
				} else {
					s.charged++
				}
				s.jobs[ref] = job
			}
			if s.loses > 0 {
				s.loses--
				return nil, errors.New("context deadline exceeded")
			}
			return answer(map[string]any{"jobs": []any{map[string]any{"id": job, "status": "queued"}}, "assets": []any{}})
		},
	}
}

// allowedTools is an account that may draw comics.
func allowedTools() map[string]bool {
	out := map[string]bool{toolJob: true}
	for _, tool := range Tools {
		out[tool] = true
	}
	return out
}

// prompted is what an order for a page told the model.
func prompted(order map[string]any) string {
	return order["items"].([]any)[0].(map[string]any)["prompt"].(string)
}

// sent is everything that left, as text.
func (s *studio) sent() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, _ := json.Marshal(s.orders)
	return string(raw)
}

func (s *studio) refs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, order := range s.orders {
		out = append(out, order["ref"].(string))
	}
	return out
}

func scripted(caption string, change func(*written)) json.RawMessage {
	out := written{OK: true, TakenOut: []string{}, Punchlines: []string{"The cat signs for it. Surprise.", "The box is a door", "The box wins"}, Slips: []string{"猫签收了", "纸箱是一扇门", "纸箱赢了"}, Chosen: 1, Title: "The box"}
	out.Cast, out.Things = []string{"MOTHER: a round grown-up in a green cardigan"}, []string{"BOX: a plain brown box"}
	for range panelCount {
		out.Panels = append(out.Panels, Panel{Picture: "THE CAT sits left of the BOX.", Caption: caption})
	}
	if change != nil {
		change(&out)
	}
	raw, _ := json.Marshal(out)
	return raw
}

const nothingPrivate = `{"private":[]}`

type rig struct {
	*Manager
	studio *studio
	mu     sync.Mutex
	views  []View
	write  func(n int, prompt string) (json.RawMessage, error)
	list   func(system, prompt string) (json.RawMessage, error)
	writes []string
}

func newRig(t *testing.T) *rig {
	r := &rig{studio: newStudio(t)}
	r.write = func(int, string) (json.RawMessage, error) { return scripted("Not my box.", nil), nil }
	r.list = func(string, string) (json.RawMessage, error) { return json.RawMessage(nothingPrivate), nil }
	r.Manager = r.manager(t.TempDir())
	r.begin(t, r.Manager)
	return r
}

func (r *rig) manager(dir string) *Manager {
	return &Manager{
		Dir: dir, Artist: r.studio.artist(),
		Write: func(_ context.Context, _, prompt, _ string, _ []string) (json.RawMessage, error) {
			r.mu.Lock()
			r.writes = append(r.writes, prompt)
			n := len(r.writes)
			r.mu.Unlock()
			return r.write(n, prompt)
		},
		List: func(_ context.Context, system, prompt, _ string, _ []string) (json.RawMessage, error) {
			return r.list(system, prompt)
		},
		Show: func(view View, _ bool) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.views = append(r.views, view)
			return nil
		},
	}
}

func (r *rig) begin(t *testing.T, m *Manager) context.CancelFunc {
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); m.jobs.Wait() })
	return cancel
}

func (r *rig) until(t *testing.T, id, what string, ok func(View) bool) View {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		view, err := r.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if ok(view) {
			return view
		}
		if time.Now().After(deadline) {
			t.Fatalf("never %s: %+v", what, view)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func done(view View) bool {
	return view.State == StateRefused || view.State == StateBroke || len(view.Takes) > 0 && (view.Takes[0].State == StateReady || view.Takes[0].State == StateBroke)
}

func TestAMomentBecomesAComic(t *testing.T) {
	r := newRig(t)
	view, err := r.Make(Source{Text: "妈妈：快递到了，猫坐在上面不走"}, "p13")
	if err != nil {
		t.Fatal(err)
	}
	if view.State != StateThinking || view.Pet != "p13" {
		t.Fatalf("at first %+v", view)
	}
	view = r.until(t, view.ID, "drawn", done)
	take := view.Takes[0]
	if view.State != StateReady || take.State != StateReady || take.Captions[0] != "Not my box." || !view.More {
		t.Fatalf("drawn %+v", view)
	}
	if len(view.Crossed) != 2 || view.Crossed[0] != "纸箱是一扇门" {
		t.Fatalf("crossed out %q", view.Crossed)
	}
	plain, marked := size(t, take.Picture), size(t, take.Marked)
	if plain != image.Pt(200, 300) || marked.X != 200 || marked.Y <= 300 {
		t.Fatalf("pictures %v and %v", plain, marked)
	}
	if sent := r.studio.sent(); strings.Contains(sent, "快递") || !strings.Contains(sent, cats["p13"].look) {
		t.Fatalf("sent %s", sent)
	}
	// One page, one call, drawn with the cat's sheet in view.
	if len(r.studio.orders) != 1 || r.studio.tools[0] != toolDraw || len(r.studio.added) != 1 || r.studio.added[0]["title"] != "Comic cat p13" {
		t.Fatalf("ordered %q with %d files", r.studio.tools, len(r.studio.added))
	}
	item := r.studio.orders[0]["items"].([]any)[0].(map[string]any)
	if item["size"] != "1024x1536" || item["quality"] != "high" || !reflect.DeepEqual(item["references"], []any{"img_sheet1"}) || item["model"] != nil {
		t.Fatalf("ordered %v", item)
	}
}

func size(t *testing.T, path string) image.Point {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	config, format, err := image.DecodeConfig(file)
	if err != nil || format != "jpeg" {
		t.Fatal(format, err)
	}
	return image.Pt(config.Width, config.Height)
}

// The owner's five: a name, a company, a date, a price and a long number. The
// writer puts each of them into every place a script has, the second reading
// finds it or its shape gives it away, and no order ever carries it.
func TestPrivateThingsNeverLeave(t *testing.T) {
	private := `{"private":[{"kind":"person","written":"罗晓彤","english":"Luo Xiaotong"},{"kind":"company","written":"云帆科技","english":"Yunfan Tech"}]}`
	for name, secret := range map[string]string{
		"name": "罗晓彤", "name in English": "Xiaotong", "company": "Yunfan Tech", "date": "十二月二十四号", "price": "88元", "long number": "13800138000",
	} {
		for place, put := range map[string]func(*written){
			"cast":    func(w *written) { w.Cast[0] = "WOMAN: " + secret + ", a tall grown-up" },
			"thing":   func(w *written) { w.Things[0] = "BOX: a box of " + secret },
			"picture": func(w *written) { w.Panels[2].Picture = "THE CAT shows " + secret + " to a neighbour" },
			"caption": func(w *written) { w.Panels[3].Caption = secret },
		} {
			t.Run(name+" in the "+place, func(t *testing.T) {
				r := newRig(t)
				r.list = func(string, string) (json.RawMessage, error) { return json.RawMessage(private), nil }
				r.write = func(int, string) (json.RawMessage, error) { return scripted("Not mine.", put), nil }
				view, err := r.Make(Source{Text: "罗晓彤：云帆科技的包裹 88元，12月24日到，13800138000"}, "p05")
				if err != nil {
					t.Fatal(err)
				}
				view = r.until(t, view.ID, "settled", done)
				if view.State != StateRefused || view.Say != sayPrivate {
					t.Fatalf("it went on: %+v", view)
				}
				if sent := r.studio.sent(); sent != "null" {
					t.Fatalf("something was sent: %s", sent)
				}
				if len(r.writes) != 2 {
					t.Fatalf("written %d times", len(r.writes))
				}
			})
		}
	}
}

// Written a second time without it, the comic is drawn, and what was left out
// is told to the person only.
func TestAScriptIsWrittenAgainWithoutThePrivateThing(t *testing.T) {
	r := newRig(t)
	r.list = func(string, string) (json.RawMessage, error) {
		return json.RawMessage(`{"private":[{"kind":"person","written":"罗晓彤","english":""},{"kind":"other","written":"妈妈","english":""}]}`), nil
	}
	r.write = func(n int, prompt string) (json.RawMessage, error) {
		if n == 1 {
			return scripted("罗晓彤别哭", nil), nil
		}
		return scripted("别哭了", nil), nil
	}
	view, err := r.Make(Source{Text: "罗晓彤：我十分钟就到"}, "")
	if err != nil {
		t.Fatal(err)
	}
	view = r.until(t, view.ID, "drawn", done)
	if view.State != StateReady || len(view.Left) != 1 || view.Left[0] != "罗晓彤" {
		t.Fatalf("%+v", view)
	}
	if !strings.Contains(r.writes[1], "罗晓彤") || strings.Contains(r.studio.sent(), "罗晓彤") {
		t.Fatalf("second prompt %q", r.writes[1])
	}
}

// Without the second reading nobody has checked the moment: nothing is sent.
func TestNothingIsSentWhenTheCheckFails(t *testing.T) {
	for name, answer := range map[string]string{"no answer": "", "not a list": `{}`, "not JSON": `sorry`} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.list = func(string, string) (json.RawMessage, error) {
				if answer == "" {
					return nil, errors.New("the agent did not answer")
				}
				return json.RawMessage(answer), nil
			}
			view, err := r.Make(Source{Text: "hello"}, "")
			if err != nil {
				t.Fatal(err)
			}
			view = r.until(t, view.ID, "settled", done)
			if view.State != StateBroke || r.studio.sent() != "null" {
				t.Fatalf("%+v, sent %s", view, r.studio.sent())
			}
		})
	}
}

func TestAMomentThatIsNoJokeIsRefused(t *testing.T) {
	r := newRig(t)
	r.write = func(int, string) (json.RawMessage, error) {
		return json.RawMessage(`{"ok":false,"decline":"这件事我陪着你，不画。"}`), nil
	}
	view, err := r.Make(Source{Text: "外婆走了"}, "")
	if err != nil {
		t.Fatal(err)
	}
	view = r.until(t, view.ID, "settled", done)
	if view.State != StateRefused || view.Say != "这件事我陪着你，不画。" || view.More || r.studio.sent() != "null" {
		t.Fatalf("%+v", view)
	}
}

// An order whose answer got lost was taken: asking again under the same id
// brings the same picture, paid for once.
func TestALostAnswerNeverDrawsTwice(t *testing.T) {
	r := newRig(t)
	r.studio.loses = 3
	view, err := r.Make(Source{Text: "the box"}, "")
	if err != nil {
		t.Fatal(err)
	}
	view = r.until(t, view.ID, "drawn", done)
	refs := r.studio.refs()
	if view.Takes[0].State != StateReady || r.studio.charged != 1 || len(refs) != 4 {
		t.Fatalf("%+v charged %d for %q", view, r.studio.charged, refs)
	}
	for _, ref := range refs {
		if ref != view.ID+".0.0.0" {
			t.Fatalf("another id: %q", refs)
		}
	}
}

// Lost for good, it says so; Try again asks under the id it had.
func TestTryAgainFetchesWhatWasDrawnAfterAll(t *testing.T) {
	r := newRig(t)
	r.studio.loses = asks
	view, err := r.Make(Source{Text: "the box"}, "")
	if err != nil {
		t.Fatal(err)
	}
	view = r.until(t, view.ID, "settled", done)
	if view.Takes[0].State != StateBroke || view.Takes[0].Say != sayNoDrawing {
		t.Fatalf("%+v", view)
	}
	if _, err := r.Again(view.ID, 0); err != nil {
		t.Fatal(err)
	}
	view = r.until(t, view.ID, "drawn", func(v View) bool { return v.Takes[0].State == StateReady })
	if r.studio.charged != 1 {
		t.Fatalf("charged %d", r.studio.charged)
	}
}

// A job Onlora failed cost nothing and is over: another order, another id, and
// not for ever.
func TestAFailedJobIsOrderedAgainUnderAnotherID(t *testing.T) {
	r := newRig(t)
	r.studio.fails = 1
	view, err := r.Make(Source{Text: "the box"}, "")
	if err != nil {
		t.Fatal(err)
	}
	view = r.until(t, view.ID, "drawn", done)
	if refs := r.studio.refs(); view.Takes[0].State != StateReady || len(refs) != 2 || refs[1] != view.ID+".0.0.1" || r.studio.charged != 1 {
		t.Fatalf("%+v %q", view, refs)
	}

	r = newRig(t)
	r.studio.fails = maxTries
	if view, err = r.Make(Source{Text: "the box"}, ""); err != nil {
		t.Fatal(err)
	}
	view = r.until(t, view.ID, "settled", done)
	if view.Takes[0].State != StateBroke || len(r.studio.refs()) != maxTries || r.studio.charged != 0 {
		t.Fatalf("%+v %q", view, r.studio.refs())
	}
	if _, err := r.Again(view.ID, 0); err != nil {
		t.Fatal(err)
	}
	r.until(t, view.ID, "drawn", func(v View) bool { return v.Takes[0].State == StateReady })
	if refs := r.studio.refs(); refs[maxTries] != view.ID+".0.0.3" {
		t.Fatalf("%q", refs)
	}
}

// A daemon that restarts while a comic is drawn asks for the same picture.
func TestARestartGoesOnWithTheSameOrder(t *testing.T) {
	r := newRig(t)
	r.studio.hold = make(chan struct{})
	first := r.Manager
	ctx, cancel := context.WithCancel(context.Background())
	if err := first.Start(ctx); err != nil {
		t.Fatal(err)
	}
	view, err := r.Make(Source{Text: "the box"}, "")
	if err != nil {
		t.Fatal(err)
	}
	for len(r.studio.refs()) == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	first.jobs.Wait()
	close(r.studio.hold)
	r.Manager = r.manager(first.Dir)
	r.begin(t, r.Manager)
	view = r.until(t, view.ID, "drawn", done)
	if view.Takes[0].State != StateReady || r.studio.charged != 1 {
		t.Fatalf("%+v charged %d", view, r.studio.charged)
	}
}

// Swiping shows another ending. It was written while the first was drawn, and
// costs a picture only when asked for.
func TestAnotherEndingIsWrittenAheadAndDrawnWhenAsked(t *testing.T) {
	r := newRig(t)
	r.studio.hold = make(chan struct{})
	r.write = func(n int, prompt string) (json.RawMessage, error) {
		if n == 1 {
			return scripted("Mine.", nil), nil
		}
		return scripted("Still mine.", func(w *written) { w.Chosen = 2 }), nil
	}
	view, err := r.Make(Source{Text: "the box"}, "")
	if err != nil {
		t.Fatal(err)
	}
	for {
		if comic, _ := r.read(view.ID); len(comic.Takes) == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !strings.Contains(r.writes[1], "already seen this ending: The cat signs for it.") || !strings.Contains(r.writes[1], "The box is a door | The box wins") {
		t.Fatalf("asked %q", r.writes[1])
	}
	close(r.studio.hold)
	view = r.until(t, view.ID, "drawn", done)
	if len(view.Takes) != 1 || r.studio.charged != 1 {
		t.Fatalf("the second one was drawn unasked: %+v", view)
	}
	if view, err = r.Next(view.ID); err != nil || len(view.Takes) != 2 || view.Takes[1].State != StateDrawing || view.Takes[1].Captions != nil {
		t.Fatalf("%+v %v", view, err)
	}
	view = r.until(t, view.ID, "drawn again", func(v View) bool { return v.Takes[1].State == StateReady })
	if view.Takes[1].Captions[0] != "Still mine." || r.studio.charged != 2 {
		t.Fatalf("%+v", view)
	}
}

func lines(answer string) func(system, prompt string) (json.RawMessage, error) {
	return func(system, prompt string) (json.RawMessage, error) {
		if system == lineSystem {
			return json.RawMessage(answer), nil
		}
		return json.RawMessage(nothingPrivate), nil
	}
}

func (r *rig) drawn(t *testing.T) View {
	t.Helper()
	view, err := r.Make(Source{Text: "the box"}, "")
	if err != nil {
		t.Fatal(err)
	}
	return r.until(t, view.ID, "drawn", done)
}

func settled(v View) bool { return v.Takes[0].Asked == "" }

func TestALineIsChangedInWordsAndTakenBack(t *testing.T) {
	r := newRig(t)
	r.list = lines(`{"ok":true,"panel":4,"caption":"“Fine.”","private":[]}`)
	view := r.drawn(t)
	first := view.Takes[0].Picture
	if view, err := r.Change(view.ID, 0, "make the last one just Fine"); err != nil || view.Takes[0].Asked == "" || view.Takes[0].Picture != first {
		t.Fatalf("%+v %v", view, err)
	}
	view = r.until(t, view.ID, "changed", settled)
	if take := view.Takes[0]; take.Captions[3] != "Fine." || take.Captions[0] != "Not my box." || take.Picture == first || !take.Undo {
		t.Fatalf("%+v", take)
	}
	order := r.studio.orders[len(r.studio.orders)-1]
	if r.studio.tools[len(r.studio.tools)-1] != toolLine || !reflect.DeepEqual(order["region"], panelRegion(4)) || order["prompt"] != captionPrompt("Fine.") || order["quality"] != "high" || !strings.HasPrefix(order["asset_id"].(string), "img_") {
		t.Fatalf("ordered %v", order)
	}
	if view, _ = r.Undo(view.ID, 0); view.Takes[0].Picture != first || view.Takes[0].Undo {
		t.Fatalf("%+v", view)
	}
	// Changed again after taking it back: a new order, never the old id with
	// other words.
	if _, err := r.Change(view.ID, 0, "make it Hm"); err != nil {
		t.Fatal(err)
	}
	r.until(t, view.ID, "changed again", settled)
	refs := r.studio.refs()
	if refs[len(refs)-1] == refs[len(refs)-2] || r.studio.charged != 3 {
		t.Fatalf("%q", refs)
	}
}

func TestAChangeHoldsNothingPrivate(t *testing.T) {
	for _, caption := range []string{"罗晓彤别哭", "明天给你 88元", "12月24日见", "13800138000", "云帆科技万岁"} {
		r := newRig(t)
		r.list = lines(`{"ok":true,"panel":1,"caption":"` + caption + `","private":["罗晓彤","云帆科技"]}`)
		view := r.drawn(t)
		if _, err := r.Change(view.ID, 0, "第一句换成 "+caption); err != nil {
			t.Fatal(err)
		}
		view = r.until(t, view.ID, "settled", settled)
		if view.Takes[0].Note != sayNoLine || len(r.studio.refs()) != 1 {
			t.Fatalf("%q: %+v", caption, view.Takes[0])
		}
	}
}

func TestAChangeThatIsNoneSaysSo(t *testing.T) {
	r := newRig(t)
	r.list = lines(`{"ok":false,"panel":0,"caption":"","private":[]}`)
	view := r.drawn(t)
	if _, err := r.Change(view.ID, 0, "make it a dog"); err != nil {
		t.Fatal(err)
	}
	if view = r.until(t, view.ID, "settled", settled); view.Takes[0].Note != sayNoChange || view.Takes[0].State != StateReady {
		t.Fatalf("%+v", view.Takes[0])
	}
}

func TestAnAccountThatMayNotDrawSaysWhatToDo(t *testing.T) {
	r := newRig(t)
	r.Artist.Accounts = func(context.Context) ([]Account, error) {
		return []Account{{ID: "acc", Tools: map[string]bool{toolJob: true}}}, nil
	}
	if view := r.drawn(t); view.Takes[0].Say != "This Onlora account can’t draw comics." {
		t.Fatalf("%+v", view)
	}
}

func TestAPictureMustBeOnThisComputer(t *testing.T) {
	r := newRig(t)
	for _, path := range []string{"shot.png", filepath.Join(t.TempDir(), "gone.png"), t.TempDir()} {
		if _, err := r.Make(Source{Picture: path}, ""); err == nil {
			t.Errorf("%q was taken", path)
		}
	}
	if _, err := r.Make(Source{Text: " \n"}, ""); !errors.Is(err, ErrNothing) {
		t.Errorf("nothing was taken: %v", err)
	}
}

// Every script shape the drawing service refuses is caught here, so a refused
// order never costs the person a wait.
func TestAScriptThatCannotBeDrawnIsWrittenAgain(t *testing.T) {
	r := newRig(t)
	r.write = func(n int, _ string) (json.RawMessage, error) {
		if n == 1 {
			return scripted("Mine.", func(w *written) { w.Panels = w.Panels[:3] }), nil
		}
		return scripted("“Mine.”", nil), nil
	}
	if view := r.drawn(t); view.Takes[0].Captions[0] != "Mine." || !strings.Contains(r.writes[1], "exactly four") {
		t.Fatalf("%+v", view)
	}
}

// ---- What the independent review of 12-23 found.

func (r *rig) charged() int {
	r.studio.mu.Lock()
	defer r.studio.mu.Unlock()
	return r.studio.charged
}

// An English name beside Chinese, a name only the writer listed, and part of
// one: each is stopped, first drawing and changed line alike.
func TestAPartOfAListedNameNeverLeaves(t *testing.T) {
	r := newRig(t)
	r.list = func(string, string) (json.RawMessage, error) {
		return json.RawMessage(`{"private":[{"kind":"person","written":"Kevin","english":""}]}`), nil
	}
	r.write = func(int, string) (json.RawMessage, error) { return scripted("Kevin又迟到了", nil), nil }
	if view := r.drawn(t); view.State != StateRefused || r.studio.sent() != "null" {
		t.Errorf("Kevin left: %+v", view)
	}

	r = newRig(t)
	r.write = func(int, string) (json.RawMessage, error) {
		return scripted("晓彤别哭", func(w *written) { w.TakenOut = []string{"罗晓彤"} }), nil
	}
	if view := r.drawn(t); view.State != StateRefused || r.studio.sent() != "null" {
		t.Errorf("晓彤 left: %+v", view)
	}

	r = newRig(t)
	r.list = lines(`{"ok":true,"panel":4,"caption":"Thanks Kevin","private":["Kevin Zhang"]}`)
	view := r.drawn(t)
	if _, err := r.Change(view.ID, 0, "the last line: Thanks Kevin"); err != nil {
		t.Fatal(err)
	}
	if view = r.until(t, view.ID, "settled", settled); view.Takes[0].Note != sayNoLine || strings.Contains(r.studio.sent(), "Kevin") {
		t.Errorf("Kevin left: %+v", view)
	}
}

// The person's own words get the second reading a moment gets, and without it
// nothing is sent.
func TestAChangeIsReadByTwo(t *testing.T) {
	for name, second := range map[string]string{"it finds the name": `{"private":[{"kind":"person","written":"小明","english":""}]}`, "it fails": ""} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			view := r.drawn(t)
			r.list = func(system, prompt string) (json.RawMessage, error) {
				if system == lineSystem {
					return json.RawMessage(`{"ok":true,"panel":4,"caption":"谢谢小明","private":[]}`), nil
				}
				if second == "" {
					return nil, errors.New("the agent did not answer")
				}
				if !strings.Contains(prompt, "谢谢小明") {
					t.Errorf("read %q", prompt)
				}
				return json.RawMessage(second), nil
			}
			if _, err := r.Change(view.ID, 0, "最后一句改成 谢谢小明"); err != nil {
				t.Fatal(err)
			}
			view = r.until(t, view.ID, "settled", settled)
			if view.Takes[0].Note == "" || strings.Contains(r.studio.sent(), "小明") {
				t.Fatalf("%+v sent %s", view, r.studio.sent())
			}
		})
	}
}

// A change whose answers all got lost was taken: asking again, by Try again or
// in the same words, brings the same picture, paid for once.
func TestALostChangeIsPaidForOnce(t *testing.T) {
	for name, retry := range map[string]func(*rig, string) error{
		"try again":      func(r *rig, id string) error { _, err := r.Again(id, 0); return err },
		"the same words": func(r *rig, id string) error { _, err := r.Change(id, 0, "last one: Fine"); return err },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.list = lines(`{"ok":true,"panel":4,"caption":"Fine.","private":[]}`)
			view := r.drawn(t)
			before := r.charged()
			r.studio.loses = asks
			if _, err := r.Change(view.ID, 0, "last one: Fine"); err != nil {
				t.Fatal(err)
			}
			if view = r.until(t, view.ID, "settled", settled); view.Takes[0].Note != sayLineLost || view.Takes[0].State != StateReady {
				t.Fatalf("%+v", view)
			}
			if err := retry(r, view.ID); err != nil {
				t.Fatal(err)
			}
			view = r.until(t, view.ID, "changed", settled)
			if view.Takes[0].Captions[3] != "Fine." || view.Takes[0].Note != "" || r.charged()-before != 1 {
				t.Fatalf("%+v charged %d for %q", view, r.charged()-before, r.studio.refs())
			}
		})
	}
}

// The hour an unfinished comic goes on by itself counts from the last request.
func TestAChangeOnAnOldComicGoesOnAfterARestart(t *testing.T) {
	r := newRig(t)
	r.list = lines(`{"ok":true,"panel":4,"caption":"Fine.","private":[]}`)
	first := r.manager(t.TempDir())
	r.Manager = first
	cancel := r.begin(t, first)
	view := r.drawn(t)
	first.jobs.Wait()
	if err := first.change(view.ID, func(c *Comic) error {
		c.CreatedAt = time.Now().UTC().Add(-2 * time.Hour)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before, orders := r.charged(), len(r.studio.refs())
	r.studio.mu.Lock()
	r.studio.hold = make(chan struct{})
	r.studio.mu.Unlock()
	if _, err := r.Change(view.ID, 0, "last one: Fine"); err != nil {
		t.Fatal(err)
	}
	for len(r.studio.refs()) == orders {
		time.Sleep(time.Millisecond)
	}
	cancel()
	first.jobs.Wait()
	close(r.studio.hold)
	r.Manager = r.manager(first.Dir)
	r.begin(t, r.Manager)
	view = r.until(t, view.ID, "changed", settled)
	if view.Takes[0].Captions[3] != "Fine." || r.charged()-before != 1 {
		t.Fatalf("%+v charged %d", view, r.charged()-before)
	}
}

// A row Chat did not take is shown again when the daemon starts.
func TestEveryComicIsShownAgainAtTheStart(t *testing.T) {
	r := newRig(t)
	view := r.drawn(t)
	r.jobs.Wait()
	r.mu.Lock()
	r.views = nil
	r.mu.Unlock()
	r.Manager = r.manager(r.Dir)
	r.begin(t, r.Manager)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.views) != 1 || r.views[0].ID != view.ID || r.views[0].Takes[0].State != StateReady {
		t.Fatalf("shown %+v", r.views)
	}
}

// An order stays with the account it went to: another one would draw it, and
// charge for it, a second time.
func TestAnOrderStaysWithItsAccount(t *testing.T) {
	r := newRig(t)
	r.list = lines(`{"ok":true,"panel":4,"caption":"Fine.","private":[]}`)
	r.studio.loses = asks
	allowed := allowedTools()
	a, b := Account{ID: "a", Tools: allowed}, Account{ID: "b", Tools: allowed}
	var mu sync.Mutex
	accounts, used := []Account{a, b}, []string{}
	r.Artist.Accounts = func(context.Context) ([]Account, error) {
		mu.Lock()
		defer mu.Unlock()
		return accounts, nil
	}
	call := r.Artist.Call
	r.Artist.Call = func(ctx context.Context, account, tool string, args map[string]any) (json.RawMessage, error) {
		mu.Lock()
		used = append(used, account)
		mu.Unlock()
		return call(ctx, account, tool, args)
	}
	have := func(now ...Account) {
		mu.Lock()
		accounts = now
		mu.Unlock()
	}
	view := r.drawn(t)
	have(b)
	if _, err := r.Again(view.ID, 0); err != nil {
		t.Fatal(err)
	}
	view = r.until(t, view.ID, "settled", func(v View) bool { return v.Takes[0].State != StateDrawing })
	if view.Takes[0].State != StateBroke {
		t.Fatalf("%+v", view)
	}
	have(b, a)
	if _, err := r.Again(view.ID, 0); err != nil {
		t.Fatal(err)
	}
	r.until(t, view.ID, "drawn", func(v View) bool { return v.Takes[0].State == StateReady })
	// A changed line is made of the first picture, which only that account has.
	if _, err := r.Change(view.ID, 0, "last one: Fine"); err != nil {
		t.Fatal(err)
	}
	r.until(t, view.ID, "changed", settled)
	mu.Lock()
	defer mu.Unlock()
	for _, account := range used {
		if account != "a" {
			t.Fatalf("asked %q", used)
		}
	}
}

// An order Onlora will never take is not sent again: Try again writes another
// script, under another id.
func TestARefusedOrderIsWrittenAnew(t *testing.T) {
	r := newRig(t)
	call, refused := r.Artist.Call, 0
	r.Artist.Call = func(ctx context.Context, account, tool string, args map[string]any) (json.RawMessage, error) {
		if tool == toolDraw && refused == 0 {
			refused++
			return json.RawMessage(`{"isError":true,"structuredContent":{"error":{"code":"INVALID_INPUT","message":"no","retryable":false}}}`), nil
		}
		return call(ctx, account, tool, args)
	}
	view := r.drawn(t)
	if view.Takes[0].State != StateBroke || view.Takes[0].Say != sayRefused {
		t.Fatalf("%+v", view)
	}
	r.jobs.Wait()
	written := len(r.writes)
	if _, err := r.Again(view.ID, 0); err != nil {
		t.Fatal(err)
	}
	r.until(t, view.ID, "drawn", func(v View) bool { return v.Takes[0].State == StateReady })
	if refs := r.studio.refs(); len(r.writes) == written || refs[0] == view.ID+".0.0.0" {
		t.Fatalf("written %d then %d, ordered %q", written, len(r.writes), refs)
	}
}

// A full disk is said, not worked round: the agent is asked once.
func TestAFullDiskAsksTheAgentOnce(t *testing.T) {
	r := newRig(t)
	once := sync.Once{}
	var shut []string
	r.write = func(int, string) (json.RawMessage, error) {
		once.Do(func() {
			entries, _ := os.ReadDir(r.Dir)
			for _, entry := range entries {
				shut = append(shut, filepath.Join(r.Dir, entry.Name()))
			}
			for _, dir := range shut {
				_ = os.Chmod(dir, 0o500)
			}
		})
		return scripted("Mine.", nil), nil
	}
	t.Cleanup(func() {
		for _, dir := range shut {
			_ = os.Chmod(dir, 0o700)
		}
	})
	view := r.drawn(t)
	time.Sleep(50 * time.Millisecond)
	r.mu.Lock()
	asked, last := len(r.writes), r.views[len(r.views)-1]
	r.mu.Unlock()
	if view.State != StateBroke || view.Say != sayNotKept || asked != 1 || last.State != StateBroke {
		t.Fatalf("%+v asked %d, shown %+v", view, asked, last)
	}
	for _, dir := range shut {
		_ = os.Chmod(dir, 0o700)
	}
	if _, err := r.Again(view.ID, 0); err != nil {
		t.Fatal(err)
	}
	r.until(t, view.ID, "drawn", func(v View) bool { return len(v.Takes) > 0 && v.Takes[0].State == StateReady })
}

// Off means off: what is being made stops, nothing goes on after a restart,
// and nothing is lost: once on again, Try again fetches what was ordered.
func TestOffStopsAndNothingGoesOnByItself(t *testing.T) {
	r := newRig(t)
	var on atomic.Bool
	on.Store(true)
	first := r.manager(t.TempDir())
	first.On = on.Load
	r.Manager = first
	cancel := r.begin(t, first)
	r.studio.hold = make(chan struct{})
	view, err := r.Make(Source{Text: "the box"}, "")
	if err != nil {
		t.Fatal(err)
	}
	for len(r.studio.refs()) == 0 {
		time.Sleep(time.Millisecond)
	}
	on.Store(false)
	first.Stop()
	first.jobs.Wait()
	view, _ = r.Get(view.ID)
	if view.Takes[0].State != StateBroke || view.Takes[0].Say != sayOff {
		t.Fatalf("%+v", view)
	}
	for name, ask := range map[string]func() error{
		"make":  func() error { _, err := r.Make(Source{Text: "x"}, ""); return err },
		"next":  func() error { _, err := r.Next(view.ID); return err },
		"again": func() error { _, err := r.Again(view.ID, 0); return err },
	} {
		if err := ask(); !errors.Is(err, ErrOff) {
			t.Errorf("%s while off: %v", name, err)
		}
	}
	cancel()
	// It was still going on when the daemon went down.
	raw, _ := os.ReadFile(filepath.Join(first.Dir, view.ID, "comic.json"))
	raw = bytes.ReplaceAll(raw, []byte(`"state": "broke"`), []byte(`"state": "drawing"`))
	if err := os.WriteFile(filepath.Join(first.Dir, view.ID, "comic.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	close(r.studio.hold)
	asked, ordered := len(r.writes), len(r.studio.refs())
	r.Manager = r.manager(first.Dir)
	r.Manager.On = on.Load
	r.begin(t, r.Manager)
	time.Sleep(30 * time.Millisecond)
	on.Store(true)
	time.Sleep(30 * time.Millisecond)
	if view, _ = r.Get(view.ID); view.Takes[0].State != StateBroke || len(r.writes) != asked || len(r.studio.refs()) != ordered {
		t.Fatalf("it went on: %+v", view)
	}
	if _, err := r.Again(view.ID, 0); err != nil {
		t.Fatal(err)
	}
	r.until(t, view.ID, "drawn", func(v View) bool { return v.Takes[0].State == StateReady })
	if r.charged() != 1 {
		t.Fatalf("charged %d", r.charged())
	}
}

// Off between the script and the order: the order does not go out.
func TestOffIsLookedAtBeforeEveryOrder(t *testing.T) {
	r := newRig(t)
	var on atomic.Bool
	on.Store(true)
	r.On = on.Load
	r.write = func(int, string) (json.RawMessage, error) { return scripted("Mine.", nil), nil }
	pick := r.Artist.Accounts
	r.Artist.Accounts = func(ctx context.Context) ([]Account, error) {
		on.Store(false)
		return pick(ctx)
	}
	view := r.drawn(t)
	if view.Takes[0].Say != sayOff || r.studio.sent() != "null" {
		t.Fatalf("%+v sent %s", view, r.studio.sent())
	}
}

// Deleting forgets the moment, the pictures and the row, whatever is going on.
func TestDeletingForgetsAll(t *testing.T) {
	for name, wait := range map[string]bool{"drawn": true, "being drawn": false} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			var removed []string
			r.Manager.Remove = func(id string) error { removed = append(removed, id); return nil }
			picture := filepath.Join(t.TempDir(), "shot.png")
			if err := os.WriteFile(picture, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if !wait {
				r.studio.hold = make(chan struct{})
			}
			view, err := r.Make(Source{Text: "the box", Picture: picture}, "")
			if err != nil {
				t.Fatal(err)
			}
			if wait {
				r.until(t, view.ID, "drawn", done)
			} else {
				for len(r.studio.refs()) == 0 {
					time.Sleep(time.Millisecond)
				}
			}
			if err := r.Delete(view.ID); err != nil {
				t.Fatal(err)
			}
			if !wait {
				close(r.studio.hold)
			}
			r.jobs.Wait()
			if _, err := os.Stat(filepath.Join(r.Dir, view.ID)); !os.IsNotExist(err) {
				t.Errorf("kept: %v", err)
			}
			if _, err := os.Stat(picture); err != nil {
				t.Errorf("the person's own picture: %v", err)
			}
			if _, err := r.Get(view.ID); !errors.Is(err, ErrNotFound) || len(removed) != 1 {
				t.Errorf("%v, removed %q", err, removed)
			}
		})
	}
}

// Going to the empty sheet twice asks for one ending and is no error.
func TestAnotherEndingAskedForTwiceIsOne(t *testing.T) {
	r := newRig(t)
	view := r.drawn(t)
	r.studio.mu.Lock()
	r.studio.hold = make(chan struct{})
	r.studio.mu.Unlock()
	for range 2 {
		if after, err := r.Next(view.ID); err != nil || len(after.Takes) != 2 {
			t.Fatalf("%+v %v", after, err)
		}
	}
	close(r.studio.hold)
	r.until(t, view.ID, "drawn", func(v View) bool { return v.Takes[1].State == StateReady })
}

// Of a moment that is not made into a comic nothing is kept.
func TestARefusedMomentIsNotKept(t *testing.T) {
	r := newRig(t)
	r.write = func(int, string) (json.RawMessage, error) {
		return json.RawMessage(`{"ok":false,"decline":"Not this one."}`), nil
	}
	view, err := r.Make(Source{Text: "grandma is gone"}, "")
	if err != nil {
		t.Fatal(err)
	}
	r.until(t, view.ID, "settled", done)
	if raw, _ := os.ReadFile(filepath.Join(r.Dir, view.ID, "comic.json")); len(raw) == 0 || strings.Contains(string(raw), "grandma") {
		t.Fatalf("kept %s", raw)
	}
}

// A row Chat did not take is shown again until it does.
func TestARowChatDidNotTakeIsShownAgain(t *testing.T) {
	was := showAgainAfter
	showAgainAfter = time.Millisecond
	t.Cleanup(func() { showAgainAfter = was })
	r := newRig(t)
	show, failed := r.Manager.Show, 0
	r.Manager.Show = func(view View, first bool) error {
		if len(view.Takes) > 0 && view.Takes[0].State == StateReady && failed < 3 {
			failed++
			return errors.New("database is locked")
		}
		return show(view, first)
	}
	view := r.drawn(t)
	r.jobs.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	if last := r.views[len(r.views)-1]; last.ID != view.ID || last.Takes[0].State != StateReady || failed != 3 {
		t.Fatalf("shown last %+v, failed %d", last, failed)
	}
}

// What Settings says is what the person can do about it, of the account that
// is nearest to drawing.
func TestWhatIsMissing(t *testing.T) {
	yes, no := allowedTools(), allowedTools()
	no[toolDraw] = false
	old := Account{Tools: map[string]bool{toolJob: true}}
	changed := Account{Tools: no, Changed: map[string]bool{toolDraw: true}}
	for _, c := range []struct {
		accounts []Account
		want     string
	}{
		{nil, "Connect Onlora"}, {[]Account{{Paused: true, Tools: yes}}, "Turn on Onlora"}, {[]Account{old}, "can’t draw comics"},
		{[]Account{old, {Tools: no}}, "Allow Onlora’s drawing tools"}, {[]Account{{Tools: no}, changed}, "Onlora changed"}, {[]Account{changed, {Tools: yes}}, ""},
	} {
		if got := Missing(c.accounts); c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%+v: %q, want %q", c.accounts, got, c.want)
		}
	}
}

// Off while an order picks its account: nothing is left looking as if it were
// still being made, whatever the job was about to write down.
func TestOffLeavesNothingHalfMade(t *testing.T) {
	r := newRig(t)
	r.list = lines(`{"ok":true,"panel":4,"caption":"Fine.","private":[]}`)
	var on atomic.Bool
	on.Store(true)
	r.On = on.Load
	view := r.drawn(t)
	r.jobs.Wait()
	// No account on the page yet, so picking one is written down.
	if err := r.change(view.ID, func(c *Comic) error { c.Takes[0].Pages[0].Account = ""; return nil }); err != nil {
		t.Fatal(err)
	}
	orders, pick := len(r.studio.refs()), r.Artist.Accounts
	r.Artist.Accounts = func(ctx context.Context) ([]Account, error) {
		on.Store(false)
		r.Stop()
		return pick(ctx)
	}
	if _, err := r.Change(view.ID, 0, "last one: Fine"); err != nil {
		t.Fatal(err)
	}
	r.jobs.Wait()
	view, _ = r.Get(view.ID)
	if take := view.Takes[0]; take.Asked != "" || !take.Again || take.Note != sayOff || len(r.studio.refs()) != orders {
		t.Fatalf("%+v ordered %q", take, r.studio.refs())
	}
}

// Something private that only the last look finds (a project made since) is
// not sent, and trying again writes another script instead of looking again.
func TestTheLastLookWritesAnew(t *testing.T) {
	r := newRig(t)
	var known atomic.Bool
	r.Manager.Known = func(text string) []string {
		if known.Load() && strings.Contains(text, "Tidepool") {
			return []string{"Tidepool"}
		}
		return nil
	}
	r.write = func(n int, _ string) (json.RawMessage, error) {
		if n == 1 {
			return scripted("Tidepool!", nil), nil
		}
		return scripted("Mine.", nil), nil
	}
	r.studio.hold = make(chan struct{})
	view, err := r.Make(Source{Text: "the box"}, "")
	if err != nil {
		t.Fatal(err)
	}
	for len(r.studio.refs()) == 0 {
		time.Sleep(time.Millisecond)
	}
	r.Stop()
	r.jobs.Wait()
	known.Store(true)
	close(r.studio.hold)
	if _, err := r.Again(view.ID, 0); err != nil {
		t.Fatal(err)
	}
	view = r.until(t, view.ID, "settled", func(v View) bool { return v.Takes[0].State != StateDrawing })
	if view.Takes[0].State != StateBroke || view.Takes[0].Say != sayPrivate {
		t.Fatalf("%+v", view)
	}
	if _, err := r.Again(view.ID, 0); err != nil {
		t.Fatal(err)
	}
	view = r.until(t, view.ID, "drawn", func(v View) bool { return v.Takes[0].State == StateReady })
	if view.Takes[0].Captions[0] != "Mine." {
		t.Fatalf("%+v", view)
	}
}

// ---- What the recheck of 12-23 found.

func refusal(code string) json.RawMessage {
	return json.RawMessage(`{"isError":true,"structuredContent":{"error":{"code":"` + code + `","message":"m","retryable":false}}}`)
}

// The picture engine refuses a script only after Onlora took the order: the
// job fails, and Try again writes another script instead of sending this one
// for ever. An engine that is only down keeps it.
func TestAScriptTheEngineRefusesIsWrittenAnew(t *testing.T) {
	for code, anew := range map[string]bool{"UPSTREAM_REFUSED": true, "UPSTREAM_ERROR": false} {
		t.Run(code, func(t *testing.T) {
			r := newRig(t)
			var mu sync.Mutex
			var refs []string
			call := r.Artist.Call
			r.Artist.Call = func(ctx context.Context, account, tool string, args map[string]any) (json.RawMessage, error) {
				if tool != toolDraw && tool != toolJob {
					return call(ctx, account, tool, args)
				}
				if tool != toolJob {
					mu.Lock()
					refs = append(refs, args["ref"].(string))
					mu.Unlock()
					return json.RawMessage(`{"structuredContent":{"jobs":[{"id":"j","status":"queued"}]}}`), nil
				}
				return json.RawMessage(`{"structuredContent":{"jobs":[{"id":"j","status":"failed","error":{"code":"` + code + `","message":"m","retryable":false}}]}}`), nil
			}
			view := r.drawn(t)
			r.jobs.Wait()
			want := map[bool]string{true: sayRefused, false: sayNoDrawing}[anew]
			if view.Takes[0].Say != want || len(refs) != maxTries {
				t.Fatalf("%+v ordered %q", view, refs)
			}
			before := len(r.writes)
			if _, err := r.Again(view.ID, 0); err != nil {
				t.Fatal(err)
			}
			r.jobs.Wait()
			if (len(r.writes) > before) != anew || len(refs) != 2*maxTries {
				t.Fatalf("%d more scripts, ordered %q", len(r.writes)-before, refs)
			}
			seen := map[string]bool{}
			for _, ref := range refs {
				if seen[ref] {
					t.Fatalf("an id used twice: %q", refs)
				}
				seen[ref] = true
			}
		})
	}
}

// Once an order was taken, whatever goes wrong with asking how it stands says
// nothing about the order: it keeps its id, and is paid for once.
func TestAnErrorAfterTheOrderIsNotARefusal(t *testing.T) {
	answers := map[string]json.RawMessage{
		"NOT_FOUND": refusal("NOT_FOUND"), "ACCESS_REQUIRED": refusal("ACCESS_REQUIRED"), "INTERNAL": refusal("INTERNAL"), "INVALID_INPUT": refusal("INVALID_INPUT"),
		"plain text": json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"Something went wrong"}]}`),
	}
	for name, answer := range answers {
		for _, change := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, a changed line: %v", name, change), func(t *testing.T) {
				r := newRig(t)
				r.list = lines(`{"ok":true,"panel":4,"caption":"Fine.","private":[]}`)
				var broken atomic.Bool
				call := r.Artist.Call
				r.Artist.Call = func(ctx context.Context, account, tool string, args map[string]any) (json.RawMessage, error) {
					if tool == toolJob && broken.Load() {
						return answer, nil
					}
					return call(ctx, account, tool, args)
				}
				broken.Store(!change)
				view := r.drawn(t)
				want := 1
				if change {
					want = 2
					broken.Store(true)
					if _, err := r.Change(view.ID, 0, "last one: Fine"); err != nil {
						t.Fatal(err)
					}
					if view = r.until(t, view.ID, "settled", settled); !view.Takes[0].Again {
						t.Fatalf("the change was given up: %+v", view)
					}
				} else if view.Takes[0].State != StateBroke {
					t.Fatalf("%+v", view)
				}
				r.jobs.Wait()
				written := len(r.writes)
				broken.Store(false)
				if _, err := r.Again(view.ID, 0); err != nil {
					t.Fatal(err)
				}
				r.until(t, view.ID, "here", func(v View) bool { return v.Takes[0].State == StateReady && settled(v) && !v.Takes[0].Again })
				if r.jobs.Wait(); r.charged() != want || !change && len(r.writes) != written {
					t.Fatalf("charged %d, want %d; %d more scripts", r.charged(), want, len(r.writes)-written)
				}
			})
		}
	}
}

// What is wrong with the account or the engine is not wrong with the script:
// it is kept, and the agent is not asked for another.
func TestAnAccountProblemKeepsTheScript(t *testing.T) {
	for code, say := range map[string]string{"ACCESS_REQUIRED": sayNoAccess, "MODEL_UNAVAILABLE": sayNoDrawing, "UNAUTHORIZED": sayNoDrawing, quotaExceeded: sayNoQuota, "INVALID_WORK": sayRefused} {
		t.Run(code, func(t *testing.T) {
			r := newRig(t)
			call := r.Artist.Call
			r.Artist.Call = func(ctx context.Context, account, tool string, args map[string]any) (json.RawMessage, error) {
				if tool != toolDraw && tool != toolJob {
					return call(ctx, account, tool, args)
				}
				return refusal(code), nil
			}
			view := r.drawn(t)
			r.jobs.Wait()
			if view.Takes[0].Say != say {
				t.Fatalf("said %q", view.Takes[0].Say)
			}
			before := len(r.writes)
			_, _ = r.Again(view.ID, 0)
			r.jobs.Wait()
			if anew := len(r.writes) > before; anew != (say == sayRefused) {
				t.Fatalf("%d more scripts", len(r.writes)-before)
			}
		})
	}
}

// When Chat does not let go of the row, nothing is deleted and the comic goes
// on as it was: deleting can be tried again.
func TestDeletingTakesTheRowAwayFirst(t *testing.T) {
	r := newRig(t)
	view := r.drawn(t)
	locked := true
	r.Manager.Remove = func(string) error {
		if locked {
			return errors.New("database is locked")
		}
		return nil
	}
	if err := r.Delete(view.ID); err == nil {
		t.Fatal("said nothing")
	}
	after, err := r.Get(view.ID)
	if err != nil || after.Takes[0].State != StateReady {
		t.Fatalf("%+v %v", after, err)
	}
	size(t, after.Takes[0].Picture)
	locked = false
	if err := r.Delete(view.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, view.ID)); !os.IsNotExist(err) {
		t.Fatalf("kept: %v", err)
	}
}
