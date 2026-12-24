package brain

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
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
	// Asked is the person's own messages that asked for this Work or added
	// to it, oldest first, as the judge picked them from Brain's thread.
	Asked []ShownAsked `json:"asked,omitempty"`
	// MergedInto names the Work the person merged this one into: its row is
	// shown under that Work. Presentation only: the lifecycle is untouched.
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
	// shownAskedMax bounds Asked; the first asks are kept, as they name the Work.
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

// shownFormat is what the judge writes for a row now. Raise it when rows need
// something the judge did not write before.
const shownFormat = 2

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
	if s == nil || (s.Title == "" && s.Line == "" && s.Project == "" && s.MergedInto == "" && s.Ask == "") {
		return nil
	}
	out := cloneWorkShown(s)
	out.Asked, out.SoFar, out.Steps, out.Format = nil, nil, nil, 0
	return out
}

// detailView is the shown text whole, for one Work's detail.
func (s *WorkShown) detailView() *WorkShown {
	if s == nil {
		return nil
	}
	out := cloneWorkShown(s)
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
	// Asked is the person's messages the judge says asked for the Work.
	Asked []personMessage
	// Step is the round the judge says ended since its last judgment; Session is
	// the Worker's Session then.
	Step    shownStepVerdict
	Session string
}

// stillHolds says a judge may keep the line shown: one written in the present
// format while the Work stood as it does now.
func stillHolds(shown *WorkShown, status string) bool {
	return shown != nil && shown.Line != "" && shown.State != "" && shown.Format == shownFormat && shown.Status == status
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
	changed, asked := false, false
	for _, message := range verdict.Asked {
		if message.Seq == 0 || len(next.Asked) == shownAskedMax || hasAsked(next.Asked, message.Seq) {
			continue
		}
		next.Asked = append(next.Asked, ShownAsked{Seq: message.Seq, At: message.At, Text: message.Text})
		asked = true
	}
	if asked {
		sort.SliceStable(next.Asked, func(i, j int) bool { return next.Asked[i].Seq < next.Asked[j].Seq })
	}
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

func hasAsked(asked []ShownAsked, seq int64) bool {
	for _, message := range asked {
		if message.Seq == seq {
			return true
		}
	}
	return false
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
	// ShownMergedInto shows the Work under another one; the value is that
	// Work's id, empty to show it on its own again.
	ShownMergedInto ShownField = "merged_into"
)

// ErrShownMerge is a merge the list cannot show: into itself, into a Work
// that is itself merged, or a Work others are merged into.
var ErrShownMerge = errors.New("cannot merge")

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
	case ShownMergedInto:
		return s.mergeWorkShown(workID, strings.TrimSpace(value))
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
	return out, err
}

// mergeWorkShown shows workID under into, or on its own again when into is
// empty. One level only: a Work merged into another takes no merges itself.
func (s *Store) mergeWorkShown(workID, into string) (WorkShown, error) {
	if into != "" {
		items, err := s.ListWork()
		if err != nil {
			return WorkShown{}, err
		}
		target, found := Work{}, false
		for _, item := range items {
			if item.ID == into {
				target, found = item, true
			}
			if into != workID && item.Shown != nil && item.Shown.MergedInto == workID {
				return WorkShown{}, fmt.Errorf("%w: other Work is shown under this one", ErrShownMerge)
			}
		}
		switch {
		case into == workID:
			return WorkShown{}, fmt.Errorf("%w: a Work into itself", ErrShownMerge)
		case !found:
			return WorkShown{}, ErrWorkNotFound
		case target.Shown != nil && target.Shown.MergedInto != "":
			return WorkShown{}, fmt.Errorf("%w: that Work is itself merged into another", ErrShownMerge)
		}
	}
	var out WorkShown
	err := s.updateWorkProgressLocked(workID, func(item *Work) (*WorkEvent, bool) {
		shown := WorkShown{}
		if item.Shown != nil {
			shown = *cloneWorkShown(item.Shown)
		}
		shown.MergedInto = into
		item.Shown = &shown
		out = *cloneWorkShown(&shown)
		return nil, true
	})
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
}

