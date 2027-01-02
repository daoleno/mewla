// Package feed makes a stream of things out in the world that matter to the
// person (Settings, General, Feed; on unless they turned it off).
//
// It is made in rounds, as it is read: one ready when the person usually
// starts, the next when they near the end of it or ask for one. The person's
// own agent makes them on this computer, in questions that do not see the
// same things. The reader sees what Brain knows of the person
// and has no web; it says what to look for, in words a stranger may read. The
// holder and a check of names keep back what is private all the same. The
// finder has the web and only those lines: no search word and no address can
// carry what it never saw, and a page that talks to it finds nothing to take.
// Then this computer opens each page itself.
package feed

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
)

var logger = applog.Component("feed")

// Card is one thing in the feed.
type Card struct {
	ID       string `json:"id"`
	Headline string `json:"headline"`
	// Why is what it means for the person; empty on a small one, whose
	// headline tells it all.
	Why string `json:"why,omitempty"`
	// Cover is what stands large on the card when it has no picture to show.
	Cover  *Cover `json:"cover,omitempty"`
	URL    string `json:"url"`
	Source string `json:"source"`
	// Published is the day it came out (YYYY-MM-DD): the page's own word, else
	// the finder's reading of it.
	Published string `json:"published"`
	// Via is the page that told it at second hand, when URL is where it comes
	// from; Retold says that URL itself is such a page, no first source found.
	Via    string `json:"via,omitempty"`
	Retold bool   `json:"retold,omitempty"`
	// Picture is the page's own picture, a file under Dir; Width and Height are
	// its size. More are the others of its page, best first; Film is a video of
	// it, which stands before them all.
	Picture string    `json:"picture,omitempty"`
	Width   int       `json:"width,omitempty"`
	Height  int       `json:"height,omitempty"`
	Look    *Look     `json:"look,omitempty"`
	More    []Picture `json:"more,omitempty"`
	Film    *CardFilm `json:"film,omitempty"`

	// What the person did with it. ReadAt is when it was first before them long
	// enough to be read, or they did something with it.
	ReadAt      *time.Time `json:"read_at,omitempty"`
	OpenedAt    *time.Time `json:"opened_at,omitempty"`
	DiscussedAt *time.Time `json:"discussed_at,omitempty"`
	SavedAt     *time.Time `json:"saved_at,omitempty"`
	LessAt      *time.Time `json:"less_at,omitempty"`
}

