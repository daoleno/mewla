package brain

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/lazyre"
)

// WorkShown is how a Work reads in the person's list: a short name for the
// outcome, one line on where it stands, what comes next and the project it
// belongs to. The progress judge writes it in the same call that judges
// progress; the person may correct the title and the project, and a field the
// person set is never written by the judge again. Like Progress it is
// presentation state: setting it never moves the Work's Revision.
type WorkShown struct {
	Title string `json:"title,omitempty"`
	Line  string `json:"line,omitempty"`
	// State is where it stands in a few words, for the end of a row.
	State   string `json:"state,omitempty"`
	Next    string `json:"next,omitempty"`
	Project string `json:"project,omitempty"`
	// Kind is what sort of work it is (WorkKinds), for Stats: the kind judge
	// writes it once (kind_judge.go); the person may correct it.
	Kind string `json:"kind,omitempty"`
	// Ask is the Work's open question, short, for one row (craft plan 12-06:
	// "14-day or 7-day trial?" for a whole paragraph). AskOf is the question it
	// shortens: a list shows Ask only while the Work still asks that.
	Ask   string `json:"ask,omitempty"`
	AskOf string `json:"ask_of,omitempty"`
	// JudgedAt is when the judge last wrote it; ChangedAt when what a person
	// sees (title, line, state or project) last changed, by the judge or the person.
	JudgedAt  time.Time `json:"judged_at,omitempty"`
	ChangedAt time.Time `json:"changed_at,omitempty"`
	// ByPerson names the fields the person set ("title", "project").
	ByPerson []string `json:"by_person,omitempty"`
	// Format is the shownFormat the judge last wrote it in: an open Work in an
	// older one is written once more (requestChanged).
	Format int `json:"format,omitempty"`
	// Status is where the Work stood when the judge last wrote the line
	// ("active", "waiting" or "done"), so a list can tell a line written
	// while it ran from one that says how it ended.
	Status string `json:"status,omitempty"`
	// Asked is the person's own messages about this Work, oldest first, as
	// the judge last picked them from Brain's thread: often none.
	Asked []ShownAsked `json:"asked,omitempty"`
	// AskedRead is the timeline row up to which the person's messages were
	// read for this Work: one the judge left out is not put to it again.
	AskedRead int64 `json:"asked_read,omitempty"`
	// MergedInto names the Work the person had shown this one under before
	// there were things; read once to make them (adoptMerged).
	MergedInto string `json:"merged_into,omitempty"`
	// SoFar is the Work's story for its detail: each line the judge wrote
	// when it changed, with when, oldest first, the newest few kept.
	SoFar []ShownMoment `json:"so_far,omitempty"`
	// Steps is the Work's process for the person: one plain line each time a
	// Worker reported back and Brain or the judge answered it, written by the
	// progress judge in the same call (owner 12-09, Process in place), oldest
	// first, the newest shownStepsMax kept. Detail only.
	Steps []ShownStep `json:"steps,omitempty"`
}

// The kinds of a step: how a Worker's round ended. The client draws a glyph from
// the kind, so no word of the page is written in a language.
const (
	StepDelivered = "delivered"
	StepSentBack  = "sent_back"
	StepAsked     = "asked"
	StepAccepted  = "accepted"
	StepWaiting   = "waiting"
)

// ShownStep is one round of a Work: what the Worker came back with (Text), how it
// ended (Kind), and, for a round Brain sent back or asked about, the reason or
// the question (Note). Session is the Worker's Session when the round ended.
type ShownStep struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Text    string    `json:"text"`
	Note    string    `json:"note,omitempty"`
	Session string    `json:"session_id,omitempty"`
}

// shownStepVerdict is the step as the judge answers it; empty Kind or Text says
// nothing new happened since the last judgment.
type shownStepVerdict struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
	Note string `json:"note"`
}

func validStepKind(kind string) bool {
	switch kind {
	case StepDelivered, StepSentBack, StepAsked, StepAccepted, StepWaiting:
		return true
	}
	return false
}

