package brain

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/google/uuid"
)

// The person's emoji on a piece of Brain's chat (owner 12-28). It is a light
// word, bound to the piece as a reply is, and the app draws it as a badge on
// that piece, never as a message. One taken back stays as an empty one: an app
// with a pick of its own knows by it that the piece was changed since.
//
// On words that ask the person something it goes to Brain at once, as their
// message: a 👍 can be a yes. On anything else it costs no turn: Brain reads it
// beside its next message or event, whichever comes first. One taken back
// before Brain read it leaves nothing; after that Brain hears that too.

const (
	reactionsFile = "reactions.json"
	// reactionsKept pieces keep their emoji; the oldest lose it first.
	reactionsKept = 500
	// reactionGrace is how long an emoji on words that ask waits, so a slip of
	// the finger can be changed before Brain acts on it.
	reactionGrace = 2 * time.Second
)

// ErrNoEmoji: what was sent is no emoji.
var ErrNoEmoji = errors.New("that is not an emoji")

type reaction struct {
	MessageID string `json:"message_id"`
	From      string `json:"from,omitempty"`
	Words     string `json:"words,omitempty"`
	WorkID    string `json:"work_id,omitempty"`
	// Emoji is what stands on the piece now, "" once taken back; Told is the
	// last one Brain was told, "" when it was told of none.
	Emoji string    `json:"emoji,omitempty"`
	Told  string    `json:"told,omitempty"`
	At    time.Time `json:"at"`
	// Asks are the asks written in the piece, by id; Question: its other words
	// ask the person something. Said is what Brain reads of a piece that asks.
	Asks     []string `json:"asks,omitempty"`
	Question bool     `json:"question,omitempty"`
	Said     string   `json:"said,omitempty"`
}

func (r reaction) same(other reaction) bool {
	return r.MessageID == other.MessageID && r.WorkID == other.WorkID && r.Words == other.Words
}

// reactionBook keeps them in one file. handed are the ones a note gave Brain
// in the turn that runs, as they were before: a turn that fails gives them back.
type reactionBook struct {
	path   string
	mu     sync.Mutex
	items  []reaction
	handed []reaction
	// moved counts what changed on the thread.
	moved uint64
}

func (b *reactionBook) changes() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.moved
}

func openReactionBook(root string) (*reactionBook, error) {
	book := &reactionBook{path: filepath.Join(root, "state", reactionsFile)}
	raw, err := os.ReadFile(book.path)
	if errors.Is(err, os.ErrNotExist) {
		return book, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &book.items); err != nil {
		// Emoji are not worth a daemon that does not start: the file is set
		// aside for a look, and they start anew.
		aside := book.path + ".broken"
		logger.Warn("the person's emoji could not be read and start anew", applog.Err(err), slog.String("kept", aside))
		book.items = nil
		if err := os.Rename(book.path, aside); err != nil {
			logger.Warn("could not set the unread emoji aside", applog.Err(err))
		}
	}
	return book, nil
}

func (b *reactionBook) saveLocked(next []reaction) error {
	if len(next) > reactionsKept {
		next = next[len(next)-reactionsKept:]
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := atomicfile.Write(b.path, raw, 0o600); err != nil && !errors.Is(err, atomicfile.ErrDirSync) {
		return err
	}
	b.items = next
	return nil
}

// set returns when the piece was last changed, which only grows for one piece.
func (b *reactionBook) set(item reaction) (at time.Time, changed bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := slices.Clone(b.items)
	if at := slices.IndexFunc(next, item.same); at >= 0 {
		before := next[at]
		if before.Emoji == item.Emoji {
			return before.At, false, nil
		}
		item.Told = before.Told
		if !item.At.After(before.At.Add(time.Millisecond)) {
			item.At = before.At.Add(time.Millisecond)
		}
		next = slices.Delete(next, at, at+1)
	} else if item.Emoji == "" {
		return time.Time{}, false, nil
	}
	if err := b.saveLocked(append(next, item)); err != nil {
		return time.Time{}, false, err
	}
	b.moved++
	return item.At, true, nil
}

// take marks as told what Brain has not been told of (of one piece, or of all)
// and returns it as it was before.
func (b *reactionBook) take(only *reaction) ([]reaction, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := slices.Clone(b.items)
	var taken []reaction
	for index, item := range next {
		if item.Emoji != item.Told && (only == nil || item.same(*only)) {
			taken = append(taken, item)
			next[index].Told = item.Emoji
		}
	}
	if len(taken) == 0 {
		return nil, nil
	}
	return taken, b.saveLocked(next)
}

// giveBack undoes take for what did not reach Brain; a piece the person has
// changed since keeps their newest emoji.
func (b *reactionBook) giveBack(taken []reaction) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := slices.Clone(b.items)
	for _, item := range taken {
		if at := slices.IndexFunc(next, item.same); at >= 0 {
			next[at].Told = item.Told
		} else {
			next = append(next, item) // a taking back that Brain did not hear of
		}
	}
	return b.saveLocked(next)
}

