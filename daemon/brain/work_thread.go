package brain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/google/uuid"
)

// A Work's page reads as one thread (owner 12-08, Work page design A): what
// the person asked, Brain's dispatch, each Worker's result and question, what
// Brain asked and the person answered, Brain's replies about the Work, and its
// state changes, in time order. Routine progress folds into one "updates"
// item. The daemon builds it from canonical records so the app never parses
// text: Work events, the Work's Worker records, the judge's person-language
// lines, and the Brain thread's rows that the Host turns handling this Work
// wrote.
const (
	WorkThreadPerson   = "person"
	WorkThreadDispatch = "dispatch"
	WorkThreadWorker   = "worker"
	WorkThreadQuestion = "question"
	WorkThreadBrain    = "brain"
	WorkThreadSystem   = "system"
	WorkThreadUpdates  = "updates"

	// WorkThreadProgress is the state of Brain's words on where the Work
	// stands (asks.Progress): the page's Process lists them.
	WorkThreadProgress = "progress"

	// workThreadItemLimit bounds the items one detail carries: the newest,
	// with how many older ones were left out. Brain's words that Chat leaves
	// out come whatever their age.
	workThreadItemLimit = 120
	// workThreadTextLimit bounds one item's text; a longer one is clipped.
	workThreadTextLimit = 3000
)

// WorkThreadItem is one entry of a Work's thread.
type WorkThreadItem struct {
	// ID is stable across reads: the event or timeline row it comes from.
	ID   string    `json:"id"`
	Kind string    `json:"kind"`
	At   time.Time `json:"at"`
	// Text is the words shown: the person's message, the Worker's result in
	// full, Brain's reply, the question asked, the system line.
	Text    string `json:"text,omitempty"`
	Clipped bool   `json:"clipped,omitempty"`
	// Cut marks a Worker's report kept only as its one line: the Worker wrote
	// more, and the rest was not kept (see classifier.ProgressSummaryCut).
	Cut bool `json:"cut,omitempty"`
	// SessionID, Name and ExecutorID name the Worker of a dispatch or result.
	SessionID  string `json:"session_id,omitempty"`
	Name       string `json:"name,omitempty"`
	ExecutorID string `json:"executor_id,omitempty"`
	// State is a Worker result's (done, failed, needs_input, uncertain) or a
	// system line's (stopped, closed, cancelled, reopened, snoozed). Brain's
	// words that Chat leaves out are WorkThreadProgress.
	State string `json:"state,omitempty"`
	// Choices are what a question offered, when recorded; Answer is the
	// person's reply to it.
	Choices []string `json:"choices,omitempty"`
	Answer  string   `json:"answer,omitempty"`
	// Lines are an updates item's routine lines, oldest first.
	Lines []ShownMoment `json:"lines,omitempty"`
	// Files are the keys of the deliverables this item named.
	Files []string `json:"files,omitempty"`
}

// workThreadSources is what one Work's thread is built from, read under the
// Store lock.
type workThreadSources struct {
	work    Work
	ids     map[string]bool
	events  []WorkEvent
	workers []WorkWorkerRecord
	// brain is the Brain thread's rows about this Work, oldest first.
	brain []TimelineItem
	// soFar are the judge's lines for this Work and the Works merged into it.
	soFar []ShownMoment
	asked []ShownAsked
}