// ShownMoment is one line the Work's row read, from At.
type ShownMoment struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// ShownAsked is one message the person typed to Brain about a Work.
type ShownAsked struct {
	Seq  int64     `json:"seq"`
	At   time.Time `json:"at"`
	Text string    `json:"text"`
	// Doubted says the last judgment called it unrelated; the next that agrees
	// takes it out.
	Doubted bool `json:"doubted,omitempty"`
}

func shownStatus(status WorkStatus) string {
	switch status {
	case WorkDone, WorkCancelled:
		return "done"
	case WorkWaiting:
		return "waiting"
	}
	return "active"
}

// Limits on what the judge writes, in characters: a row has one line for the
// title and two for the line.
const (
	// shownMinRunes is the least a title, line or next step says: fewer
	// characters are not a reading of the Work, whatever the language.
	shownMinRunes = 4
	shownTitleMax = 60
	// shownLineMax holds the 18 words the judge may write.
	shownLineMax    = 160
	shownNextMax    = 200
	shownProjectMax = 24
	// shownStateWidth bounds State, in latin letters: a CJK character is two.
	shownStateWidth = 16
	// shownAskMax bounds Ask: one row beside a name (the judge aims for 24).
	shownAskMax = 32
	// shownAskedMax bounds Asked (askedWords).
	shownAskedMax = 6
	// shownSoFarMax is how many past lines So far keeps.
	shownSoFarMax = 10
	// shownStepsMax is how many steps Steps keeps; shownStepMax bounds a step's
	// text and note (the judge aims for 24 characters, 40 for a note).
	shownStepsMax = 60
	shownStepMax  = 60
	// shownNoteMax bounds a step's note: a few words beside the round.
	shownNoteMax = 24
)

// shownFormat is what the judge writes for a Work now: raise it when what is
// shown needs something the judge did not write before, and every row is
// written once more. In 3 the person's words are held against the Work's own
// title and brief. lineFormat is the oldest whose line still reads right.
const (
	shownFormat = 3
	lineFormat  = 2
)

// stateWord is the judge's few words, or none when they are not a few: a row's
// end is never cut off mid-word.
func stateWord(value string) string {
	value = strings.TrimRight(strings.Join(strings.Fields(value), " "), "。.…")
	width := 0
	for _, r := range value {
		width++
		if r >= 0x1100 {
			width++
		}
	}
	if width > shownStateWidth {
		return ""
	}
	return value
}

// cjkText says whether text carries Han, kana or Hangul.
func cjkText(text string) bool {
	for _, r := range text {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return true
		}
	}
	return false
}

// stepNote is the note a round shows: the judge's few words, only when they are
// in the language the round's own text is in. A Chinese round never shows an
// English note (the Worker's text copied over): no note is better than that.
func stepNote(text, note string) string {
	note = clipShown(note, shownNoteMax)
	if note == "" || (cjkText(text) && !cjkText(note)) {
		return ""
	}
	return note
}

func cloneWorkShown(s *WorkShown) *WorkShown {
	if s == nil {
		return nil
	}
	out := *s
	out.ByPerson = append([]string(nil), s.ByPerson...)
	out.Asked = append([]ShownAsked(nil), s.Asked...)
	out.SoFar = append([]ShownMoment(nil), s.SoFar...)
	out.Steps = append([]ShownStep(nil), s.Steps...)
	return &out
}

// view is the shown text as lists read it, or nil when there is none. Asked
// and So far belong to the detail only (detailView).
func (s *WorkShown) view() *WorkShown {
	if s == nil || (s.Title == "" && s.Line == "" && s.Project == "" && s.Ask == "") {
		return nil
	}
	out := cloneWorkShown(s)
	out.Asked, out.AskedRead, out.SoFar, out.Steps, out.Format, out.MergedInto = nil, 0, nil, nil, 0, ""
	return out
}

// detailView is the shown text whole, for one Work's detail.
func (s *WorkShown) detailView() *WorkShown {
	if s == nil {
		return nil
	}
	out := cloneWorkShown(s)
	out.Asked, out.AskedRead = slices.Clone(s.words()), 0
	// Notes written before the language rule stay unseen rather than shown in another language.
	for i := range out.Steps {
		out.Steps[i].Note = stepNote(out.Steps[i].Text, out.Steps[i].Note)
	}
	return out
}

