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
	// resumeWithin is how long ago an unfinished comic may have been asked for
	// when the daemon starts and still go on by itself; an older one offers
	// Try again.
	resumeWithin = time.Hour
)

// Reasons a comic gives in the app, in words.
const (
	sayPrivate   = "I couldn’t tell this one without something private, so I left it."
	sayNoQuota   = "Onlora has no pictures left for now."
	sayNoScript  = "I couldn’t write this one."
	sayNoDrawing = "The drawing didn’t come."
	sayNoChange  = "I can change the words under one panel."
	sayNoLine    = "That would put something private in the picture."
	sayLineLost  = "The change didn’t come."
	sayRefused   = "Onlora wouldn’t draw that one."
	sayNoAccess  = "This Onlora account has no access yet."
	sayNotTaken  = "Onlora wouldn’t take that change."
	sayNotKept   = "This computer couldn’t save it."
	sayOff       = "Stopped when Comics was turned off."
	sayNoAgent   = "Comics need Claude Code or Codex as Brain’s agent."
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
	// agent made of them. Private is what those words hold that is private.
	Asked   string    `json:"asked,omitempty"`
	Panel   int       `json:"panel,omitempty"`
	Line    string    `json:"line,omitempty"`
	Private []Private `json:"private,omitempty"`
	// Serial numbers the pictures ordered for this ending, never reused, and
	// Try the orders for this one: it moves only when Onlora says one failed.
	// Account is where the order went: under this id it is asked for nowhere else.
	Serial  int    `json:"serial"`
	Try     int    `json:"try"`
	Account string `json:"account,omitempty"`
	// Order is what that id asked for, written before it was first sent: it is
	// asked again word for word.
	Order  map[string]any `json:"order,omitempty"`
	Asset  string         `json:"asset,omitempty"`
	File   string         `json:"file,omitempty"`
	Marked string         `json:"marked,omitempty"`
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
	// AskedAt is when the person last asked something of it.
	AskedAt time.Time `json:"asked_at"`
	Pet     string    `json:"pet"`
	State   string    `json:"state"`
	Say     string    `json:"say,omitempty"`
	Source  Source    `json:"source"`
	Endings []string  `json:"endings,omitempty"`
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
	// Again: that change is kept, and can be tried again.
	Again bool `json:"again,omitempty"`
}

// Manager makes comics.
type Manager struct {
	// Dir keeps the comics, one directory each.
	Dir string
	// Write scripts (the person's agent at its best), List reads and checks
	// (a quicker one). Artist is the person's Onlora account.
	Write, List AskFunc
	Artist      *Artist
	// Known finds this computer's private names and secrets in a text.
	Known func(text string) []string
	// On says whether comics are on now; nil is always. It is asked before
	// every job and every order.
	On func() bool
	// Show puts a comic into Chat (first), and again on every change: a row
	// that is no longer there stays away. Remove takes it out.
	Show   func(view View, first bool) error
	Remove func(id string) error
	Now    func() time.Time

	mu      sync.Mutex
	ctx     context.Context
	comics  map[string]*Comic
	running map[string]bool
	// lives ends each comic's jobs: when it is deleted, or comics go off.
	lives map[string]life
	// behind are the comics whose row Chat did not take yet.
	behind map[string]bool
	// runs counts a job's runs: one that never settles must not ask the agent
	// for ever.
	runs map[string]int
	jobs sync.WaitGroup
}

type life struct {
	ctx context.Context
	end context.CancelFunc
}

// What the person reads when something cannot be asked.
var (
	// ErrNotFound: no such comic.
	ErrNotFound = errors.New("This comic is no longer on this computer.")
	// ErrNothing: neither words nor a picture to make one of.
	ErrNothing = errors.New("A comic needs a message or a picture.")
	// ErrBusy: the comic is not at a point where that can be asked.
	ErrBusy = errors.New("This comic is still being made.")
	// ErrOff: nothing is made while comics are off.
	ErrOff = errors.New("Comics are off (Settings, Labs).")
	// ErrNoAgent: Brain runs on an agent that cannot write one, and no other
	// agent is given the moment instead.
	ErrNoAgent = errors.New(sayNoAgent)
	errNotKept = errors.New(sayNotKept)
)

func (m *Manager) gate(private ...[]Private) Gate {
	return Gate{Private: slices.Concat(private...), Known: m.Known}
}

