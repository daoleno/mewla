package main

import (
	"context"
	"encoding/json"
	"errors"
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
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/comics"
	"github.com/daoleno/mewla/daemon/connections"
	"github.com/daoleno/mewla/daemon/friends"
	"github.com/daoleno/mewla/daemon/watch"
)

const (
	draw = "generate_image"
	line = "edit_image"
)

// plugin is one account as connections.Manager keeps it: the definition of
// each tool, and the definition the person (or the switch) allowed.
type plugin struct {
	id, kind        string
	paused, signOut bool
	tools, grants   map[string]string
}

// fakePlugins answers as connections.Manager does: a grant is for one
// definition of a tool, policy refuses the whole list when a tool is unknown,
// and what "updates" finds arrives as new tools.
type fakePlugins struct {
	mu       sync.Mutex
	accounts []*plugin
	arriving map[string]string
	fail     map[string]bool // action/account
	invoked  []string
	policies []connections.Request
}

func onlora(id string, tools ...string) *plugin {
	p := &plugin{id: id, kind: "onlora", tools: map[string]string{"get_job": "1", "generate_voice": "1", "delete_project": "1"}, grants: map[string]string{"get_job": "1", "generate_voice": "1"}}
	for _, tool := range tools {
		p.tools[tool] = "1"
	}
	return p
}

func (p *plugin) allowed(tool string) bool {
	return p.grants[tool] != "" && p.grants[tool] == p.tools[tool]
}

func (p *plugin) account() connections.Account {
	out := connections.Account{ID: p.id, Integration: p.kind, Enabled: !p.paused, Status: "connected"}
	if p.signOut {
		out.Status, out.Enabled = "disconnected", false
	}
	for name := range p.tools {
		out.Tools = append(out.Tools, connections.Tool{Name: name, Allowed: p.allowed(name), Changed: p.grants[name] != "" && !p.allowed(name)})
	}
	return out
}

func (f *fakePlugins) handle(_ context.Context, q connections.Request) (connections.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if q.Action == "list" {
		var out []connections.Account
		for _, a := range f.accounts {
			out = append(out, a.account())
		}
		return connections.Response{Accounts: out}, nil
	}
	at := slices.IndexFunc(f.accounts, func(p *plugin) bool { return p.id == q.ID })
	if at < 0 {
		return connections.Response{}, errors.New("plugin account not found")
	}
	p := f.accounts[at]
	if f.fail[q.Action+"/"+q.ID] {
		return connections.Response{}, errors.New("disk full")
	}
	switch q.Action {
	case "updates":
		for name, definition := range f.arriving {
			p.tools[name] = definition
		}
	case "get":
	case "policy":
		f.policies = append(f.policies, q)
		for _, name := range q.Tools {
			if p.tools[name] == "" {
				return connections.Response{}, errors.New("tool not found: " + name)
			}
		}
		for _, name := range q.Tools {
			if delete(p.grants, name); q.Allowed {
				p.grants[name] = p.tools[name]
			}
		}
	case "invoke":
		if !p.allowed(q.Tool) {
			return connections.Response{}, errors.New("tool is not allowed")
		}
		f.invoked = append(f.invoked, q.Tool)
		return connections.Response{Result: json.RawMessage(`{"structuredContent":{"job":{"id":"j"},"jobs":[{"id":"j","status":"running"}]}}`)}, nil
	default:
		return connections.Response{}, errors.New("not asked for: " + q.Action)
	}
	account := p.account()
	return connections.Response{Account: &account}, nil
}

func (f *fakePlugins) maker(t *testing.T) *comicMaker {
	return &comicMaker{stateDir: t.TempDir(), plugins: f.handle}
}

// allows says whether every one of these tools may run on the account.
func allows(p *plugin, tools ...string) bool {
	return !slices.ContainsFunc(tools, func(tool string) bool { return !p.allowed(tool) })
}

// turn is the switch in the app: set, then what is said under it.
func turn(t *testing.T, m *comicMaker, on bool) string {
	t.Helper()
	if err := m.Set(t.Context(), on, "p13"); err != nil {
		t.Fatal(err)
	}
	if m.Setting().Enabled != on {
		t.Fatalf("the switch stands at %v", !on)
	}
	return m.Check(t.Context())
}

