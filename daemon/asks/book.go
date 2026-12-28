package asks

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// FileName is the asks' file in Brain's state directory.
const FileName = "asks.json"

// State is where an ask stands. Only the person or Brain moves it from open.
type State string

const (
	Open State = "open"
	// Answered: the person answered on the card.
	Answered State = "answered"
	// Settled: Brain ended it, with the answer it heard in Chat or the reason.
	Settled State = "settled"
	// Dismissed: the person set it aside for good.
	Dismissed State = "dismissed"
)

// Done is what the button of something to do says and Brain reads.
const Done = "Done"

const (
	// closedKept closed asks stay, so a card in Chat says how it ended.
	closedKept = 300
	// seenKept replies are known as read, so one read again asks nothing twice.
	seenKept = 2000
	// dismissedTold is how long Brain is told that the person dismissed one.
	dismissedTold = 24 * time.Hour
	noteQuestion  = 160
)

var (
	ErrNotFound = errors.New("no such ask")
	ErrClosed   = errors.New("this ask is already closed")
)

// Place is where an ask is written: a reply's row and which of its ask blocks.
type Place struct {
	MessageID string `json:"message_id"`
	Block     int    `json:"block"`
}

// Ask is one thing Brain needs from the person.
type Ask struct {
	ID          string   `json:"id"`
	Todo        bool     `json:"todo,omitempty"`
	Question    string   `json:"question"`
	Choices     []string `json:"choices,omitempty"`
	Recommended string   `json:"recommended,omitempty"`
	// Connect is the kind of phone data its button opens on the phone; only what brain let through (brain/connect.go).
	Connect  string `json:"connect,omitempty"`
	WorkID   string `json:"work_id,omitempty"`
	ThreadID string `json:"thread_id,omitempty"`
	// Places are the blocks that ask it, oldest first; Settles the ones that
	// ended it.
	Places  []Place   `json:"places"`
	Settles []Place   `json:"settles,omitempty"`
	AskedAt time.Time `json:"asked_at"`
	State   State     `json:"state"`
	// Answer is what the person or Brain said when it ended.
	Answer   string     `json:"answer,omitempty"`
	ClosedAt *time.Time `json:"closed_at,omitempty"`
}

type file struct {
	Next int `json:"next"`
	// ReadTo is the newest timeline row already read for asks; -1 before the
	// first one (New).
	ReadTo int64    `json:"read_to"`
	Seen   []string `json:"seen,omitempty"`
	Asks   []Ask    `json:"asks"`
}

// Book keeps the asks in one file.
type Book struct {
	path string
	mu   sync.Mutex
	file file
}

// OpenBook reads the asks at path. A file that cannot be read is an error, never an
// empty book: that would lose what is open.
func OpenBook(path string) (*Book, error) {
	contents, err := readFile(path)
	if err != nil {
		return nil, err
	}
	return &Book{path: path, file: contents}, nil
}

func readFile(path string) (file, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return file{Next: 1, ReadTo: -1}, nil
	}
	if err != nil {
		return file{}, err
	}
	var contents file
	if err := json.Unmarshal(raw, &contents); err != nil {
		return file{}, fmt.Errorf("read asks: %w", err)
	}
	contents.Next = max(contents.Next, 1)
	return contents, nil
}

// ReadTo is the newest timeline row read for asks, -1 when none ever was.
func (b *Book) ReadTo() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.file.ReadTo
}

// Reply is one of Brain's replies as its timeline row holds it.
type Reply struct {
	Row       int64
	MessageID string
	ThreadID  string
	At        time.Time
	Blocks    []Block
}

// Read takes replies in timeline order, up to row to: what they ask opens or
// updates an ask, what they settle ends one. A settled id the book does not
// hold is handed back (a Work's question: Brain's store ends that one).
// changed says whether any ask changed.
func (b *Book) Read(replies []Reply, to int64) (unknown []Block, changed bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := b.file.clone()
	first := next.ReadTo < 0
	next.ReadTo = max(next.ReadTo, to)
	for _, reply := range replies {
		if len(reply.Blocks) == 0 || slices.Contains(next.Seen, reply.MessageID) {
			continue
		}
		next.Seen = append(next.Seen, reply.MessageID)
		if len(next.Seen) > seenKept {
			next.Seen = next.Seen[len(next.Seen)-seenKept:]
		}
		for index, block := range reply.Blocks {
			place := Place{MessageID: reply.MessageID, Block: index}
			switch {
			case block.Settled:
				at := next.find(block.ID)
				if at < 0 {
					unknown = append(unknown, block)
					continue
				}
				item := &next.Asks[at]
				item.Settles = append(item.Settles, place)
				if item.State == Open {
					item.close(Settled, block.Answer, reply.At)
				}
				changed = true
			case block.Question != "":
				next.ask(block, reply, place)
				changed = true
			}
		}
	}
	if !changed && !first {
		// Only the cursor moved: rows without asks may be read again.
		b.file.ReadTo = next.ReadTo
		return unknown, false, nil
	}
	next.prune()
	return unknown, changed, b.save(next)
}

