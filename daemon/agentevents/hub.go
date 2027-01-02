package agentevents

import (
	"sort"
	"strings"
	"sync"
	"time"
)

// maxTerminalTurns bounds the settled turns a Worker's state remembers.
const maxTerminalTurns = 16

// Turn is the state of one agent turn.
type Turn struct {
	ID         string
	Status     TurnStatus
	StartedAt  time.Time
	SettledAt  time.Time
	ProgressAt time.Time
	Error      *TurnError
	// Sleep is set while the running turn sleeps.
	Sleep *Sleep
	// Midway marks a turn already running when its agent was first reached
	// (a daemon restart): its start and its prompt were not seen.
	Midway bool
}

// Admission is the last user message the agent accepted.
type Admission struct {
	TurnID               string // the turn the agent explicitly named for this input, if any
	ID                   string
	At                   time.Time
	InputSHA256          string
	InputUnwrappedSHA256 string
	ClientID             string
	// Cursor increases with every admission, so a stale snapshot can be told
	// from a newer one.
	Cursor uint64
}

// State is everything the Hub knows about one Worker.
type State struct {
	Binding Binding
	Bound   bool
	// Connected is true while the adapter's event source is live. A Worker
	// whose source is down is not described by events; callers fall back.
	Connected bool
	// Current is the latest turn, running or settled.
	Current   *Turn
	Terminals []Turn
	Admission *Admission
	Approvals []Approval
	// Activity is what the agent said it started last, within the turn that
	// is running; empty between turns.
	Activity string
	// ActivityTool and ActivitySummary are Activity's tool and what it works
	// on (Event.ActivityTool, Event.ActivitySummary).
	ActivityTool    string
	ActivitySummary string
	Exited          bool
	ExitCode        *int
	LastEvent       time.Time
}

// Hub holds each Worker's state and fans events out to subscribers. It is the
// only place adapters publish to and core code reads from.
type Hub struct {
	mu          sync.Mutex
	workers     map[string]*workerState
	nextSub     int
	onApprovals func(workerID string)
	onBound     func(workerID string)
	onResolved  func(workerID string, approval Approval, e Event)
	onStopped   func(e Event)
}

type workerState struct {
	State
	subs    map[int]chan Event
	waiters map[string]chan Decision
}

// NewHub returns an empty Hub.
func NewHub() *Hub { return &Hub{workers: map[string]*workerState{}} }

func (h *Hub) worker(id string) *workerState {
	w := h.workers[id]
	if w == nil {
		w = &workerState{subs: map[int]chan Event{}}
		h.workers[id] = w
	}
	return w
}

// SetConnected records whether the adapter's event source for the Worker is
// live.
func (h *Hub) SetConnected(workerID string, connected bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.worker(workerID).Connected = connected
}

// Publish applies an event to its Worker's state and delivers it to the
// Worker's subscribers. A subscriber that cannot keep up misses events rather
// than blocking the adapter; it recovers from State.
func (h *Hub) Publish(e Event) {
	if e.WorkerID == "" {
		return
	}
	h.mu.Lock()
	w := h.worker(e.WorkerID)
	var resolved *Approval
	if e.Kind == KindApprovalResolved {
		for i := range w.Approvals {
			if w.Approvals[i].ID == e.ApprovalID {
				copied := w.Approvals[i]
				resolved = &copied
			}
		}
	}
	before := approvalIDs(w.Approvals)
	bindingBefore, boundBefore := w.Binding, w.Bound
	w.apply(e)
	changed := before != approvalIDs(w.Approvals)
	rebound := e.Kind == KindBound && (w.Bound != boundBefore || w.Binding.ConversationID != bindingBefore.ConversationID || w.Binding.Ref != bindingBefore.Ref)
	onApprovals, onBound, onResolved, onStopped := h.onApprovals, h.onBound, h.onResolved, h.onStopped
	subs := make([]chan Event, 0, len(w.subs))
	for _, ch := range w.subs {
		subs = append(subs, ch)
	}
	h.mu.Unlock()
	if changed && onApprovals != nil {
		onApprovals(e.WorkerID)
	}
	if rebound && onBound != nil {
		onBound(e.WorkerID)
	}
	if resolved != nil && onResolved != nil {
		onResolved(e.WorkerID, *resolved, e)
	}
	if (e.Kind == KindCommandsStopped || e.Kind == KindMewlaFailed) && onStopped != nil {
		onStopped(e)
	}
	for _, ch := range subs {
		select {
		case ch <- e:
		default:
		}
	}
}