func (s *WorkShown) setByPerson(field string) bool {
	for _, f := range s.ByPerson {
		if f == field {
			return true
		}
	}
	return false
}

// shownVerdict is the judge's answer about how the Work reads.
type shownVerdict struct {
	Title string
	Line  string
	State string
	// Same: the line and word already shown still hold, so they are kept
	// (stillHolds).
	Same    bool
	Next    string
	Project string
	// Ask is the short question, AskOf the question the judge read (empty: it asks nothing).
	Ask   string
	AskOf string
	// Asked is the person's messages the judge says are about the Work,
	// Unrelated those it chose before and now says are not; ReadTo is the row
	// up to which it has read them (AskedRead).
	Asked, Unrelated []personMessage
	ReadTo           int64
	// Misread: what was shown so far is about something else, and none of it stays.
	Misread bool
	// Step is the round the judge says ended since its last judgment; Session is
	// the Worker's Session then.
	Step    shownStepVerdict
	Session string
}

// stillHolds says a judge may keep the line shown: one with all a row's line
// has now, written while the Work stood as it does now.
func stillHolds(shown *WorkShown, status string) bool {
	return shown != nil && shown.Line != "" && shown.State != "" && shown.Format >= lineFormat && shown.Status == status
}

// applyShownVerdict folds the judge's answer into what is shown. An empty
// answer keeps the last good text (a judge that could not say leaves the row
// as it was), and a field the person set is kept. changed says whether what
// a person sees moved.
func applyShownVerdict(prior *WorkShown, verdict shownVerdict, now time.Time) (WorkShown, bool) {
	next := WorkShown{}
	if prior != nil {
		next = *cloneWorkShown(prior)
	}
	changed := false
	if verdict.Misread {
		// What the person set is theirs, and right.
		title, project := next.Title, next.Project
		next.Title, next.Line, next.State, next.Next, next.Project, next.SoFar, next.Steps = "", "", "", "", "", nil, nil
		if next.setByPerson("title") {
			next.Title = title
		}
		if next.setByPerson("project") {
			next.Project = project
		}
		verdict.Same, changed = false, true
	}
	words := askedWords(prior.words(), verdict)
	asked := !slices.Equal(words, next.Asked)
	next.Asked, next.AskedRead = words, max(next.AskedRead, verdict.ReadTo)
	set := func(field string, dst *string, value string, max int) {
		value = clipShown(value, max)
		// A word or two is not a reading ("矫正", 11-19 22:00): the last good text stays.
		if field != "project" && utf8.RuneCountInString(value) < shownMinRunes {
			value = ""
		}
		if value == "" || next.setByPerson(field) || *dst == value {
			return
		}
		*dst = value
		if field != "next" {
			changed = true
		}
	}
	set("title", &next.Title, verdict.Title, shownTitleMax)
	line := next.Line
	if !verdict.Same {
		set("line", &next.Line, verdict.Line, shownLineMax)
	}
	if next.Line != line {
		next.SoFar = append(next.SoFar, ShownMoment{At: now, Text: next.Line})
		if len(next.SoFar) > shownSoFarMax {
			next.SoFar = append([]ShownMoment(nil), next.SoFar[len(next.SoFar)-shownSoFarMax:]...)
		}
	}
	stepped := false
	if kind, text := strings.TrimSpace(verdict.Step.Kind), clipShown(verdict.Step.Text, shownStepMax); validStepKind(kind) && utf8.RuneCountInString(text) >= shownMinRunes {
		last := ShownStep{}
		if n := len(next.Steps); n > 0 {
			last = next.Steps[n-1]
		}
		// The same round said twice (a judgment with nothing new) adds nothing.
		if last.Text != text || last.Kind != kind {
			next.Steps = append(next.Steps, ShownStep{At: now, Kind: kind, Text: text, Note: stepNote(text, verdict.Step.Note), Session: strings.TrimSpace(verdict.Session)})
			if len(next.Steps) > shownStepsMax {
				next.Steps = append([]ShownStep(nil), next.Steps[len(next.Steps)-shownStepsMax:]...)
			}
			stepped = true
		}
	}
	if state := stateWord(verdict.State); state != next.State && !verdict.Same {
		// Never the word of an earlier moment: one that says nothing leaves none.
		next.State, changed = state, true
	}
	next.Format = shownFormat
	set("next", &next.Next, verdict.Next, shownNextMax)
	set("project", &next.Project, verdict.Project, shownProjectMax)
	// The ask follows the question it was written for: none asked, none kept; a judge with no word keeps the last
	// for the same question only.
	ask := clipShown(verdict.Ask, shownAskMax)
	switch {
	case verdict.AskOf == "":
		if next.Ask != "" || next.AskOf != "" {
			next.Ask, next.AskOf, changed = "", "", true
		}
	case utf8.RuneCountInString(ask) >= shownMinRunes && (ask != next.Ask || verdict.AskOf != next.AskOf):
		next.Ask, next.AskOf, changed = ask, verdict.AskOf, true
	case verdict.AskOf != next.AskOf:
		next.Ask, next.AskOf, changed = "", "", changed || next.Ask != ""
	}
	next.JudgedAt = now
	if changed {
		next.ChangedAt = now
	}
	return next, changed || asked || stepped
}

