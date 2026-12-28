// Package feed makes a few cards a day about things out in the world that
// matter to the person (Settings, Labs, Feed; off by default).
//
// The person's own agent makes them on this computer, in three questions that
// do not see the same things. The reader sees what Brain knows of the person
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
	"strings"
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
	Why      string `json:"why"`
	URL      string `json:"url"`
	Source   string `json:"source"`
	// Published is the day it came out (YYYY-MM-DD): the page's own word, else
	// the finder's reading of it.
	Published string `json:"published"`
	// Picture is the page's own picture, a file under Dir; Width and Height are its size.
	Picture string `json:"picture,omitempty"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`

	// Told: the site shows this computer no page, so the card was checked with
	// what the web step read there, not with the page itself.
	Told bool `json:"told,omitempty"`

	// What the person did with it.
	OpenedAt    *time.Time `json:"opened_at,omitempty"`
	DiscussedAt *time.Time `json:"discussed_at,omitempty"`
	SavedAt     *time.Time `json:"saved_at,omitempty"`
	LessAt      *time.Time `json:"less_at,omitempty"`
}

// Round is one making of cards.
type Round struct {
	ID     string    `json:"id"`
	MadeAt time.Time `json:"made_at"`
	// SeenAt is when the person first looked at it; until then none is made.
	SeenAt *time.Time `json:"seen_at,omitempty"`
	Cards  []Card     `json:"cards"`
	// Lines are what was looked for, Held what was kept back for being
	// private, Dropped the cards that did not hold and why.
	Lines   []Line `json:"lines,omitempty"`
	Held    []Held `json:"held,omitempty"`
	Dropped []Drop `json:"dropped,omitempty"`
	// Cost is what the round took.
	Cost Cost `json:"cost"`
}

// Held is a line that did not leave this computer, and what it carried.
type Held struct {
	Line
	Why string `json:"why"`
}

// Drop is a card that did not hold.
type Drop struct {
	Headline string `json:"headline"`
	URL      string `json:"url"`
	Why      string `json:"why"`
}

// Cost adds up the questions of a round.
type Cost struct {
	Questions   int     `json:"questions"`
	Input       int     `json:"input_tokens"`
	CacheWrite  int     `json:"cache_write_tokens"`
	CacheRead   int     `json:"cache_read_tokens"`
	Output      int     `json:"output_tokens"`
	WebSearches int     `json:"web_searches"`
	Pages       int     `json:"pages"`
	USD         float64 `json:"usd"`
	Seconds     int     `json:"seconds"`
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

// Said is something the person said about the feed.
type Said struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// state is what is kept, in one file.
type state struct {
	Enabled bool    `json:"enabled"`
	Rounds  []Round `json:"rounds,omitempty"`
	Said    []Said  `json:"said,omitempty"`
	// Asked: the person asked for a round now. FailedAt, Failures and Trouble are the tries since the last that worked.
	Asked    bool       `json:"asked,omitempty"`
	FailedAt *time.Time `json:"failed_at,omitempty"`
	Failures int        `json:"failures,omitempty"`
	Trouble  string     `json:"trouble,omitempty"`
}

const (
	// roundsKept is how far back the feed goes; a saved card stays.
	roundsKept = 30
	// saidKept is how many things said about the feed the reader is given.
	saidKept = 40
	maxSaid  = 600
)

// Store keeps the feed in the daemon's state directory.
type Store struct {
	// Dir is <state>/feed.
	Dir string

	mu sync.Mutex
}

// NewStore is the feed of the daemon state directory.
func NewStore(stateDir string) *Store { return &Store{Dir: filepath.Join(stateDir, "feed")} }

func (s *Store) path() string { return filepath.Join(s.Dir, "feed.json") }

func (s *Store) read() (state, error) {
	var kept state
	raw, err := os.ReadFile(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return kept, nil
	}
	if err != nil {
		return kept, err
	}
	return kept, json.Unmarshal(raw, &kept)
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

// Enabled is the Labs switch; off when nobody touched it.
func (s *Store) Enabled() bool {
	kept, err := s.now()
	return err == nil && kept.Enabled
}

// SetEnabled turns the feed on or off. On for the first time, a round is made at once.
func (s *Store) SetEnabled(on bool) error {
	return s.change(func(kept *state) error {
		if on && !kept.Enabled {
			kept.FailedAt, kept.Failures, kept.Trouble = nil, 0, ""
			if len(kept.Rounds) == 0 {
				kept.Asked = true
			}
		}
		kept.Enabled = on
		return nil
	})
}

// ErrOff: nothing is made while the feed is off.
var ErrOff = errors.New("The feed is off (Settings, Labs).")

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

// Seen notes that the person looked at a round.
func (s *Store) Seen(id string, at time.Time) error {
	return s.change(func(kept *state) error {
		for r := range kept.Rounds {
			if kept.Rounds[r].ID == id && kept.Rounds[r].SeenAt == nil {
				kept.Rounds[r].SeenAt = &at
			}
		}
		return nil
	})
}

// Say keeps what the person said about the feed: the next round follows it.
func (s *Store) Say(text string, at time.Time) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("Say what the feed should do differently.")
	}
	if words := []rune(text); len(words) > maxSaid {
		text = string(words[:maxSaid])
	}
	return s.change(func(kept *state) error {
		kept.Said = append(kept.Said, Said{At: at, Text: text})
		if over := len(kept.Said) - saidKept; over > 0 {
			kept.Said = slices.Delete(kept.Said, 0, over)
		}
		return nil
	})
}

// Unsay takes back something said, by its place in Said.
func (s *Store) Unsay(at time.Time) error {
	return s.change(func(kept *state) error {
		kept.Said = slices.DeleteFunc(kept.Said, func(said Said) bool { return said.At.Equal(at) })
		return nil
	})
}

// Ask has the next look make a round, seen or not.
func (s *Store) Ask() error {
	return s.change(func(kept *state) error { kept.Asked, kept.FailedAt, kept.Failures = true, nil, 0; return nil })
}

// add keeps a round that was made, and forgets old ones with their pictures.
func (s *Store) add(round Round) error {
	var gone []Card
	err := s.change(func(kept *state) error {
		kept.Asked, kept.FailedAt, kept.Failures, kept.Trouble = false, nil, 0, ""
		if len(round.Cards) == 0 {
			// There is nothing of it to look at.
			round.SeenAt = &round.MadeAt
		}
		kept.Rounds = append(kept.Rounds, round)
		for r := 0; r < len(kept.Rounds)-roundsKept; r++ {
			kept.Rounds[r].Cards = slices.DeleteFunc(kept.Rounds[r].Cards, func(card Card) bool {
				if card.SavedAt == nil {
					gone = append(gone, card)
				}
				return card.SavedAt == nil
			})
		}
		old := len(kept.Rounds) - roundsKept
		index := -1
		kept.Rounds = slices.DeleteFunc(kept.Rounds, func(round Round) bool {
			index++
			return index < old && len(round.Cards) == 0
		})
		return nil
	})
	if err != nil {
		return err
	}
	s.forget(gone)
	return nil
}

// forget deletes the pictures of cards that are not kept.
func (s *Store) forget(cards []Card) {
	for _, card := range cards {
		if card.Picture != "" {
			_ = os.Remove(filepath.Join(s.Dir, filepath.Base(card.Picture)))
		}
	}
}

func (s *Store) failed(why string, at time.Time) error {
	return s.change(func(kept *state) error {
		kept.FailedAt, kept.Trouble = &at, why
		kept.Failures++
		return nil
	})
}
