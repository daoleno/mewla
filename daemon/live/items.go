package live

import (
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/brain"
)

// The live surfaces (the phone's live update, Dynamic Island, widgets) show
// what the app's header and tray show (soft-final SPEC §1.2): the requests
// that wait for the person, the Works and Sessions that run, and the queued
// and waiting Work, counted the same way. Items are the rows a surface draws.

// Item opens.
const (
	OpenWork    = "work"
	OpenSession = "session"
	OpenBrain   = "brain"
)

// Needs labels, the tray row's tag.
const (
	NeedsAnswer  = "answer"
	NeedsApprove = "approve"
)

// AgentBrain is Brain's mark: Brain itself, or a Work with several Workers or none.
const AgentBrain = "brain"

// maxItems is how many rows a state carries: what the tallest widget fits (a
// resizable tray, 12-03). Its text is clipped to fit a push (FCM data is at most
// 4 KB) with five rows in CJK: maxRowRunes for a title or what a row does,
// maxAskRunes for what a row asks.
const (
	maxItems    = 5
	maxRowRunes = 40
	maxAskRunes = 60
)

// StallAfter is how long a delegated Worker may go without a progress report
// before its row says since when it has been quiet. Time shows only then: a
// row that moves carries no clock (owner 2026-12-03).
const StallAfter = 20 * time.Minute

// Ring is a Work's judged progress as the app draws it (client
// core/work/judgedProgress.ts): moving or back with a value rounded to 5 and
// capped at 95, or the last stretch. Never a number for the person to read.
type Ring struct {
	Stage   string `json:"stage"`
	Percent int    `json:"percent,omitempty"`
}

// Item is one row of a live surface.
type Item struct {
	// Key is stable while the row is the same thing: "work:<id>",
	// "session:<id>", "ask:<id>" or "brain".
	Key string `json:"key"`
	// Open is what a tap opens (OpenWork, OpenSession, OpenBrain) and ID its id.
	Open  string `json:"open"`
	ID    string `json:"id,omitempty"`
	Title string `json:"title"`
	// Line is what it does, or, needing the person, what it asks.
	Line string `json:"line,omitempty"`
	// Agent is the Session's provider (claude, codex, opencode, …), AgentBrain,
	// or empty for a plain terminal.
	Agent string `json:"agent,omitempty"`
	// Needs is NeedsAnswer or NeedsApprove while it waits for the person.
	Needs string `json:"needs,omitempty"`
	Ring  *Ring  `json:"ring,omitempty"`
	// StartedAt (unix ms) is when a running row started; it orders the rows and never makes a new state.
	StartedAt int64 `json:"started_at,omitempty"`
	// QuietSince (unix ms) is set only on a running row whose delegated Worker
	// has reported nothing for StallAfter: its last report, else its start.
	// Becoming quiet, and moving again, are new states.
	QuietSince int64 `json:"quiet_since,omitempty"`

	since time.Time
	// brains is Brain's own question (a Work's, or Brain's prompt): first
	// among what waits for the person.
	brains bool
}

// Session is one visible Session as the server sees it (never Brain's own).
type Session struct {
	ID        string
	Title     string
	Provider  string
	Line      string
	Delegated bool
	Running   bool
	StartedAt time.Time
	// ProgressAt is the delegated Worker's last progress report; zero for none.
	ProgressAt time.Time
	// CheckBy is when the Worker said it would report next (its --lease);
	// until then a quiet Worker is not stalled.
	CheckBy time.Time
	// Asks is NeedsAnswer or NeedsApprove when the Session waits for the
	// person (server asksOwner: a delegated Worker's own report is Brain's).
	Asks string
	// Ask is what it asks; Requests how many requests it holds (its approvals, else one).
	Ask      string
	Requests int
	AskSince time.Time
}

// Input is everything the live state is projected from.
type Input struct {
	Snapshot brain.Snapshot
	Sessions []Session
	// HostAsk is the prompt Brain's own Session is blocked on, "" for none.
	HostAsk      string
	HostAskSince time.Time
}

type workGroup int

const (
	groupNone workGroup = iota
	groupNeeds
	groupRunning
	groupWaiting
	groupQueued
)

// groupOf is the tray's grouping of a current Work (client core/work/surface.ts).
func groupOf(work brain.CurrentWork, now time.Time) workGroup {
	if work.Status == brain.WorkDone || work.Status == brain.WorkCancelled {
		return groupNone
	}
	snoozed := work.SnoozedUntil != nil && work.SnoozedUntil.After(now)
	// Only Brain's question asks the person (owner 2026-11-19): a user_input
	// wake with nothing asked is Brain's own wait, quiet like any other.
	if strings.TrimSpace(work.Question) != "" {
		if snoozed {
			return groupWaiting
		}
		return groupNeeds
	}
	switch {
	case work.AttentionState == brain.WorkAttentionReviewing, work.Status == brain.WorkNeedsInput:
		return groupRunning
	case work.AttentionState == brain.WorkAttentionQueued, work.AttentionState == "reserved", work.ProgressMode == brain.WorkProgressReady:
		// A result back for Brain to read: not on the live surfaces.
		return groupNone
	case work.Status == brain.WorkWaiting, work.ProgressMode == brain.WorkProgressWaiting:
		return groupWaiting
	}
	return groupRunning
}