func (m *Manager) on() bool { return m.On == nil || m.On() }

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
	m.lives, m.behind = map[string]life{}, map[string]bool{}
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
	on := m.on()
	for _, comic := range m.all() {
		// The last change may never have reached Chat: every row is shown once.
		m.mu.Lock()
		m.show(m.comics[comic.ID])
		m.mu.Unlock()
		switch {
		case !comic.unfinished():
		case !on:
			m.giveUp(comic.ID, sayOff)
		case m.now().Sub(comic.asked()) >= resumeWithin:
			m.giveUp(comic.ID, "")
		}
		m.advance(comic.ID)
	}
	return nil
}

// Stop ends every job, because comics went off: nothing more is asked of the
// agent or of Onlora, now or when they are on again, until the person tries
// again. An order that was already taken is fetched then, under its id.
func (m *Manager) Stop() {
	m.mu.Lock()
	for id := range m.lives {
		m.end(id)
	}
	m.mu.Unlock()
	for _, comic := range m.all() {
		if comic.unfinished() {
			m.giveUp(comic.ID, sayOff)
		}
	}
}

// end stops a comic's jobs. The caller holds the lock.
func (m *Manager) end(id string) {
	if life, ok := m.lives[id]; ok {
		life.end()
		delete(m.lives, id)
	}
}

func (m *Manager) giveUp(id, say string) {
	if err := m.change(id, func(c *Comic) error { c.giveUp(say); return nil }); errors.Is(err, errNotKept) {
		m.unkept(id)
	}
}

// Delete forgets a comic: its moment, its pictures and its row in Chat. The
// picture it was made of is the person's own and stays where it is.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.comics[id] == nil {
		return ErrNotFound
	}
	// The row first: when Chat does not let go of it, nothing is lost and
	// deleting can be tried again.
	if m.Remove != nil {
		if err := m.Remove(id); err != nil {
			logger.Error("a comic's row could not be deleted", applog.Err(err))
			return errors.New("Chat couldn’t delete it. Try again.")
		}
	}
	m.end(id)
	delete(m.comics, id)
	if err := os.RemoveAll(filepath.Join(m.Dir, id)); err != nil {
		logger.Error("a comic's files could not be deleted", applog.Err(err))
		return errors.New("This computer couldn’t delete the comic’s files.")
	}
	return nil
}