// OnMewlaLine calls notify, outside the Hub's lock, with each event Mewla
// itself reports for the Session's thread (KindCommandsStopped,
// KindMewlaFailed).
func (h *Hub) OnMewlaLine(notify func(e Event)) {
	h.mu.Lock()
	h.onStopped = notify
	h.mu.Unlock()
}

// OnApprovalResolved calls notify, outside the Hub's lock, with each pending
// approval as it is resolved and the event that resolved it (By says who:
// mewla, agent, timeout).
func (h *Hub) OnApprovalResolved(notify func(workerID string, approval Approval, e Event)) {
	h.mu.Lock()
	h.onResolved = notify
	h.mu.Unlock()
}

// OnApprovalsChanged calls notify, outside the Hub's lock, whenever the set of
// decisions a Worker is waiting on changes: a request came, was answered, or
// went away because the agent moved on.
func (h *Hub) OnApprovalsChanged(notify func(workerID string)) {
	h.mu.Lock()
	h.onApprovals = notify
	h.mu.Unlock()
}

// OnBound calls notify, outside the Hub's lock, whenever a Worker's binding
// changes: it was bound for the first time, or moved to another conversation
// or transcript (a clear, a resume).
func (h *Hub) OnBound(notify func(workerID string)) {
	h.mu.Lock()
	h.onBound = notify
	h.mu.Unlock()
}

func approvalIDs(approvals []Approval) string {
	ids := make([]string, len(approvals))
	for i, a := range approvals {
		ids[i] = a.ID
	}
	return strings.Join(ids, "\x00")
}