// Which of the person's messages the judge reads for a Work: those from a
// while before it began (the ask that started it) and the newest since (a
// follow-up about it), clipped. They set the language of the title and line
// and the person's own words for the thing.
const (
	personLookBack   = 3 * time.Hour
	personBeforeMax  = 8
	personAfterMax   = 6
	personMessageMax = 300
	personScanRows   = 600
)

// personMessagesFor reads the person's messages around a Work from Brain's
// chat timeline. Messages a computer, Watch or a tool wrote into the chat are
// not the person's and are left out.
func (s *Store) personMessagesFor(item Work, now time.Time) []personMessage {
	if s == nil || s.db == nil {
		return nil
	}
	rows, err := s.db.Query(`SELECT seq, body FROM timeline WHERE json_extract(body, '$.role') = 'user' ORDER BY seq DESC LIMIT ?`, personScanRows)
	if err != nil {
		return nil
	}
	defer rows.Close()
	from := item.CreatedAt.Add(-personLookBack)
	start := item.CreatedAt.Add(10 * time.Minute)
	var before, after []personMessage
	for rows.Next() {
		var seq int64
		var body string
		if rows.Scan(&seq, &body) != nil {
			continue
		}
		message, ok := personMessageOf([]byte(body))
		message.Seq = seq
		if !ok || message.At.After(now) {
			continue
		}
		if message.At.Before(from) {
			break
		}
		if message.At.After(start) {
			if len(after) < personAfterMax {
				after = append(after, message)
			}
		} else if len(before) < personBeforeMax {
			before = append(before, message)
		}
	}
	out := make([]personMessage, 0, len(before)+len(after))
	for i := len(before) - 1; i >= 0; i-- {
		out = append(out, before[i])
	}
	for i := len(after) - 1; i >= 0; i-- {
		out = append(out, after[i])
	}
	return out
}

// personRecent reads the person's newest messages to Brain, whatever Work
// they are about: the language they write in is theirs, not a Work's, and a
// Work started by Brain (a review, a Trigger) may have none of its own near it.
func (s *Store) personRecent(n int, now time.Time) []personMessage {
	if s == nil || s.db == nil {
		return nil
	}
	rows, err := s.db.Query(`SELECT seq, body FROM timeline WHERE json_extract(body, '$.role') = 'user' ORDER BY seq DESC LIMIT ?`, personScanRows)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []personMessage
	for rows.Next() && len(out) < n {
		var seq int64
		var body string
		if rows.Scan(&seq, &body) != nil {
			continue
		}
		if message, ok := personMessageOf([]byte(body)); ok && !message.At.After(now) {
			message.Seq = seq
			out = append(out, message)
		}
	}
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
	}
	if json.Unmarshal(body, &row) != nil {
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
	b.WriteString("\n<<<PERSON\n## The person's own messages to Brain around this Work (oldest first; many are about other Work)\n")
	if len(messages) == 0 {
		b.WriteString("(none)\n")
	}
	for index, message := range messages {
		offset := message.At.Sub(item.CreatedAt)
		sign := "+"
		if offset < 0 {
			sign, offset = "-", -offset
		}
		fmt.Fprintf(&b, "[%d] %s%s: %s\n", index+1, sign, progressDuration(offset), message.Text)
	}
	b.WriteString("\n## Projects already in use\n")
	if len(projects) == 0 {
		b.WriteString("(none yet)\n")
	} else {
		b.WriteString(strings.Join(projects, ", ") + "\n")
	}
	if item.Shown != nil && (item.Shown.Title != "" || item.Shown.Line != "") {
		fmt.Fprintf(&b, "\n## Shown so far (keep the title and project unless wrong)\ntitle: %s\nproject: %s\n", item.Shown.Title, item.Shown.Project)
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