// Turning comics on is the person's yes to the tools that draw them, on
// their Onlora account and on nothing else; turning them off takes those back.
func TestTheSwitchAllowsTheComicToolsAndNoOther(t *testing.T) {
	account := onlora("on")
	paused := onlora("paused", comics.Tools...)
	paused.paused = true
	other := &plugin{id: "gh", kind: "github", tools: map[string]string{draw: "1"}, grants: map[string]string{}}
	f := &fakePlugins{accounts: []*plugin{other, paused, account}, arriving: map[string]string{draw: "1", line: "1", "add_asset": "1", "create_project": "1", "publish_everything": "1"}}
	m := f.maker(t)
	if m.Setting().Enabled {
		t.Fatal("on before anyone turned it on")
	}
	before := map[string]string{"get_job": "1", "generate_voice": "1"}
	if say := turn(t, m, true); say != "" || !allows(account, comics.Tools...) || m.Setting().Pet != "p13" {
		t.Fatalf("%q %+v", say, account)
	}
	if len(other.grants) != 0 || !reflect.DeepEqual(paused.grants, before) || len(account.grants) != len(before)+len(comics.Tools) {
		t.Fatalf("more was allowed: %v %v %v", other.grants, paused.grants, account.grants)
	}
	if say := turn(t, m, false); say != "" || !reflect.DeepEqual(account.grants, before) || len(m.Setting().Granted) != 0 {
		t.Fatalf("off: %q %v %v", say, account.grants, m.Setting())
	}
	for _, q := range f.policies {
		if q.ID != "on" || q.Tool != "" || q.Group != "" {
			t.Fatalf("asked for more: %+v", q)
		}
	}
}

// The switch takes back what it allowed itself, all of it and nothing else.
func TestOffTakesBackWhatTheSwitchAllowed(t *testing.T) {
	t.Run("not what the person had allowed before", func(t *testing.T) {
		account := onlora("a", comics.Tools...)
		account.grants[draw] = "1"
		m := (&fakePlugins{accounts: []*plugin{account}}).maker(t)
		turn(t, m, true)
		turn(t, m, false)
		if !account.allowed(draw) || account.allowed(line) {
			t.Fatalf("%v", account.grants)
		}
	})
	t.Run("on an account paused meanwhile", func(t *testing.T) {
		account := onlora("a", comics.Tools...)
		m := (&fakePlugins{accounts: []*plugin{account}}).maker(t)
		turn(t, m, true)
		account.paused = true
		if say := turn(t, m, false); say != "" || account.allowed(draw) || account.allowed(line) {
			t.Fatalf("%q %v", say, account.grants)
		}
	})
	t.Run("one that fails is said and tried again", func(t *testing.T) {
		a, b := onlora("a", comics.Tools...), onlora("b", comics.Tools...)
		f := &fakePlugins{accounts: []*plugin{a, b}, fail: map[string]bool{}}
		m := f.maker(t)
		turn(t, m, true)
		f.fail["policy/a"] = true
		if say := turn(t, m, false); say != comicsStillAllowed || m.Left() != say || b.allowed(draw) || !a.allowed(draw) {
			t.Fatalf("%q %v %v", say, a.grants, b.grants)
		}
		f.fail["policy/a"] = false
		if say := m.Check(t.Context()); say != "" || m.Left() != "" || a.allowed(draw) || a.allowed(line) {
			t.Fatalf("%q %v", say, a.grants)
		}
	})
	t.Run("an account that is gone keeps nothing", func(t *testing.T) {
		a, b := onlora("a", comics.Tools...), onlora("b", comics.Tools...)
		f := &fakePlugins{accounts: []*plugin{a, b}}
		m := f.maker(t)
		turn(t, m, true)
		a.signOut, f.accounts = true, []*plugin{a}
		if say := turn(t, m, false); say != "" || len(m.Setting().Granted) != 0 {
			t.Fatalf("%q %v", say, m.Setting())
		}
	})
	t.Run("a tool Onlora no longer has keeps no other allowed", func(t *testing.T) {
		account := onlora("a", comics.Tools...)
		m := (&fakePlugins{accounts: []*plugin{account}}).maker(t)
		turn(t, m, true)
		delete(account.tools, draw)
		delete(account.grants, draw)
		if say := turn(t, m, false); say != "" || account.allowed(line) {
			t.Fatalf("%q %v", say, account.grants)
		}
	})
}

// Following "Connect Onlora in Extensions" is enough, and so is making a comic
// right after it; one account that cannot draw or does not answer keeps no
// other back.
func TestOnloraConnectedAfterTheSwitchIsAllowed(t *testing.T) {
	f := &fakePlugins{fail: map[string]bool{}}
	m := f.maker(t)
	if say := turn(t, m, true); say != "Connect Onlora in Extensions" {
		t.Fatalf("said %q", say)
	}
	first := onlora("a", comics.Tools...)
	f.accounts = []*plugin{onlora("old"), onlora("down", comics.Tools...), first}
	f.fail["get/down"], f.fail["updates/old"] = true, true
	if say := m.Check(t.Context()); say != "" || !first.allowed(draw) || !first.allowed(line) {
		t.Fatalf("%q %v", say, first.grants)
	}
	second := onlora("b", comics.Tools...)
	f.accounts = []*plugin{second}
	if account, err := m.artist().Pick(t.Context(), ""); err != nil || account != "b" {
		t.Fatalf("%q %v", account, err)
	}
}

