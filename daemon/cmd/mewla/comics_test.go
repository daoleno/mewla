package main

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"maps"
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
		// As connections does: a call of Mewla's own needs no grant.
		if p.paused || p.tools[q.Tool] == "" || !q.Own && !p.allowed(q.Tool) {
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

// agent invokes a tool as Brain or a Worker does: with the person's grant only.
func (f *fakePlugins) agent(t *testing.T, account, tool string) error {
	_, err := f.handle(t.Context(), connections.Request{Action: "invoke", ID: account, Tool: tool})
	return err
}

// Turning comics on is the person's yes to Mewla drawing them. The comics call
// the drawing tools on that right; agents may do exactly what they could before.
func TestTheSwitchLetsMewlaDrawAndAllowsAgentsNothing(t *testing.T) {
	account := onlora("a", comics.Tools...)
	f := &fakePlugins{accounts: []*plugin{account}}
	m := f.maker(t)
	before := maps.Clone(account.grants)
	if say := turn(t, m, true); say != "" || m.Setting().Pet != "p13" {
		t.Fatalf("%q %+v", say, m.Setting())
	}
	artist := m.artist()
	for _, tool := range comics.Tools {
		if _, err := artist.Call(t.Context(), "a", tool, nil); err != nil {
			t.Fatalf("a comic could not call %s: %v", tool, err)
		}
		if f.agent(t, "a", tool) == nil {
			t.Fatalf("an agent could call %s", tool)
		}
	}
	// Any other tool a comic asks for is held to the person's grant.
	if _, err := artist.Call(t.Context(), "a", "delete_project", nil); err == nil {
		t.Fatal("a comic called a tool that is not a drawing tool")
	}
	if say := turn(t, m, false); say != "" {
		t.Fatalf("off: %q", say)
	}
	for _, tool := range comics.Tools {
		if _, err := artist.Call(t.Context(), "a", tool, nil); !errors.Is(err, comics.ErrOff) {
			t.Fatalf("%s while off: %v", tool, err)
		}
	}
	if len(f.policies) != 0 || !reflect.DeepEqual(account.grants, before) {
		t.Fatalf("the switch changed what agents may do: %v %+v", account.grants, f.policies)
	}
}

// What agents may not do, or must review, is nothing to a comic. An account that
// is turned off, or lacks a tool, draws none.
func TestWhatAgentsMayDoIsNothingToAComic(t *testing.T) {
	account := onlora("a", comics.Tools...)
	f := &fakePlugins{accounts: []*plugin{account}}
	m := f.maker(t)
	turn(t, m, true)
	// The person blocked one for agents, and Onlora changed another they had allowed.
	account.grants[line], account.tools[line] = "1", "2"
	account.grants[draw] = ""
	if say := m.Check(t.Context()); say != "" {
		t.Fatalf("said %q", say)
	}
	if id, err := m.artist().Pick(t.Context(), ""); err != nil || id != "a" {
		t.Fatalf("%q %v", id, err)
	}
	// Looking at the job is a read the person allows, as before.
	account.tools["get_job"] = "2"
	if say := m.Check(t.Context()); say != "Onlora changed a tool comics use. Review it in Extensions" {
		t.Fatalf("said %q", say)
	}
	delete(account.grants, "get_job")
	if say := m.Check(t.Context()); say != "Allow Onlora’s get_job tool in Extensions" {
		t.Fatalf("said %q", say)
	}
	account.paused = true
	if say := m.Check(t.Context()); say != "Turn on Onlora in Extensions" {
		t.Fatalf("said %q", say)
	}
	account.paused = false
	delete(account.tools, line)
	if say := m.Check(t.Context()); say != "This Onlora account can’t draw comics" {
		t.Fatalf("said %q", say)
	}
}

// Following "Connect Onlora in Extensions" is enough; one account that cannot
// draw or does not answer keeps no other back.
func TestOnloraConnectedAfterTheSwitchDraws(t *testing.T) {
	f := &fakePlugins{fail: map[string]bool{}}
	m := f.maker(t)
	if say := turn(t, m, true); say != "Connect Onlora in Extensions" {
		t.Fatalf("said %q", say)
	}
	f.accounts = []*plugin{onlora("old"), onlora("down", comics.Tools...), onlora("b", comics.Tools...)}
	f.fail["get/down"] = true
	if account, err := m.artist().Pick(t.Context(), ""); err != nil || account != "b" {
		t.Fatalf("%q %v", account, err)
	}
}

// earlier is a computer whose comics were on when the switch allowed agents the
// comic tools itself: the accounts, and what it wrote down.
func earlier(t *testing.T, m *comicMaker, enabled bool, accounts ...*plugin) {
	t.Helper()
	for _, account := range accounts {
		for _, tool := range []string{"draw_cat_comic", "change_cat_comic_line"} {
			account.tools[tool], account.grants[tool] = "1", "1"
		}
	}
	if err := comics.ChangeSetting(m.stateDir, func(s *comics.Setting) {
		s.Enabled = enabled
		for _, account := range accounts {
			s.Granted[account.id] = []string{"draw_cat_comic", "change_cat_comic_line"}
		}
	}); err != nil {
		t.Fatal(err)
	}
}

// Whoever had comics on notices nothing after the update. What the earlier
// switch allowed agents is taken back while they stay on, and nothing else.
func TestAnUpdateTakesBackTheSwitchesGrantsAndComicsGoOn(t *testing.T) {
	account := onlora("a", comics.Tools...)
	f := &fakePlugins{accounts: []*plugin{account}}
	m := f.maker(t)
	before := maps.Clone(account.grants)
	// As the switch that allowed agents the drawing tools themselves left it.
	for _, tool := range comics.Tools {
		account.grants[tool] = "1"
	}
	if err := comics.ChangeSetting(m.stateDir, func(s *comics.Setting) { s.Enabled, s.Granted["a"] = true, comics.Tools }); err != nil {
		t.Fatal(err)
	}
	if say := m.Check(t.Context()); say != "" || !m.Setting().Enabled || len(m.Setting().Granted) != 0 {
		t.Fatalf("%q %+v", say, m.Setting())
	}
	if !reflect.DeepEqual(account.grants, before) {
		t.Fatalf("agents still have %v", account.grants)
	}
	if _, err := m.artist().Call(t.Context(), "a", draw, nil); err != nil {
		t.Fatal(err)
	}
}

// Off takes back what an earlier switch allowed, all of it and nothing else.
func TestOffTakesBackWhatAnEarlierSwitchAllowed(t *testing.T) {
	const old, oldLine = "draw_cat_comic", "change_cat_comic_line"
	clean := func(a *plugin) bool { return !a.allowed(old) && !a.allowed(oldLine) }
	t.Run("and nothing the person had allowed", func(t *testing.T) {
		account := onlora("a", comics.Tools...)
		m := (&fakePlugins{accounts: []*plugin{account}}).maker(t)
		before := maps.Clone(account.grants)
		earlier(t, m, true, account)
		if say := turn(t, m, false); say != "" || !reflect.DeepEqual(account.grants, before) || len(m.Setting().Granted) != 0 {
			t.Fatalf("%q %v %v", say, account.grants, m.Setting())
		}
	})
	t.Run("on an account paused meanwhile", func(t *testing.T) {
		account := onlora("a")
		m := (&fakePlugins{accounts: []*plugin{account}}).maker(t)
		earlier(t, m, true, account)
		account.paused = true
		if say := turn(t, m, false); say != "" || !clean(account) {
			t.Fatalf("%q %v", say, account.grants)
		}
	})
	t.Run("one that fails is said and tried again", func(t *testing.T) {
		a, b := onlora("a"), onlora("b")
		f := &fakePlugins{accounts: []*plugin{a, b}, fail: map[string]bool{"policy/a": true}}
		m := f.maker(t)
		earlier(t, m, true, a, b)
		if say := turn(t, m, false); say != comicsStillAllowed || m.Left() != say || !clean(b) || clean(a) {
			t.Fatalf("%q %v %v", say, a.grants, b.grants)
		}
		f.fail["policy/a"] = false
		if say := m.Check(t.Context()); say != "" || m.Left() != "" || !clean(a) {
			t.Fatalf("%q %v", say, a.grants)
		}
	})
	t.Run("an account that is gone keeps nothing", func(t *testing.T) {
		a, b := onlora("a"), onlora("b")
		f := &fakePlugins{accounts: []*plugin{a, b}}
		m := f.maker(t)
		earlier(t, m, true, a, b)
		a.signOut, f.accounts = true, []*plugin{a}
		if say := turn(t, m, false); say != "" || len(m.Setting().Granted) != 0 {
			t.Fatalf("%q %v", say, m.Setting())
		}
	})
	t.Run("a tool Onlora no longer has keeps no other allowed", func(t *testing.T) {
		account := onlora("a")
		m := (&fakePlugins{accounts: []*plugin{account}}).maker(t)
		earlier(t, m, true, account)
		delete(account.tools, old)
		delete(account.grants, old)
		if say := turn(t, m, false); say != "" || account.allowed(oldLine) {
			t.Fatalf("%q %v", say, account.grants)
		}
	})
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
	earlier(t, m, true, f.accounts[0])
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