func (b *reactionBook) shownOn(ids map[string]bool) map[string][]work.ConversationReaction {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out map[string][]work.ConversationReaction
	for _, item := range b.items {
		if !ids[item.MessageID] {
			continue
		}
		if out == nil {
			out = map[string][]work.ConversationReaction{}
		}
		out[item.MessageID] = append(out[item.MessageID], work.ConversationReaction{Emoji: item.Emoji, Words: item.Words, WorkID: item.WorkID, At: item.At.UnixMilli()})
	}
	return out
}

// PersonReaction is the app's `brain_react`.
type PersonReaction struct {
	// On is the piece, WorkID the Work whose part it is.
	On     *work.ConversationReplyTo
	WorkID string
	// Text is the whole piece: whether it asks something is read from it.
	Text string
	// Emoji is empty to take it back.
	Emoji string
}

// React puts the person's emoji on a piece of the chat, or takes it back.
// It returns when that piece was last changed (ConversationReaction.At), zero
// when nothing ever stood on it.
func (s *Service) React(from PersonReaction) (time.Time, error) {
	if s == nil || s.store == nil || s.store.reactions == nil {
		return time.Time{}, errors.New("brain service is not configured")
	}
	on := CleanReplyTo(from.On)
	if on == nil {
		return time.Time{}, errors.New("an emoji needs the message it stands on")
	}
	emoji := strings.TrimSpace(from.Emoji)
	if emoji != "" && !isEmoji(emoji) {
		return time.Time{}, ErrNoEmoji
	}
	item := reaction{MessageID: on.MessageID, From: on.From, Words: on.Words, WorkID: strings.TrimSpace(from.WorkID), Emoji: emoji, At: s.nowUTC()}
	if on.From == "brain" {
		text := from.Text
		if text == "" {
			text = item.Words
		}
		if item.Asks, item.Question = s.asksInPiece(item.MessageID, item.WorkID, text); len(item.Asks) > 0 || item.Question {
			item.Said = pieceSaid(text, item.Words)
		}
	}
	at, changed, err := s.store.reactions.set(item)
	if err != nil || !changed {
		return at, err
	}
	item.At = at
	s.store.broadcastWorkChange("")
	if s.stillAsks(item) {
		s.afterGrace(func() { s.sayReaction(item) })
	}
	return at, nil
}

// stillAsks says whether the piece asks the person something now: an ask of
// its own that is open, or a question in its words.
func (s *Service) stillAsks(item reaction) bool {
	return item.Question || slices.ContainsFunc(item.Asks, func(id string) bool {
		_, open := s.askStands(id, item.WorkID)
		return open
	})
}

// yoursToJudge is all Brain is told of what an emoji means.
const yoursToJudge = "is yours to judge. Before anything that cannot be undone (money, sending, publishing, deleting), ask them."

// sayReaction sends Brain the emoji on words that ask, as the person's
// message. One it does not get goes with its next message.
func (s *Service) sayReaction(item reaction) {
	if !s.stillAsks(item) {
		return // answered in that moment: it goes with the next message
	}
	taken, err := s.store.reactions.take(&item)
	if err != nil || len(taken) == 0 {
		return // taken back, or told beside a message that came first
	}
	now := taken[0]
	text := firstNonEmpty(now.Emoji, now.Told)
	admission, err := s.submitExternalUserInput(emojiReceipt+uuid.NewString(), s.reactionBody(now), "", WorkInput{WorkID: now.WorkID, Text: text, Emoji: true})
	if admission != ExternalInputNotSubmitted {
		return
	}
	if err != nil {
		logger.Info("an emoji waits for Brain's next message", applog.Err(err))
	}
	if err := s.store.reactions.giveBack(taken); err != nil {
		logger.Warn("could not keep an emoji Brain did not get", applog.Err(err))
	}
}

