// Package comics turns a moment in Chat into a four-panel comic starring the
// person's own cat (Settings, Labs, Comics; off by default).
//
// The person's own agent writes the script on this computer; the script, held
// against the privacy gate, is all that leaves, and the person's Onlora account
// draws it. A comic is kept in a directory of its own as it stands, so a daemon
// that restarts goes on where it was, under the ids it had already picked.
package comics

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
)

var logger = applog.Component("comics")

// States of a comic, of an ending and of a picture.
const (
	// StateThinking: the script is being written.
	StateThinking = "thinking"
	// StateWritten: the ending is scripted and waits to be asked for.
	StateWritten = "written"
	// StateDrawing: the picture is ordered.
	StateDrawing = "drawing"
	// StateReady: the picture is here.
	StateReady = "ready"
	// StateRefused: the agent will not make a comic of this.
	StateRefused = "refused"
	// StateBroke: it did not work out; trying again may.
	StateBroke = "broke"
)

const (
	// maxTakes is how many endings one moment gets.
	maxTakes = 4
	// maxTries is how many orders one picture gets when Onlora fails them.
	maxTries = 3
	// maxRuns is how often one job may run while the daemon is up.
	maxRuns = 12
	// maxText bounds a moment's words, maxAsked a change's.
	maxText  = 8000
	maxAsked = 300
	// thinkTime and drawTime bound a script and a picture, waiting included.
	thinkTime = 4 * time.Minute
	drawTime  = 10 * time.Minute
	// resumeWithin is how old an unfinished comic may be when the daemon
	// starts and still go on by itself; an older one offers Try again.
	resumeWithin = time.Hour
)

// Reasons a comic gives in the app, in words.
const (
	sayPrivate   = "I couldn’t tell this one without something private, so I left it."
	sayNoAccount = "Connect Onlora in Extensions, then try again."
	sayNoQuota   = "Onlora has no pictures left for now."
	sayNoScript  = "I couldn’t write this one."
	sayNoDrawing = "The drawing didn’t come."
	sayNoChange  = "I can change the words under one panel."
	sayNoLine    = "That would put something private in the picture."
	sayLineLost  = "The change didn’t come."
)

// Source is the moment. It stays on this computer.
type Source struct {
	Text    string `json:"text,omitempty"`
	Picture string `json:"picture,omitempty"`
}

// Page is one picture of an ending: the first, or the same with a line changed.
type Page struct {
	State    string   `json:"state"`
	Captions []string `json:"captions,omitempty"`
	// Asked, Panel and Line are a change: the person's words, and what the
	// agent made of them.
	Asked string `json:"asked,omitempty"`
	Panel int    `json:"panel,omitempty"`
	Line  string `json:"line,omitempty"`
	// Serial numbers the pictures ordered for this ending, never reused, and
	// Try the orders for this one: it moves only when Onlora says one failed.
	Serial int    `json:"serial"`
	Try    int    `json:"try"`
	Asset  string `json:"asset,omitempty"`
	File   string `json:"file,omitempty"`
	Marked string `json:"marked,omitempty"`
}

// Take is one ending.
type Take struct {
	State  string `json:"state"`
	Ending string `json:"ending,omitempty"`
	Title  string `json:"title,omitempty"`
	Script Script `json:"script"`
	// Wanted: the person asked to see it. The next ending is written while
	// one is drawn, and drawn when they do.
	Wanted bool   `json:"wanted"`
	Say    string `json:"say,omitempty"`
	Pages  []Page `json:"pages,omitempty"`
	// Page is the one shown; Changes counts the changes ever asked for.
	Page    int `json:"page"`
	Changes int `json:"changes,omitempty"`
	// Note says why the last change did not happen.
	Note string `json:"note,omitempty"`
}

// Comic is one moment's comic as it is kept.
type Comic struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Pet       string    `json:"pet"`
	State     string    `json:"state"`
	Say       string    `json:"say,omitempty"`
	Source    Source    `json:"source"`
	Endings   []string  `json:"endings,omitempty"`
	// Slips are the endings in a few words of the moment's own language.
	Slips   []string  `json:"slips,omitempty"`
	Private []Private `json:"private,omitempty"`
	Takes   []Take    `json:"takes,omitempty"`
}