// askedWords are the messages held and the ones the judge picked now, without
// those it says are unrelated, oldest first: the first ones, which name the
// Work, and the newest when there are too many. A message held stays until two
// judgments in a row call it unrelated, or one that starts the Work over: a Work
// is judged many times, and one slip in each wore the right ones away.
func askedWords(held []ShownAsked, verdict shownVerdict) []ShownAsked {
	var words []ShownAsked
	add := func(word ShownAsked) {
		same := func(other ShownAsked) bool { return other.Seq == word.Seq }
		unrelated := slices.ContainsFunc(verdict.Unrelated, func(message personMessage) bool { return message.Seq == word.Seq })
		out := unrelated && (word.Doubted || verdict.Misread)
		word.Doubted = unrelated
		if word.Seq != 0 && !out && !slices.ContainsFunc(words, same) {
			words = append(words, word)
		}
	}
	for _, word := range held {
		add(word)
	}
	for _, message := range verdict.Asked {
		add(ShownAsked{Seq: message.Seq, At: message.At, Text: message.Text})
	}
	sort.SliceStable(words, func(i, j int) bool { return words[i].Seq < words[j].Seq })
	if over := len(words) - shownAskedMax; over > 0 {
		words = slices.Delete(words, shownAskedMax/2, shownAskedMax/2+over)
	}
	return words
}

// words are the person's words on the Work, once they were held against its
// own title and brief: before that (shownFormat 3) they may be on anything.
func (s *WorkShown) words() []ShownAsked {
	if s == nil || s.Format < shownFormat {
		return nil
	}
	return s.Asked
}

// clipShown makes one line of at most max characters.
func clipShown(value string, max int) string {
	value = strings.Join(strings.Fields(value), " ")
	if utf8.RuneCountInString(value) <= max {
		return value
	}
	runes := []rune(value)
	return strings.TrimSpace(string(runes[:max-1])) + "…"
}

// ShownField is a field of WorkShown the person may set.
type ShownField string

const (
	ShownTitle   ShownField = "title"
	ShownProject ShownField = "project"
	// ShownKind is one of WorkKinds.
	ShownKind ShownField = "kind"
	// ShownWith puts the Work in the same thing as another; the value is that
	// Work's id, empty to show it on its own (things.go).
	ShownWith ShownField = "with"
	// ShownThingName names the thing the Work is in.
	ShownThingName ShownField = "thing_name"
)

var ErrShownField = errors.New("unknown shown field")