// A computer that had comics on when they drew with two tools of their own has
// said yes to those only. The general tools are not allowed by that yes: the
// switch says what is missing, and turning comics off and on allows them.
func TestAnUpdateAllowsNoWiderToolsByItself(t *testing.T) {
	account := onlora("a", comics.Tools...)
	account.tools["draw_cat_comic"], account.tools["change_cat_comic_line"] = "1", "1"
	account.grants["draw_cat_comic"], account.grants["change_cat_comic_line"] = "1", "1"
	m := (&fakePlugins{accounts: []*plugin{account}}).maker(t)
	if err := comics.ChangeSetting(m.stateDir, func(s *comics.Setting) {
		s.Enabled, s.Granted["a"] = true, []string{"draw_cat_comic", "change_cat_comic_line"}
	}); err != nil {
		t.Fatal(err)
	}
	if say := m.Check(t.Context()); say != "Allow Onlora’s drawing tools in Extensions" {
		t.Fatalf("said %q", say)
	}
	for _, tool := range comics.Tools {
		if account.allowed(tool) {
			t.Fatalf("%s was allowed", tool)
		}
	}
	turn(t, m, false)
	if account.allowed("draw_cat_comic") || account.allowed("change_cat_comic_line") {
		t.Fatalf("still allowed: %v", account.grants)
	}
	if say := turn(t, m, true); say != "" || !allows(account, comics.Tools...) {
		t.Fatalf("%q %v", say, account.grants)
	}
}

// What the person decides in Extensions stands: a tool they turn off there
// stays off, and one Onlora changed waits for their review.
func TestTheSwitchDecidesNothingInThePersonsPlace(t *testing.T) {
	account := onlora("a", comics.Tools...)
	m := (&fakePlugins{accounts: []*plugin{account}}).maker(t)
	turn(t, m, true)
	delete(account.grants, line)
	if say := m.Check(t.Context()); say != "Allow Onlora’s drawing tools in Extensions" || account.allowed(line) {
		t.Fatalf("%q %v", say, account.grants)
	}
	account.grants[line] = "1"
	account.tools[draw] = "2"
	for range 2 {
		if say := m.Check(t.Context()); say != "Onlora changed the tools comics use. Review them in Extensions" || account.allowed(draw) {
			t.Fatalf("%q %v", say, account.grants)
		}
	}
	// Nor does turning the switch on allow a changed one the person had allowed.
	mine := onlora("a", comics.Tools...)
	mine.grants[draw], mine.tools[draw] = "1", "2"
	m = (&fakePlugins{accounts: []*plugin{mine}}).maker(t)
	if say := turn(t, m, true); !strings.HasPrefix(say, "Onlora changed") || mine.allowed(draw) {
		t.Fatalf("%q %v", say, mine.grants)
	}
}

const quietScript = `{"ok":true,"decline":"","taken_out":["罗晓彤"],"punchlines":["a","b"],"slips":["a","b"],"chosen":1,"title":"TITLE","cast":[],"things":[],"panels":[{"picture":"THE CAT","caption":"a"},{"picture":"THE CAT","caption":"b"},{"picture":"THE CAT","caption":"c"},{"picture":"THE CAT","caption":"d"}]}`

// Off ends what is being made, also when taking the permission back failed,
// and a daemon that starts while comics are off asks nobody anything.
func TestOffIsOff(t *testing.T) {
	f := &fakePlugins{accounts: []*plugin{onlora("a", comics.Tools...)}, fail: map[string]bool{"policy/a": false}}
	var mu sync.Mutex
	asked, gate := 0, make(chan struct{})
	m := f.maker(t)
	dir := t.TempDir()
	manager := func() *comics.Manager {
		return &comics.Manager{Dir: dir, Artist: m.artist(), On: func() bool { return m.Setting().Enabled },
			Write: func(ctx context.Context, _, _, _ string, _ []string) (json.RawMessage, error) {
				mu.Lock()
				asked++
				mu.Unlock()
				// An agent that finishes although nobody waits for it.
				<-gate
				return json.RawMessage(quietScript), nil
			},
			List: func(context.Context, string, string, string, []string) (json.RawMessage, error) {
				return json.RawMessage(`{"private":[]}`), nil
			},
		}
	}
	m.Manager = manager()
	if err := m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	turn(t, m, true)
	view, err := m.Make(comics.Source{Text: "x"}, "")
	if err != nil {
		t.Fatal(err)
	}
	for start := time.Now(); ; time.Sleep(time.Millisecond) {
		mu.Lock()
		n := asked
		mu.Unlock()
		if n == 1 {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatal("the agent was never asked")
		}
	}
	f.fail["policy/a"] = true
	if say := turn(t, m, false); say != comicsStillAllowed {
		t.Fatalf("said %q", say)
	}
	close(gate)
	time.Sleep(50 * time.Millisecond)
	m.Manager = manager()
	if err := m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	if view, _ = m.Get(view.ID); asked != 1 || len(f.invoked) != 0 || view.State != comics.StateBroke {
		t.Fatalf("asked %d, invoked %q, %+v", asked, f.invoked, view)
	}
}