// View is a comic as the apps see it: nothing of the moment but what is said
// under the panels, and what was left out, which only the person sees.
type View struct {
	ID    string `json:"id"`
	Pet   string `json:"pet"`
	State string `json:"state"`
	Say   string `json:"say,omitempty"`
	// Crossed are the endings that were thought of and not taken.
	Crossed []string   `json:"crossed,omitempty"`
	Left    []string   `json:"left,omitempty"`
	Takes   []TakeView `json:"takes,omitempty"`
	// More: another ending can be asked for.
	More bool `json:"more,omitempty"`
}

// TakeView is one ending in the app.
type TakeView struct {
	State    string   `json:"state"`
	Title    string   `json:"title,omitempty"`
	Captions []string `json:"captions,omitempty"`
	Picture  string   `json:"picture,omitempty"`
	Marked   string   `json:"marked,omitempty"`
	Say      string   `json:"say,omitempty"`
	// Asked is the change being made; Undo says one can be taken back.
	Asked string `json:"asked,omitempty"`
	Undo  bool   `json:"undo,omitempty"`
	Note  string `json:"note,omitempty"`
}

// Manager makes comics.
type Manager struct {
	// Dir keeps the comics, one directory each.
	Dir string
	// Write scripts (the person's agent at its best), List reads and checks
	// (a quicker one). Draw is the person's Onlora account.
	Write, List AskFunc
	Artist      *Artist
	// Known finds this computer's private names and secrets in a text.
	Known func(text string) []string
	// Show puts a comic into Chat, and again on every change.
	Show func(View) error
	Now  func() time.Time

	mu      sync.Mutex
	ctx     context.Context
	comics  map[string]*Comic
	running map[string]bool
	// runs counts a job's runs: one that never settles (a full disk) must not
	// ask the agent for ever.
	runs map[string]int
	jobs sync.WaitGroup
}

var (
	// ErrNotFound: no such comic.
	ErrNotFound = errors.New("no such comic")
	// ErrNothing: neither words nor a picture to make one of.
	ErrNothing = errors.New("a comic needs a message or a picture")
	// ErrBusy: the comic is not at a point where that can be asked.
	ErrBusy = errors.New("this comic is still being made")
)

func (m *Manager) gate(private []Private) Gate { return Gate{Private: private, Known: m.Known} }

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

// Start reads the kept comics and goes on with the unfinished ones. It must be
// called before anything else; ctx ends every job.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	m.ctx, m.comics, m.running, m.runs = ctx, map[string]*Comic{}, map[string]bool{}, map[string]int{}
	m.mu.Unlock()
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(m.Dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(m.Dir, entry.Name(), "comic.json"))
		if err != nil {
			continue
		}
		var comic Comic
		if json.Unmarshal(raw, &comic) != nil || comic.ID != entry.Name() {
			continue
		}
		m.mu.Lock()
		m.comics[comic.ID] = &comic
		m.mu.Unlock()
	}
	for _, comic := range m.all() {
		if m.now().Sub(comic.CreatedAt) < resumeWithin {
			m.advance(comic.ID)
			continue
		}
		if comic.unfinished() {
			_ = m.change(comic.ID, func(c *Comic) error { c.giveUp(); return nil })
		}
	}
	return nil
}