// Picture is one of a card's pictures, a file under Dir.
type Picture struct {
	File   string `json:"file"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Look   *Look  `json:"look,omitempty"`
}

// CardFilm is a page's video on its card, with its still.
type CardFilm struct {
	Film
	Still Picture `json:"still"`
}

// files are a card's under Dir.
func (c Card) files() (out []string) {
	if c.Picture != "" {
		out = append(out, c.Picture)
	}
	for _, one := range c.More {
		out = append(out, one.File)
	}
	if c.Film != nil {
		out = append(out, c.Film.Still.File)
	}
	return out
}

// Round is one making of cards.
type Round struct {
	ID     string    `json:"id"`
	MadeAt time.Time `json:"made_at"`
	// SeenAt is when the person first looked at it; until then none is made.
	SeenAt *time.Time `json:"seen_at,omitempty"`
	// Small: one of the two a day between the morning's (due).
	Small bool `json:"small,omitempty"`
	// Open: more cards of it are still to come.
	Open bool `json:"open,omitempty"`
	// Follows is only on rounds from before v0.5.41: reading on to the end of a
	// round had another made that went on from it.
	Follows string `json:"follows,omitempty"`
	// From is the scheduled action whose result this is; nil on a round of the
	// feed's own.
	From *From `json:"from,omitempty"`
	// More is how many things of that result have no card here.
	More  int    `json:"more,omitempty"`
	Cards []Card `json:"cards"`
	// Lines are what was looked for, Held what was kept back for being
	// private, Dropped the cards that did not hold and why.
	Lines   []Line `json:"lines,omitempty"`
	Held    []Held `json:"held,omitempty"`
	Dropped []Drop `json:"dropped,omitempty"`
	// Cost is what the round took.
	Cost Cost `json:"cost"`

	// ahead is what its reading leaves for the next (state.Ahead).
	ahead *plan
}

// plan is a reading's topics, checked for private things.
type plan struct {
	At       time.Time `json:"at"`
	Language string    `json:"language"`
	Lines    []Line    `json:"lines"`
	// Rules hold for all of the looking. Guide is the feed.md it was read with.
	Rules []string `json:"rules,omitempty"`
	Guide string   `json:"guide,omitempty"`
}

// Held is a line that did not leave this computer, and what it carried.
type Held struct {
	Line
	Why string `json:"why"`
}

// From is one run of an item of the person's calendar.
type From struct {
	Item  string `json:"item"`
	Run   string `json:"run"`
	Title string `json:"title"`
}

// Drop is a card that did not hold.
type Drop struct {
	Headline string `json:"headline"`
	URL      string `json:"url"`
	Why      string `json:"why"`
}

// Cost adds up the questions of a round.
type Cost struct {
	Questions   int `json:"questions"`
	Input       int `json:"input_tokens"`
	CacheWrite  int `json:"cache_write_tokens"`
	CacheRead   int `json:"cache_read_tokens"`
	Output      int `json:"output_tokens"`
	WebSearches int `json:"web_searches"`
	// Pages is how many this computer opened to check what was found.
	Pages int     `json:"pages"`
	USD   float64 `json:"usd"`
	// Unpriced: some of it ran on an agent that reports no price, or was
	// stopped before it answered.
	Unpriced bool `json:"unpriced,omitempty"`
	Seconds  int  `json:"seconds"`
	// Steps are the questions one by one, by model.
	Steps []Step `json:"steps,omitempty"`
}

// Step is what one model took for one question.
type Step struct {
	Step    string  `json:"step"`
	Model   string  `json:"model"`
	Tokens  int     `json:"tokens"`
	USD     float64 `json:"usd"`
	Seconds int     `json:"seconds"`
}

// Said is something the person wrote to their agent.
type Said struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

type oldSaid struct {
	Text string `json:"text"`
	Why  string `json:"why,omitempty"`
}

// state is what is kept, in one file.
type state struct {
	// Enabled is the switch: on when nobody touched it. No file was written
	// before somebody did, so one that says off is their own choice.
	Enabled bool `json:"enabled"`
	// Unopened: it is on by itself, and the person neither looked at it, asked for
	// a round nor touched the switch (firstOne).
	Unopened bool `json:"unopened,omitempty"`
	// Needs is what this computer lacks to make a round, in words for the person;
	// empty: nothing (Maker.LookAround).
	Needs  string  `json:"needs,omitempty"`
	Rounds []Round `json:"rounds,omitempty"`
	// Skip are the hours no round is made for by itself (Hours).
	Skip []string `json:"skip,omitempty"`
	// Said and TakenBack are from before there was a feed.md (MoveSaid); with a
	// Why it is what Brain had learned.
	Said      []oldSaid `json:"said,omitempty"`
	TakenBack []oldSaid `json:"taken_back,omitempty"`
	// Ahead is of the last reading what the next round can begin with when they
	// ask for one, while they are read anew: the topics that start from a page
	// they follow, and those its own round had no room for.
	Ahead *plan `json:"ahead,omitempty"`
	// Lost is what rounds cost that were given up before they were made.
	Lost []Lost `json:"lost,omitempty"`
	// Asked: a round is wanted now. Failures counts consecutive failures on the Feed day of FailedAt.
	Asked    bool       `json:"asked,omitempty"`
	FailedAt *time.Time `json:"failed_at,omitempty"`
	Failures int        `json:"failures,omitempty"`
	Trouble  string     `json:"trouble,omitempty"`
	// Tried is when the last making of cards began, whatever came of it. Alone:
	// the person was not there since, and until they are nothing is made. Here is
	// when they last were, to some minutes.
	Tried *time.Time `json:"tried,omitempty"`
	Alone bool       `json:"alone,omitempty"`
	Here  *time.Time `json:"here,omitempty"`
	// Reads: every card says for itself whether it was read (Card.ReadAt).
	Reads bool `json:"reads,omitempty"`
}

// Lost is the cost of a round that was given up.
type Lost struct {
	At       time.Time `json:"at"`
	USD      float64   `json:"usd"`
	Unpriced bool      `json:"unpriced,omitempty"`
}

const (
	// detailKept is how long a round keeps how it was made: what was looked
	// for, held back and dropped, and its steps. The cards stay longer.
	detailKept = 7
	// daysKept is how far back the feed goes; a saved card stays.
	daysKept = 30
	maxSaid  = 600
)

// Store keeps the feed in the daemon's state directory.
type Store struct {
	// Dir is <state>/feed.
	Dir string
	// Guide is the path of feed.md; empty is Dir's own.
	Guide string

	mu sync.Mutex
}

// NewStore is the feed of the daemon state directory.
func NewStore(stateDir string) *Store { return &Store{Dir: filepath.Join(stateDir, "feed")} }

func (s *Store) path() string { return filepath.Join(s.Dir, "feed.json") }

func (s *Store) read() (state, error) {
	var kept state
	raw, err := os.ReadFile(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		kept.Enabled, kept.Unopened, kept.Reads = true, true, true
		return kept, nil
	}
	if err != nil {
		return kept, err
	}
	if err := json.Unmarshal(raw, &kept); err != nil || kept.Reads {
		return kept, err
	}
	// From before each card had its own: a round looked at was read.
	for r := range kept.Rounds {
		for c := range kept.Rounds[r].Cards {
			if card := &kept.Rounds[r].Cards[c]; card.ReadAt == nil {
				card.ReadAt = kept.Rounds[r].SeenAt
			}
		}
	}
	kept.Reads = true
	return kept, nil
}

// change alters what is kept. An unreadable file is an error, never a fresh start over it.
func (s *Store) change(alter func(*state) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept, err := s.read()
	if err != nil {
		return err
	}
	if err := alter(&kept); err != nil {
		return err
	}
	raw, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	return atomicfile.Write(s.path(), raw, 0o600)
}

func (s *Store) now() (state, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

// Enabled is the switch in Settings; on when nobody touched it.
func (s *Store) Enabled() bool {
	kept, err := s.now()
	return err == nil && kept.on()
}

// on says whether there is a feed here: the person did not turn it off, and it
// has cards or can make some. A cat that opens a page saying that it cannot is
// worse than none; it comes by itself once the computer has what it needs.
func (s state) on() bool {
	return s.Enabled && (s.Needs == "" || slices.ContainsFunc(s.Rounds, func(round Round) bool { return len(round.Cards) > 0 }))
}

// SetEnabled turns the feed on or off, as the person says. On without a round, one is made at once.
func (s *Store) SetEnabled(on bool) error {
	return s.change(func(kept *state) error {
		if on && (!kept.Enabled || kept.Unopened) {
			kept.FailedAt, kept.Failures, kept.Trouble = nil, 0, ""
			if len(kept.Rounds) == 0 {
				kept.Asked = true
			}
			kept.Alone = false
		}
		kept.Enabled, kept.Unopened = on, false
		return nil
	})
}

// Plain is an error in words for the person, such as a missing prerequisite.
type Plain string

func (p Plain) Error() string { return string(p) }

// inWords is an error as the person is told it.
func inWords(err error) string {
	if said := Plain(""); errors.As(err, &said) {
		return said.Error()
	}
	var failure stepFailure
	if errors.As(err, &failure) {
		switch failure.step {
		case "reading":
			return "Feed reading failed."
		case "privacy":
			return "Privacy check failed."
		case "finding":
			return "Web search failed."
		case "sourcing":
			return "Source search failed."
		case "checking":
			return "Source check failed."
		case "writing":
			return "Card writing failed."
		}
	}
	return troubleElse.Error()
}

const troubleElse = Plain("The last round could not be finished.")

// ErrOff: nothing is made while the feed is off.
var ErrOff = errors.New("The feed is off (Settings, General).")

// ErrNotFound: the card is no longer kept.
var ErrNotFound = errors.New("This card is no longer on this computer.")

// Card is one kept card.
func (s *Store) Card(id string) (Card, error) {
	kept, err := s.now()
	if err != nil {
		return Card{}, err
	}
	for _, round := range kept.Rounds {
		for _, card := range round.Cards {
			if card.ID == id {
				return card, nil
			}
		}
	}
	return Card{}, ErrNotFound
}

// What a person does with a card.
const (
	DidOpen    = "open"
	DidDiscuss = "discuss"
	DidSave    = "save"
	DidUnsave  = "unsave"
	DidLess    = "less"
	DidMore    = "more" // takes "less" back
)

// Did notes what the person did with a card.
func (s *Store) Did(id, what string, at time.Time) error {
	return s.change(func(kept *state) error {
		for r := range kept.Rounds {
			for c := range kept.Rounds[r].Cards {
				card := &kept.Rounds[r].Cards[c]
				if card.ID != id {
					continue
				}
				if card.ReadAt == nil {
					card.ReadAt = &at
				}
				switch what {
				case DidOpen:
					card.OpenedAt = &at
				case DidDiscuss:
					card.DiscussedAt = &at
				case DidSave:
					card.SavedAt = &at
				case DidUnsave:
					card.SavedAt = nil
				case DidLess:
					card.LessAt = &at
				case DidMore:
					card.LessAt = nil
				default:
					return errors.New("unknown action")
				}
				return nil
			}
		}
		return ErrNotFound
	})
}

// SetHour says whether a round is made by itself for one of the Hours.
func (s *Store) SetHour(hour string, on bool) error {
	if !slices.Contains(Hours, hour) {
		return errors.New("There is no such hour.")
	}
	return s.change(func(kept *state) error {
		kept.Unopened = false
		kept.Skip = slices.DeleteFunc(kept.Skip, func(one string) bool { return one == hour })
		if !on {
			kept.Skip = append(kept.Skip, hour)
		}
		return nil
	})
}

// Seen notes that the person looked at a round.
func (s *Store) Seen(id string, at time.Time) error {
	return s.change(func(kept *state) error {
		kept.Unopened = false
		for r := range kept.Rounds {
			if kept.Rounds[r].ID == id && kept.Rounds[r].SeenAt == nil {
				kept.Rounds[r].SeenAt = &at
			}
		}
		return nil
	})
}

// Read notes that the person had these cards before them.
func (s *Store) Read(ids []string, at time.Time) error {
	return s.change(func(kept *state) error {
		for r := range kept.Rounds {
			for c := range kept.Rounds[r].Cards {
				if card := &kept.Rounds[r].Cards[c]; card.ReadAt == nil && slices.Contains(ids, card.ID) {
					card.ReadAt = &at
				}
			}
		}
		return nil
	})
}

// Ask has the next look make a round on top, seen or not.
func (s *Store) Ask() error {
	return s.change(func(kept *state) error {
		kept.Asked, kept.Unopened, kept.FailedAt, kept.Failures, kept.Alone = true, false, nil, 0, false
		return nil
	})
}

// put has a round as it now is among those kept. What the person did with a
// card of it stays; a card that is new to it has them look at it again.
func (s *state) put(round Round) {
	at := slices.IndexFunc(s.Rounds, func(one Round) bool { return one.ID == round.ID })
	if at < 0 {
		s.Rounds = append(s.Rounds, round)
		return
	}
	had := s.Rounds[at]
	if len(round.Cards) == len(had.Cards) {
		round.SeenAt = had.SeenAt
	}
	round.Cards = slices.Concat(had.Cards, round.Cards[min(len(had.Cards), len(round.Cards)):])
	s.Rounds[at] = round
}

// Show has what is ready of a round in the feed while the rest is made.
func (s *Store) Show(round Round) error {
	return s.change(func(kept *state) error { round.Open = true; kept.put(round); return nil })
}

// Keep keeps a round that was made, and forgets old ones with their pictures.
func (s *Store) Keep(round Round) error {
	var gone []Card
	err := s.change(func(kept *state) error {
		if round.From == nil {
			kept.Asked, kept.FailedAt, kept.Failures, kept.Trouble = false, nil, 0, ""
			if round.ahead != nil {
				kept.Ahead = round.ahead
			}
		}
		if len(round.Cards) == 0 {
			// There is nothing of it to look at.
			round.SeenAt = &round.MadeAt
		}
		kept.put(round)
		for r := range kept.Rounds {
			kept.Rounds[r].Open = false
		}
		old := func(r Round) bool { return r.MadeAt.Before(round.MadeAt.AddDate(0, 0, -daysKept)) }
		for r := range kept.Rounds {
			if !old(kept.Rounds[r]) {
				continue
			}
			kept.Rounds[r].Cards = slices.DeleteFunc(kept.Rounds[r].Cards, func(card Card) bool {
				if card.SavedAt == nil {
					gone = append(gone, card)
				}
				return card.SavedAt == nil
			})
		}
		kept.Rounds = slices.DeleteFunc(kept.Rounds, func(r Round) bool { return old(r) && len(r.Cards) == 0 })
		for r := range kept.Rounds {
			if one := &kept.Rounds[r]; one.MadeAt.Before(round.MadeAt.AddDate(0, 0, -detailKept)) {
				one.Lines, one.Held, one.Dropped, one.Cost.Steps = nil, nil, nil, nil
			}
		}
		kept.Lost = slices.DeleteFunc(kept.Lost, func(lost Lost) bool { return lost.At.Before(round.MadeAt.AddDate(0, 0, -daysKept)) })
		return nil
	})
	if err != nil {
		return err
	}
	s.forget(gone)
	path := s.unfinishedPath()
	if round.From != nil {
		path = s.resultPath()
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// forget deletes the pictures of cards that are not kept.
func (s *Store) forget(cards []Card) {
	for _, card := range cards {
		for _, file := range card.files() {
			_ = os.Remove(filepath.Join(s.Dir, filepath.Base(file)))
		}
	}
}

func (s *Store) failed(err error, at time.Time, zone *time.Location) error {
	why := inWords(err)
	return s.change(func(kept *state) error {
		// The previous day must not use this day's retry. Keep the checkpoint and its cost.
		if kept.FailedAt == nil || dayOfFeed(*kept.FailedAt, zone).Before(dayOfFeed(at, zone)) {
			kept.Failures = 0
		}
		kept.FailedAt, kept.Trouble, kept.Asked = &at, why, false
		kept.Failures++
		return nil
	})
}
