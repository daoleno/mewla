// Package live projects what the daemon already knows (running delegated
// Workers, Brain's open questions, the current objective) into one small
// "live state" the phone shows as an ongoing notification or a widget.
//
// It invents no state: every field is read from brain.Snapshot. The Projector
// numbers and de-duplicates the projection so a phone, a push and a widget
// all agree on which state is newest.
package live

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/classifier"
)

// Kinds of live state. A question that needs the person outranks running work.
const (
	KindIdle     = "idle"
	KindRunning  = "running"
	KindNeedsYou = "needs_you"
)

// QuestionWork is the kind of a Work's own question, answered through the Work.
const QuestionWork = "work"

// QuestionAsk is what Brain asked in a reply (package asks), answered as that ask.
const QuestionAsk = "ask"

const (
	maxWorkers      = 3
	maxChoices      = 3
	maxChoiceRunes  = 40
	maxQuestionText = 140
	maxTextRunes    = 80
)

// DefaultDebounce coalesces a burst of snapshot changes into one state.
const DefaultDebounce = 1500 * time.Millisecond

// Worker is one running Worker line.
type Worker struct {
	Name  string `json:"name"`
	Phase string `json:"phase,omitempty"`
}

// Question is what Brain asks the person. Choices are shortened for a
// notification; the full choices stay in the unexported field so an answer
// replies with exactly what Brain offered.
type Question struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	WorkID  string   `json:"work_id,omitempty"`
	AskID   string   `json:"ask_id,omitempty"`
	Text    string   `json:"text,omitempty"`
	Choices []string `json:"choices"`

	full []string
}

// FullChoice returns the untruncated choice at index (0-based).
func (q *Question) FullChoice(index int) (string, bool) {
	if q == nil || index < 0 || index >= len(q.full) {
		return "", false
	}
	return q.full[index], true
}

// State is the wire projection. Epoch+Seq order states across daemon
// restarts: the epoch is the boot time, the sequence counts within a boot.
type State struct {
	Kind        string    `json:"kind"`
	Epoch       int64     `json:"epoch"`
	Seq         uint64    `json:"seq"`
	RunKey      string    `json:"run_key"`
	Title       string    `json:"title"`
	Phase       string    `json:"phase"`
	StartedAt   int64     `json:"started_at"`
	Workers     []Worker  `json:"workers"`
	WorkerCount int       `json:"worker_count"`
	NeedsCount  int       `json:"needs_count"`
	Question    *Question `json:"question"`

	// Items are the rows the surfaces draw (items.go): what needs the person,
	// newest first, then what is in progress, the one that started last first;
	// at most maxItems. Running is the app header's "N in progress", Waiting
	// its Waiting section (brain.NewWorkList).
	Items   []Item `json:"items"`
	Running int    `json:"running"`
	Waiting int    `json:"waiting,omitempty"`
}

// Project is the pure projection of a Brain snapshot alone.
func Project(snapshot brain.Snapshot, now time.Time) State {
	return ProjectInput(Input{Snapshot: snapshot}, now)
}

// ProjectInput is the pure projection of a Brain snapshot and the visible
// Sessions.
func ProjectInput(in Input, now time.Time) State {
	snapshot := in.Snapshot
	state := State{Kind: KindIdle, Workers: []Worker{}, Items: []Item{}}
	// Native views infer a running row from KindRunning even when Items
	// is empty. Derive that signal from the same things as the count.
	surface := project(in, now)
	running := runningWorkers(snapshot.Workers, surface.executing, now)
	if len(running) > 0 {
		state.Kind = KindRunning
		state.WorkerCount = len(running)
		for index, worker := range running {
			if index == maxWorkers {
				break
			}
			state.Workers = append(state.Workers, Worker{
				Name:  clip(strings.TrimSpace(worker.ref.Name), maxTextRunes),
				Phase: clip(strings.TrimSpace(worker.ref.Phase), maxTextRunes),
			})
		}
		// The earliest start drives the elapsed clock; the newest start
		// identifies the run, so a new Worker beginning is a new run.
		state.StartedAt = running[0].started.UnixMilli()
		newest := running[0]
		for _, worker := range running {
			if worker.started.After(newest.started) {
				newest = worker
			}
		}
		state.RunKey = "run:" + newest.ref.ID + "@" + itoa(newest.started.UnixMilli())
		if len(running) == 1 {
			state.Title = clip(workTitleFor(snapshot.CurrentWork, newest.ref), maxTextRunes)
			state.Phase = clip(strings.TrimSpace(newest.ref.Phase), maxTextRunes)
		} else {
			state.Title = itoa(int64(len(running))) + " workers"
		}
	}

	state.Items = surface.items()
	state.Running = len(surface.running)
	state.Waiting = surface.waiting
	if state.Kind == KindIdle && state.Running > 0 {
		newest := surface.running[0]
		state.Kind = KindRunning
		state.RunKey = "run:" + newest.Key + "@" + itoa(newest.StartedAt)
	}

	question := questionFor(snapshot, now)
	state.NeedsCount = surface.requests
	if question != nil {
		state.Kind = KindNeedsYou
		state.Question = question
		state.RunKey = "ask:" + question.ID
		if state.Title == "" {
			switch question.Kind {
			case QuestionWork:
				state.Title = clip(workTitle(snapshot.CurrentWork, question.WorkID), maxTextRunes)
			case QuestionAsk:
				state.Title = "Brain"
			}
		}
	} else if len(surface.needs) > 0 {
		first := surface.needs[0]
		state.Kind = KindNeedsYou
		state.RunKey = "ask:" + first.Key + "@" + itoa(millis(first.since))
		if state.Title == "" {
			state.Title = first.Title
		}
	}
	return state
}