func (m *Manager) all() []Comic {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Comic, 0, len(m.comics))
	for _, comic := range m.comics {
		out = append(out, *comic)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// waiting: an ending the person asked for is on its way.
func (c *Comic) waiting() bool {
	return slices.ContainsFunc(c.Takes, func(take Take) bool {
		return take.Wanted && (take.State == StateThinking || take.State == StateDrawing)
	})
}

func (c *Comic) unfinished() bool {
	return c.State == StateThinking || c.waiting() || slices.ContainsFunc(c.Takes, func(take Take) bool { return take.changing() })
}

// giveUp turns what was never finished into something to try again.
func (c *Comic) giveUp() {
	if c.State == StateThinking {
		c.State, c.Say = StateBroke, sayNoScript
	}
	for i := range c.Takes {
		take := &c.Takes[i]
		if take.State == StateThinking || take.State == StateDrawing {
			take.State, take.Say = StateBroke, sayNoDrawing
		}
		take.dropChange(sayLineLost)
	}
}

// dropChange takes back a change that did not happen.
func (t *Take) dropChange(note string) {
	if n := len(t.Pages); n > 1 && t.Pages[n-1].State == StateDrawing {
		t.Pages, t.Note = t.Pages[:n-1], note
		t.Page = min(t.Page, n-2)
	}
}

func (t *Take) changing() bool {
	n := len(t.Pages)
	return n > 1 && t.Pages[n-1].State == StateDrawing
}

// Make starts a comic of the source, starring pet, and returns it as it
// stands. The rest arrives through Show.
func (m *Manager) Make(source Source, pet string) (View, error) {
	source.Text = clip(source.Text, maxText)
	source.Picture = strings.TrimSpace(source.Picture)
	if source.Text == "" && source.Picture == "" {
		return View{}, ErrNothing
	}
	if source.Picture != "" {
		if info, err := os.Stat(source.Picture); err != nil || !info.Mode().IsRegular() || !filepath.IsAbs(source.Picture) {
			return View{}, errors.New("the picture is not on this computer")
		}
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return View{}, err
	}
	comic := &Comic{ID: "mc-" + hex.EncodeToString(id[:]), CreatedAt: m.now(), Pet: Pet(pet), State: StateThinking, Source: source}
	m.mu.Lock()
	if m.comics == nil {
		m.mu.Unlock()
		return View{}, errors.New("comics are not running")
	}
	m.comics[comic.ID] = comic
	view := comic.view(m.Dir)
	err := m.save(comic)
	if err == nil {
		err = m.show(view)
	}
	if err != nil {
		delete(m.comics, comic.ID)
		_ = os.RemoveAll(filepath.Join(m.Dir, comic.ID))
	}
	m.mu.Unlock()
	if err != nil {
		return View{}, err
	}
	m.advance(comic.ID)
	return view, nil
}

// Next asks for another ending.
func (m *Manager) Next(id string) (View, error) {
	return m.act(id, func(c *Comic) error {
		if c.State != StateReady || c.waiting() {
			return ErrBusy
		}
		for i := range c.Takes {
			if !c.Takes[i].Wanted {
				c.Takes[i].Wanted = true
				if c.Takes[i].State == StateWritten {
					c.Takes[i].State = StateDrawing
				}
				return nil
			}
		}
		if len(c.Takes) >= maxTakes {
			return errors.New("that was the last ending")
		}
		c.Takes = append(c.Takes, Take{State: StateThinking, Wanted: true})
		return nil
	})
}

// Change asks for other words under one panel, in the person's own words.
func (m *Manager) Change(id string, take int, asked string) (View, error) {
	asked = clip(oneLine(asked), maxAsked)
	if asked == "" {
		return View{}, errors.New("say what to change")
	}
	return m.act(id, func(c *Comic) error {
		t, err := c.take(take)
		if err != nil {
			return err
		}
		if t.State != StateReady || t.changing() {
			return ErrBusy
		}
		// A change made after taking others back replaces them.
		t.Changes++
		t.Pages = append(t.Pages[:t.Page+1:t.Page+1], Page{State: StateDrawing, Asked: asked, Serial: t.Changes})
		t.Note = ""
		return nil
	})
}

// Undo shows the picture before the last change again.
func (m *Manager) Undo(id string, take int) (View, error) {
	return m.act(id, func(c *Comic) error {
		t, err := c.take(take)
		if err != nil {
			return err
		}
		if t.changing() || t.Page == 0 {
			return ErrBusy
		}
		t.Page, t.Note = t.Page-1, ""
		return nil
	})
}

// Again tries what broke once more. An order whose outcome is not known goes
// out under the id it had, so a picture that was drawn after all is fetched.
func (m *Manager) Again(id string, take int) (View, error) {
	return m.act(id, func(c *Comic) error {
		if c.State == StateBroke {
			c.State, c.Say, c.Takes = StateThinking, "", nil
			return nil
		}
		t, err := c.take(take)
		if err != nil {
			return err
		}
		if t.State != StateBroke {
			return ErrBusy
		}
		t.Say = ""
		if t.State = StateThinking; len(t.Script.Panels) > 0 {
			t.State = StateDrawing
		}
		return nil
	})
}

// Get is a comic as it stands.
func (m *Manager) Get(id string) (View, error) {
	return m.act(id, func(*Comic) error { return nil })
}

func (c *Comic) take(index int) (*Take, error) {
	if index < 0 || index >= len(c.Takes) || !c.Takes[index].Wanted {
		return nil, ErrNotFound
	}
	return &c.Takes[index], nil
}

func (m *Manager) act(id string, change func(*Comic) error) (View, error) {
	if err := m.change(id, change); err != nil {
		return View{}, err
	}
	m.mu.Lock()
	for name := range m.runs {
		// A person asking again gives every job its runs back.
		if strings.HasPrefix(name, id+"/") && !strings.HasSuffix(name, "/ahead") {
			delete(m.runs, name)
		}
	}
	m.mu.Unlock()
	m.advance(id)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.comics[id].view(m.Dir), nil
}

// change alters one comic, writes it down and shows it when it looks different.
func (m *Manager) change(id string, change func(*Comic) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	comic, ok := m.comics[id]
	if !ok {
		return ErrNotFound
	}
	next := comic.copy()
	if err := change(next); err != nil {
		return err
	}
	before, _ := json.Marshal(comic)
	after, _ := json.Marshal(next)
	if string(before) == string(after) {
		return nil
	}
	if err := m.save(next); err != nil {
		return err
	}
	was, _ := json.Marshal(comic.view(m.Dir))
	view := next.view(m.Dir)
	is, _ := json.Marshal(view)
	m.comics[id] = next
	if string(was) != string(is) {
		if err := m.show(view); err != nil {
			logger.Error("a comic could not be shown in Chat", applog.Err(err))
		}
	}
	return nil
}

func (m *Manager) show(view View) error {
	if m.Show == nil {
		return nil
	}
	return m.Show(view)
}

func (m *Manager) save(comic *Comic) error {
	dir := filepath.Join(m.Dir, comic.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(comic, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(dir, "comic.json"), raw, 0o600)
}

func (c *Comic) copy() *Comic {
	raw, _ := json.Marshal(c)
	var out Comic
	_ = json.Unmarshal(raw, &out)
	return &out
}

func (c *Comic) view(dir string) View {
	view := View{ID: c.ID, Pet: c.Pet, State: c.State, Say: c.Say}
	taken := map[string]bool{}
	for _, take := range c.Takes {
		if !take.Wanted {
			continue
		}
		taken[take.Ending] = true
		shown := TakeView{State: take.State, Title: take.Title, Captions: take.Script.Captions(), Say: take.Say, Note: take.Note}
		if take.State == StateReady {
			page := take.Pages[take.Page]
			shown.Captions = page.Captions
			shown.Picture = filepath.Join(dir, c.ID, page.File)
			shown.Marked = filepath.Join(dir, c.ID, page.Marked)
			shown.Undo = take.Page > 0
			if take.changing() {
				shown.Asked, shown.Undo = take.Pages[len(take.Pages)-1].Asked, false
			}
		} else {
			// What it will say is not told before it is drawn.
			shown.Title, shown.Captions = "", nil
		}
		view.Takes = append(view.Takes, shown)
	}
	for index, ending := range c.Endings {
		if taken[ending] {
			continue
		}
		if len(c.Slips) == len(c.Endings) && strings.TrimSpace(c.Slips[index]) != "" {
			ending = c.Slips[index]
		}
		view.Crossed = append(view.Crossed, slip(oneLine(ending)))
	}
	view.Left = leftOut(c.Source, c.Private)
	view.More = c.State == StateReady && (len(view.Takes) < len(c.Takes) || len(c.Takes) < maxTakes)
	return view
}

// leftOut is what the person is told was taken out of their moment: each
// private thing once, as it stands there. Both readings name things, and the
// writer's also names clock times, which may stay, and things the moment never
// says in so many words; a name inside a longer one is the same thing again.
func leftOut(source Source, private []Private) []string {
	var out []string
	for _, one := range private {
		name := strings.TrimSpace(one.Written)
		bare := letters(plain(name))
		if bare == "" || mayStay(name) {
			continue
		}
		if source.Picture == "" && !strings.Contains(letters(plain(source.Text)), bare) {
			continue
		}
		again := false
		for index, had := range out {
			had = letters(plain(had))
			if again = strings.Contains(had, bare); again {
				break
			}
			if again = strings.Contains(bare, had); again {
				out[index] = name
				break
			}
		}
		if !again {
			out = append(out, name)
		}
	}
	return out
}

// slip is an ending short enough for a scrap of paper: its first sentence.
func slip(ending string) string {
	if at := strings.IndexAny(ending, "。；;！!？?\n"); at > 0 {
		ending = ending[:at]
	} else if at := strings.Index(ending, ". "); at > 0 {
		ending = ending[:at]
	}
	return clip(ending, 60)
}

// advance starts whatever a comic waits for and is not being done.
func (m *Manager) advance(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	comic := m.comics[id]
	if comic == nil || m.ctx == nil || m.ctx.Err() != nil {
		return
	}
	if comic.State == StateThinking {
		m.start(id+"/first", func(ctx context.Context) { m.first(ctx, id) })
		return
	}
	if comic.State != StateReady || len(comic.Takes) == 0 {
		return
	}
	drawn := false
	for i, take := range comic.Takes {
		n := id + "/" + strconv.Itoa(i)
		switch {
		case take.State == StateThinking && !m.running[n+"/ahead"]:
			m.start(n+"/script", func(ctx context.Context) { m.another(ctx, id, i) })
		case take.State == StateDrawing:
			m.start(n+"/draw", func(ctx context.Context) { m.draw(ctx, id, i) })
		case take.changing():
			m.start(n+"/line", func(ctx context.Context) { m.redo(ctx, id, i, len(take.Pages)-1) })
		}
		drawn = drawn || take.State == StateDrawing
	}
	// The next ending is written while this one is drawn, so a swipe waits for
	// the drawing only.
	if last := comic.Takes[len(comic.Takes)-1]; drawn && last.Wanted && last.State == StateDrawing && len(comic.Takes) < maxTakes {
		index := len(comic.Takes)
		if name := id + "/" + strconv.Itoa(index) + "/ahead"; m.runs[name] == 0 {
			m.start(name, func(ctx context.Context) { m.ahead(ctx, id, index) })
		}
	}
}

// start runs one job unless it runs already. The caller holds the lock.
func (m *Manager) start(name string, job func(context.Context)) {
	if m.running[name] || m.runs[name] >= maxRuns {
		return
	}
	m.running[name] = true
	m.runs[name]++
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		job(m.ctx)
		m.mu.Lock()
		delete(m.running, name)
		m.mu.Unlock()
		if id, _, _ := strings.Cut(name, "/"); m.ctx.Err() == nil {
			m.advance(id)
		}
	}()
}

func (m *Manager) read(id string) (Comic, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	comic, ok := m.comics[id]
	if !ok {
		return Comic{}, false
	}
	return *comic.copy(), true
}

func (m *Manager) settle(id string, change func(*Comic) error) {
	if m.ctx.Err() != nil {
		// The daemon is going down: what is on disk goes on when it is back.
		return
	}
	if err := m.change(id, change); err != nil && !errors.Is(err, errMoved) {
		logger.Error("a comic could not be kept", applog.Err(err))
	}
}

// errMoved: the comic changed under a job whose result no longer fits.
var errMoved = errors.New("the comic moved on")

// first writes the first script.
func (m *Manager) first(ctx context.Context, id string) {
	comic, ok := m.read(id)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, thinkTime)
	defer cancel()
	out, private, err := m.script(ctx, comic.Source, nil, nil, nil)
	m.settle(id, func(c *Comic) error {
		switch {
		case errors.Is(err, errPrivate):
			c.State, c.Say = StateRefused, sayPrivate
		case err != nil:
			logger.Info("a comic's script did not come", applog.Err(err))
			c.State, c.Say = StateBroke, sayNoScript
		case !out.OK:
			c.State, c.Say = StateRefused, clip(oneLine(out.Decline), 200)
			if c.Say == "" {
				c.Say = "I’d rather not make a comic of this one."
			}
		default:
			c.State, c.Endings, c.Slips, c.Private = StateReady, out.Punchlines, out.Slips, private
			c.Takes = []Take{{State: StateDrawing, Wanted: true, Ending: out.ending(), Title: oneLine(out.Title), Script: out.Script}}
		}
		return nil
	})
}