// ringOf is the ring a Work's row carries (client workProgressMark), or nil.
func ringOf(work brain.CurrentWork) *Ring {
	progress := work.Progress
	if progress == nil {
		return nil
	}
	waiting := strings.TrimSpace(work.Question) != "" || work.Status == brain.WorkNeedsInput ||
		work.Wake != nil && (work.Wake.Kind == brain.WorkWakeUserInput || work.Wake.Kind == brain.WorkWakeNamed) ||
		work.Status == brain.WorkWaiting && strings.TrimSpace(work.WaitFor) != ""
	if waiting || work.Status == brain.WorkDone || work.Status == brain.WorkCancelled {
		return nil
	}
	switch progress.Stage {
	case brain.ProgressLast:
		return &Ring{Stage: brain.ProgressLast}
	case brain.ProgressMoving, brain.ProgressBack:
		percent := (progress.Percent + 2) / 5 * 5
		if percent < 0 {
			percent = 0
		}
		if percent > 95 {
			percent = 95
		}
		return &Ring{Stage: progress.Stage, Percent: percent}
	}
	return nil
}

type surface struct {
	needs   []Item
	running []Item
	queued  int
	waiting int
	// requests counts what waits for the person (a Session's approvals count one each).
	requests int
}

func project(in Input, now time.Time) surface {
	var out surface
	workers := map[string]brain.WorkerRef{}
	for _, ref := range in.Snapshot.Workers {
		workers[ref.ID] = ref
	}
	sessions := map[string]Session{}
	for _, session := range in.Sessions {
		sessions[session.ID] = session
	}

	if in.HostAsk != "" {
		out.requests++
		out.needs = append(out.needs, Item{Key: "brain", Open: OpenBrain, Title: "Brain", Line: clip(oneLine(in.HostAsk), maxAskRunes), Agent: AgentBrain, Needs: NeedsAnswer, since: in.HostAskSince, brains: true})
	}

	for _, ask := range in.Snapshot.Asks {
		if ask.State == asks.Open {
			out.requests++
			out.needs = append(out.needs, Item{Key: "ask:" + ask.ID, Open: OpenBrain, Title: "Brain", Line: clip(oneLine(ask.Question), maxAskRunes), Agent: AgentBrain, Needs: NeedsAnswer, since: ask.AskedAt, brains: true})
		}
	}

	folded := map[string]bool{}
	for _, work := range in.Snapshot.CurrentWork {
		group := groupOf(work, now)
		if group == groupNone {
			continue
		}
		live := liveSessions(work)
		for _, id := range live {
			folded[id] = true
		}
		if work.AttemptSessionID != "" {
			folded[work.AttemptSessionID] = true
		}
		item := workItem(work, live, workers, sessions, now)
		switch group {
		case groupNeeds:
			out.requests++
			item.Needs = NeedsAnswer
			item.Ring = nil
			item.StartedAt = 0
			item.QuietSince = 0
			item.brains = true
			item.Line = clip(oneLine(work.Question), maxAskRunes)
			item.since = work.UpdatedAt
			if work.AttentionSince != nil {
				item.since = *work.AttentionSince
			}
			out.needs = append(out.needs, item)
		case groupRunning:
			if asking(live, sessions) {
				// Its Session asks: that request is its row until it is answered.
				continue
			}
			out.running = append(out.running, item)
		case groupWaiting:
			out.waiting++
		case groupQueued:
			out.queued++
		}
	}
	listed := map[string]bool{}
	for _, work := range in.Snapshot.CurrentWork {
		listed[work.ID] = true
	}
	for _, work := range in.Snapshot.OpenWork {
		if listed[work.ID] || work.Status == brain.WorkDone || work.Status == brain.WorkCancelled {
			continue
		}
		if work.ProgressMode == brain.WorkProgressWaiting || work.Status == brain.WorkWaiting || work.Status == brain.WorkNeedsInput {
			out.waiting++
		} else {
			out.queued++
		}
	}

	for _, session := range in.Sessions {
		if session.Asks != "" {
			requests := session.Requests
			if requests < 1 {
				requests = 1
			}
			out.requests += requests
			out.needs = append(out.needs, Item{
				Key: "session:" + session.ID, Open: OpenSession, ID: session.ID,
				Title: clip(session.Title, maxRowRunes), Line: clip(oneLine(session.Ask), maxAskRunes),
				Agent: session.Provider, Needs: session.Asks, since: session.AskSince,
			})
			continue
		}
		if !session.Running || folded[session.ID] {
			continue
		}
		out.running = append(out.running, Item{
			Key: "session:" + session.ID, Open: OpenSession, ID: session.ID,
			Title: clip(session.Title, maxRowRunes), Line: clip(oneLine(session.Line), maxRowRunes),
			Agent: session.Provider, StartedAt: millis(session.StartedAt), QuietSince: quietSince(session, now), since: session.StartedAt,
		})
	}

	// Needs: Brain's question first (bbe504c36), then the newest first (what
	// just arrived is what a glance is for). Running: the one that started last first.
	sort.SliceStable(out.needs, func(i, j int) bool {
		if out.needs[i].brains != out.needs[j].brains {
			return out.needs[i].brains
		}
		return out.needs[i].since.After(out.needs[j].since)
	})
	sort.SliceStable(out.running, func(i, j int) bool { return out.running[i].since.After(out.running[j].since) })
	return out
}