type runningWorker struct {
	ref     brain.WorkerRef
	started time.Time
}

// runningWorkers are the delegated, visible Workers the watcher classifies as
// running, earliest start first.
func runningWorkers(workers []brain.WorkerRef, executing map[string]bool, now time.Time) []runningWorker {
	var out []runningWorker
	for _, ref := range workers {
		if !executing[ref.ID] || ref.Hidden || !ref.Delegated || ref.Status != string(classifier.StateRunning) {
			continue
		}
		started := ref.Updated
		if ref.StartedAt != nil && !ref.StartedAt.IsZero() {
			started = *ref.StartedAt
		}
		if started.IsZero() {
			started = now
		}
		out = append(out, runningWorker{ref: ref, started: started})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].started.Before(out[j].started) })
	return out
}

func workTitleFor(current []brain.CurrentWork, ref brain.WorkerRef) string {
	for _, item := range current {
		if item.AttemptSessionID == ref.ID && strings.TrimSpace(item.Title) != "" {
			return strings.TrimSpace(item.Title)
		}
	}
	return strings.TrimSpace(ref.Name)
}

func workTitle(current []brain.CurrentWork, workID string) string {
	for _, item := range current {
		if item.ID == workID {
			return strings.TrimSpace(item.Title)
		}
	}
	return ""
}

// asksNow says a Work's question waits for the person now: not one of a
// finished or snoozed Work (server openWorkQuestions, the app's Needs you).
func asksNow(work brain.CurrentWork, now time.Time) bool {
	return strings.TrimSpace(work.Question) != "" && work.Status != brain.WorkDone && work.Status != brain.WorkCancelled &&
		(work.SnoozedUntil == nil || !work.SnoozedUntil.After(now))
}

// questionFor returns the question to show. Among Work questions the one that
// has waited the least shows.
func questionFor(snapshot brain.Snapshot, now time.Time) *Question {
	var newest *brain.CurrentWork
	var newestAt time.Time
	for index := range snapshot.CurrentWork {
		item := &snapshot.CurrentWork[index]
		if !asksNow(*item, now) {
			continue
		}
		at := item.UpdatedAt
		if item.AttentionSince != nil {
			at = *item.AttentionSince
		}
		if newest == nil || at.After(newestAt) {
			newest, newestAt = item, at
		}
	}
	var ask *asks.Ask
	for index := range snapshot.Asks {
		item := &snapshot.Asks[index]
		if item.State != asks.Open {
			continue
		}
		if ask == nil || item.AskedAt.After(ask.AskedAt) {
			ask = item
		}
	}
	if ask != nil && (newest == nil || ask.AskedAt.After(newestAt)) {
		choices := ask.Choices
		if ask.Todo && ask.Connect == "" { // a kind of phone data is connected in the app, not said to be done
			choices = []string{asks.Done}
		}
		full := firstChoices(choices)
		return &Question{
			ID:      questionID(QuestionAsk, ask.ID, ask.AskedAt.UTC().Format(time.RFC3339Nano), ask.Question, strings.Join(full, "\x00")),
			Kind:    QuestionAsk,
			AskID:   ask.ID,
			Text:    clip(oneLine(ask.Question), maxQuestionText),
			Choices: clipAll(full),
			full:    full,
		}
	}
	if newest != nil {
		full := firstChoices(newest.Choices)
		since := ""
		if newest.AttentionSince != nil {
			since = newest.AttentionSince.UTC().Format(time.RFC3339Nano)
		}
		return &Question{
			ID:      questionID(QuestionWork, newest.ID, since, strings.TrimSpace(newest.Question), strings.Join(full, "\x00")),
			Kind:    QuestionWork,
			WorkID:  newest.ID,
			Text:    clip(strings.Join(strings.Fields(newest.Question), " "), maxQuestionText),
			Choices: clipAll(full),
			full:    full,
		}
	}
	return nil
}