func (c *Comic) seen() (seen, left []string) {
	for _, take := range c.Takes {
		if take.Ending != "" {
			seen = append(seen, take.Ending)
		}
	}
	for _, ending := range c.Endings {
		if !slices.Contains(seen, ending) {
			left = append(left, ending)
		}
	}
	return seen, left
}

func (m *Manager) scriptNext(ctx context.Context, id string) (written, error) {
	comic, ok := m.read(id)
	if !ok {
		return written{}, ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, thinkTime)
	defer cancel()
	seen, left := comic.seen()
	private := comic.Private
	if private == nil {
		private = []Private{}
	}
	out, _, err := m.script(ctx, comic.Source, private, seen, left)
	if err == nil && !out.OK {
		err = errors.New("the agent would not script another ending")
	}
	return out, err
}

// ahead writes the next ending before anyone asks. When it does not work out
// nothing is said: asking tries again.
func (m *Manager) ahead(ctx context.Context, id string, index int) {
	out, err := m.scriptNext(ctx, id)
	if err != nil {
		logger.Info("the next ending was not written ahead", applog.Err(err))
		return
	}
	m.settle(id, func(c *Comic) error {
		take := Take{State: StateWritten, Ending: out.ending(), Title: oneLine(out.Title), Script: out.Script}
		switch {
		case len(c.Takes) == index:
			c.Takes = append(c.Takes, take)
		case len(c.Takes) == index+1 && c.Takes[index].Wanted && c.Takes[index].State == StateThinking:
			// Asked for while it was being written.
			take.State, take.Wanted = StateDrawing, true
			c.Takes[index] = take
		default:
			return errMoved
		}
		return nil
	})
}