// ask opens block, or updates the ask it repeats: the one it names, else an
// open one with the same words.
func (f *file) ask(block Block, reply Reply, place Place) {
	at := f.find(block.ID)
	if at < 0 {
		at = slices.IndexFunc(f.Asks, func(item Ask) bool {
			return item.State == Open && item.Todo == block.Todo && (sameWords(item.Question, block.Question) || block.Connect != "" && item.Connect == block.Connect)
		})
	}
	if at < 0 {
		f.Asks = append(f.Asks, Ask{ID: "a" + strconv.Itoa(f.Next), AskedAt: reply.At})
		f.Next++
		at = len(f.Asks) - 1
	}
	item := &f.Asks[at]
	if item.State != Open {
		item.AskedAt = reply.At
	}
	item.State, item.Answer, item.ClosedAt = Open, "", nil
	item.Todo, item.Question, item.Connect = block.Todo, block.Question, block.Connect
	item.Choices, item.Recommended = slices.Clone(block.Choices), block.Recommended
	if block.WorkID != "" {
		item.WorkID = block.WorkID
	}
	item.ThreadID = reply.ThreadID
	item.Places = append(item.Places, place)
}

func sameWords(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

func (f *file) find(id string) int {
	if id == "" {
		return -1
	}
	return slices.IndexFunc(f.Asks, func(item Ask) bool { return strings.EqualFold(item.ID, id) })
}

func (a *Ask) close(state State, answer string, at time.Time) {
	at = at.UTC()
	a.State, a.Answer, a.ClosedAt = state, strings.TrimSpace(answer), &at
}

func (f *file) prune() {
	closed := 0
	for _, item := range f.Asks {
		if item.State != Open {
			closed++
		}
	}
	f.Asks = slices.DeleteFunc(f.Asks, func(item Ask) bool {
		if item.State == Open || closed <= closedKept {
			return false
		}
		closed--
		return true
	})
}

// Get is the ask id names.
func (b *Book) Get(id string) (Ask, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	at := b.file.find(id)
	if at < 0 {
		return Ask{}, ErrNotFound
	}
	return b.file.clone().Asks[at], nil
}

// End closes an open ask for the person (Answered or Dismissed).
func (b *Book) End(id string, state State, answer string, at time.Time) (Ask, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := b.file.clone()
	index := next.find(id)
	if index < 0 {
		return Ask{}, ErrNotFound
	}
	if next.Asks[index].State != Open {
		return next.Asks[index], ErrClosed
	}
	next.Asks[index].close(state, answer, at)
	return next.Asks[index], b.save(next)
}

// Change keeps what the person says now of an ask they had answered.
func (b *Book) Change(id, answer string, at time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := b.file.clone()
	index := next.find(id)
	if index < 0 {
		return ErrNotFound
	}
	if next.Asks[index].State != Answered {
		return ErrClosed
	}
	next.Asks[index].close(Answered, answer, at)
	return b.save(next)
}

// All are the asks for the apps: the open ones, and the closed ones kept so a
// card in Chat says how it ended, oldest first.
func (b *Book) All() []Ask {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.file.clone().Asks
}

func (b *Book) save(next file) error {
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := atomicfile.Write(b.path, raw, 0o600); err != nil && !errors.Is(err, atomicfile.ErrDirSync) {
		return err
	}
	b.file = next
	return nil
}

func (f file) clone() file {
	f.Seen = slices.Clone(f.Seen)
	f.Asks = slices.Clone(f.Asks)
	for index := range f.Asks {
		item := &f.Asks[index]
		item.Choices, item.Places, item.Settles = slices.Clone(item.Choices), slices.Clone(item.Places), slices.Clone(item.Settles)
	}
	return f
}

// Line is one open question for the Note: an ask, or a Work's own question.
type Line struct {
	ID       string
	Question string
	Todo     bool
	At       time.Time
}

// Note is what Brain is told beside each message: the asks still open and what
// the person dismissed lately, nothing when there are neither.
func Note(open []Line, dismissed []string, now time.Time) string {
	var out strings.Builder
	if len(open) > 0 {
		out.WriteString("Asks still open (settle each the moment it is answered or no longer matters):")
		for _, line := range open {
			question := strings.Join(strings.Fields(line.Question), " ")
			if runes := []rune(question); len(runes) > noteQuestion {
				question = string(runes[:noteQuestion]) + "…"
			}
			if line.Todo {
				question = "to do: " + question
			}
			fmt.Fprintf(&out, "\n%s · %s · %s", line.ID, age(now.Sub(line.At)), question)
		}
	}
	if len(dismissed) > 0 {
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString("The person dismissed " + strings.Join(dismissed, ", ") + ": don't ask again.")
	}
	return out.String()
}

func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + "d"
}

// Lines are the open asks and the ids the person dismissed of late.
func Lines(all []Ask, now time.Time) (open []Line, dismissed []string) {
	for _, item := range all {
		switch {
		case item.State == Open:
			open = append(open, Line{ID: item.ID, Question: item.Question, Todo: item.Todo, At: item.AskedAt})
		case item.State == Dismissed && item.ClosedAt != nil && now.Sub(*item.ClosedAt) < dismissedTold:
			dismissed = append(dismissed, item.ID)
		}
	}
	return open, dismissed
}

// NoteFromFile is the Note read from the asks' file alone: what a prompt hook
// says while the computer's Mewla does not answer.
func NoteFromFile(path string, now time.Time) string {
	contents, err := readFile(path)
	if err != nil {
		return ""
	}
	open, dismissed := Lines(contents.Asks, now)
	return Note(open, dismissed, now)
}