// workThreadSourcesOf reads one Work's thread sources.
func (s *Store) workThreadSourcesOf(workID string) (workThreadSources, error) {
	records, err := s.workWorkerRecords()
	if err != nil {
		return workThreadSources{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database, err := s.workImageLocked(strings.TrimSpace(workID))
	if err != nil {
		return workThreadSources{}, err
	}
	index := workIndex(database.BrainWork, strings.TrimSpace(workID))
	if index < 0 {
		return workThreadSources{}, ErrWorkNotFound
	}
	item := database.BrainWork[index]
	src := workThreadSources{work: cloneWork(item), ids: map[string]bool{item.ID: true}}
	for _, other := range database.BrainWork {
		if src.ids[other.ID] && other.Shown != nil {
			src.soFar = append(src.soFar, other.Shown.SoFar...)
			src.asked = append(src.asked, other.askedWords(s.nowUTC())...)
		}
	}
	for _, event := range database.BrainWorkEvents {
		if src.ids[event.WorkID] {
			src.events = append(src.events, cloneWorkEvent(event))
		}
	}
	for _, record := range records {
		if src.ids[record.WorkID] {
			src.workers = append(src.workers, record)
		}
	}
	sort.SliceStable(src.workers, func(i, j int) bool { return src.workers[i].JoinedAt.Before(src.workers[j].JoinedAt) })
	if err := s.loadTimelineCacheLocked(); err != nil {
		return workThreadSources{}, err
	}
	src.brain = brainRowsAboutWork(s.timelineCache.items, s.hostTurnsLocked().list, item, src.ids)
	return src, nil
}

// hostWindow is one Host turn: when Brain took an input and when its reply
// ended.
type hostWindow struct {
	workID     string
	start, end time.Time
}

func (w hostWindow) holds(at time.Time) bool {
	return !at.Before(w.start) && !at.After(w.end)
}

var mewlaWorkLink = regexp.MustCompile(`mewla://brain/work/([0-9A-Za-z:_.-]+)`)

// linksWork says a Work link's id names the Work: its whole id, or the short
// form Brain also writes (12-10: "mewla://brain/work/0467588c"), at least
// eight characters of its start.
func linksWork(linkID, workID string) bool {
	return linkID == workID || (len(linkID) >= 8 && strings.HasPrefix(workID, linkID))
}

// brainRowsAboutWork is the Brain thread's replies about a Work, each cut to
// what counts for it (replyFor), by structure only:
//   - written in a Host turn that handled one of its events (the turn record
//     names the Work; its accepted..settled window holds the rows, the
//     settled time being the reply's own);
//   - written in the Host turn during which the Work was created, after it;
//   - linking it (mewla://brain/work/<id>);
//   - or asking for it (```mewla-ask work=<id>).
//
// A reply to the person's chat message is not matched by being next: Brain
// answers queued messages in its own order (12-08: the row after a reply from
// the page answered an earlier question about another Work).
func brainRowsAboutWork(rows []TimelineItem, turns []hostTurn, item Work, ids map[string]bool) []TimelineItem {
	thread := strings.TrimSpace(item.SourceThreadID)
	var windows []hostWindow
	for _, turn := range turns {
		// Only a settled turn is bounded: one that never settled (its outcome
		// unknown) would hold every reply after it.
		if turn.end.IsZero() {
			continue
		}
		windows = append(windows, hostWindow{workID: turn.workID, start: turn.start, end: turn.end})
	}
	var out []TimelineItem
	for _, row := range rows {
		if row.Kind != timelineKindAssistantMessage || (thread != "" && strings.TrimSpace(row.ThreadID) != thread) {
			continue
		}
		if row.CreatedAt.Before(item.CreatedAt) || strings.TrimSpace(row.Body) == "" {
			continue
		}
		tied := false
		for _, window := range windows {
			if window.holds(row.CreatedAt) && (ids[window.workID] || window.holds(item.CreatedAt)) {
				tied = true
				break
			}
		}
		if text, about := replyFor(row.Body, ids, tied, nil); about {
			row.Body = text
			out = append(out, row)
		}
	}
	return out
}

// workResultKinds are the Work events that carry a Worker's own report.
func workResultState(kind string) string {
	switch kind {
	case "session.done":
		return "done"
	case "session.failed":
		return "failed"
	case "session.needs_input":
		return "needs_input"
	case "session.uncertain":
		return "uncertain"
	}
	return ""
}

// delegatedPlaceholder is a lifecycle event's own text, written when the
// Worker had not reported: never shown as the Worker's words.
func delegatedPlaceholder(summary string) bool { return classifier.PersonWords(summary) == "" }

// stalledReason is a stalled Worker's reason, without the terminal output the
// runtime appends after it; "" when it only stopped, which the row's state says.
func stalledReason(summary string) string {
	if at := strings.Index(summary, " Last output:"); at >= 0 {
		summary = summary[:at]
	}
	return classifier.PersonWords(summary)
}

func clipThreadText(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= workThreadTextLimit {
		return text, false
	}
	runes := []rune(text)
	return strings.TrimSpace(string(runes[:workThreadTextLimit])) + "…", true
}

// workEventText is a Worker event's words: its full result when recorded,
// else its summary.
func workEventText(event WorkEvent) string {
	if result := strings.TrimSpace(event.Result); result != "" {
		return result
	}
	return strings.TrimSpace(event.Summary)
}

func eventSessionID(event WorkEvent) string {
	if id := strings.TrimPrefix(strings.TrimSpace(event.PayloadRef), "session:"); id != strings.TrimSpace(event.PayloadRef) && id != "" {
		return id
	}
	return ""
}

// replyDetails is what a user.replied event records of the question it
// answered.
type replyDetails struct {
	Question    string   `json:"question"`
	Choices     []string `json:"choices"`
	Recommended string   `json:"recommended"`
}

// buildWorkThread lays a Work's sources out as its thread, oldest first, and
// says how many older items were left out. mention records, per item, the
// texts that may name deliverables, and whether they are Brain's words to the
// person (a Worker's report and a scheduled run's result are not).
func buildWorkThread(src workThreadSources, mention func(itemID string, at time.Time, text, details, sessionID string, fromBrain bool)) ([]WorkThreadItem, int) {
	workers := map[string]WorkWorkerRecord{}
	for _, record := range src.workers {
		workers[record.SessionID] = record
	}
	var items []WorkThreadItem
	add := func(item WorkThreadItem) {
		item.Text, item.Clipped = clipThreadText(item.Text)
		items = append(items, item)
	}
	// Routine lines: the judge's, folded between the items that matter.
	type routine struct {
		at   time.Time
		text string
	}
	var routines []routine
	for _, line := range src.soFar {
		if text := strings.TrimSpace(line.Text); text != "" {
			routines = append(routines, routine{at: line.At, text: text})
		}
	}

	brief := strings.TrimSpace(PersonBrief(src.work.Objective))
	first := WorkThreadItem{ID: "work:" + src.work.ID, Kind: WorkThreadDispatch, At: src.work.CreatedAt, Text: brief}
	opened := false
	for _, record := range src.workers {
		item := WorkThreadItem{ID: "join:" + record.WorkID + ":" + record.SessionID, Kind: WorkThreadDispatch, At: record.JoinedAt,
			SessionID: record.SessionID, Name: record.Name, ExecutorID: record.ExecutorID}
		if !opened && record.WorkID == src.work.ID && record.JoinedAt.Sub(src.work.CreatedAt) < 2*time.Minute {
			// The Work's first Worker carries its brief: one dispatch, not two.
			item.Text, opened = brief, true
		}
		add(item)
	}
	if !opened {
		add(first)
	}

	for _, message := range src.asked {
		text := strings.TrimSpace(message.Text)
		if text == "" || strings.HasPrefix(text, "Re: ") {
			// A reply from the Work's page is its user.replied event.
			continue
		}
		add(WorkThreadItem{ID: "asked:" + message.At.UTC().Format(time.RFC3339Nano), Kind: WorkThreadPerson, At: message.At, Text: text})
	}

	for _, event := range src.events {
		sessionID := eventSessionID(event)
		record := workers[sessionID]
		switch {
		case workResultState(event.Kind) != "" && sessionID != "" && !delegatedPlaceholder(workEventText(event)) &&
			// The delivery copy of a report's ask: the report's own row is listed.
			!event.ReportCopy():
			item := WorkThreadItem{ID: event.ID, Kind: WorkThreadWorker, At: event.CreatedAt, Text: workEventText(event),
				SessionID: sessionID, Name: record.Name, ExecutorID: record.ExecutorID, State: workResultState(event.Kind),
				Cut: strings.TrimSpace(event.Result) == "" && classifier.ProgressSummaryCut(strings.TrimSpace(event.Summary))}
			mention(item.ID, item.At, item.Text, event.DetailsJSON, sessionID, false)
			add(item)
		case event.Kind == "session.stale" && sessionID != "":
			add(WorkThreadItem{ID: event.ID, Kind: WorkThreadSystem, At: event.CreatedAt, State: "stopped",
				SessionID: sessionID, Name: record.Name, Text: stalledReason(event.Summary)})
		case event.Kind == workerArtifactEventKind:
			text := workEventText(event)
			mention(event.ID, event.CreatedAt, text, event.DetailsJSON, sessionID, false)
			routines = append(routines, routine{at: event.CreatedAt, text: text})
		case event.Kind == "user.replied":
			var details replyDetails
			_ = json.Unmarshal([]byte(event.DetailsJSON), &details)
			answer := strings.TrimSpace(event.Summary)
			if question := strings.TrimSpace(details.Question); question != "" {
				add(WorkThreadItem{ID: event.ID, Kind: WorkThreadQuestion, At: event.CreatedAt, Text: question,
					Choices: details.Choices, Answer: answer})
				mention(event.ID, event.CreatedAt, question, "", "", true)
			} else if answer != "" {
				add(WorkThreadItem{ID: event.ID, Kind: WorkThreadPerson, At: event.CreatedAt, Text: answer})
			}
		case event.Kind == "user.snoozed":
			add(WorkThreadItem{ID: event.ID, Kind: WorkThreadSystem, At: event.CreatedAt, State: "snoozed"})
		case event.Kind == "brain.work_closed":
			state := "closed"
			if strings.Contains(event.DedupeKey, ":cancelled") {
				state = "cancelled"
			} else if strings.Contains(event.DedupeKey, ":done") {
				state = "done"
			}
			add(WorkThreadItem{ID: event.ID, Kind: WorkThreadSystem, At: event.CreatedAt, State: state})
		case event.Kind == "calendar.result" || event.Kind == "calendar.failure":
			state := "done"
			if event.Kind == "calendar.failure" {
				state = "failed"
			}
			text := workEventText(event)
			mention(event.ID, event.CreatedAt, text, event.DetailsJSON, "", false)
			add(WorkThreadItem{ID: event.ID, Kind: WorkThreadWorker, At: event.CreatedAt, Text: text, State: state, Name: "Calendar"})
		}
	}

	for _, row := range src.brain {
		// The page draws no cards: what Brain asks reads as words.
		item := WorkThreadItem{ID: row.ID, Kind: WorkThreadBrain, At: row.CreatedAt, Text: asks.Readable(row.Body)}
		if row.Progress {
			item.State = WorkThreadProgress
		}
		mention(item.ID, item.At, row.Body, "", "", true)
		add(item)
	}

	sort.SliceStable(items, func(i, j int) bool { return items[i].At.Before(items[j].At) })
	// Fold the routine lines into one updates item in each gap between the
	// items that matter.
	sort.SliceStable(routines, func(i, j int) bool { return routines[i].at.Before(routines[j].at) })
	var out []WorkThreadItem
	next := 0
	flush := func(before time.Time, last bool) {
		var lines []ShownMoment
		for next < len(routines) && (last || routines[next].at.Before(before)) {
			lines = append(lines, ShownMoment{At: routines[next].at, Text: routines[next].text})
			next++
		}
		if len(lines) > 0 {
			out = append(out, WorkThreadItem{ID: "updates:" + lines[0].At.UTC().Format(time.RFC3339Nano), Kind: WorkThreadUpdates,
				At: lines[0].At, Lines: lines})
		}
	}
	for _, item := range items {
		flush(item.At, false)
		out = append(out, item)
	}
	flush(time.Time{}, true)
	earlier := 0
	if len(out) > workThreadItemLimit {
		// Brain's words that Chat leaves to this page are always on it.
		cut := len(out) - workThreadItemLimit
		var kept []WorkThreadItem
		for _, item := range out[:cut] {
			if item.State == WorkThreadProgress {
				kept = append(kept, item)
			}
		}
		earlier = cut - len(kept)
		out = append(kept, out[cut:]...)
	}
	return out, earlier
}

// workerArtifactEventKind is a Worker's report of something it produced
// (`mewla worker progress --event-kind artifact`), kept per report.
const workerArtifactEventKind = "worker.artifact"

// factResult is a fact's report in full, kept only when the event's summary
// cut it.
func factResult(fact watcher.TurnFact, summary string) string {
	result := strings.TrimSpace(fact.Result)
	if result == "" || result == strings.TrimSpace(summary) {
		return ""
	}
	return result
}

// appendWorkerArtifactLocked records one artifact report on its Work, once
// per report (a retry of the same words and details is the same event).
func appendWorkerArtifactLocked(database *presentationDatabase, workIndex int, sessionID, turnID string, fact watcher.TurnFact, now time.Time) (WorkEvent, bool, error) {
	digest := sha256.Sum256([]byte(fact.Summary + "\x00" + fact.Result + "\x00" + fact.DetailsJSON))
	workID := database.BrainWork[workIndex].ID
	dedupeKey := "artifact:" + sessionID + ":" + turnID + ":" + hex.EncodeToString(digest[:8])
	for _, current := range database.BrainWorkEvents {
		if current.WorkID == workID && current.DedupeKey == dedupeKey {
			return current, false, nil
		}
	}
	summary := strings.TrimSpace(fact.Summary)
	if summary == "" {
		summary = "Artifact"
	}
	event, err := appendWorkEventLocked(database, workIndex, WorkEvent{
		ID: uuid.NewString(), WorkID: workID, Kind: workerArtifactEventKind, DedupeKey: dedupeKey,
		PayloadRef: "session:" + sessionID, SourceName: sessionID, Summary: summary, Result: factResult(fact, summary),
		Phase: fact.Phase, EventKind: fact.EventKind, DetailsJSON: fact.DetailsJSON, Actionable: false, CreatedAt: now,
	}, false)
	return event, err == nil, err
}