// another writes an ending the person waits for.
func (m *Manager) another(ctx context.Context, id string, index int) {
	out, err := m.scriptNext(ctx, id)
	m.settle(id, func(c *Comic) error {
		if index >= len(c.Takes) || c.Takes[index].State != StateThinking {
			return errMoved
		}
		if err != nil {
			logger.Info("another ending was not written", applog.Err(err))
			c.Takes[index].State, c.Takes[index].Say = StateBroke, sayNoScript
			return nil
		}
		c.Takes[index] = Take{State: StateDrawing, Wanted: true, Ending: out.ending(), Title: oneLine(out.Title), Script: out.Script}
		return nil
	})
}

// ref is the id an order goes out under: the comic's, the ending's, the
// picture's and the try's.
func ref(id string, take, serial, try int) string {
	return id + "." + strconv.Itoa(take) + "." + strconv.Itoa(serial) + "." + strconv.Itoa(try)
}

// order draws one picture of an ending, giving an order Onlora failed another
// try, and leaves it on disk.
func (m *Manager) order(ctx context.Context, id string, take, serial int, tool string, args map[string]any, count func(try int) error, try int) (Page, error) {
	ctx, cancel := context.WithTimeout(ctx, drawTime)
	defer cancel()
	for {
		picture, err := m.Artist.Order(ctx, tool, ref(id, take, serial, try), args)
		var failed failedJob
		if errors.As(err, &failed) {
			// Nothing was charged. The next order is written down before it
			// goes out, so its id is never lost either.
			logger.Info("Onlora failed a comic", applog.Err(err))
			if countErr := count(try + 1); countErr != nil {
				return Page{}, countErr
			}
			if try++; try%maxTries == 0 {
				return Page{}, err
			}
			continue
		}
		if err != nil {
			return Page{}, err
		}
		out := Page{State: StateReady, Serial: serial, Try: try, Asset: picture.asset}
		comic, ok := m.read(id)
		if !ok {
			return Page{}, ErrNotFound
		}
		name := "comic-" + strconv.Itoa(take+1) + "-" + strconv.Itoa(serial+1) + "-" + strconv.Itoa(try+1)
		out.File, out.Marked, err = keep(filepath.Join(m.Dir, id), name, picture.data, comic.Pet)
		return out, err
	}
}