// reactionBody is what Brain reads of an emoji on words that ask.
func (s *Service) reactionBody(item reaction) string {
	var out strings.Builder
	if about, err := s.store.Work(item.WorkID); item.WorkID != "" && err == nil {
		out.WriteString(workReplyHead(about) + "\n")
	}
	where := "your message " + item.MessageID
	if said := firstNonEmpty(item.Said, item.Words); said != "" {
		where = "these words of " + where + ": \"" + said + "\""
	}
	where += s.asksMarks(item.Asks, item.WorkID)
	if item.Emoji == "" {
		out.WriteString("(They took back the " + item.Told + " they had put on " + where + ".)\n" + item.Told + " taken back")
		return out.String()
	}
	out.WriteString("(They put this emoji on " + where + ". What it means " + yoursToJudge + ")\n" + item.Emoji)
	return out.String()
}

// ReactionNote is what goes beside Brain's next message, or event, of the
// emoji it has not been told of; asking for it tells Brain. After until (zero:
// no limit) nobody reads it any more, and they stay untold.
func (s *Service) ReactionNote(until time.Time) string {
	late := func() bool { return !until.IsZero() && time.Now().After(until) }
	if s == nil || s.store == nil || s.store.reactions == nil || late() {
		return ""
	}
	taken, err := s.store.reactions.take(nil)
	if err != nil {
		// Unrecorded it would come again and again.
		logger.Warn("could not note the person's emoji as told", applog.Err(err))
		return ""
	}
	if len(taken) == 0 {
		return ""
	}
	if late() {
		if err := s.store.reactions.giveBack(taken); err != nil {
			logger.Warn("could not keep the emoji nobody read", applog.Err(err))
		}
		return ""
	}
	s.store.reactions.mu.Lock()
	s.store.reactions.handed = append(s.store.reactions.handed, taken...)
	s.store.reactions.mu.Unlock()
	var out strings.Builder
	out.WriteString("The person put emoji on earlier messages. One on words that ask nothing needs no reply. What each means " + yoursToJudge)
	for _, item := range taken {
		whose := "your"
		if item.From == "you" {
			whose = "their own"
		}
		said := item.Emoji
		if said == "" {
			said = "took back " + item.Told
		}
		fmt.Fprintf(&out, "\n%s · %s message %s", said, whose, item.MessageID)
		if item.WorkID != "" {
			out.WriteString(" (work " + item.WorkID + ")")
		}
		if said := firstNonEmpty(item.Said, item.Words); said != "" {
			out.WriteString(" · \"" + said + "\"")
		}
		out.WriteString(s.asksMarks(item.Asks, item.WorkID))
		if s.stillAsks(item) {
			out.WriteString(" · these words ask them something")
		}
	}
	return out.String()
}

// ReactionsAnswered is told how a turn of Brain's ended: a failed one read
// nothing, so what went with it goes with the next.
func (s *Service) ReactionsAnswered(failed bool) {
	if s == nil || s.store == nil || s.store.reactions == nil {
		return
	}
	book := s.store.reactions
	book.mu.Lock()
	handed := book.handed
	book.handed = nil
	book.mu.Unlock()
	if !failed || len(handed) == 0 {
		return
	}
	if err := book.giveBack(handed); err != nil {
		logger.Warn("could not keep the emoji of a failed turn", applog.Err(err))
	}
}

// annotateReactions puts the person's emoji on the messages they stand on.
func (s *Store) annotateReactions(events []work.CodexConversationEvent) {
	if s.reactions == nil {
		return
	}
	ids := make(map[string]bool, len(events))
	for _, event := range events {
		ids[event.ID] = true
	}
	on := s.reactions.shownOn(ids)
	for index := range events {
		events[index].Reactions = on[events[index].ID]
	}
}

// isEmoji: one short run of symbols, no letters, spaces or controls.
func isEmoji(text string) bool {
	if len(text) > 64 {
		return false
	}
	symbol := false
	for _, r := range text {
		switch {
		case r == '\u200d' || r == '\ufe0f' || r == '\u20e3': // joiner, emoji form, keycap
		case unicode.Is(unicode.Mn, r) || r >= 0xe0020 && r <= 0xe007f: // a flag's tags
		case r >= '0' && r <= '9' || r == '#' || r == '*':
			if !strings.ContainsRune(text, '\u20e3') {
				return false
			}
		case r >= 0x1f000 || unicode.Is(unicode.So, r) || unicode.Is(unicode.Sk, r) && r > 0xff || r == '‼' || r == '⁉' || r >= 0x2190 && r <= 0x2bff:
			symbol = true
		default:
			return false
		}
	}
	return symbol || strings.ContainsRune(text, '\u20e3')
}