// SetWorkShown records the person's own title or project for a Work. Their
// value sticks: the judge never writes that field again. An empty value hands
// the field back to the judge, which fills it at its next judgment.
func (s *Store) SetWorkShown(workID string, field ShownField, value string, now time.Time) (WorkShown, error) {
	max := 0
	switch field {
	case ShownTitle:
		max = shownTitleMax
	case ShownProject:
		max = shownProjectMax
	case ShownKind:
		value = strings.ToLower(strings.TrimSpace(value))
		if value != "" && !slices.Contains(WorkKinds, value) {
			return WorkShown{}, fmt.Errorf("%w: kind %q", ErrShownField, value)
		}
		max = shownProjectMax
	default:
		return WorkShown{}, fmt.Errorf("%w: %q", ErrShownField, field)
	}
	value = clipShown(value, max)
	var out WorkShown
	err := s.updateWorkProgressLocked(workID, func(item *Work) (*WorkEvent, bool) {
		shown := WorkShown{}
		if item.Shown != nil {
			shown = *cloneWorkShown(item.Shown)
		}
		kept := shown.ByPerson[:0]
		for _, f := range shown.ByPerson {
			if f != string(field) {
				kept = append(kept, f)
			}
		}
		shown.ByPerson = kept
		if value != "" {
			shown.ByPerson = append(shown.ByPerson, string(field))
			sort.Strings(shown.ByPerson)
			switch field {
			case ShownTitle:
				shown.Title = value
			case ShownKind:
				shown.Kind = value
			default:
				shown.Project = value
			}
			shown.ChangedAt = now
		} else if field == ShownKind {
			// Handed back: the kind judge names it again.
			shown.Kind = ""
		}
		item.Shown = &shown
		out = *cloneWorkShown(&shown)
		return nil, true
	})
	if err == nil && field == ShownTitle {
		err = s.nameOnlyWork(workID, value)
	}
	return out, err
}

// projectsInUse lists the projects open Work is shown under, most used first,
// so the judge keeps one name per project.
func projectsInUse(items []Work, except string) []string {
	count := map[string]int{}
	for _, item := range items {
		if item.ID == except || item.Shown == nil || item.Shown.Project == "" {
			continue
		}
		if item.Status == WorkDone || item.Status == WorkCancelled {
			continue
		}
		count[item.Shown.Project]++
	}
	names := make([]string, 0, len(count))
	for name := range count {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if count[names[i]] != count[names[j]] {
			return count[names[i]] > count[names[j]]
		}
		return names[i] < names[j]
	})
	if len(names) > 12 {
		names = names[:12]
	}
	return names
}

// applyWorkShown folds the judge's answer about how the Work reads into the
// Work, and tells the clients when what a person sees changed. A done Work
// keeps its last text.
func (s *Store) applyWorkShown(workID string, verdict shownVerdict, now time.Time) error {
	return s.updateWorkProgressLocked(workID, func(item *Work) (*WorkEvent, bool) {
		if item.Status == WorkCancelled {
			return nil, false
		}
		verdict.Same = verdict.Same && stillHolds(item.Shown, shownStatus(item.Status))
		next, changed := applyShownVerdict(item.Shown, verdict, now)
		next.Status = shownStatus(item.Status)
		item.Shown = &next
		return nil, changed
	})
}

// personMessage is one message the person typed to Brain.
type personMessage struct {
	Seq  int64
	At   time.Time
	Text string
	// Chosen: the judge picked it for the Work before, by its title and brief.
	Chosen bool
	// On is what is on record of the Work it is about, in words for the judge;
	// Before is what Brain had said last when they wrote it.
	On, Before string
}

// Which of the person's messages the judge reads for a Work: those from a
// while before it began (the ask that started it), each one since, once, and
// the ones it chose before. A message stays among them for askedSettle, as
// Brain may not have acted on it yet.
const (
	personLookBack   = 3 * time.Hour
	personBeforeMax  = 8
	personAfterMax   = 24
	personOnMax      = 8
	personMessageMax = 300
	personBeforeText = 160
	personScanRows   = 600
	askedSettle      = 30 * time.Minute
)