func (s surface) items() []Item {
	items := make([]Item, 0, maxItems)
	for _, list := range [][]Item{s.needs, s.running} {
		for _, item := range list {
			if len(items) == maxItems {
				return items
			}
			items = append(items, item)
		}
	}
	return items
}

// workItem is a Work's row: its one Session's logo and target, or Brain's
// mark and Work detail with several Workers or none. It reads as the Work's
// card (client core/tray/model.ts workRow): the judge's title and line, the
// Work's name and its Worker's words only until the judge has written them.
func workItem(work brain.CurrentWork, live []string, workers map[string]brain.WorkerRef, sessions map[string]Session, now time.Time) Item {
	title := strings.TrimSpace(work.Title)
	shownLine := ""
	if work.Shown != nil {
		title = firstNonEmpty(work.Shown.Title, title)
		shownLine = strings.TrimSpace(work.Shown.Line)
	}
	item := Item{Key: "work:" + work.ID, Open: OpenWork, ID: work.ID, Title: clip(title, maxRowRunes), Agent: AgentBrain, Ring: ringOf(work)}
	joined := work.WorkerSessions
	sessionID := ""
	switch {
	case len(joined) == 1:
		sessionID = joined[0].SessionID
	case len(joined) == 0:
		sessionID = work.AttemptSessionID
	}
	var lead *brain.WorkWorkerSession
	for index := range joined {
		if joined[index].Live {
			lead = &joined[index]
			break
		}
	}
	if lead == nil && len(joined) == 1 {
		lead = &joined[0]
	}
	if sessionID != "" {
		item.Open, item.ID = OpenSession, sessionID
		if session, ok := sessions[sessionID]; ok {
			item.Agent = session.Provider
			item.Line = session.Line
			item.StartedAt = millis(session.StartedAt)
			item.QuietSince = quietSince(session, now)
		} else if ref, ok := workers[sessionID]; ok {
			item.Agent = ref.Provider
			if strings.TrimSpace(ref.Phase) != "" {
				// Only a reported line: without a phase the summary is the terminal's text.
				item.Line = firstNonEmpty(ref.Summary, ref.Phase)
			}
			if ref.StartedAt != nil {
				item.StartedAt = millis(*ref.StartedAt)
			}
		} else if lead != nil {
			item.Agent = lead.Provider
		}
	}
	if lead != nil {
		if item.Line == "" {
			item.Line = firstNonEmpty(lead.Summary, lead.Phase)
		}
		if !lead.JoinedAt.IsZero() {
			item.StartedAt = millis(lead.JoinedAt)
		}
	}
	if len(joined) > 1 && item.Line == "" {
		item.Line = itoa(int64(len(joined))) + " Workers"
	}
	if shownLine != "" {
		item.Line = shownLine
	}
	item.Line = clip(oneLine(item.Line), maxRowRunes)
	if item.StartedAt > 0 {
		item.since = time.UnixMilli(item.StartedAt)
	} else {
		item.since = work.UpdatedAt
	}
	return item
}

// quietSince is a running delegated Worker's last report (else its start)
// once StallAfter has passed since it and its declared lease is over, in unix
// ms; 0 while it moves, and for the person's own Sessions, which report nothing.
func quietSince(session Session, now time.Time) int64 {
	if !session.Delegated || !session.Running {
		return 0
	}
	from := session.ProgressAt
	if from.IsZero() {
		from = session.StartedAt
	}
	if from.IsZero() || now.Sub(from) < StallAfter || now.Before(session.CheckBy) {
		return 0
	}
	return from.UnixMilli()
}

func liveSessions(work brain.CurrentWork) []string {
	var out []string
	for _, joined := range work.WorkerSessions {
		if joined.Live && joined.SessionID != "" {
			out = append(out, joined.SessionID)
		}
	}
	return out
}

func asking(ids []string, sessions map[string]Session) bool {
	for _, id := range ids {
		if sessions[id].Asks != "" {
			return true
		}
	}
	return false
}

func oneLine(value string) string { return strings.Join(strings.Fields(value), " ") }

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func millis(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.UnixMilli()
}