func say(err error, otherwise string) string {
	var refused refusedOrder
	switch {
	case errors.Is(err, errNoAccount):
		return sayNoAccount
	case errors.As(err, &refused) && refused.code == "QUOTA_EXCEEDED":
		return sayNoQuota
	}
	return otherwise
}

// draw draws an ending's first picture.
func (m *Manager) draw(ctx context.Context, id string, index int) {
	comic, ok := m.read(id)
	if !ok || index >= len(comic.Takes) {
		return
	}
	take := comic.Takes[index]
	try := 0
	if len(take.Pages) > 0 {
		try = take.Pages[0].Try
	}
	var out Page
	// The script on disk is held to the gate again: this is the last look
	// before it leaves.
	err := error(errPrivate)
	if hits := m.gate(comic.Private).Hits(take.Script.texts()...); len(hits) == 0 {
		cast, things := take.Script.Cast, take.Script.Things
		out, err = m.order(ctx, id, index, 0, toolDraw, map[string]any{"script": map[string]any{
			"cat": comic.Pet, "cast": append([]string{}, cast...), "things": append([]string{}, things...), "panels": take.Script.Panels,
		}}, func(next int) error {
			return m.change(id, func(c *Comic) error {
				c.Takes[index].Pages = []Page{{State: StateDrawing, Try: next}}
				return nil
			})
		}, try)
	}
	m.settle(id, func(c *Comic) error {
		t := &c.Takes[index]
		if err != nil {
			logger.Info("a comic was not drawn", applog.Err(err))
			t.State, t.Say = StateBroke, say(err, sayNoDrawing)
			return nil
		}
		out.Captions = t.Script.Captions()
		t.State, t.Pages, t.Page = StateReady, []Page{out}, 0
		return nil
	})
}

