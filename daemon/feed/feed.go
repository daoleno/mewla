// Package feed makes a stream of things out in the world that matter to the
// person (Settings, Labs, Feed; off by default).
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
	// Why is what it means for the person; empty on a small one, whose
	// headline tells it all.
	Why    string `json:"why,omitempty"`
	URL    string `json:"url"`
	Source string `json:"source"`
	// Published is the day it came out (YYYY-MM-DD): the page's own word, else
	// the finder's reading of it.
	Published string `json:"published"`
	// Via is the page that told it at second hand, when URL is where it comes
	// from; Retold says that URL itself is such a page, no first source found.
	Via    string `json:"via,omitempty"`
	Retold bool   `json:"retold,omitempty"`
	// Picture is the page's own picture, a file under Dir; Width and Height are its size.
	Picture string `json:"picture,omitempty"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`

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
	// Follows is the round this one goes on from: the person had come near its
	// end. Without it a round goes on top.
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

	// rest is what of the reading is still to be looked for, heard is
	// state.Heard when it was read.
	rest  *plan
	heard int
}

// plan is a reading's topics that no round has looked for yet, checked for
// private things already: the next rounds of the day are made of them.
type plan struct {
	At       time.Time `json:"at"`
	Language string    `json:"language"`
	Lines    []Line    `json:"lines"`
	Avoid    []string  `json:"avoid,omitempty"`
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

// Said is something the person said about the feed, or a wish of theirs that
// Brain learned.
type Said struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
	// Why is what Brain learned it from: with it the wish is Brain's words, not theirs.
	Why string `json:"why,omitempty"`
}

// state is what is kept, in one file.
type state struct {
	Enabled bool    `json:"enabled"`
	Rounds  []Round `json:"rounds,omitempty"`
	Said    []Said  `json:"said,omitempty"`
	// TakenBack are Brain's wishes the person took back, so that Brain does
	// not learn them again.
	TakenBack []Said `json:"taken_back,omitempty"`
	// Heard counts what was said and taken back: topics chosen before that are
	// not looked for any more.
	Heard int `json:"heard,omitempty"`
	// Next are the topics left for the round that goes on from the last.
	Next *plan `json:"next,omitempty"`
	// Lost is what rounds cost that were given up before they were made.
	Lost []Lost `json:"lost,omitempty"`
	// Asked: a round is wanted now, going on from the round After, or on top. FailedAt, Failures and Trouble are the tries since the last that worked.
	Asked    bool       `json:"asked,omitempty"`
	After    string     `json:"after,omitempty"`
	FailedAt *time.Time `json:"failed_at,omitempty"`
	Failures int        `json:"failures,omitempty"`
	Trouble  string     `json:"trouble,omitempty"`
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
	// saidKept is how many things said about the feed the reader is given.
	saidKept = 40
	maxSaid  = 600
	// learnedKept is how many of Brain's own wishes stand beside them.
	learnedKept = 15
	maxWhy      = 200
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

// Plain is an error in words for the person; any other is shown to them as
// troubleElse, and its own words go to the log.
type Plain string

func (p Plain) Error() string { return string(p) }

const troubleElse = Plain("The last round could not be finished.")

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
// instead is the wish they said another way, which it stands for from now on;
// zero is none.
func (s *Store) Say(text string, at, instead time.Time) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("Say what the feed should do differently.")
	}
	if words := []rune(text); len(words) > maxSaid {
		text = string(words[:maxSaid])
	}
	return s.change(func(kept *state) error {
		if !instead.IsZero() {
			kept.Said = slices.DeleteFunc(kept.Said, func(said Said) bool { return said.At.Equal(instead) })
		}
		// What they say themselves is so, also when they once took it back.
		kept.TakenBack = slices.DeleteFunc(kept.TakenBack, func(said Said) bool { return strings.EqualFold(tidy(said.Text), tidy(text)) })
		kept.Said = append(kept.Said, Said{At: at, Text: text})
		// What was still to be looked for was chosen without it.
		kept.Heard, kept.Next = kept.Heard+1, nil
		if learned := kept.learned(); len(kept.Said)-len(learned) > saidKept {
			first := slices.IndexFunc(kept.Said, func(said Said) bool { return said.Why == "" })
			kept.Said = slices.Delete(kept.Said, first, first+1)
		}
		return nil
	})
}