func firstChoices(values []string) []string {
	out := make([]string, 0, maxChoices)
	for _, value := range values {
		value = strings.Join(strings.Fields(value), " ")
		if value == "" {
			continue
		}
		out = append(out, value)
		if len(out) == maxChoices {
			break
		}
	}
	return out
}

func clipAll(values []string) []string {
	out := make([]string, len(values))
	for index, value := range values {
		out[index] = clip(value, maxChoiceRunes)
	}
	return out
}

func questionID(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:8])
}

func clip(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit-1]) + "…"
}

func itoa(value int64) string { return strconv.FormatInt(value, 10) }

// materialKey is what makes two states the same: everything a person would
// see change. The elapsed clock (started_at) and the numbering are excluded.
func materialKey(state State) string {
	state.Epoch, state.Seq, state.StartedAt = 0, 0, 0
	// A running row's line moves with each report; it shows on the next new
	// state and in every fetch, but never makes one. What a request asks does.
	items := make([]Item, len(state.Items))
	for index, item := range state.Items {
		item.StartedAt = 0
		if item.Needs == "" {
			item.Line = ""
		}
		items[index] = item
	}
	state.Items = items
	data, _ := json.Marshal(state)
	return string(data)
}

// Projector numbers projections and reports each distinct one once.
type Projector struct {
	mu       sync.Mutex
	epoch    int64
	seq      uint64
	debounce time.Duration
	onChange func(State)
	now      func() time.Time

	emitted    bool
	emittedKey string
	current    State
	pending    *State
	timer      *time.Timer
}

// NewProjector starts numbering at the given boot epoch (unix ms). onChange is
// called without the projector's lock held.
func NewProjector(epoch int64, debounce time.Duration, onChange func(State)) *Projector {
	return &Projector{
		epoch: epoch, debounce: debounce, onChange: onChange, now: time.Now,
		current: State{Kind: KindIdle, Epoch: epoch, Workers: []Worker{}, Items: []Item{}},
	}
}

// Current is the newest state that was reported (idle before the first).
func (p *Projector) Current() State {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current
}

// Settled is the newest reported state, and whether it still holds: something
// was reported and no change waits for its debounce.
func (p *Projector) Settled() (State, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current, p.emitted && p.pending == nil
}

// Observe projects a snapshot. A change is reported after the debounce, with
// the newest projection of the burst; no change reports nothing.
func (p *Projector) Observe(in Input) {
	candidate := ProjectInput(in, p.now())
	key := materialKey(candidate)

	p.mu.Lock()
	if p.emitted && key == p.emittedKey {
		// Back to what was last reported: drop a pending flap, but keep the
		// newest elapsed-clock anchor for the next report.
		p.pending = nil
		p.current.StartedAt = candidate.StartedAt
		p.current.Items = candidate.Items
		p.mu.Unlock()
		return
	}
	p.pending = &candidate
	if p.debounce <= 0 {
		p.mu.Unlock()
		p.flush()
		return
	}
	if p.timer == nil {
		p.timer = time.AfterFunc(p.debounce, p.flush)
	}
	p.mu.Unlock()
}

// ObserveNow projects a snapshot and reports it at once (no debounce), for a
// phone that is asking what is happening right now. It returns the state.
func (p *Projector) ObserveNow(in Input) State {
	candidate := ProjectInput(in, p.now())
	key := materialKey(candidate)
	p.mu.Lock()
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	if p.emitted && key == p.emittedKey {
		p.pending = nil
		p.current.StartedAt = candidate.StartedAt
		p.current.Items = candidate.Items
		current := p.current
		p.mu.Unlock()
		return current
	}
	p.pending = &candidate
	p.mu.Unlock()
	p.flush()
	return p.Current()
}

func (p *Projector) flush() {
	p.mu.Lock()
	p.timer = nil
	if p.pending == nil {
		p.mu.Unlock()
		return
	}
	state := *p.pending
	p.pending = nil
	key := materialKey(state)
	if p.emitted && key == p.emittedKey {
		p.mu.Unlock()
		return
	}
	p.seq++
	state.Epoch, state.Seq = p.epoch, p.seq
	p.emitted, p.emittedKey, p.current = true, key, state
	onChange := p.onChange
	p.mu.Unlock()
	if onChange != nil {
		onChange(state)
	}
}

// Stop cancels a pending report.
func (p *Projector) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	p.pending = nil
}