// A comic's title is the agent's own and goes to nobody but Friends: there it
// is held to what the comic's own moment holds that is private.
func TestADraftsTitleHoldsNothingPrivate(t *testing.T) {
	for title, want := range map[string]string{"罗晓彤和快递": "A comic", "晓彤等快递": "A comic", "猫签收了": "猫签收了"} {
		t.Run(title, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			state := t.TempDir()
			manager, err := auth.NewManager(state)
			if err != nil {
				t.Fatal(err)
			}
			store := friends.NewStore(state)
			if err := store.SaveState(friends.State{Handle: "alice", EnabledAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			pictures := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = png.Encode(w, image.NewGray(image.Rect(0, 0, 200, 300)))
			}))
			t.Cleanup(pictures.Close)
			f := &fakePlugins{accounts: []*plugin{onlora("a", comics.Tools...)}}
			m := f.maker(t)
			m.stateDir, m.friends = state, &friends.Local{StateDir: state, Auth: manager}
			artist := m.artist()
			artist.HTTP = pictures.Client()
			artist.Call = func(context.Context, string, string, map[string]any) (json.RawMessage, error) {
				return json.RawMessage(`{"structuredContent":{"id":"prj","asset":{"id":"img_sheet"},"jobs":[{"id":"j","status":"succeeded"}],"assets":[{"id":"i","url":"` + pictures.URL + `"}]}}`), nil
			}
			m.Manager = &comics.Manager{Dir: t.TempDir(), Artist: artist,
				Write: func(context.Context, string, string, string, []string) (json.RawMessage, error) {
					return json.RawMessage(strings.Replace(quietScript, "TITLE", title, 1)), nil
				},
				List: func(context.Context, string, string, string, []string) (json.RawMessage, error) {
					return json.RawMessage(`{"private":[]}`), nil
				}}
			if err := m.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			turn(t, m, true)
			view, err := m.Make(comics.Source{Text: "x"}, "")
			for start := time.Now(); err == nil && (len(view.Takes) == 0 || view.Takes[0].Picture == ""); time.Sleep(time.Millisecond) {
				if view, err = m.Get(view.ID); time.Since(start) > 10*time.Second {
					t.Fatalf("never drawn: %+v", view)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Draft(t.Context(), view.ID, 0, true); err != nil {
				t.Fatal(err)
			}
			if drafts, _ := store.Drafts(); len(drafts) != 1 || drafts[0].Text != want {
				t.Fatalf("drafts %+v", drafts)
			}
		})
	}
}

// A moment goes to the agent the person chose, and to no other one that
// happens to be installed.
func TestAMomentIsNotHandedToAnotherAgent(t *testing.T) {
	automatic, row := watch.Routing{Source: "automatic"}, watch.Routing{Source: "routing.md"}
	for _, c := range []struct {
		agent, brains string
		routing       watch.Routing
		want          bool
	}{
		{"claude", "Claude", automatic, true}, {"codex", "claude", automatic, false}, {"claude", "grok", automatic, false},
		{"claude", "", automatic, false}, {"", "claude", automatic, false}, {"codex", "claude", row, true},
	} {
		if got := comicAgent(c.agent, c.brains, c.routing); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	// A row for the second reading names no other writer.
	bin, route := t.TempDir(), filepath.Join(t.TempDir(), "routing.md")
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	if err := os.WriteFile(route, []byte("| "+comicReaderTask+" | codex | default | low |"), 0o600); err != nil {
		t.Fatal(err)
	}
	for task, want := range map[string]string{comicWriterTask: "claude", comicReaderTask: "codex"} {
		asker := watch.NewAsker(watch.AskerOptions{Task: task, RoutingPath: route, Workdir: t.TempDir(), Preferred: func() string { return "claude" }, Strict: true})
		if agent, _, _ := asker.Expected(); agent != want {
			t.Errorf("%s is read by %s", task, agent)
		}
	}
	// With Claude chosen and only Codex installed, Codex would be asked.
	bin = t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	asker := watch.NewAsker(watch.AskerOptions{Task: "Comics", Workdir: t.TempDir(), Preferred: func() string { return "claude" }, Strict: true})
	if agent, _, routing := asker.Expected(); comicAgent(agent, "claude", routing) {
		t.Fatalf("%s would read it", agent)
	}
}