func (w *workerState) apply(e Event) {
	if e.Kind == KindCommandsStopped || e.Kind == KindMewlaFailed {
		// Mewla's own report, not the agent moving: it settles nothing.
		return
	}
	if e.At.After(w.LastEvent) {
		w.LastEvent = e.At
	}
	switch e.Kind {
	case KindProgress, KindTurnStarted, KindTurnFinished, KindUserMessage:
		// An agent waiting on a decision does not move. If it moved, the
		// decision was made somewhere else (its own prompt). A sub-agent's
		// request is settled by that sub-agent moving, not by the Worker's
		// own agent (which carries on, or ends its turn, while a background
		// sub-agent waits).
		kept := w.Approvals[:0:0]
		for _, a := range w.Approvals {
			if a.AgentID != e.AgentID {
				kept = append(kept, a)
			}
		}
		w.Approvals = kept
	}
	switch e.Kind {
	case KindBound:
		if e.Binding != nil {
			if w.Bound && w.Binding.ConversationID != e.Binding.ConversationID {
				// The Worker moved to another conversation (a clear, a
				// resume): what the old one was waiting on can no longer be
				// answered, and its waiting hook must not be given an answer.
				w.Approvals = nil
				for _, answer := range w.waiters {
					select {
					case answer <- Decision{By: "rebind"}:
					default:
					}
				}
			}
			w.Binding, w.Bound = *e.Binding, true
		}
	case KindActivity:
		if w.Current != nil && !w.Current.Status.Terminal() {
			w.Activity, w.ActivityTool, w.ActivitySummary = e.Activity, e.ActivityTool, e.ActivitySummary
		}
	case KindTurnStarted:
		w.Activity, w.ActivityTool, w.ActivitySummary = "", "", ""
		w.Current = &Turn{ID: e.TurnID, Status: TurnRunning, StartedAt: e.At, ProgressAt: e.At, Midway: e.Midway}
	case KindProgress:
		if w.Current != nil && !w.Current.Status.Terminal() && e.At.After(w.Current.ProgressAt) {
			w.Current.ProgressAt = e.At
		}
	case KindSleep:
		if w.Current != nil && w.Current.ID == e.TurnID && !w.Current.Status.Terminal() {
			w.Current.Sleep = e.Sleep
		}
	case KindTurnFinished:
		w.Activity, w.ActivityTool, w.ActivitySummary = "", "", ""
		turn := Turn{ID: e.TurnID, Status: e.Status, SettledAt: e.At, Error: e.Error, ProgressAt: e.At}
		if w.Current != nil && (w.Current.ID == e.TurnID || e.TurnID == "") {
			turn.ID, turn.StartedAt = w.Current.ID, w.Current.StartedAt
		}
		if turn.Status == "" {
			turn.Status = TurnCompleted
		}
		// A failure the agent is still retrying is progress, not an end.
		if turn.Status == TurnFailed && turn.Error != nil && turn.Error.WillRetry {
			if w.Current != nil {
				w.Current.Error = turn.Error
				w.Current.ProgressAt = e.At
			}
			return
		}
		w.Current = &turn
		w.Terminals = append(w.Terminals, turn)
		if len(w.Terminals) > maxTerminalTurns {
			w.Terminals = w.Terminals[len(w.Terminals)-maxTerminalTurns:]
		}
	case KindUserMessage:
		var cursor uint64 = 1
		if w.Admission != nil {
			cursor = w.Admission.Cursor + 1
		}
		w.Admission = &Admission{
			ID: e.ID, TurnID: e.TurnID, At: e.At, InputSHA256: e.InputSHA256,
			InputUnwrappedSHA256: e.InputUnwrappedSHA256, ClientID: e.ClientID, Cursor: cursor,
		}
	case KindApprovalRequest:
		if e.Approval != nil {
			w.Approvals = append(w.Approvals[:0:0], w.Approvals...)
			w.Approvals = append(w.Approvals, *e.Approval)
		}
	case KindApprovalResolved:
		kept := w.Approvals[:0:0]
		for _, a := range w.Approvals {
			if a.ID != e.ApprovalID {
				kept = append(kept, a)
			}
		}
		w.Approvals = kept
	case KindExit:
		w.Exited, w.ExitCode = true, e.ExitCode
		w.Connected = false
	}
}

// State returns a copy of the Worker's state; ok is false when the Hub has
// never heard of it.
func (h *Hub) State(workerID string) (State, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w, ok := h.workers[workerID]
	if !ok {
		return State{}, false
	}
	return w.snapshot(), true
}

func (w *workerState) snapshot() State {
	s := w.State
	if w.Current != nil {
		c := *w.Current
		s.Current = &c
	}
	s.Terminals = append([]Turn(nil), w.Terminals...)
	if w.Admission != nil {
		a := *w.Admission
		s.Admission = &a
	}
	s.Approvals = append([]Approval(nil), w.Approvals...)
	return s
}

// Subscribe delivers the Worker's future events until cancel is called.
func (h *Hub) Subscribe(workerID string) (events <-chan Event, cancel func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.worker(workerID)
	h.nextSub++
	id := h.nextSub
	ch := make(chan Event, 64)
	w.subs[id] = ch
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := w.subs[id]; ok {
			delete(w.subs, id)
		}
	}
}

// Forget drops everything known about a Worker.
func (h *Hub) Forget(workerID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.workers, workerID)
}

// Workers lists the ids the Hub holds state for.
func (h *Hub) Workers() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	ids := make([]string, 0, len(h.workers))
	for id := range h.workers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Snapshot returns every Worker's state, for diagnostics.
func (h *Hub) Snapshot() map[string]State {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]State, len(h.workers))
	for id, w := range h.workers {
		out[id] = w.snapshot()
	}
	return out
}