// Wish keeps what Brain learned of the person's taste, and what from. What is
// kept already stays as it is, and what the person took back is not kept again.
func (s *Store) Wish(text, why string, at time.Time) error {
	text, why = tidy(text), tidy(why)
	if text == "" || why == "" {
		return errors.New("Say what to bring more or less of, and what you learned it from (-why).")
	}
	cut := func(text string, most int) string {
		runes := []rune(text)
		return string(runes[:min(len(runes), most)])
	}
	text, why = cut(text, maxSaid), cut(why, maxWhy)
	same := func(said Said) bool { return strings.EqualFold(tidy(said.Text), text) }
	return s.change(func(kept *state) error {
		if slices.ContainsFunc(kept.TakenBack, same) {
			return errors.New("The person took this back. Keep it only when they say it themselves (mewla feed say).")
		}
		if slices.ContainsFunc(kept.Said, same) {
			return nil
		}
		kept.Said = append(kept.Said, Said{At: at, Text: text, Why: why})
		kept.Heard, kept.Next = kept.Heard+1, nil
		// Brain's own make room for each other, never for the person's words to go.
		if learned := kept.learned(); len(learned) > learnedKept {
			kept.Said = slices.Delete(kept.Said, learned[0], learned[0]+1)
		}
		return nil
	})
}

// learned are the places of Brain's wishes in Said.
func (s *state) learned() []int {
	var out []int
	for i, said := range s.Said {
		if said.Why != "" {
			out = append(out, i)
		}
	}
	return out
}

// Unsay takes back something said, by its place in Said.
func (s *Store) Unsay(at time.Time) error {
	return s.change(func(kept *state) error {
		kept.Heard, kept.Next = kept.Heard+1, nil
		kept.Said = slices.DeleteFunc(kept.Said, func(said Said) bool {
			if said.At.Equal(at) && said.Why != "" {
				kept.TakenBack = append(kept.TakenBack, said)
			}
			return said.At.Equal(at)
		})
		if over := len(kept.TakenBack) - saidKept; over > 0 {
			kept.TakenBack = slices.Delete(kept.TakenBack, 0, over)
		}
		return nil
	})
}

// Ask has the next look make a round on top, seen or not.
func (s *Store) Ask() error {
	return s.change(func(kept *state) error {
		kept.Asked, kept.After, kept.FailedAt, kept.Failures = true, "", nil, 0
		return nil
	})
}

// AskMore has the next look make the round that goes on from after, whose end
// the person is near; it says whether one is to come. None is when another
// goes on from it already, when the last one came back empty a while ago, or
// when making one just failed (Ask tries again).
func (s *Store) AskMore(after string, at time.Time) (asked bool, err error) {
	err = s.change(func(kept *state) error {
		if !kept.Enabled || kept.Asked || kept.FailedAt != nil && at.Sub(*kept.FailedAt) < failedWait {
			return nil
		}
		index := slices.IndexFunc(kept.Rounds, func(round Round) bool { return round.ID == after })
		if index < 0 {
			return ErrNotFound
		}
		for _, round := range kept.Rounds {
			if round.Follows == after && (len(round.Cards) > 0 || at.Sub(round.MadeAt) < emptyWait) {
				return nil
			}
		}
		asked, kept.Asked, kept.After = true, true, after
		return nil
	})
	return asked, err
}

// Keep keeps a round that was made, and forgets old ones with their pictures.
func (s *Store) Keep(round Round) error {
	var gone []Card
	err := s.change(func(kept *state) error {
		if round.From == nil {
			kept.Asked, kept.After, kept.FailedAt, kept.Failures, kept.Trouble = false, "", nil, 0, ""
			kept.Next = nil
			if kept.Heard == round.heard {
				kept.Next = round.rest
			}
		}
		if len(round.Cards) == 0 {
			// There is nothing of it to look at.
			round.SeenAt = &round.MadeAt
		}
		kept.Rounds = append(kept.Rounds, round)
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
		if card.Picture != "" {
			_ = os.Remove(filepath.Join(s.Dir, filepath.Base(card.Picture)))
		}
	}
}

func (s *Store) failed(err error, at time.Time) error {
	why := troubleElse.Error()
	if plain := Plain(""); errors.As(err, &plain) {
		why = plain.Error()
	}
	return s.change(func(kept *state) error {
		kept.FailedAt, kept.Trouble, kept.Asked, kept.After = &at, why, false, ""
		kept.Failures++
		return nil
	})
}