// personMessagesFor reads the person's messages for a Work from Brain's chat
// timeline, oldest first, and the row up to which they are settled. Messages a
// computer, Watch or a tool wrote into the chat are not the person's and are
// left out.
func (s *Store) personMessagesFor(item Work, now time.Time) ([]personMessage, int64) {
	if s == nil || s.db == nil {
		return nil, 0
	}
	var out []personMessage
	readTo := int64(0)
	onWork := s.recordedWork(item)
	if item.Shown != nil {
		if item.Shown.Format >= shownFormat {
			readTo = item.Shown.AskedRead
		}
		for _, word := range item.Shown.Asked {
			if item.Shown.Format < shownFormat && s.notThePersons(word.Seq) {
				continue
			}
			on, _ := onWork(word.Text)
			out = append(out, personMessage{Seq: word.Seq, At: word.At, Text: word.Text, On: on, Chosen: item.Shown.Format >= shownFormat})
		}
	}
	from, start := item.CreatedAt.Add(-personLookBack), item.CreatedAt.Add(10*time.Minute)
	before, after, on, settled := 0, 0, 0, readTo
	s.eachPersonMessage(readTo, now, func(message personMessage) bool {
		if message.At.Before(from) {
			return false
		}
		if !message.At.After(now.Add(-askedSettle)) {
			settled = max(settled, message.Seq)
		}
		if slices.ContainsFunc(out, func(kept personMessage) bool { return kept.Seq == message.Seq }) {
			return true
		}
		this := false
		message.On, this = onWork(message.Text)
		switch {
		case this && on < personOnMax:
			on++
		case !message.At.After(start) && before < personBeforeMax:
			before++
		case message.At.After(start) && after < personAfterMax:
			after++
		default:
			return true
		}
		out = append(out, message)
		return true
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	last := ""
	for index := range out {
		// An answer names its question, and one reply is quoted once.
		if out[index].On == "" {
			if said := s.brainSaidBefore(out[index].Seq); said != last {
				out[index].Before, last = said, said
			}
		}
	}
	return out, settled
}

// eachPersonMessage reads the person's messages after a row, newest first,
// until read returns false.
func (s *Store) eachPersonMessage(after int64, now time.Time, read func(personMessage) bool) {
	rows, err := s.db.Query(`SELECT seq, body FROM timeline WHERE seq > ? AND json_extract(body, '$.role') = 'user' ORDER BY seq DESC LIMIT ?`, after, personScanRows)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var seq int64
		var body string
		if rows.Scan(&seq, &body) != nil {
			continue
		}
		message, ok := personMessageOf([]byte(body))
		if message.Seq = seq; ok && !message.At.After(now) && !read(message) {
			return
		}
	}
}

// notThePersons says a row taken for a message of the person's is none.
func (s *Store) notThePersons(seq int64) bool {
	var body string
	if err := s.db.QueryRow(`SELECT body FROM timeline WHERE seq = ?`, seq).Scan(&body); err != nil {
		return false
	}
	_, ok := personMessageOf([]byte(body))
	return !ok
}

// recordedWork reads what is on record of the Work a message is about: it
// answers an ask Brain put on a Work, or was sent on this Work's page. It is
// told to the judge, which decides.
func (s *Store) recordedWork(item Work) func(text string) (words string, this bool) {
	type head struct{ text, work string }
	var heads []head
	if s.asks != nil {
		for _, ask := range s.asks.All() {
			if ask.WorkID != "" {
				heads = append(heads, head{strings.TrimSpace(answerHead(ask)), ask.WorkID})
			}
		}
	}
	return func(text string) (string, bool) {
		if strings.Contains(text, item.ID) {
			return "sent on this Work", true
		}
		if other, err := s.Work(workRepliedOn(text)); err == nil {
			return "sent on another Work, " + strconv.Quote(judgeClip(other.Title, 80)), false
		}
		for _, head := range heads {
			if !strings.HasPrefix(text, judgeClip(head.text, personMessageMax)) {
				continue
			}
			if head.work == item.ID {
				return "answers what Brain asked about this Work", true
			}
			if other, err := s.Work(head.work); err == nil {
				return "answers what Brain asked about another Work, " + strconv.Quote(judgeClip(other.Title, 80)), false
			}
		}
		return "", false
	}
}

// brainSaidBefore is the start of the last thing Brain said in Chat before a
// timeline row.
func (s *Store) brainSaidBefore(seq int64) string {
	var said string
	err := s.db.QueryRow(`SELECT json_extract(body, '$.body') FROM timeline WHERE seq < ? AND json_extract(body, '$.role') = 'assistant' AND json_extract(body, '$.kind') = ? ORDER BY seq DESC LIMIT 1`, seq, timelineKindAssistantMessage).Scan(&said)
	if err != nil {
		return ""
	}
	return judgeClip(strings.Join(strings.Fields(said), " "), personBeforeText)
}

// personRecent reads the person's newest messages to Brain, whatever Work
// they are about: the language they write in is theirs, not a Work's, and a
// Work started by Brain (a review, a Trigger) may have none of its own near it.
func (s *Store) personRecent(n int, now time.Time) []personMessage {
	if s == nil || s.db == nil {
		return nil
	}
	var out []personMessage
	s.eachPersonMessage(0, now, func(message personMessage) bool {
		out = append(out, message)
		return len(out) < n
	})
	return out
}

// personLanguageRecent is how many of the person's newest messages set the
// language the judge writes in.
const personLanguageRecent = 30

var personMarkup = lazyre.New(`(?s)<mewla_attachments>.*?</mewla_attachments>`)

func personMessageOf(body []byte) (personMessage, bool) {
	var row struct {
		Role      string `json:"role"`
		Kind      string `json:"kind"`
		Body      string `json:"body"`
		CreatedAt string `json:"created_at"`
		Origin    string `json:"origin"`
	}
	if json.Unmarshal(body, &row) != nil || row.Origin == TimelineOriginProvider {
		return personMessage{}, false
	}
	if row.Kind != "user_message" && !(row.Kind == "" && row.Role == "user") {
		return personMessage{}, false
	}
	text := strings.TrimSpace(personMarkup.ReplaceAllString(row.Body, ""))
	if text == "" || strings.HasPrefix(text, "<mewla_") || strings.HasPrefix(text, "Execute:") {
		return personMessage{}, false
	}
	at := conversationTime(row.CreatedAt)
	if at.IsZero() {
		return personMessage{}, false
	}
	return personMessage{At: at.UTC(), Text: judgeClip(text, personMessageMax)}, true
}

// buildShownContext is what the judge reads besides the Work to say how it
// reads: the person's messages around it and the projects in use.
func buildShownContext(item Work, messages []personMessage, projects []string, now time.Time, language string) string {
	var b strings.Builder
	b.WriteString(workStanding(item, now))
	b.WriteString("\n<<<PERSON\n## The person's own messages to Brain since around when this Work began (oldest first; most are about other Work, often all of them)\n")
	if len(messages) == 0 {
		b.WriteString("(none)\n")
	}
	for index, message := range messages {
		offset := message.At.Sub(item.CreatedAt)
		sign := "+"
		if offset < 0 {
			sign, offset = "-", -offset
		}
		var notes []string
		if message.Chosen {
			notes = append(notes, "chosen")
		}
		if message.On != "" {
			notes = append(notes, message.On)
		}
		note := ""
		if len(notes) > 0 {
			note = " (" + strings.Join(notes, "; ") + ")"
		}
		fmt.Fprintf(&b, "[%d] %s%s%s: %s\n", index+1, sign, progressDuration(offset), note, message.Text)
		if message.Before != "" {
			fmt.Fprintf(&b, "    Brain had said: %s\n", message.Before)
		}
	}
	b.WriteString("\n## Projects already in use\n")
	if len(projects) == 0 {
		b.WriteString("(none yet)\n")
	} else {
		b.WriteString(strings.Join(projects, ", ") + "\n")
	}
	if item.Shown != nil && (item.Shown.Title != "" || item.Shown.Line != "") {
		fmt.Fprintf(&b, "\n## Shown so far (keep the title and project unless wrong; none of it says what the Work is about)\ntitle: %s\nproject: %s\n", item.Shown.Title, item.Shown.Project)
		// A line that may not be kept is not shown: the judge copies what it sees.
		if stillHolds(item.Shown, shownStatus(item.Status)) {
			fmt.Fprintf(&b, "line: %s\nword: %s\n", item.Shown.Line, item.Shown.State)
		}
		if n := len(item.Shown.Steps); n > 0 {
			b.WriteString("Steps written so far (newest last; do not write one of these again):\n")
			for _, step := range item.Shown.Steps[max(0, n-5):] {
				fmt.Fprintf(&b, "- %s: %s\n", step.Kind, step.Text)
			}
		}
		if len(item.Shown.ByPerson) > 0 {
			fmt.Fprintf(&b, "The person set: %s (kept as they wrote it).\n", strings.Join(item.Shown.ByPerson, ", "))
		}
	}
	b.WriteString("PERSON>>>\n")
	// Last, so it is the rule the judge reads nearest its answer: a brief, reports and notes in another
	// language pull the words toward theirs.
	if language != "" {
		fmt.Fprintf(&b, "\nThe person writes in %s: write title, line, word and next in %s.\n", language, language)
	} else {
		b.WriteString("\nWrite title, line, word and next in the language of the person's own messages above.\n")
	}
	return b.String()
}

// personLanguage names the language the person writes in when their script
// says it: most of their messages carry Han, kana or Hangul (a Chinese message
// is often half English words and ids, so it is counted by message, not by
// letter). Else "": the judge reads the messages for any other language.
func personLanguage(messages []personMessage) string {
	counts := map[string]int{}
	for _, message := range messages {
		var han, kana, hangul int
		for _, r := range message.Text {
			switch {
			case unicode.In(r, unicode.Hiragana, unicode.Katakana):
				kana++
			case unicode.Is(unicode.Hangul, r):
				hangul++
			case unicode.Is(unicode.Han, r):
				han++
			}
		}
		switch {
		case kana > 0:
			counts["Japanese"]++
		case hangul >= 2:
			counts["Korean"]++
		case han >= 2:
			counts["Chinese"]++
		}
	}
	for language, n := range counts {
		if n*2 > len(messages) {
			return language
		}
	}
	return ""
}

// workStanding tells the judge where Brain has put the Work for the person:
// whether anything runs on it, whether Brain asks the person anything (only a
// question does), and Brain's own notes, which are shorthand for Brain and
// never words for the person. And the person's local time, so a time in the
// line is one they read without converting.
func workStanding(item Work, now time.Time) string {
	var b strings.Builder
	b.WriteString("\n<<<STANDING\n## Where the Work stands\n")
	switch item.Status {
	case WorkDone, WorkCancelled:
		b.WriteString("Closed by Brain: nothing more runs on it.\n")
	case WorkWaiting:
		b.WriteString("Parked: nothing runs on it now; it waits for something before it goes on.\n")
	case WorkNeedsInput:
		b.WriteString("Brain is reviewing what its Worker sent.\n")
	case WorkRunning:
		b.WriteString("A Worker is on it.\n")
	default:
		b.WriteString("Not started yet: it starts when Brain sends it or its trigger fires.\n")
	}
	if question := strings.TrimSpace(item.Question); question != "" {
		fmt.Fprintf(&b, "Brain asks the person: %s\n", judgeClip(question, 600))
	} else {
		b.WriteString("Brain asks the person nothing.\n")
	}
	if item.Wake != nil {
		switch item.Wake.Kind {
		case WorkWakeSessionTerminal:
			b.WriteString("It goes on when its Worker's turn ends.\n")
		case WorkWakeCalendarResult:
			b.WriteString("It goes on when a scheduled run reports.\n")
		case WorkWakeNamed:
			b.WriteString("Brain named what it waits for (its note below).\n")
		}
	}
	if wait := strings.TrimSpace(item.WaitFor); wait != "" {
		fmt.Fprintf(&b, "Brain's own note on what it waits for (Brain's shorthand, never words for the person): %s\n", judgeClip(wait, 600))
	}
	if next := strings.TrimSpace(item.NextAction); next != "" {
		fmt.Fprintf(&b, "Brain's own note on its next step (Brain's shorthand, never words for the person): %s\n", judgeClip(next, 600))
	}
	local := now.In(time.Local)
	fmt.Fprintf(&b, "The person's local time now: %s (UTC%s)\n", local.Format("2006-01-02 15:04 Mon"), local.Format("-07:00"))
	b.WriteString("STANDING>>>\n")
	return b.String()
}

// sameProject reads a project name the judge wrote as one already in use when
// they differ only in case, spaces or punctuation, or one is the other with a
// word added ("0G" and "0G app"), so the person's chips do not split one
// project in two. Otherwise the judge's name stands.
func sameProject(name string, inUse []string) string {
	key := projectKey(name)
	if key == "" {
		return name
	}
	for _, used := range inUse {
		other := projectKey(used)
		if other == "" {
			continue
		}
		if key == other || (len(other) >= 2 && strings.HasPrefix(key, other)) || (len(key) >= 2 && strings.HasPrefix(other, key)) {
			return used
		}
	}
	return name
}

func projectKey(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