// redo changes the words under one panel.
func (m *Manager) redo(ctx context.Context, id string, index, page int) {
	comic, ok := m.read(id)
	if !ok || index >= len(comic.Takes) || page >= len(comic.Takes[index].Pages) {
		return
	}
	take := comic.Takes[index]
	change, before := take.Pages[page], take.Pages[take.Page]
	drop := func(note string) {
		m.settle(id, func(c *Comic) error { c.Takes[index].dropChange(note); return nil })
	}
	if change.Line == "" {
		thinking, cancel := context.WithTimeout(ctx, thinkTime)
		line, err := m.line(thinking, before.Captions, change.Asked, comic.Private)
		cancel()
		switch {
		case errors.Is(err, errPrivate):
			drop(sayNoLine)
			return
		case err != nil:
			logger.Info("a comic's change was not understood", applog.Err(err))
			drop(sayLineLost)
			return
		case !line.OK:
			drop(sayNoChange)
			return
		}
		change.Panel, change.Line = line.Panel, line.Caption
		// Written down before it is ordered, so the same words go out again
		// under the same id.
		m.settle(id, func(c *Comic) error {
			c.Takes[index].Pages[page].Panel, c.Takes[index].Pages[page].Line = line.Panel, line.Caption
			return nil
		})
	}
	if len(m.gate(comic.Private).Hits(change.Line)) > 0 {
		drop(sayNoLine)
		return
	}
	out, err := m.order(ctx, id, index, change.Serial, toolLine, map[string]any{"comic": before.Asset, "panel": change.Panel, "caption": change.Line}, func(next int) error {
		return m.change(id, func(c *Comic) error {
			c.Takes[index].Pages[page].Try = next
			return nil
		})
	}, change.Try)
	if err != nil {
		logger.Info("a comic's line was not changed", applog.Err(err))
		if m.ctx.Err() == nil {
			drop(say(err, sayLineLost))
		}
		return
	}
	m.settle(id, func(c *Comic) error {
		t := &c.Takes[index]
		if page >= len(t.Pages) {
			return errMoved
		}
		out.Asked, out.Panel, out.Line = change.Asked, change.Panel, change.Line
		out.Captions = append([]string{}, before.Captions...)
		out.Captions[change.Panel-1] = change.Line
		t.Pages[page], t.Page, t.Note = out, page, ""
		return nil
	})
}
