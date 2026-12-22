package comics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// studio is a fake Onlora: it remembers every order as it arrived, answers the
// same ref with the same job, and can lose an answer after taking an order or
// fail a job.
type studio struct {
	mu      sync.Mutex
	orders  []map[string]any
	tools   []string
	jobs    map[string]string // ref -> job
	charged int
	// loses is how many answers to an order get lost after it was taken,
	// fails how many jobs fail.
	loses, fails int
	hold         chan struct{}
	server       *httptest.Server
}

func newStudio(t *testing.T) *studio {
	s := &studio{jobs: map[string]string{}}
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
			return []Account{{ID: "acc", Allowed: map[string]bool{toolDraw: true, toolLine: true, toolJob: true}}}, nil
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
			ref := args["ref"].(string)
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
			return answer(map[string]any{"job": map[string]any{"id": job, "status": "queued"}, "assets": []any{}})
		},
	}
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
		Show: func(view View) error {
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
	if sent := r.studio.sent(); strings.Contains(sent, "快递") || !strings.Contains(sent, `"cat":"p13"`) {
		t.Fatalf("sent %s", sent)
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
	if r.studio.tools[len(r.studio.tools)-1] != toolLine || order["panel"] != 4 || order["caption"] != "Fine." || !strings.HasPrefix(order["comic"].(string), "img_") {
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
		return []Account{{ID: "acc", Allowed: map[string]bool{toolJob: true}}}, nil
	}
	if view := r.drawn(t); view.Takes[0].Say != sayNoAccount {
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