// Passes says whether a text may go where others read it: it is held to what
// this comic's moment and changes hold that is private.
func (m *Manager) Passes(id, text string) bool {
	comic, ok := m.read(id)
	if !ok {
		return false
	}
	private := comic.Private
	for _, take := range comic.Takes {
		for _, page := range take.Pages {
			private = append(private, page.Private...)
		}
	}
	return len(m.gate(private).Hits(text)) == 0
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

func (c *Comic) asked() time.Time {
	if c.AskedAt.After(c.CreatedAt) {
		return c.AskedAt
	}
	return c.CreatedAt
}

// giveUp turns what was never finished into something to try again, saying say
// or what each of them did not do.
func (c *Comic) giveUp(say string) {
	because := func(otherwise string) string {
		if say != "" {
			return say
		}
		return otherwise
	}
	if c.State == StateThinking {
		c.State, c.Say = StateBroke, because(sayNoScript)
	}
	for i := range c.Takes {
		take := &c.Takes[i]
		if take.State == StateThinking || take.State == StateDrawing {
			take.State, take.Say = StateBroke, because(sayNoDrawing)
		}
		take.loseChange(because(sayLineLost))
	}
}

// dropChange takes back a change that cannot be made.
func (t *Take) dropChange(note string) {
	if t.changing() {
		t.Pages, t.Note = t.Pages[:len(t.Pages)-1], note
		t.Page = min(t.Page, len(t.Pages)-1)
	}
}

// loseChange keeps a change that did not come, with its id: it may have been
// drawn and paid for, and trying again fetches it.
func (t *Take) loseChange(note string) {
	if t.changing() {
		t.Pages[len(t.Pages)-1].State, t.Note = StateBroke, note
	}
}

func (t *Take) lastIs(state string) bool {
	n := len(t.Pages)
	return n > 1 && t.Pages[n-1].State == state
}

func (t *Take) changing() bool { return t.lastIs(StateDrawing) }

// lost: the last change did not come, and can be tried again.
func (t *Take) lost() bool { return t.lastIs(StateBroke) }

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
			return View{}, errors.New("That picture is not on this computer.")
		}
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return View{}, err
	}
	comic := &Comic{ID: "mc-" + hex.EncodeToString(id[:]), CreatedAt: m.now(), Pet: Pet(pet), State: StateThinking, Source: source}
	comic.AskedAt = comic.CreatedAt
	m.mu.Lock()
	if !m.on() {
		// Asked under the lock: Stop then sees every comic that got in.
		m.mu.Unlock()
		return View{}, ErrOff
	}
	if m.comics == nil {
		m.mu.Unlock()
		return View{}, errors.New("Comics are not running on this computer.")
	}
	m.comics[comic.ID] = comic
	view := comic.view(m.Dir)
	err := m.save(comic)
	if err == nil && m.Show != nil {
		if err = m.Show(view, true); err != nil {
			logger.Error("a comic could not be shown in Chat", applog.Err(err))
			err = errors.New("Chat couldn’t show a comic. Try again.")
		}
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

// Next asks for another ending; asked again while one is on its way, that is
// the one.
func (m *Manager) Next(id string) (View, error) {
	return m.act(id, func(c *Comic) error {
		if c.State != StateReady {
			return ErrBusy
		}
		if c.waiting() {
			return nil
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
			return errors.New("That was the last ending.")
		}
		c.Takes = append(c.Takes, Take{State: StateThinking, Wanted: true})
		return nil
	})
}

// Change asks for other words under one panel, in the person's own words.
func (m *Manager) Change(id string, take int, asked string) (View, error) {
	asked = clip(oneLine(asked), maxAsked)
	if asked == "" {
		return View{}, errors.New("Say what to change.")
	}
	return m.act(id, func(c *Comic) error {
		t, err := c.take(take)
		if err != nil {
			return err
		}
		if t.State != StateReady || t.changing() {
			return ErrBusy
		}
		t.Note = ""
		if last := &t.Pages[len(t.Pages)-1]; t.lost() && last.Asked == asked {
			// The same words again: the change that did not come.
			last.State = StateDrawing
			return nil
		}
		// A change made after taking others back replaces them. It is made of
		// a picture only the account that drew it has.
		t.Changes++
		t.Pages = append(t.Pages[:t.Page+1:t.Page+1], Page{State: StateDrawing, Asked: asked, Serial: t.Changes, Account: t.Pages[t.Page].Account})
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
		if t.lost() {
			t.Pages = t.Pages[:len(t.Pages)-1]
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
		if t.lost() {
			t.Pages[len(t.Pages)-1].State, t.Note = StateDrawing, ""
			return nil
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
	m.mu.Lock()
	defer m.mu.Unlock()
	comic, ok := m.comics[id]
	if !ok {
		return View{}, ErrNotFound
	}
	return comic.view(m.Dir), nil
}

func (c *Comic) take(index int) (*Take, error) {
	if index < 0 || index >= len(c.Takes) || !c.Takes[index].Wanted {
		return nil, ErrNotFound
	}
	return &c.Takes[index], nil
}

func (m *Manager) act(id string, change func(*Comic) error) (View, error) {
	if err := m.change(id, func(c *Comic) error {
		if !m.on() {
			return ErrOff
		}
		if err := change(c); err != nil {
			return err
		}
		c.AskedAt = m.now()
		return nil
	}); err != nil {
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
	return m.Get(id)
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
	is, _ := json.Marshal(next.view(m.Dir))
	m.comics[id] = next
	if string(was) != string(is) {
		m.show(next)
	}
	return nil
}

// showAgainAfter is the wait before a row Chat did not take is shown again.
var showAgainAfter = 5 * time.Second

// show puts a comic's row into Chat as it stands, and keeps at it when Chat
// does not take it: a finished comic must not go on "drawing" there. The
// caller holds the lock.
func (m *Manager) show(comic *Comic) {
	if m.Show == nil || m.behind[comic.ID] {
		return
	}
	err := m.Show(comic.view(m.Dir), false)
	if err == nil {
		return
	}
	logger.Error("a comic could not be shown in Chat", applog.Err(err))
	id := comic.ID
	m.behind[id] = true
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-time.After(showAgainAfter):
			}
			m.mu.Lock()
			comic := m.comics[id]
			done := comic == nil || m.Show(comic.view(m.Dir), false) == nil
			if done {
				delete(m.behind, id)
			}
			m.mu.Unlock()
			if done {
				return
			}
		}
	}()
}

func (m *Manager) save(comic *Comic) error {
	dir := filepath.Join(m.Dir, comic.ID)
	raw, err := json.MarshalIndent(comic, "", "  ")
	if err == nil {
		err = os.MkdirAll(dir, 0o700)
	}
	if err == nil {
		err = atomicfile.Write(filepath.Join(dir, "comic.json"), raw, 0o600)
	}
	if err != nil {
		logger.Error("a comic could not be kept", applog.Err(err))
		return errNotKept
	}
	return nil
}

// unkept is a comic whose next step could not be written down (a full disk).
// Going on would ask the agent the same again, or order under an id nobody
// remembers: it says so, here only, and waits for the person.
func (m *Manager) unkept(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if comic := m.comics[id]; comic != nil && comic.unfinished() {
		next := comic.copy()
		next.giveUp(sayNotKept)
		m.comics[id] = next
		m.show(next)
	}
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
			shown.Undo, shown.Again = take.Page > 0, take.lost()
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
	if comic == nil || m.ctx == nil || m.ctx.Err() != nil || !m.on() {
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
	id, _, _ := strings.Cut(name, "/")
	if _, ok := m.lives[id]; !ok {
		ctx, end := context.WithCancel(m.ctx)
		m.lives[id] = life{ctx, end}
	}
	ctx := m.lives[id].ctx
	m.running[name] = true
	m.runs[name]++
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		job(ctx)
		m.mu.Lock()
		delete(m.running, name)
		m.mu.Unlock()
		if m.ctx.Err() == nil {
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

// settle writes a job's result down. A job that was ended (the daemon goes
// down, comics went off, the comic was deleted) has none: what is on disk
// stands.
func (m *Manager) settle(run context.Context, id string, change func(*Comic) error) {
	err := m.change(id, func(c *Comic) error {
		if run.Err() != nil {
			return errMoved
		}
		return change(c)
	})
	if errors.Is(err, errNotKept) {
		m.unkept(id)
	}
}

// errMoved: the comic changed under a job whose result no longer fits.
var errMoved = errors.New("the comic moved on")

// first writes the first script.
func (m *Manager) first(run context.Context, id string) {
	comic, ok := m.read(id)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(run, thinkTime)
	defer cancel()
	out, private, err := m.script(ctx, comic.Source, nil, nil, nil)
	m.settle(run, id, func(c *Comic) error {
		switch {
		case errors.Is(err, errPrivate):
			c.State, c.Say = StateRefused, sayPrivate
		case err != nil:
			logger.Info("a comic's script did not come", applog.Err(err))
			c.State, c.Say = StateBroke, say(err, sayNoScript)
		case !out.OK:
			c.State, c.Say = StateRefused, clip(oneLine(out.Decline), 200)
			if c.Say == "" {
				c.Say = "I’d rather not make a comic of this one."
			}
		default:
			c.State, c.Endings, c.Slips, c.Private = StateReady, out.Punchlines, out.Slips, private
			c.Takes = []Take{out.take(nil)}
		}
		if c.State == StateRefused {
			// Nothing more can be asked of it, so its moment is not kept.
			c.Source = Source{}
		}
		return nil
	})
}

// take is a script the person waits for, on its way to be drawn. pages are
// what the ending had before: an id Onlora refused is not used again.
func (w written) take(pages []Page) Take {
	return Take{State: StateDrawing, Wanted: true, Ending: w.ending(), Title: oneLine(w.Title), Script: w.Script, Pages: pages}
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
func (m *Manager) ahead(run context.Context, id string, index int) {
	out, err := m.scriptNext(run, id)
	if err != nil {
		logger.Info("the next ending was not written ahead", applog.Err(err))
		return
	}
	m.settle(run, id, func(c *Comic) error {
		switch {
		case len(c.Takes) == index:
			take := out.take(nil)
			take.State, take.Wanted = StateWritten, false
			c.Takes = append(c.Takes, take)
		case len(c.Takes) == index+1 && c.Takes[index].Wanted && c.Takes[index].State == StateThinking:
			// Asked for while it was being written.
			c.Takes[index] = out.take(c.Takes[index].Pages)
		default:
			return errMoved
		}
		return nil
	})
}

// another writes an ending the person waits for.
func (m *Manager) another(run context.Context, id string, index int) {
	out, err := m.scriptNext(run, id)
	m.settle(run, id, func(c *Comic) error {
		if index >= len(c.Takes) || c.Takes[index].State != StateThinking {
			return errMoved
		}
		if err != nil {
			logger.Info("another ending was not written", applog.Err(err))
			c.Takes[index].State, c.Takes[index].Say = StateBroke, say(err, sayNoScript)
			return nil
		}
		c.Takes[index] = out.take(c.Takes[index].Pages)
		return nil
	})
}

// ref is the id an order goes out under: the comic's, the ending's, the
// picture's and the try's.
func ref(id string, take, serial, try int) string {
	return id + "." + strconv.Itoa(take) + "." + strconv.Itoa(serial) + "." + strconv.Itoa(try)
}

// order draws one picture of an ending and leaves it on disk. page is how its
// order stands: its account, what it asks for (compose) and its try are written
// down (keepPage) before anything goes out, so an id is never lost, never asked
// of another account and never asked for something else.
func (m *Manager) order(run context.Context, id string, take int, page Page, tool string, compose func(ctx context.Context, account string) (map[string]any, error), keepPage func(Page) error) (Page, error) {
	ctx, cancel := context.WithTimeout(run, drawTime)
	defer cancel()
	afresh := false
	for {
		account, err := m.Artist.Pick(ctx, page.Account)
		if err != nil {
			return page, err
		}
		if account != page.Account {
			page.Account, page.Order = account, nil
			if err := keepPage(page); err != nil {
				return page, err
			}
		}
		if !m.on() {
			return page, ErrOff
		}
		if page.Order == nil {
			if page.Order, err = compose(ctx, account); err != nil {
				if forGood(err) {
					// What was refused is the project or the sheet, not the
					// script: that is kept.
					err = errors.New(err.Error())
				}
				return page, err
			}
			if err := keepPage(page); err != nil {
				return page, err
			}
			if !m.on() {
				return page, ErrOff
			}
		}
		picture, err := m.Artist.Order(ctx, account, tool, ref(id, take, page.Serial, page.Try), page.Order)
		var refused refusedOrder
		if errors.As(err, &refused) && !afresh && (refused.code == notFound || refused.code == assetNotFound || refused.code == conflict) {
			// Nothing was taken under this id: the project or the sheet is
			// gone, and is made again. An id already used for something else
			// is left for the next one.
			if refused.code == conflict {
				page.Try++
			} else {
				m.Artist.forget(account)
			}
			afresh, page.Order = true, nil
			if keepErr := keepPage(page); keepErr != nil {
				return page, keepErr
			}
			continue
		}
		var failed failedJob
		if errors.As(err, &failed) {
			// Nothing was charged: the next order has an id of its own, and a
			// first drawing may go to any account.
			logger.Info("Onlora failed a comic", applog.Err(err))
			page.Order = nil
			if page.Try++; tool == toolDraw {
				page.Account = ""
			}
			if keepErr := keepPage(page); keepErr != nil {
				return page, keepErr
			}
			if page.Try%maxTries == 0 {
				return page, err
			}
			continue
		}
		if err != nil {
			return page, err
		}
		comic, ok := m.read(id)
		if !ok || run.Err() != nil {
			return page, errMoved
		}
		page.State, page.Asset, page.Order = StateReady, picture.asset, nil
		name := "comic-" + strconv.Itoa(take+1) + "-" + strconv.Itoa(page.Serial+1) + "-" + strconv.Itoa(page.Try+1)
		page.File, page.Marked, err = keep(filepath.Join(m.Dir, id), name, picture.data, comic.Pet)
		return page, err
	}
}

// say is what the person reads about an error, or otherwise.
func say(err error, otherwise string) string {
	var refused refusedOrder
	var account noAccount
	switch {
	case errors.As(err, &account):
		return account.say
	case errors.As(err, &refused) && refused.code == quotaExceeded:
		return sayNoQuota
	case errors.As(err, &refused) && refused.code == accessRequired:
		return sayNoAccess
	case errors.Is(err, errNotKept):
		return sayNotKept
	case errors.Is(err, ErrNoAgent):
		return sayNoAgent
	case errors.Is(err, ErrOff):
		return sayOff
	}
	return otherwise
}

// draw draws an ending's first picture.
func (m *Manager) draw(run context.Context, id string, index int) {
	comic, ok := m.read(id)
	if !ok || index >= len(comic.Takes) {
		return
	}
	take := comic.Takes[index]
	page := Page{State: StateDrawing}
	if len(take.Pages) > 0 {
		page = take.Pages[0]
	}
	// The script on disk is held to the gate again: this is the last look
	// before it leaves.
	err := error(errPrivate)
	if problem := take.Script.problem(); problem != "" {
		err = refusedOrder{invalidInput, problem}
	} else if hits := m.gate(comic.Private).Hits(take.Script.texts()...); len(hits) == 0 {
		page, err = m.order(run, id, index, page, toolDraw, func(ctx context.Context, account string) (map[string]any, error) {
			return m.Artist.pageOrder(ctx, account, comic.Pet, take.Script)
		}, func(page Page) error {
			return m.change(id, func(c *Comic) error {
				if run.Err() != nil {
					return errMoved
				}
				c.Takes[index].Pages = []Page{page}
				return nil
			})
		})
	}
	m.settle(run, id, func(c *Comic) error {
		t := &c.Takes[index]
		if err != nil {
			logger.Info("a comic was not drawn", applog.Err(err))
			t.State, t.Say = StateBroke, say(err, sayNoDrawing)
			if private := errors.Is(err, errPrivate); private || forGood(err) {
				// It would be refused again, by the gate or by Onlora: trying
				// again writes another script, which goes out under another id.
				if t.Say, t.Script = sayRefused, (Script{}); private {
					t.Say = sayPrivate
				}
				next := page.Try
				var failed failedJob
				if !errors.As(err, &failed) {
					next++ // A failed job has moved it on already.
				}
				t.Pages = []Page{{State: StateDrawing, Try: next}}
			}
			return nil
		}
		page.Captions = t.Script.Captions()
		t.State, t.Pages, t.Page = StateReady, []Page{page}, 0
		return nil
	})
}

// redo changes the words under one panel.
func (m *Manager) redo(run context.Context, id string, index, at int) {
	comic, ok := m.read(id)
	if !ok || index >= len(comic.Takes) || at < 1 || at >= len(comic.Takes[index].Pages) {
		return
	}
	change, before := comic.Takes[index].Pages[at], comic.Takes[index].Pages[at-1]
	keepPage := func(page Page) error {
		return m.change(id, func(c *Comic) error {
			if run.Err() != nil || index >= len(c.Takes) || at >= len(c.Takes[index].Pages) {
				return errMoved
			}
			c.Takes[index].Pages[at] = page
			return nil
		})
	}
	drop := func(note string) {
		m.settle(run, id, func(c *Comic) error { c.Takes[index].dropChange(note); return nil })
	}
	lose := func(note string) {
		m.settle(run, id, func(c *Comic) error { c.Takes[index].loseChange(note); return nil })
	}
	if change.Line == "" {
		thinking, cancel := context.WithTimeout(run, thinkTime)
		line, private, err := m.line(thinking, before.Captions, change.Asked, comic.Private)
		cancel()
		switch {
		case run.Err() != nil:
			return
		case errors.Is(err, errPrivate):
			drop(sayNoLine)
			return
		case err != nil:
			logger.Info("a comic's change was not understood", applog.Err(err))
			lose(say(err, sayLineLost))
			return
		case !line.OK:
			drop(sayNoChange)
			return
		}
		// Written down before it is ordered, so the same words go out again
		// under the same id, held to the same list.
		change.Panel, change.Line, change.Private = line.Panel, line.Caption, private
		if err := keepPage(change); err != nil {
			lose(say(err, sayLineLost))
			return
		}
	}
	if len(m.gate(comic.Private, change.Private).Hits(change.Line)) > 0 || forbidden(change.Line) != "" {
		drop(sayNoLine)
		return
	}
	out, err := m.order(run, id, index, change, toolLine, func(ctx context.Context, account string) (map[string]any, error) {
		return m.Artist.lineOrder(ctx, account, before.Asset, change.Panel, change.Line)
	}, keepPage)
	if err != nil {
		if run.Err() == nil {
			logger.Info("a comic's line was not changed", applog.Err(err))
		}
		if forGood(err) {
			drop(sayNotTaken)
		} else {
			lose(say(err, sayLineLost))
		}
		return
	}
	m.settle(run, id, func(c *Comic) error {
		t := &c.Takes[index]
		if at >= len(t.Pages) {
			return errMoved
		}
		out.Captions = append([]string{}, before.Captions...)
		out.Captions[change.Panel-1] = change.Line
		t.Pages[at], t.Page, t.Note = out, at, ""
		return nil
	})
}
