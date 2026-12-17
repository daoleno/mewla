package screen

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	xdraw "golang.org/x/image/draw"
)

// The person and agents share the screen: a person's view never ends an
// agent's control or refuses its actions; what the person does is told to the
// agent with its next answer. Stop is the person's one hard switch.
var (
	// ErrStoppedByPerson is what an agent hears when the person pressed Stop:
	// its action then, or its next one, does not run. It is not locked out.
	errAgentsOff       = errors.New("Agents' use of this computer's screen was turned off")
	ErrStoppedByPerson = errors.New("The person pressed Stop on this computer's screen in Mewla, so this action did not run. Do not just try it again: tell them what is done and what is left, and use the screen again only if they ask you to.")
	ErrScreenReplaced  = errors.New("Another device took over this screen")
	ErrScreenLocked    = errors.New("This computer's screen is locked; agents can use it again once it's unlocked")
	ErrDisplayAsleep   = errors.New("This computer's display went to sleep or off, so the agent lost its view; try again and Mewla wakes it (a closed lid with no external display stays off)")
)

// Someone using the computer itself does not pause an agent: it is told what
// they did and when, with its next answer, and judges for itself (they may
// have tapped by mistake, or be typing a password). Input counts as theirs
// when it came personMargin after the agent's own last event, which the
// system may count as input too. The one mechanical rule is that a button or
// key the agent holds is let go when they use the computer, so it is never
// pressed under their hand; the agent is told its drag or hold was cut.
var personMargin = 300 * time.Millisecond

// personLookback is how far before a session started input still counts as
// something the agent should hear: someone typing as it begins, not hours ago.
var personLookback = 10 * time.Second

// errPersonInterrupted ends an action that was holding a button or keys when
// the person used the computer. What it held is already let go.
var errPersonInterrupted = errors.New("the person used the computer while the action held a button or key")

// AgentLongEdge is the long edge of agent screenshots. Agents give
// coordinates on the screenshot; Mewla converts them to the display.
const AgentLongEdge = 1280

const agentIdle = 60 * time.Second

// errAgentIdle is why an agent that went quiet loses its control of the screen.
var errAgentIdle = errors.New("the agent stopped using the screen")

var (
	agentSettle      = 400 * time.Millisecond
	agentFirstFrame  = 5 * time.Second
	agentMaxWait     = 30 * time.Second
	agentAuditMaxAge = 30 * 24 * time.Hour
)

// Control is one holder of the screen.
type Control struct {
	agent  bool
	cancel context.CancelCauseFunc
}

// TakeControl gives the screen's view to a person's viewer, replacing an
// older viewer, whose cancel gets the reason. Agents using the screen go on:
// the person shares it with them (PersonInput tells them what they do).
func (s *Service) TakeControl(cancel context.CancelCauseFunc) *Control {
	s.control.Lock()
	defer s.control.Unlock()
	if s.current != nil {
		s.current.cancel(ErrScreenReplaced)
	}
	s.current = &Control{cancel: cancel}
	return s.current
}

// PersonInput tells every agent using the screen that the person used it from
// a view of their own (not Watch, which tells the one agent it watches): like
// input at the computer, it never pauses them.
func (s *Service) PersonInput(kind InputKind) {
	s.agentMu.Lock()
	agents := make([]*agentSession, 0, len(s.agents))
	for _, agent := range s.agents {
		if agent.ctx.Err() == nil {
			agents = append(agents, agent)
		}
	}
	s.agentMu.Unlock()
	for _, agent := range agents {
		agent.watchInput(kind)
	}
}

// ReleaseControl ends a holder's control if it still has it.
func (s *Service) ReleaseControl(c *Control) {
	s.control.Lock()
	defer s.control.Unlock()
	if s.current == c {
		s.current = nil
	}
	delete(s.agentControls, c)
}

// AgentAction is one computer-use action, shaped like the computer tool
// models already know. Coordinates are screenshot pixels.
type AgentAction struct {
	Action          string  `json:"action"`
	Coordinate      []int   `json:"coordinate,omitempty"`
	StartCoordinate []int   `json:"start_coordinate,omitempty"`
	Text            string  `json:"text,omitempty"`
	ScrollDirection string  `json:"scroll_direction,omitempty"`
	ScrollAmount    int     `json:"scroll_amount,omitempty"`
	Duration        float64 `json:"duration,omitempty"`
	// App names the app an app action is for: its name or pid.
	App string `json:"app,omitempty"`
	// Element is an id from the latest app_state, and ElementAction what to
	// do to it; set_value takes Text.
	Element       int    `json:"element,omitempty"`
	ElementAction string `json:"element_action,omitempty"`
	// Match names an element of the latest read by what it is instead of
	// its id, for element, wait_for and expect.
	Match *ElementMatch `json:"match,omitempty"`
	// Until is what wait_for waits for: appears (the default), gone or enabled.
	Until string `json:"until,omitempty"`
	// ConfirmUserAsked says the person asked for a menu item that ends an
	// app or the session, such as Quit.
	ConfirmUserAsked bool `json:"confirm_user_asked,omitempty"`
	// Under, Depth and Match narrow app_state's answer to the inside of an
	// element, so many levels down, and the elements a match names.
	Under       int  `json:"under,omitempty"`
	Depth       int  `json:"depth,omitempty"`
	Interactive bool `json:"interactive,omitempty"`
	// Steps are a batch's actions, run in order.
	Steps []AgentAction `json:"steps,omitempty"`
	// Frame is the picture a click was decided on (its number); 0 means the
	// one the agent's last answer held.
	Frame uint64 `json:"frame,omitempty"`

	// noShot: a step of a batch before its last answers without a picture,
	// which the agent would not see. noCheck: a step after one that changed
	// the screen was planned on a screen the agent had not seen.
	noShot  bool
	noCheck bool
}

// AgentResult is what the agent sees: a JPEG screenshot and/or a short line
// of text.
type AgentResult struct {
	Text   string `json:"text,omitempty"`
	Image  []byte `json:"image,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`

	// rows and truncated count what a read of an app answered with, for the
	// audit: counts only, never content. They are not part of the answer.
	rows      int
	truncated bool
	// diff says the answer held only what changed.
	diff bool
	// notes is what the person did at the computer since the agent last heard;
	// Act adds it to the text.
	notes string
	// frame is the picture this answer holds, numbered, which the agent's
	// next action is decided on; dropped says the action was not sent because
	// the screen changed where it aimed.
	frame   *shownFrame
	dropped bool
}

// AgentState is what the app shows while an agent uses the screen.
type AgentState struct {
	Worker string    `json:"worker"`
	Name   string    `json:"name,omitempty"`
	Since  time.Time `json:"since"`
	// Target is what it last acted on, in points on the screen: an element's frame, or a box around a point it
	// clicked; empty until it acts on one. Steps counts its actions that change something.
	Target image.Rectangle `json:"-"`
	Steps  int             `json:"-"`
	// LastUse is when it last asked for an action.
	LastUse time.Time `json:"-"`
}

// SetAgentGate is the app's switch for agents on this computer. Turned off,
// even from another process, it ends the agent using the screen within
// seconds.
func (s *Service) SetAgentGate(enabled func() bool) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	s.agentGate = enabled
}

// agentBlocked says why an agent may no longer use the screen, if it may not.
func (s *Service) agentBlocked() error {
	if cfg, err := LoadConfig(s.stateDir); err == nil && cfg.Disabled {
		return ErrDisabled
	}
	s.agentMu.Lock()
	gate := s.agentGate
	s.agentMu.Unlock()
	if gate != nil && !gate() {
		return errors.New("Agents were turned off in the app")
	}
	return nil
}

// SetWorkerNames lets the app show a Worker's name instead of its id.
func (s *Service) SetWorkerNames(name func(id string) string) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	s.workerName = name
}

// SetOnScreen names the Workers that act on the person's own screen, in the
// apps where they see them (Brain answering in Quick Chat): those apps are
// never moved to the agent display. A session asks once, as it starts.
func (s *Service) SetOnScreen(onScreen func(worker string) bool) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	s.onScreen = onScreen
}

// SetWorkerAlive tells the screen whether a Worker is still running. A Worker
// that is closed or whose Work ends gives back what it holds here at once:
// its control of the screen, and the apps it left on the agent display.
func (s *Service) SetWorkerAlive(alive func(worker string) bool) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	s.alive = alive
}

// SetWorkerTurnActive tells the screen whether a Worker has a turn running. An
// idle agent's display and apps stay held while it does, and for ten minutes
// after it ends.
func (s *Service) SetWorkerTurnActive(active func(worker string) bool) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	s.turnActive = active
}

// errWorkerGone is why an agent whose Worker ended loses the screen.
var errWorkerGone = errors.New("the Worker ended")

// aliveCheck gives the Worker's liveness test and how often to ask. A Worker
// is gone only when two asks in a row say so: right after a restart the
// daemon may not have found its Workers yet.
func (s *Service) aliveCheck() (alive func(worker string) bool, every time.Duration) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	every = s.aliveEvery
	if every == 0 {
		every = 3 * time.Second
	}
	return s.alive, every
}

type agentSession struct {
	// releaseDisplay lets go of this agent's display hold.
	releaseDisplay func()
	worker         string
	// onScreen: this agent works where the person sees it; nothing is parked.
	onScreen bool
	label    string
	since    time.Time
	session  Session
	control  *Control
	cancel   context.CancelCauseFunc
	ctx      context.Context
	// stopped is set when the person stopped the agent,
	// whatever ended the session first.
	stopped *atomic.Bool

	mu       sync.Mutex
	latest   *image.RGBA
	seq      uint64
	changed  chan struct{} // closed when latest changes, for watchers
	frameErr error
	ready    chan struct{}
	lastUse  time.Time
	inflight int
	// lastAct is when the agent's last input ended and inputAt when it began;
	// latestAt is when latest was captured. A screenshot settles on them.
	lastAct  time.Time
	inputAt  time.Time
	latestAt time.Time
	before   *beforeInput
	// frames numbers and keeps the pictures agents were handed.
	frames  *frameBook
	pointer image.Point
	buttons uint8
	// presence reports the person at the computer; lastPost is when this
	// agent's own last event went out, and lastAppKey and lastAppClick
	// when it last sent one to an app, which a Mac may count as that kind
	// of input too.
	// ids is the Service's element id counter.
	ids          *atomic.Int64
	presence     func() Presence
	lastPost     time.Time
	lastAppKey   time.Time
	lastAppClick time.Time
	// shared is what every agent last posted; a person's input is what comes
	// after all of it.
	shared *sharedPosts
	// claimApp and freeApp say which agent works in which app.
	claimApp func(pid int, worker string) error
	freeApp  func(pid int, worker string)
	// What the person did at the computer is told to the agent with its next
	// answer: toldAt is how far it has been told, actionAt when the current
	// action began, during whether the person's input landed inside it, and
	// cut what was let go when it did. watched is input through Watch.
	toldAt   time.Time
	actionAt time.Time
	during   bool
	cut      string
	inMu     sync.Mutex // guards watched, which Watch writes while an action holds mu
	watched  [inputKinds]time.Time
	watchedN [inputKinds]int
	// watchedButtons are the buttons the person holds through Watch.
	watchedButtons uint8
	// pending is what the person did that the agent has not heard, as seen
	// before and during actions: the agent's own events that follow would hide
	// it from a look made afterwards.
	pending [inputKinds]time.Time
	// readElements reads the focused window, when the backend can.
	readElements func(ctx context.Context, limit int) (ElementTree, error)
	scale        float64 // framebuffer pixels per screenshot pixel

	// parked are the apps this agent moved to the agent display (see
	// parking.go); parkTold is whether it was told there is none.
	parkMu   sync.Mutex
	parked   map[int]bool
	parkTold bool

	// appMu serializes reading apps and acting on their elements: tree is
	// the agent's latest read, whose ids its element actions name, and the
	// handles it holds are released only under appMu.
	appMu   sync.Mutex
	apps    appReader
	tree    *ElementTree
	treeApp App

	// markMu guards target, steps and used (AgentState's), apart from mu, which Agents can't take under agentMu.
	markMu sync.Mutex
	target image.Rectangle
	steps  int
	used   time.Time
}

// noteTarget records what the agent is acting on now, in points on the screen.
func (a *agentSession) noteTarget(r image.Rectangle) {
	if r.Empty() {
		return
	}
	a.markMu.Lock()
	a.target = r
	a.markMu.Unlock()
}

func (a *agentSession) noteStep() {
	a.markMu.Lock()
	a.steps++
	a.markMu.Unlock()
}

// targetBox is the least a clicked point outlines when no element read holds it.
const targetBox = 12

// hitTarget is the element of the agent's last read under a point (the smallest that holds it), else a small box
// around the point.
func (a *agentSession) hitTarget(p image.Point) image.Rectangle {
	a.appMu.Lock()
	var best image.Rectangle
	if a.tree != nil {
		for _, e := range a.tree.Elements {
			if e.Frame.Empty() || !p.In(e.Frame) {
				continue
			}
			if best.Empty() || e.Frame.Dx()*e.Frame.Dy() < best.Dx()*best.Dy() {
				best = e.Frame
			}
		}
	}
	a.appMu.Unlock()
	// A window or a page is no outline of what was clicked.
	if best.Empty() || best.Dx() > 900 || best.Dy() > 600 {
		return image.Rect(p.X-targetBox, p.Y-targetBox, p.X+targetBox, p.Y+targetBox)
	}
	return best
}

// changesSomething says whether an action may change what is on the screen (a read or a wait doesn't).
func changesSomething(action AgentAction) bool {
	switch action.Action {
	case "screenshot", "elements", "apps", "app_state", "wait_for", "expect", "cursor_position", "wait":
		return false
	case "element":
		return !strings.EqualFold(strings.TrimSpace(action.ElementAction), "read")
	}
	return true
}

// Agent reports the agent using the screen, if any.
func (s *Service) Agent() (AgentState, bool) {
	states := s.Agents()
	if len(states) == 0 {
		return AgentState{}, false
	}
	return states[0], true
}

// Agents are the agents using the screen, longest first.
func (s *Service) Agents() []AgentState {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	var states []AgentState
	for _, agent := range s.agents {
		if agent.ctx.Err() != nil {
			continue
		}
		agent.markMu.Lock()
		state := AgentState{Worker: agent.worker, Since: agent.since, Target: agent.target, Steps: agent.steps, LastUse: agent.used}
		agent.markMu.Unlock()
		if s.workerName != nil {
			state.Name = s.workerName(agent.worker)
		}
		states = append(states, state)
	}
	sort.Slice(states, func(i, j int) bool { return states[i].Since.Before(states[j].Since) })
	return states
}

// StopAgent ends every agent's control when Screen or agents' use of it is
// turned off.
func (s *Service) StopAgent() { s.stopAgents(errAgentsOff, false) }

// StopAgentsByPerson is the person's Stop for every agent, from the app: each
// hears that the person pressed it (its next action, when none is under way).
func (s *Service) StopAgentsByPerson() { s.stopAgents(ErrStoppedByPerson, true) }

func (s *Service) stopAgents(cause error, tell bool) {
	s.agentMu.Lock()
	var stop []*agentSession
	for _, agent := range s.agents {
		stop = append(stop, agent)
		if tell {
			s.tellStoppedLocked(agent.worker)
		}
	}
	// Every action in flight ends with the sessions, one that has none yet too.
	for worker := range s.calls {
		s.endCallsLocked(worker, cause)
	}
	hook := s.stopHook
	s.agentMu.Unlock()
	for _, agent := range stop {
		agent.cancel(cause)
		if hook != nil {
			hook(agent.worker)
		}
	}
	s.releaseAllHolds()
}

// StopAgentFor ends one Worker's control, from the app; the others go on.
func (s *Service) StopAgentFor(worker string) {
	s.agentMu.Lock()
	agent := s.agents[worker]
	hook := s.stopHook
	// Only a Worker using the screen hears it: one with no session (it ended, or never began) would be
	// refused once, perhaps days later, for a Stop it was never under.
	if agent != nil && agent.ctx.Err() == nil {
		s.tellStoppedLocked(worker)
	}
	// Under the lock that hands out sessions: an action of this Worker begun before this point ends
	// (and one in a batch, at its next step, is refused), so none opens a session around the Stop.
	s.endCallsLocked(worker, ErrStoppedByPerson)
	s.agentMu.Unlock()
	if agent != nil {
		agent.control.cancel(ErrStoppedByPerson)
	}
	s.dropHold(worker)
	if hook != nil {
		hook(worker)
	}
}

// tellStoppedLocked marks a stopped Worker's next action to be refused once,
// saying the person pressed Stop (agentMu held).
func (s *Service) tellStoppedLocked(worker string) {
	if s.stopTold == nil {
		s.stopTold = map[string]bool{}
	}
	s.stopTold[worker] = true
}

// EndAgentFor ends a Worker's use of the screen as going quiet does, with nothing said to it: its run is over
// (Brain's turn in Quick Chat ended). Not a Stop: its next action begins a new session.
func (s *Service) EndAgentFor(worker string) {
	s.agentMu.Lock()
	agent := s.agents[worker]
	s.agentMu.Unlock()
	if agent != nil && agent.ctx.Err() == nil {
		agent.cancel(errAgentIdle)
	}
}

// HoldStop keeps refusing a Worker's actions, each saying the person pressed Stop, until ReleaseStop: the
// actions an agent already sent in one batch end there too, not only the first.
func (s *Service) HoldStop(worker string) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	if s.stopHeld == nil {
		s.stopHeld = map[string]bool{}
	}
	s.stopHeld[worker] = true
	s.endCallsLocked(worker, ErrStoppedByPerson)
}

// ReleaseStop lets a held Worker act again: the person asked it to.
func (s *Service) ReleaseStop(worker string) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	delete(s.stopHeld, worker)
	delete(s.stopTold, worker)
}

// SetStopHook tells what else a Worker uses through this screen (the
// iPhone) when the person stops it here. A person's view needs no hook: it
// never stops an agent.
func (s *Service) SetStopHook(hook func(worker string)) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	s.stopHook = hook
}

// AgentReady says whether agents can use the screen now, and why not.
func (s *Service) AgentReady(ctx context.Context) (Capability, error) {
	capability := s.backend.Capability(ctx)
	if !capability.Supported {
		return capability, ErrUnsupported
	}
	cfg, err := LoadConfig(s.stateDir)
	if err != nil {
		return capability, err
	}
	if cfg.Disabled {
		return capability, ErrDisabled
	}
	if !capability.Ready() {
		return capability, ErrPermissions
	}
	if s.presence().Locked {
		return capability, ErrScreenLocked
	}
	return capability, nil
}

func (s *Service) presence() Presence {
	if reporter, ok := s.backend.(presenceReporter); ok {
		return reporter.Presence()
	}
	return Presence{}
}

// OpenAgentSettings shows the settings page for a permission agents need.
// The app asks through its own authenticated route; no Screen approval of a
// device is involved, since no device views the screen.
func (s *Service) OpenAgentSettings(ctx context.Context, permission string) error {
	return s.backend.OpenSettings(ctx, permission)
}

// act is Act with what the person did kept apart, in notes, so a batch of
// steps can tell it once.
func (s *Service) act(ctx context.Context, worker string, action AgentAction) (result AgentResult, err error) {
	if strings.TrimSpace(worker) == "" {
		return AgentResult{}, errors.New("computer use needs the Worker it acts for")
	}
	if ctx.Err() != nil {
		// Stopped (or out of time) before this one began: it sends nothing and begins nothing.
		return AgentResult{}, context.Cause(ctx)
	}
	if action.Action == "steps" {
		return s.runSteps(ctx, worker, action.Steps)
	}
	started := time.Now()
	if _, err := s.AgentReady(ctx); err != nil {
		return AgentResult{}, err
	}
	if gate, ok := s.backend.(workerGate); ok {
		if err := gate.Begin(worker); err != nil {
			s.audit(worker, action, AgentResult{}, started, err)
			return AgentResult{}, err
		}
		defer func() {
			if notes := strings.Join(gate.End(worker), "\n"); notes != "" && err == nil {
				result.notes = strings.TrimSpace(result.notes + "\n" + notes)
			}
		}()
	}
	agent, err := s.agentFor(ctx, worker)
	if err != nil {
		return AgentResult{}, err
	}
	// agentFor counted this action as in flight, so the idle watch can't end
	// the session while it reads apps or waits for the person.
	defer agent.endUse()
	// Work on an app behind the person's never fights them for the same
	// input. Anything on the screen itself, or on the app in front, goes on
	// too, and the agent is told what the person did: nothing waits or is
	// refused. A button the agent left down is let go so it is never pressed
	// under their hand.
	background := agent.inBackground(ctx, action)
	if !background {
		agent.beginAction()
	}
	// The pointer and keyboard are one set: one agent at a time acts on the
	// screen itself. Work on an app that isn't in front doesn't wait for it.
	if !background {
		release, err := s.screenSlot(ctx, worker)
		if err != nil {
			s.audit(worker, action, AgentResult{}, started, err)
			return AgentResult{}, err
		}
		defer release()
	}
	result, err = agent.act(ctx, action, background)
	if errors.Is(err, ErrCaptureStopped) {
		err = ErrDisplayAsleep
	}
	if errors.Is(err, errPersonInterrupted) {
		// Sent, not verified: some of it went out and what it held is let go.
		result, err = AgentResult{Text: "The action was cut short: the person used the computer while it held a button or key."}, nil
	}
	if err == nil && !background {
		if heard := agent.heard(); heard != "" {
			result.notes = heard
		}
	}
	s.audit(worker, action, result, started, err)
	return result, err
}

// stopCall is one action of a Worker in flight, which a Stop can end.
type stopCall struct{ cancel context.CancelCauseFunc }

// stopCause says whether why an action ended is the person's Stop (or agents being turned off), as
// against a timeout or its caller giving up.
func stopCause(cause error) bool {
	return errors.Is(cause, ErrStoppedByPerson) || errors.Is(cause, errAgentsOff)
}

// beginCall starts one call of a Worker: refused when the person stopped it and it has not heard so
// (a hold: every call), else its context, which a Stop of the Worker ends whatever the call is doing,
// every step of a batch included. The caller ends it with done. Checked and registered under agentMu,
// as a Stop is taken, so a Stop is either before this call (told here) or ends it.
func (s *Service) beginCall(ctx context.Context, worker string) (context.Context, func(), error) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	if s.stopTold[worker] || s.stopHeld[worker] {
		delete(s.stopTold, worker)
		return ctx, nil, ErrStoppedByPerson
	}
	ctx, cancel := context.WithCancelCause(ctx)
	call := &stopCall{cancel: cancel}
	if s.calls == nil {
		s.calls = map[string]map[*stopCall]struct{}{}
	}
	if s.calls[worker] == nil {
		s.calls[worker] = map[*stopCall]struct{}{}
	}
	s.calls[worker][call] = struct{}{}
	return ctx, func() {
		s.agentMu.Lock()
		delete(s.calls[worker], call)
		if len(s.calls[worker]) == 0 {
			delete(s.calls, worker)
		}
		s.agentMu.Unlock()
		cancel(nil)
	}, nil
}

// endCallsLocked ends every action the Worker has in flight with cause (agentMu held).
func (s *Service) endCallsLocked(worker string, cause error) {
	for call := range s.calls[worker] {
		call.cancel(cause)
	}
}

// Act performs one action for a Worker. Every call passes the same gates as
// a person's viewer and leaves an audit line without typed text. What the
// person did at the computer since the agent last heard is added to the text.
func (s *Service) Act(ctx context.Context, worker string, action AgentAction) (AgentResult, error) {
	return s.call(ctx, worker, action, true)
}

// call is Act; answered says the answer is what the agent sees next (a live feed's actions answer in
// text, and the feed hands it the pictures).
func (s *Service) call(ctx context.Context, worker string, action AgentAction, answered bool) (AgentResult, error) {
	// Stopped with no action under way: this one says so, and the next runs (held: none runs).
	ctx, done, err := s.beginCall(ctx, worker)
	if err != nil {
		return AgentResult{}, err
	}
	defer done()
	result, err := s.act(ctx, worker, action)
	if err != nil {
		if cause := context.Cause(ctx); stopCause(cause) && errors.Is(err, context.Canceled) && !errors.Is(err, cause) {
			// What a wait or a read hands back when the Stop cancels it is "canceled": the agent hears the Stop.
			err = cause
		}
	} else if cause := context.Cause(ctx); stopCause(cause) {
		// The Stop came while this action was under way (its answer waits for the screen to draw): its input
		// was out already. The agent hears it now, not from its next call.
		err = &stepsError{text: "It was done, but the screen was stopped while it was under way. " + cause.Error(), err: cause}
	}
	if errors.Is(err, ErrStoppedByPerson) {
		// An action under way heard it.
		s.agentMu.Lock()
		delete(s.stopTold, worker)
		s.agentMu.Unlock()
	}
	if err == nil && answered {
		// What the agent is handed now is what its next action is decided on.
		s.frames.answered(worker, result.frame)
	}
	if err == nil && result.notes != "" {
		result.Text = strings.TrimSpace(result.Text + "\n" + result.notes)
		result.notes = ""
	}
	return result, err
}

// agentFor gives the Worker's session, starting one when it has none, with a
// use already counted on it: the caller ends it with endUse. Counted together
// with the session being alive (and the idle watch ends a session only while
// none is counted, under the same lock), so a session handed out is never
// ended as idle before its action has begun.
func (s *Service) agentFor(ctx context.Context, worker string) (*agentSession, error) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	// An action that ended (a Stop ends every one in flight, under this lock) never begins a session:
	// the session a Stop cancelled is not replaced by one for the step after it.
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	if existing := s.agents[worker]; existing != nil && existing.beginUse() {
		return existing, nil
	}
	// What an agent posted last is not a person's input for the next
	// session either, as when a display that slept ends one.
	lastPost := later(s.agentPosted, s.posts.last().post)
	s.control.Lock()
	ctx, cancel := context.WithCancelCause(context.Background())
	// A stop reaches the agent through its control. It is
	// remembered on the session even when the idle watch ended the session
	// first, so what the idle end then keeps (holdParked) is let go instead.
	stopped := new(atomic.Bool)
	control := &Control{agent: true, cancel: func(cause error) {
		stopped.Store(true)
		cancel(cause)
	}}
	if s.agentControls == nil {
		s.agentControls = map[*Control]struct{}{}
	}
	s.agentControls[control] = struct{}{}
	s.control.Unlock()

	starting := time.Now()
	var session Session
	var err error
	if starter, ok := s.backend.(workerStarter); ok {
		session, err = starter.StartFor(ctx, worker)
	} else {
		session, err = s.backend.Start(ctx)
	}
	if err != nil {
		cancel(err)
		s.ReleaseControl(control)
		return nil, err
	}
	// Starting a capture wakes a sleeping display by declaring activity,
	// which may read as input for a moment. Only then: a person already
	// at the computer is never overlooked.
	if woke := time.Unix(0, displayWoke.Load()); !woke.Before(starting) {
		lastPost = later(lastPost, woke.Add(wakeDeclares))
		s.posts.noteWake(woke, woke.Add(wakeDeclares))
	}
	label := worker
	if name, ok := internalAgents[worker]; ok {
		label = name
	} else if s.workerName != nil {
		if name := s.workerName(worker); name != "" {
			label = name
		}
	}
	agent := &agentSession{
		worker: worker, label: label, since: time.Now(), toldAt: time.Now().Add(-personLookback), session: session, control: control, presence: s.presence, lastPost: lastPost, ids: &s.elementIDs, frames: &s.frames,
		cancel: cancel, ctx: ctx, ready: make(chan struct{}), changed: make(chan struct{}), lastUse: time.Now(),
		inflight: 1, // the caller's use, see agentFor
		stopped:  stopped,
		onScreen: s.onScreen != nil && s.onScreen(worker),
	}
	if reader, ok := s.backend.(elementReader); ok {
		agent.readElements = reader.Elements
	}
	if reader, ok := s.backend.(appReader); ok {
		agent.apps = reader
	}
	if reader, ok := session.(appReader); ok {
		// The agent's own display reads its own apps.
		agent.apps = reader
	}
	agent.releaseDisplay = s.holdDisplay()
	agent.shared = &s.posts
	agent.claimApp = s.claimApp
	agent.freeApp = s.freeApp
	if s.agents == nil {
		s.agents = map[string]*agentSession{}
	}
	if hold := s.parkHolds[worker]; hold != nil {
		// The apps this Worker left on the agent display are still its own.
		if hold.timer != nil {
			hold.timer.Stop()
		}
		delete(s.parkHolds, worker)
		if hold.display != nil {
			// This session holds the display itself already.
			hold.display()
		}
		agent.parked = map[int]bool{}
		for _, pid := range hold.pids {
			agent.parked[pid] = true
		}
	}
	s.agents[worker] = agent
	go agent.capture()
	go s.watchAgent(agent)
	go agent.sampleInput()
	Notify("Mewla", "An agent ("+label+") is using this computer. Open Screen in the app to watch or stop it.")
	return agent, nil
}

// beginUse counts one action in flight, and says whether the session was
// still alive to take it.
func (a *agentSession) beginUse() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil {
		return false
	}
	a.inflight++
	return true
}

// endUse ends the use agentFor counted.
func (a *agentSession) endUse() {
	a.mu.Lock()
	a.inflight--
	a.lastUse = time.Now()
	a.mu.Unlock()
}

// watchAgent ends an idle agent's control and cleans up when it ends.
func (s *Service) watchAgent(agent *agentSession) {
	idleAfter := s.agentIdle
	if idleAfter == 0 {
		idleAfter = agentIdle
	}
	// Screen or the switch may be turned off by another process (the mewla
	// command), so look often.
	ticker := time.NewTicker(min(idleAfter/4, 2*time.Second))
	defer ticker.Stop()
	alive, every := s.aliveCheck()
	var lastAlive time.Time
	missing := 0
	for {
		select {
		case <-agent.ctx.Done():
		case <-ticker.C:
			if err := s.agentBlocked(); err != nil {
				agent.cancel(err)
				break
			}
			// Mewla's own agents are no Worker's: alive while they act.
			if _, internal := internalAgents[agent.worker]; alive != nil && !internal && time.Since(lastAlive) >= every {
				lastAlive = time.Now()
				if alive(agent.worker) {
					missing = 0
				} else if missing++; missing >= 2 {
					agent.cancel(errWorkerGone)
					break
				}
			}
			// Ending it and counting a use are one step under the lock: a use
			// that began is never ended under, one that comes later finds it ended.
			agent.mu.Lock()
			idle := agent.inflight == 0 && time.Since(agent.lastUse) > idleAfter
			if idle {
				agent.cancel(errAgentIdle)
			}
			agent.mu.Unlock()
			if !idle {
				continue
			}
		}
		break
	}
	// An action in flight finishes letting go of its keys first, and a button
	// the agent left down between actions comes up.
	agent.mu.Lock()
	agent.letGoLocked()
	_ = agent.session.Close()
	posted := agent.lastPost
	agent.mu.Unlock()
	agent.releaseTree()
	// Apps moved to the agent display go back to where they were when the
	// agent is stopped or taken over. An agent that only went quiet is
	// usually thinking, not done: its apps stay where they are for a while
	// (see parkHold), so its windows don't jump back to the person's screen
	// between two steps.
	if !s.holdParked(agent, errors.Is(context.Cause(agent.ctx), errAgentIdle)) {
		agent.unparkAll()
		s.dropHold(agent.worker)
	}
	s.ReleaseControl(agent.control)
	s.agentMu.Lock()
	if posted.After(s.agentPosted) {
		s.agentPosted = posted
	}
	if s.agents[agent.worker] == agent {
		delete(s.agents, agent.worker)
	}
	if agent.releaseDisplay != nil {
		agent.releaseDisplay()
	}
	s.agentMu.Unlock()
	Notify("Mewla", "The agent ("+agent.label+") stopped using this computer.")
}

// elements lists what the focused window offers, placed on the screenshot.
func (a *agentSession) elements(ctx context.Context) (AgentResult, error) {
	if a.readElements == nil {
		return AgentResult{}, ErrNoElements
	}
	tree, err := a.readElements(ctx, elementsRead)
	if err != nil {
		return AgentResult{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return AgentResult{Text: formatElements(tree, a.latest.Rect, a.toAgent)}, nil
}

// inBackground says whether an action works on an app that isn't in front
// without the computer's own pointer or keyboard: reading it, acting on its
// elements, or keys sent to it alone.
func (a *agentSession) inBackground(ctx context.Context, action AgentAction) bool {
	if a.apps == nil {
		return false
	}
	treeApp := func() string {
		a.appMu.Lock()
		defer a.appMu.Unlock()
		if a.tree == nil {
			return ""
		}
		return strconv.Itoa(a.treeApp.PID)
	}
	name := action.App
	switch action.Action {
	case "apps", "open_app":
		return true
	case "element":
		name = treeApp()
	case "expect":
		if name == "" {
			name = treeApp()
		}
	case "app_state", "wait_for", "type", "key", "hold_key", "screenshot", "menu":
	default:
		if _, click := appClicks[action.Action]; (click || action.Action == "left_click_drag") && name != "" {
			_, background, _, err := a.clickPath(ctx, name)
			return err != nil || background
		}
		return false
	}
	if name == "" {
		return false
	}
	apps, err := a.apps.Apps(ctx)
	if err != nil {
		return false
	}
	app, err := resolveApp(apps, name)
	// An app that isn't there fails without input, saying so, rather than
	// waiting for the person.
	return err != nil || !app.Active
}

// appClicks are the clicks that can name an app: its button and count.
var appClicks = map[string]struct{ button, count int }{
	"left_click": {0, 1}, "right_click": {1, 1}, "middle_click": {2, 1}, "double_click": {0, 2}, "triple_click": {0, 3},
}

// clickPath says whether a click in the app named reaches it behind other
// windows, and if not, why it goes on the screen instead.
func (a *agentSession) clickPath(ctx context.Context, name string) (App, bool, string, error) {
	if a.apps == nil {
		return App{}, false, "", ErrNoApps
	}
	apps, err := a.apps.Apps(ctx)
	if err != nil {
		return App{}, false, "", err
	}
	app, err := resolveApp(apps, name)
	if err != nil {
		return App{}, false, "", err
	}
	clicker, ok := a.session.(appClicker)
	switch {
	case app.Active:
		return app, false, oneLine(app.Name) + " is in front", nil
	case app.Chromium:
		return app, false, oneLine(app.Name) + " is built on Chromium, which ignores clicks from behind", nil
	case !ok:
		return app, false, "this computer can't click behind other windows", nil
	}
	if can, why := clicker.BackgroundClicks(); !can {
		return app, false, why, nil
	}
	return app, true, "", nil
}

// clickInApp clicks a point of an app's window: behind other windows when
// it can, which leaves the pointer and the app in front alone; otherwise on
// the screen, bringing the app forward first. The answer names the path.
func (a *agentSession) clickInApp(ctx context.Context, action AgentAction) (AgentResult, error) {
	click := appClicks[action.Action]
	app, background, why, err := a.clickPath(ctx, action.App)
	if err != nil {
		return AgentResult{}, err
	}
	p, err := a.appPoint(app, action.Action, action.Coordinate)
	if err != nil {
		return AgentResult{}, err
	}
	if background {
		var window AppWindow
		for _, w := range app.Windows {
			if p.In(w.Bounds) {
				window = w
				break
			}
		}
		if window.ID == 0 {
			return AgentResult{}, fmt.Errorf("[%d, %d] is not on a window of %s; its app_state or window screenshot gives points on it", action.Coordinate[0], action.Coordinate[1], oneLine(app.Name))
		}
		// A click can open a menu, which takes the keyboard from the person's
		// window: guard it from here.
		endGuard := a.guardKey(ctx, app)
		// A plain click on something the app can press is pressed through
		// accessibility, which an app behind others acts on for sure.
		if presser, ok := a.apps.(appPresser); ok && click == appClicks["left_click"] {
			what, pressed, err := presser.PressAt(ctx, app.PID, p.X, p.Y)
			if err != nil {
				endGuard()
				return AgentResult{}, err
			}
			if pressed {
				a.mu.Lock()
				a.actedLocked(time.Time{})
				a.mu.Unlock()
				return AgentResult{Text: fmt.Sprintf("Pressed %s at that point in %s, behind other windows (path: accessibility press); it and the pointer stayed where they were.%s Read it with app_state to see the result.", what, oneLine(app.Name), endGuard())}, nil
			}
		}
		before, haveBefore := a.witnessBefore(ctx, app.PID)
		err := a.session.(appClicker).ClickTo(app.PID, window, p.X, p.Y, click.button, click.count)
		guarded := endGuard()
		a.mu.Lock()
		a.lastAppClick = time.Now()
		a.shared.noteAppClick(a.lastAppClick)
		a.mu.Unlock()
		if err != nil {
			return AgentResult{}, fmt.Errorf("The click was not sent: %w. Nothing was changed; use an element id, or bring_forward when nobody is using the computer", err)
		}
		a.mu.Lock()
		a.actedLocked(time.Time{})
		a.mu.Unlock()
		return AgentResult{Text: fmt.Sprintf("Sent a click to %s behind other windows (path: SkyLight); it and the pointer stayed where they were.%s %s", oneLine(app.Name), guarded, a.effect(ctx, app, "click", before, haveBefore))}, nil
	}
	return a.onScreenInApp(ctx, action, app, "Clicked", why)
}

// appPoint places a point the agent gave on the screenshot: on the screen, or
// for an app on the agent display (off the screenshot) on its own window
// screenshot, counted from the window's corner.
func (a *agentSession) appPoint(app App, action string, c []int) (image.Point, error) {
	if len(c) != 2 {
		return image.Point{}, fmt.Errorf("%s needs coordinate [x, y] on the screenshot", action)
	}
	a.mu.Lock()
	p := image.Pt(int(float64(c[0])*a.scale+0.5), int(float64(c[1])*a.scale+0.5))
	inside := p.In(a.latest.Rect)
	a.mu.Unlock()
	if a.isParked(app.PID) && len(app.Windows) > 0 {
		window := app.Windows[0]
		p = window.Bounds.Min.Add(p)
		if !p.In(window.Bounds) {
			return image.Point{}, fmt.Errorf("[%d, %d] is outside %s's window screenshot (it is %d x %d)", c[0], c[1], oneLine(app.Name), int(float64(window.Bounds.Dx())/a.scaleNow()+0.5), int(float64(window.Bounds.Dy())/a.scaleNow()+0.5))
		}
		return p, nil
	}
	if !inside {
		return image.Point{}, fmt.Errorf("[%d, %d] is outside the screenshot", c[0], c[1])
	}
	return p, nil
}

// onScreenInApp does an action of the screen on an app that can't take it
// behind other windows: the app comes forward first, and the answer says why.
func (a *agentSession) onScreenInApp(ctx context.Context, action AgentAction, app App, verb, why string) (AgentResult, error) {
	text := verb + " on the screen (path: screen pointer"
	if !app.Active {
		raiser, ok := a.apps.(appRaiser)
		if !ok {
			return AgentResult{}, ErrNoApps
		}
		if err := raiser.RaiseApp(ctx, app.PID); err != nil {
			return AgentResult{}, err
		}
		select {
		case <-time.After(elementSettle):
		case <-ctx.Done():
			return AgentResult{}, ctx.Err()
		}
		text += ", after bringing " + oneLine(app.Name) + " to the front"
	}
	screen := action
	screen.App = ""
	if err := a.input(screen, 0, false); err != nil {
		return AgentResult{}, err
	}
	a.mu.Lock()
	a.actedLocked(time.Time{})
	a.mu.Unlock()
	return AgentResult{Text: text + "; not behind other windows: " + why + "). Take a screenshot to see the result."}, nil
}

// dragInApp drags in an app's window from one point to another: behind other
// windows when it can, without the pointer, bringing the app forward or making
// it the active app; otherwise on the screen, after bringing the app forward.
func (a *agentSession) dragInApp(ctx context.Context, action AgentAction) (AgentResult, error) {
	app, background, why, err := a.clickPath(ctx, action.App)
	if err != nil {
		return AgentResult{}, err
	}
	if len(action.StartCoordinate) != 2 || len(action.Coordinate) != 2 {
		return AgentResult{}, errors.New("left_click_drag needs start_coordinate and coordinate")
	}
	if !background {
		return a.onScreenInApp(ctx, action, app, "Dragged", why)
	}
	dragger, ok := a.session.(appDragger)
	if !ok {
		return a.onScreenInApp(ctx, action, app, "Dragged", "this computer can't drag behind other windows")
	}
	start, err := a.appPoint(app, action.Action, action.StartCoordinate)
	if err != nil {
		return AgentResult{}, err
	}
	end, err := a.appPoint(app, action.Action, action.Coordinate)
	if err != nil {
		return AgentResult{}, err
	}
	var window AppWindow
	for _, w := range app.Windows {
		if start.In(w.Bounds) {
			window = w
			break
		}
	}
	if window.ID == 0 {
		return AgentResult{}, fmt.Errorf("%v is not on a window of %s; its app_state or window screenshot gives points on it", action.StartCoordinate, oneLine(app.Name))
	}
	if !end.In(window.Bounds) {
		return AgentResult{}, fmt.Errorf("%v is outside the window the drag starts in; a drag behind other windows stays inside one window of %s", action.Coordinate, oneLine(app.Name))
	}
	before, haveBefore := a.witnessBefore(ctx, app.PID)
	endGuard := a.guardKey(ctx, app)
	err = dragger.DragTo(app.PID, window, start.X, start.Y, end.X-start.X, end.Y-start.Y)
	guarded := endGuard()
	a.mu.Lock()
	a.lastAppClick = time.Now()
	a.shared.noteAppClick(a.lastAppClick)
	a.mu.Unlock()
	if err != nil {
		return AgentResult{}, fmt.Errorf("The drag was not sent: %w. Nothing was changed; use an element id, or bring_forward when nobody is using the computer", err)
	}
	a.mu.Lock()
	a.actedLocked(time.Time{})
	a.mu.Unlock()
	return AgentResult{Text: fmt.Sprintf("Sent a drag to %s behind other windows (path: SkyLight, the app stays inactive); it and the pointer stayed where they were.%s %s", oneLine(app.Name), guarded, a.effect(ctx, app, "drag", before, haveBefore))}, nil
}

// listApps lists the apps an agent can read and act on.
func (a *agentSession) listApps(ctx context.Context) (AgentResult, error) {
	if a.apps == nil {
		return AgentResult{}, ErrNoApps
	}
	apps, err := a.apps.Apps(ctx)
	if err != nil {
		return AgentResult{}, err
	}
	return AgentResult{Text: formatApps(apps)}, nil
}

// appState reads one app, in front or not, and gives its elements ids. The
// previous read's ids end here.
func (a *agentSession) appState(ctx context.Context, name string, scope appScope) (AgentResult, error) {
	if a.apps == nil {
		return AgentResult{}, ErrNoApps
	}
	apps, err := a.apps.Apps(ctx)
	if err != nil {
		return AgentResult{}, err
	}
	app, err := resolveApp(apps, name)
	if err != nil {
		return AgentResult{}, err
	}
	a.appMu.Lock()
	defer a.appMu.Unlock()
	return a.readAppLocked(ctx, app, scope)
}

// numberLocked gives a new read's elements their ids: an element still the
// same live element as in the latest read keeps its id, and any other gets
// one never given out before, so an old id never comes to mean another
// element. Callers hold appMu, with the latest read not yet released.
func (a *agentSession) numberLocked(tree *ElementTree) {
	same, _ := a.apps.(elementIdentity)
	previous := map[uintptr][]int{}
	if same != nil && a.tree != nil && a.tree.PID == tree.PID {
		for i, e := range a.tree.Elements {
			h := same.ElementHash(e)
			previous[h] = append(previous[h], i)
		}
	}
	tree.IDs = make([]int, len(tree.Elements))
	kept := map[int]bool{}
	for i, e := range tree.Elements {
		id := 0
		if same != nil {
			for _, j := range previous[same.ElementHash(e)] {
				if old := a.tree.id(j); !kept[old] && same.SameElement(a.tree.Elements[j], e) {
					id = old
					break
				}
			}
		}
		if id == 0 {
			id = int(a.ids.Add(1))
		}
		kept[id] = true
		tree.IDs[i] = id
	}
}

// swapTreeLocked reads app again and makes it the agent's latest read, whose
// ids element actions name; it gives back the read it replaces, if any, whose
// text can be compared but whose handles are released. Callers hold appMu.
func (a *agentSession) swapTreeLocked(ctx context.Context, app App) (previous *ElementTree, tree ElementTree, err error) {
	tree, err = a.apps.ReadApp(ctx, app.PID, elementsRead)
	if err != nil {
		return nil, ElementTree{}, a.gone(ctx, app, err)
	}
	a.numberLocked(&tree)
	if a.tree != nil {
		previous = a.tree
		a.apps.Release(*a.tree)
	}
	a.tree, a.treeApp = &tree, app
	return previous, tree, nil
}

// readAppLocked replaces the agent's latest read; callers hold appMu.
func (a *agentSession) readAppLocked(ctx context.Context, app App, scope appScope) (AgentResult, error) {
	_, tree, err := a.swapTreeLocked(ctx, app)
	if err != nil {
		return AgentResult{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	text, stats, err := formatAppTree(app, tree, a.latest.Rect, a.toAgent, scope)
	if err != nil {
		return AgentResult{}, err
	}
	return AgentResult{Text: text, rows: stats.rows, truncated: stats.truncated}, nil
}

// elementSettle lets an app redraw where it can't be fingerprinted (see
// settleApp), and after a window is raised for a click.
var elementSettle = 300 * time.Millisecond

// actOnElement does one thing to an element of the latest read, in the
// background, and answers with the app read again.
func (a *agentSession) actOnElement(ctx context.Context, action AgentAction) (AgentResult, error) {
	actor, ok := a.apps.(appActor)
	if !ok {
		return AgentResult{}, ErrNoApps
	}
	a.appMu.Lock()
	defer a.appMu.Unlock()
	if a.tree == nil {
		return AgentResult{}, errors.New("read an app with app_state first")
	}
	if action.Element == 0 && action.Match != nil {
		id, err := a.tree.match(*action.Match, true)
		if err != nil {
			return AgentResult{}, err
		}
		action.Element = id
	}
	index := a.tree.index(action.Element)
	if index < 0 {
		if action.Element >= 1 && int64(action.Element) <= a.ids.Load() {
			return AgentResult{}, fmt.Errorf("%w ([%d] isn't in the latest read: the element it named is gone, or was in another app)", ErrStaleElement, action.Element)
		}
		return AgentResult{}, fmt.Errorf("there is no element [%d] in the last app_state", action.Element)
	}
	e := a.tree.Elements[index]
	if strings.EqualFold(strings.TrimSpace(action.ElementAction), "read") {
		return a.readValue(ctx, e, action.Element)
	}
	intent := intentOf(e, action.ElementAction, action.Text)
	if intent.skip != "" {
		return AgentResult{Text: fmt.Sprintf("Nothing to do: [%d] is %s. Delivery: not needed.", action.Element, intent.skip)}, nil
	}
	asked := action.ElementAction
	if intent.action != "" {
		asked = intent.action
	}
	name, err := elementAction(e, asked)
	if err != nil {
		return AgentResult{}, err
	}
	a.noteTarget(e.Frame)
	chosen := ""
	// Listen to the app before acting, so its first notification isn't missed.
	var watch AppWatch
	if watcher, ok := a.apps.(appWatcher); ok && axObserverOn {
		if w, err := watcher.WatchApp(a.treeApp.PID); err == nil {
			watch = w
			defer w.Close()
		}
	}
	// An accessibility action posts no input event, so it leaves the
	// agent's last event as it was. An app behind the person's window that
	// opens a menu would take the keyboard from it: the guard stands for that.
	endGuard := a.guardKey(ctx, a.treeApp)
	chooser, canChoose := a.apps.(popupChooser)
	if canChoose && e.Role == "AXPopUpButton" && name == "set_value" {
		// A pop-up's items exist only while its menu is open: choose in one
		// step, so the menu is open for as short a time as the app needs.
		var choice PopupChoice
		if choice, err = chooser.ChoosePopupItem(ctx, e, intent.text); err == nil {
			intent.wantValue = choice.Title
			chosen = fmt.Sprintf(" Chose %q from the pop-up in one step; its menu was open for %d ms.", choice.Title, choice.Open.Milliseconds())
		}
	} else {
		err = actor.ActOnElement(ctx, e, name, intent.text)
	}
	guarded := endGuard()
	if err != nil {
		return AgentResult{}, notDelivered(a.gone(ctx, a.treeApp, err))
	}
	if canChoose && e.Role == "AXPopUpButton" && (name == "AXPress" || name == "AXShowMenu") {
		chosen = " That opened the pop-up's menu and it stays open until an item is chosen. Choose with set_value and the item's title: it takes the item and closes the menu."
	}
	announced := false
	if watch != nil {
		var err error
		if announced, err = waitQuiet(ctx, watch.Events(), watchFirst, watchQuiet, watchMax); err != nil {
			return AgentResult{}, err
		}
	}
	// Accessibility values change as the action runs, so read at once, not
	// after a wait. The app's fingerprint before and after that read says
	// whether it was still changing; if it was, or nothing differs from
	// before the action (the app may only be slow), wait for quiet and look
	// again. Where an app can't be fingerprinted, a short wait comes first.
	app := a.treeApp
	printer, _ := a.apps.(appPrinter)
	var before AppPrint
	known := false
	if printer != nil {
		var perr error
		before, perr = printer.PrintApp(ctx, app.PID)
		known = perr == nil
	} else if err := a.sleep(ctx, settleFast); err != nil {
		return AgentResult{}, err
	}
	previous, tree, err := a.swapTreeLocked(ctx, app)
	if err != nil {
		return AgentResult{Text: "Done; reading the app again failed: " + err.Error()}, nil
	}
	changing := false
	if known {
		now, perr := printer.PrintApp(ctx, app.PID)
		changing = perr != nil || now != before
	}
	unchanged := false
	if previous != nil {
		a.mu.Lock()
		unchanged = len(changedRows(appRows(*previous, a.latest.Rect, a.toAgent), appRows(tree, a.latest.Rect, a.toAgent))) == 0
		a.mu.Unlock()
	}
	// An action whose result is already read back as asked (the field holds
	// what was set, the box is in the state asked) needs no second look even
	// if nothing differs from before: it was already so.
	if unchanged && !changing {
		if i := tree.index(action.Element); i >= 0 && strings.HasPrefix(intent.delivery(&tree.Elements[i]), "Delivery: verified") {
			unchanged = false
		}
	}
	// An app that announced its change and went quiet is read once; one that
	// announced nothing falls back to the fingerprint and the second look.
	if announced {
		changing = false
	}
	if changing || unchanged {
		first := settleFirst
		if changing {
			first = 0
		}
		if err := a.settleApp(ctx, app.PID, first); err != nil {
			return AgentResult{}, err
		}
		if _, again, err := a.swapTreeLocked(ctx, app); err == nil {
			tree = again
		}
	}
	var after *Element
	if i := tree.index(action.Element); i >= 0 {
		after = &tree.Elements[i]
	}
	did := fmt.Sprintf("Done: %s on [%d]. %s%s%s ", strings.TrimPrefix(name, "AX"), action.Element, intent.delivery(after), chosen, guarded)
	a.mu.Lock()
	defer a.mu.Unlock()
	// What changed is the answer, unless it would mislead or save little;
	// then the whole app, as app_state gives it.
	why := "there was no earlier read"
	if previous != nil {
		beforeRows := appRows(*previous, a.latest.Rect, a.toAgent)
		afterRows := appRows(tree, a.latest.Rect, a.toAgent)
		var text string
		var stats readStats
		var ok bool
		// Only a value that was set rebuilds what lies under its element.
		collapse := 0
		if name == "set_value" {
			collapse = action.Element
		}
		if text, stats, why, ok = diffAnswer(*previous, tree, beforeRows, afterRows, collapse); ok {
			return AgentResult{Text: did + text, rows: stats.rows, diff: true}, nil
		}
	}
	text, stats, _ := formatAppTree(app, tree, a.latest.Rect, a.toAgent, appScope{})
	return AgentResult{Text: did + "The whole app now (" + why + "):\n" + text, rows: stats.rows, truncated: stats.truncated}, nil
}

// readValue gives one element's whole value, up to valueRead characters,
// for checking what a field or document holds. Callers hold appMu.
func (a *agentSession) readValue(ctx context.Context, e Element, id int) (AgentResult, error) {
	reader, ok := a.apps.(valueReader)
	if !ok {
		return AgentResult{}, ErrNoApps
	}
	if e.secureField() {
		return AgentResult{}, errors.New("a password field's value is never read")
	}
	value, length, err := reader.ReadValue(ctx, e, valueRead)
	if err != nil {
		return AgentResult{}, a.gone(ctx, a.treeApp, err)
	}
	what := strings.TrimPrefix(e.Role, "AX")
	if e.Title != "" {
		what += fmt.Sprintf(" %q", oneLine(e.Title))
	}
	if length == 0 {
		return AgentResult{Text: fmt.Sprintf("[%d] %s holds no text.", id, what)}, nil
	}
	text := fmt.Sprintf("[%d] %s holds %d characters", id, what, length)
	if length > valueRead {
		text += fmt.Sprintf("; the first %d", valueRead)
	}
	return AgentResult{Text: text + ":\n" + value}, nil
}

// frontWatch is how long after choosing a menu item an app that takes the
// front is looked for; on a Mac it does so within milliseconds.
var frontWatch = 400 * time.Millisecond

// frontApp is the app in front now, named from apps where it is listed.
func (a *agentSession) frontApp(ctx context.Context, apps []App) App {
	reader, ok := a.apps.(frontReader)
	if !ok {
		return App{}
	}
	pid, err := reader.FrontPID(ctx)
	if err != nil || pid == 0 {
		return App{}
	}
	for _, app := range apps {
		if app.PID == pid {
			return app
		}
	}
	return App{Name: "pid " + strconv.Itoa(pid), PID: pid}
}

// giveFrontBack undoes app taking the front from before when one of its
// menu items was chosen behind other windows, as a Mac app may do for a
// menu command chosen through accessibility: the person's app, and their
// typing, would go to it. Bringing an app forward is only ever asked for,
// with bring_forward. The answer says what happened.
func (a *agentSession) giveFrontBack(ctx context.Context, app, before App) string {
	reader, ok := a.apps.(frontReader)
	raiser, canRaise := a.apps.(appRaiser)
	if !ok || !canRaise || before.PID == 0 || before.PID == app.PID {
		return ""
	}
	deadline := time.Now().Add(frontWatch)
	for {
		if front, err := reader.FrontPID(ctx); err == nil && front == app.PID {
			if err := raiser.RaiseApp(ctx, before.PID); err != nil {
				return fmt.Sprintf(" Choosing it brought %s to the front, and the front couldn't be given back to %s: %v.", oneLine(app.Name), oneLine(before.Name), err)
			}
			return fmt.Sprintf(" Choosing it brought %s to the front; the front was given back to %s.", oneLine(app.Name), oneLine(before.Name))
		}
		if !time.Now().Before(deadline) {
			return ""
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return ""
		}
	}
}

// bringForward brings an app to the front, for keys it ignores behind other
// windows. That takes the front from the person's app, so it waits for them
// as anything on the screen does, and is only ever asked for.
func (a *agentSession) bringForward(ctx context.Context, name string) (AgentResult, error) {
	raiser, ok := a.apps.(appRaiser)
	if !ok || a.apps == nil {
		return AgentResult{}, ErrNoApps
	}
	if strings.TrimSpace(name) == "" {
		return AgentResult{}, errors.New("bring_forward needs app")
	}
	apps, err := a.apps.Apps(ctx)
	if err != nil {
		return AgentResult{}, err
	}
	app, err := resolveApp(apps, name)
	if err != nil {
		return AgentResult{}, err
	}
	if app.Active {
		return AgentResult{Text: fmt.Sprintf("%s is already in front.", oneLine(app.Name))}, nil
	}
	// An app on the agent display comes back to the person's screen first.
	a.unpark(app.PID)
	if err := raiser.RaiseApp(ctx, app.PID); err != nil {
		return AgentResult{}, a.gone(ctx, app, err)
	}
	a.mu.Lock()
	a.actedLocked(time.Time{})
	a.mu.Unlock()
	return AgentResult{Text: fmt.Sprintf("Brought %s to the front: keys sent to it now reach it as a person's would.", oneLine(app.Name))}, nil
}

// appGoneError is an app that quit, or closed its last window, since it was
// read. Its elements are gone with it.
type appGoneError struct{ app App }

func (e appGoneError) Error() string {
	return fmt.Sprintf("%s (pid %d) quit or closed its windows since it was read; open it with open_app, then read it again", oneLine(e.app.Name), e.app.PID)
}

func (e appGoneError) Is(target error) bool { return target == ErrStaleElement }

// gone explains a failed read of app, or action on one of its elements,
// when the app is no longer there: an app that has quit can't answer, which
// accessibility reports as an app that didn't answer in time.
func (a *agentSession) gone(ctx context.Context, app App, err error) error {
	if errors.Is(err, ErrPermissions) || ctx.Err() != nil {
		return err
	}
	apps, listErr := a.apps.Apps(ctx)
	if listErr != nil {
		return err
	}
	for _, running := range apps {
		if running.PID == app.PID {
			return err
		}
	}
	return appGoneError{app}
}

// releaseTree lets go of the latest read's elements, when the agent ends.
func (a *agentSession) releaseTree() {
	a.appMu.Lock()
	defer a.appMu.Unlock()
	if a.tree != nil {
		a.apps.Release(*a.tree)
		a.tree = nil
	}
}

// appOpenWait bounds how long open_app waits for the app's window.
var appOpenWait = 10 * time.Second

// openApp opens an app that isn't running, behind the one in front, and
// waits for it to show up in apps. Opening one never touches the pointer
// or keyboard, so it doesn't wait for a person.
func (a *agentSession) openApp(ctx context.Context, name string) (AgentResult, error) {
	opener, ok := a.apps.(appOpener)
	if !ok {
		return AgentResult{}, ErrNoApps
	}
	name = strings.TrimSpace(name)
	if err := checkAppName(name); err != nil {
		return AgentResult{}, err
	}
	before, err := a.apps.Apps(ctx)
	if err != nil {
		return AgentResult{}, err
	}
	if app, err := resolveApp(before, name); err == nil {
		return AgentResult{Text: fmt.Sprintf("%s is already open (pid %d); read it with app_state.", oneLine(app.Name), app.PID)}, nil
	}
	known := map[int]bool{}
	for _, app := range before {
		known[app.PID] = true
	}
	if err := opener.OpenApp(ctx, name); err != nil {
		return AgentResult{}, err
	}
	deadline := time.Now().Add(appOpenWait)
	for {
		if apps, err := a.apps.Apps(ctx); err == nil {
			// The new app by its name or bundle id, or the one new app: a
			// Mac lists apps by their localized names.
			var found []App
			for _, app := range apps {
				if !known[app.PID] {
					found = append(found, app)
				}
			}
			if app, err := resolveApp(found, name); err == nil {
				found = []App{app}
			}
			if len(found) == 1 {
				app := found[0]
				where := "behind the app in front"
				if app.Active {
					where = "and " + systemName + " brought it to the front"
				}
				return AgentResult{Text: fmt.Sprintf("Opened %s (pid %d) %s; read it with app_state.", oneLine(app.Name), app.PID, where)}, nil
			}
		}
		if time.Now().After(deadline) {
			return AgentResult{Text: fmt.Sprintf("Asked "+systemName+" to open %s, but no new app has shown a window yet. It may still be starting, or be running with no window open: look with apps.", oneLine(name))}, nil
		}
		select {
		case <-ctx.Done():
			return AgentResult{}, ctx.Err()
		case <-a.ctx.Done():
			return AgentResult{}, context.Cause(a.ctx)
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// personSeenLocked is when the person last used each part of the computer
// after the agent's own events and after since: at the computer itself, or
// through Watch. Zero for a kind they did not use.
func (a *agentSession) personSeenLocked(since time.Time) [inputKinds]time.Time {
	var seen [inputKinds]time.Time
	if a.presence != nil {
		for kind, at := range a.presence().Input {
			if at.IsZero() || !at.After(since) {
				continue
			}
			if a.shared != nil {
				if !a.shared.ownAt(InputKind(kind), at) {
					seen[kind] = at
				}
				continue
			}
			own := a.lastPost
			switch InputKind(kind) {
			case InputKey:
				own = later(own, a.lastAppKey)
			case InputClick:
				own = later(own, a.lastAppClick)
			}
			if at.After(own.Add(personMargin)) {
				seen[kind] = at
			}
		}
	}
	a.inMu.Lock()
	for kind, at := range a.watched {
		if at.After(since) && at.After(seen[kind]) {
			seen[kind] = at
		}
	}
	a.inMu.Unlock()
	// What any agent has seen of the person counts for this one too.
	for kind, at := range a.shared.notePerson(seen) {
		if at.After(since) && at.After(seen[kind]) {
			seen[kind] = at
		}
	}
	return seen
}

func anySeen(seen [inputKinds]time.Time) bool {
	for _, at := range seen {
		if !at.IsZero() {
			return true
		}
	}
	return false
}

// sampleInput looks at the person's input while the session lives, so that what
// they did is kept even if the agent's own events later become the last input
// of that kind (the system reports only the latest time per kind). It skips a
// beat rather than wait for an action that holds the session.
func (a *agentSession) sampleInput() {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-tick.C:
		}
		if !a.mu.TryLock() {
			continue
		}
		a.notePendingLocked(a.personSeenLocked(a.toldAt))
		a.mu.Unlock()
	}
}

// notePendingLocked keeps what the person did, to tell the agent later.
func (a *agentSession) notePendingLocked(seen [inputKinds]time.Time) {
	for kind, at := range seen {
		if at.After(a.pending[kind]) {
			a.pending[kind] = at
		}
	}
}

// beginAction is the start of an action on the screen: it notes what the
// person did since the agent last heard, before the agent's own events can hide
// it, and lets go of a button the agent left down between actions when they
// did, so it is not pressed under their hand. Nothing waits or is refused; the
// agent hears of both with the answer.
func (a *agentSession) beginAction() {
	a.mu.Lock()
	defer a.mu.Unlock()
	seen := a.personSeenLocked(a.toldAt)
	a.notePendingLocked(seen)
	if a.buttons != 0 && anySeen(seen) {
		a.letGoLocked()
		a.cut = "The button you were holding down was let go because they used the computer, so your drag or press ended there."
	}
	a.actionAt, a.during = time.Now(), false
}

// heard is what to tell the agent about the person's input since it last
// heard, or "" when there was none. It does not pause anything: the agent
// reads the screen again and judges whether it matters.
func (a *agentSession) heard() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	a.notePendingLocked(a.personSeenLocked(a.toldAt))
	seen := a.pending
	cut := a.cut
	if !anySeen(seen) && cut == "" {
		return ""
	}
	a.toldAt, a.cut = now, ""
	a.pending = [inputKinds]time.Time{}
	var did []string
	newest := time.Time{}
	for kind, at := range seen {
		if at.IsZero() {
			continue
		}
		did = append(did, InputKind(kind).String())
		if at.After(newest) {
			newest = at
		}
	}
	var b strings.Builder
	if len(did) > 0 {
		fmt.Fprintf(&b, "The person used this computer's own keyboard or pointer while you held the screen (%s, the last %s). They may have tapped by mistake or typed something private you cannot see.", strings.Join(did, ", "), roundAgo(now.Sub(newest)))
		if a.during {
			b.WriteString(" Some of it landed while your action was running.")
		}
		b.WriteString(" The pointer may have moved and the window in front may have changed: take a screenshot and judge whether it matters before you go on.")
	}
	if cut != "" {
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		b.WriteString(cut)
	}
	a.during = false
	return b.String()
}

func roundAgo(d time.Duration) string {
	if d < 2*time.Second {
		return "just now"
	}
	return strconv.Itoa(int(d.Seconds())) + " s ago"
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// watchInput records the person's input through Watch: it is the person's, not
// the agent's, so it is told like input at the computer and never pauses.
func (a *agentSession) watchInput(kind InputKind) {
	a.inMu.Lock()
	a.watched[kind] = time.Now()
	a.watchedN[kind]++
	a.inMu.Unlock()
}

func (a *agentSession) letGoLocked() {
	if a.buttons != 0 {
		_ = a.session.Pointer(a.pointer.X, a.pointer.Y, 0)
		a.buttons = 0
		a.lastPost = time.Now()
		a.shared.notePointerPost(a.lastPost)
	}
}

// capture keeps the newest frame so a screenshot never waits for a change.
func (a *agentSession) capture() {
	var seq uint64
	first := true
	for {
		frame, err := a.session.Frame(a.ctx, seq)
		got := time.Now()
		a.mu.Lock()
		if err != nil {
			// A dead capture ends the agent's control at once, so its next
			// action starts a new one, which wakes the display.
			if a.ctx.Err() == nil {
				a.cancel(err)
			}
			a.frameErr = err
			if first {
				close(a.ready)
			}
			close(a.changed)
			a.mu.Unlock()
			return
		}
		seq = frame.Seq
		if a.latest == nil || a.latest.Rect != frame.Image.Rect {
			a.latest = image.NewRGBA(frame.Image.Rect)
		}
		copy(a.latest.Pix, frame.Image.Pix)
		a.latestAt = got
		if !frame.At.IsZero() && frame.At.Before(got) {
			a.latestAt = frame.At
		}
		a.seq++
		close(a.changed)
		a.changed = make(chan struct{})
		if first {
			close(a.ready)
			first = false
		}
		a.mu.Unlock()
	}
}

func (a *agentSession) act(ctx context.Context, action AgentAction, background bool) (result AgentResult, err error) {
	if namesMirror(action.App) {
		return AgentResult{}, ErrMirrorForIPhoneTools
	}
	select {
	case <-a.ready:
	case <-time.After(agentFirstFrame):
		return AgentResult{}, errors.New("the screen did not answer in time")
	case <-ctx.Done():
		return AgentResult{}, ctx.Err()
	}
	if err := context.Cause(a.ctx); err != nil {
		return AgentResult{}, err
	}
	if ctx.Err() != nil {
		return AgentResult{}, context.Cause(ctx)
	}
	a.markMu.Lock()
	a.used = time.Now()
	a.markMu.Unlock()
	a.mu.Lock()
	a.lastUse = time.Now()
	if a.frameErr != nil {
		err := a.frameErr
		a.mu.Unlock()
		return AgentResult{}, err
	}
	// The display can change size (another monitor, a new resolution).
	bounds := a.latest.Rect
	a.scale = max(1, float64(max(bounds.Dx(), bounds.Dy()))/AgentLongEdge)
	a.mu.Unlock()

	note, parkErr := a.maybePark(ctx, action)
	if parkErr != nil {
		return AgentResult{}, parkErr
	}
	if note != "" {
		defer func() {
			if err == nil && result.Text != "" {
				result.Text = note + " " + result.Text
			}
		}()
	}

	if changesSomething(action) {
		defer func() {
			if err == nil {
				a.noteStep()
			}
		}()
	}
	if _, click := appClicks[action.Action]; click && len(action.Coordinate) == 2 {
		a.mu.Lock()
		p := image.Pt(int(float64(action.Coordinate[0])*a.scale+0.5), int(float64(action.Coordinate[1])*a.scale+0.5))
		a.mu.Unlock()
		a.noteTarget(a.hitTarget(p))
	}

	switch action.Action {
	case "screenshot":
		if action.App != "" {
			return a.windowShot(ctx, action.App)
		}
		return a.screenshot(ctx)
	case "elements":
		return a.elements(ctx)
	case "apps":
		return a.listApps(ctx)
	case "open_app":
		return a.openApp(ctx, action.App)
	case "app_state":
		return a.appState(ctx, action.App, appScope{Under: action.Under, Depth: action.Depth, Match: action.Match, Interactive: action.Interactive})
	case "bring_forward":
		return a.bringForward(ctx, action.App)
	case "menu":
		return a.menuAction(ctx, action)
	case "element":
		return a.actOnElement(ctx, action)
	case "wait_for":
		return a.waitFor(ctx, action)
	case "expect":
		return a.expect(ctx, action)
	case "cursor_position":
		a.mu.Lock()
		x, y := a.toAgent(a.pointer)
		a.mu.Unlock()
		return AgentResult{Text: fmt.Sprintf("X=%d,Y=%d", x, y)}, nil
	case "wait":
		d := time.Duration(action.Duration * float64(time.Second))
		if d <= 0 || d > agentMaxWait {
			return AgentResult{}, fmt.Errorf("wait takes a duration between 0 and %d seconds", int(agentMaxWait/time.Second))
		}
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return AgentResult{}, ctx.Err()
		case <-a.ctx.Done():
			return AgentResult{}, context.Cause(a.ctx)
		}
		return a.screenshot(ctx)
	}
	if action.Action == "key" || action.Action == "hold_key" {
		if err := guardedKeys(action.Text); err != nil {
			return AgentResult{}, err
		}
	}
	if _, click := appClicks[action.Action]; click && action.App != "" {
		return a.clickInApp(ctx, action)
	}
	if action.Action == "left_click_drag" && action.App != "" {
		return a.dragInApp(ctx, action)
	}
	// Keys can go to one app, which stays where it is.
	pid := 0
	var keyApp App
	var keyBefore Witness
	var haveKeyBefore bool
	if action.App != "" {
		switch action.Action {
		case "type", "key", "hold_key":
		default:
			return AgentResult{}, fmt.Errorf("%s works on the screen; only clicks, left_click_drag, type, key and hold_key take an app", action.Action)
		}
		if _, ok := a.session.(appKeyer); !ok || a.apps == nil {
			return AgentResult{}, ErrNoApps
		}
		apps, err := a.apps.Apps(ctx)
		if err != nil {
			return AgentResult{}, err
		}
		app, err := resolveApp(apps, action.App)
		if err != nil {
			return AgentResult{}, err
		}
		pid = app.PID
		// A shortcut is the app's menu item: chosen through accessibility,
		// it works behind other windows, where an app may ignore keys.
		if shortcut, ok := menuShortcut(action.Text); ok && action.Action == "key" {
			if presser, ok := a.apps.(menuPresser); ok {
				before := a.frontApp(ctx, apps)
				path, found, err := presser.PressMenuKey(ctx, pid, shortcut)
				var off menuItemOff
				if errors.As(err, &off) && !app.Active {
					// Close is off behind other windows, but the window's own close
					// button works from there.
					if closer, ok := a.apps.(windowCloser); ok && isCloseWindow(shortcut) {
						if result, closeErr := closer.CloseKeyWindow(ctx, pid); closeErr == nil {
							a.mu.Lock()
							a.actedLocked(time.Time{})
							a.mu.Unlock()
							return AgentResult{Text: closeWindowText(app, result)}, nil
						} else {
							err = fmt.Errorf("%w; its close button wasn't pressed either: %v", err, closeErr)
						}
					}
					return AgentResult{}, fmt.Errorf("%w. Commands like this one are often off while the app isn't in front: bring_forward it when nobody is using the computer, then try again", err)
				}
				if err != nil {
					return AgentResult{}, a.gone(ctx, app, err)
				}
				if found {
					a.mu.Lock()
					a.actedLocked(time.Time{})
					a.mu.Unlock()
					text := fmt.Sprintf("Chose %s (%s) in %s's menus, without sending keys.", path, shortcut, oneLine(app.Name))
					return AgentResult{Text: text + a.giveFrontBack(ctx, app, before) + " Read it with app_state to see the result."}, nil
				}
			}
		}
		keyApp = app
		keyBefore, haveKeyBefore = a.witnessBefore(ctx, pid)
	}
	if why, at := a.stale(ctx, action); why != "" {
		// Decided on a screen that is no longer there: nothing is sent, and
		// the agent decides again on the screen as it is now.
		shot, err := a.screenshot(ctx)
		if err != nil {
			return AgentResult{}, err
		}
		if shot.frame != nil {
			a.frames.noteDropped(a.worker, at, shot.frame.id)
		}
		shot.Text = "Not done, nothing was sent: " + why + ". " + shot.Text + " Decide again on this one."
		shot.dropped = true
		return shot, nil
	}
	a.mu.Lock()
	if pid == 0 {
		a.noteBeforeInputLocked(a.pointsLocked(action)...)
	} else {
		a.before = nil
	}
	a.mu.Unlock()
	began := time.Now()
	if err := a.input(action, pid, background); err != nil {
		return AgentResult{}, err
	}
	a.mu.Lock()
	a.actedLocked(began)
	a.mu.Unlock()
	if pid != 0 {
		sent := "keys"
		prefix := "Sent it to " + oneLine(keyApp.Name) + "."
		if !keyApp.Active {
			prefix = "Sent it to " + oneLine(keyApp.Name) + " behind other windows."
		}
		return AgentResult{Text: prefix + " " + a.effect(ctx, keyApp, sent, keyBefore, haveKeyBefore)}, nil
	}
	if action.noShot {
		return AgentResult{Text: "Done."}, nil
	}
	// The answer is the screen once the action's change has drawn, so the
	// agent sees the result without another turn.
	shot, err := a.screenshot(ctx)
	if err != nil {
		if ctx.Err() != nil {
			// Ended (a Stop) while the screen drew: the input was sent, which the caller tells.
			return AgentResult{Text: "Done."}, nil
		}
		return AgentResult{}, err
	}
	shot.Text = "Done. " + shot.Text
	return shot, nil
}

// closeWindowText says what pressing a window's close button did.
func closeWindowText(app App, result CloseResult) string {
	name := oneLine(app.Name)
	title := oneLine(result.Title)
	if len(result.Sheet) == 0 {
		return fmt.Sprintf("Cmd+w is off while %s is behind other windows, so I pressed the close button of its key window %q instead, without bringing it forward. Read the app with app_state to see that it closed.", name, title)
	}
	return fmt.Sprintf("Cmd+w is off while %s is behind other windows, so I pressed the close button of its key window %q instead, without bringing it forward. The window did not close: it asks what to do with unsaved changes, with the buttons %s. Nothing was chosen. Read the app with app_state and press the button you mean by its id; only discard the document if your task said to.", name, title, strings.Join(quoteAll(result.Sheet), ", "))
}

func quoteAll(titles []string) []string {
	out := make([]string, len(titles))
	for i, t := range titles {
		out[i] = fmt.Sprintf("%q", t)
	}
	return out
}

// input performs one action on the screen; a pid sends its keys to that app
// alone. In the background a person's input doesn't interrupt it, and its
// keys don't count as the agent's own events, which would hide the person's.
func (a *agentSession) input(action AgentAction, pid int, background bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	send := a.session.Key
	if pid != 0 {
		keyer := a.session.(appKeyer)
		send = func(keysym uint32, down bool) error { return keyer.KeyTo(pid, keysym, down) }
	}
	// A person comes first, whether they use the screen from the app or use the
	// computer itself: every event first checks that the agent still has the
	// screen and nobody else is typing or pointing, and an interrupted action
	// lets go of what it holds, so no key or button stays pressed.
	var held []uint32
	var interrupted error
	var cutWhat string
	stopped := func() error {
		if a.ctx.Err() != nil {
			interrupted = context.Cause(a.ctx)
		} else if !background {
			if seen := a.personSeenLocked(a.actionAt); anySeen(seen) {
				a.notePendingLocked(seen)
				// The person's input is the agent's to hear about, not a reason
				// to stop, unless the action holds a button or keys: those are
				// let go, so nothing stays pressed under their hand.
				a.during = true
				if a.buttons != 0 || len(held) > 0 {
					switch {
					case a.buttons != 0:
						cutWhat = "Your drag or button press was interrupted: they used the computer, so the button you held was let go and the rest of the action did not run."
					default:
						cutWhat = "Your key hold was interrupted: they used the computer, so the keys you held were let go and the rest of the action did not run."
					}
					interrupted = errPersonInterrupted
				}
			}
		}
		return interrupted
	}
	defer func() {
		if interrupted == nil {
			return
		}
		for i := len(held) - 1; i >= 0; i-- {
			_ = send(held[i], false)
			if !background {
				a.lastPost = time.Now()
				a.shared.noteKeyPost(a.lastPost)
			}
			if pid != 0 {
				a.lastAppKey = time.Now()
				a.shared.noteAppKey(a.lastAppKey)
			}
		}
		a.letGoLocked()
		if cutWhat != "" {
			a.cut = cutWhat
		}
	}()
	press := func(keysym uint32, down bool) error {
		if err := stopped(); err != nil {
			return err
		}
		err := send(keysym, down)
		if !background {
			a.lastPost = time.Now()
			a.shared.noteKeyPost(a.lastPost)
		}
		if pid != 0 {
			a.lastAppKey = time.Now()
			a.shared.noteAppKey(a.lastAppKey)
		}
		if err != nil {
			return err
		}
		if down {
			held = append(held, keysym)
		} else {
			for i := len(held) - 1; i >= 0; i-- {
				if held[i] == keysym {
					held = append(held[:i], held[i+1:]...)
					break
				}
			}
		}
		return nil
	}
	at := func(c []int) (image.Point, error) {
		if len(c) != 2 {
			return image.Point{}, fmt.Errorf("%s needs coordinate [x, y] on the screenshot", action.Action)
		}
		p := image.Pt(int(float64(c[0])*a.scale+0.5), int(float64(c[1])*a.scale+0.5))
		if !p.In(a.latest.Rect) {
			w, h := a.agentSize()
			return image.Point{}, fmt.Errorf("[%d, %d] is outside the %dx%d screenshot", c[0], c[1], w, h)
		}
		return p, nil
	}
	point := a.pointer
	if action.Coordinate != nil {
		p, err := at(action.Coordinate)
		if err != nil {
			return err
		}
		point = p
	}
	pointer := func(p image.Point, buttons uint8) error {
		if err := stopped(); err != nil {
			return err
		}
		a.pointer, a.buttons = p, buttons
		err := a.session.Pointer(p.X, p.Y, buttons)
		a.lastPost = time.Now()
		a.shared.notePointerPost(a.lastPost)
		return err
	}
	clicks := func(mask uint8, n int) error {
		if err := pointer(point, a.buttons&^mask); err != nil {
			return err
		}
		for i := 0; i < n; i++ {
			if err := pointer(point, a.buttons|mask); err != nil {
				return err
			}
			if err := pointer(point, a.buttons&^mask); err != nil {
				return err
			}
		}
		return nil
	}
	switch action.Action {
	case "mouse_move":
		if action.Coordinate == nil {
			return errors.New("mouse_move needs coordinate [x, y]")
		}
		return pointer(point, a.buttons)
	case "left_click":
		return clicks(1, 1)
	case "right_click":
		return clicks(4, 1)
	case "middle_click":
		return clicks(2, 1)
	case "double_click":
		return clicks(1, 2)
	case "triple_click":
		return clicks(1, 3)
	case "left_mouse_down":
		return pointer(point, a.buttons|1)
	case "left_mouse_up":
		return pointer(point, a.buttons&^1)
	case "left_click_drag":
		start, err := at(action.StartCoordinate)
		if err != nil {
			return errors.New("left_click_drag needs start_coordinate and coordinate")
		}
		if action.Coordinate == nil {
			return errors.New("left_click_drag needs start_coordinate and coordinate")
		}
		if err := pointer(start, 0); err != nil {
			return err
		}
		if err := pointer(start, 1); err != nil {
			return err
		}
		const steps = 8
		for i := 1; i <= steps; i++ {
			p := image.Pt(start.X+(point.X-start.X)*i/steps, start.Y+(point.Y-start.Y)*i/steps)
			if err := pointer(p, 1); err != nil {
				return err
			}
		}
		return pointer(point, 0)
	case "scroll":
		masks := map[string]uint8{"up": 8, "down": 16, "left": 32, "right": 64}
		mask, ok := masks[action.ScrollDirection]
		if !ok {
			return errors.New("scroll needs scroll_direction up, down, left or right")
		}
		amount := action.ScrollAmount
		if amount <= 0 {
			amount = 3
		}
		if amount > 50 {
			amount = 50
		}
		for i := 0; i < amount; i++ {
			if err := pointer(point, a.buttons|mask); err != nil {
				return err
			}
			if err := pointer(point, a.buttons&^mask); err != nil {
				return err
			}
		}
		return nil
	case "type":
		if action.Text == "" {
			return errors.New("type needs text")
		}
		for _, r := range action.Text {
			keysym := runeKeysym(r)
			if err := press(keysym, true); err != nil {
				return err
			}
			if err := press(keysym, false); err != nil {
				return err
			}
		}
		return nil
	case "key", "hold_key":
		keys, err := parseCombo(action.Text)
		if err != nil {
			return err
		}
		for _, k := range keys {
			if err := press(k, true); err != nil {
				return err
			}
		}
		if action.Action == "hold_key" {
			d := time.Duration(action.Duration * float64(time.Second))
			if d <= 0 || d > 10*time.Second {
				d = time.Second
			}
			// Held without a.mu released, so cleanup comes first on a stop;
			// a person's input ends the hold as well.
			tick := time.NewTicker(100 * time.Millisecond)
			defer tick.Stop()
			for deadline := time.Now().Add(d); time.Now().Before(deadline); {
				select {
				case <-tick.C:
				case <-a.ctx.Done():
				}
				if err := stopped(); err != nil {
					return err
				}
			}
		}
		for i := len(keys) - 1; i >= 0; i-- {
			if err := press(keys[i], false); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("unknown computer action %q", action.Action)
	}
}

// screenshot waits for the screen to settle after the last action, then
// returns the newest frame scaled to the agent's coordinates.
func (a *agentSession) screenshot(ctx context.Context) (AgentResult, error) {
	if err := a.settle(ctx); err != nil {
		return AgentResult{}, err
	}
	front := a.frontPID(ctx)
	a.mu.Lock()
	src := a.latest
	w, h := a.agentSize()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.ApproxBiLinear.Scale(dst, dst.Rect, src, src.Rect, xdraw.Src, nil)
	frame := &shownFrame{img: dst, scale: a.scale, bounds: src.Rect, front: front}
	a.mu.Unlock()
	if a.frames != nil {
		frame.id = a.frames.id()
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 70}); err != nil {
		return AgentResult{}, err
	}
	return AgentResult{
		Image: out.Bytes(), Width: w, Height: h, frame: frame,
		Text: fmt.Sprintf("Screenshot %dx%d, frame %d. Give coordinates on this image.", w, h, frame.id),
	}, nil
}

// windowShot is one app's front window, cut from the screen at the scale
// of a full screenshot, so a point on it is a point on the screen plus the
// window's corner.
func (a *agentSession) windowShot(ctx context.Context, name string) (AgentResult, error) {
	if a.apps == nil {
		return AgentResult{}, ErrNoApps
	}
	apps, err := a.apps.Apps(ctx)
	if err != nil {
		return AgentResult{}, err
	}
	app, err := resolveApp(apps, name)
	if err != nil {
		return AgentResult{}, err
	}
	if err := a.settle(ctx); err != nil {
		return AgentResult{}, err
	}
	if parker, ok := a.apps.(appParker); ok && a.isParked(app.PID) && !app.Window.Empty() {
		return a.parkedShot(ctx, parker, app)
	}
	a.mu.Lock()
	src := a.latest
	r := app.Window.Intersect(src.Rect)
	if r.Empty() {
		a.mu.Unlock()
		return AgentResult{}, fmt.Errorf("%s has no window on the screen (hidden, minimized or elsewhere); read it with app_state", app.Name)
	}
	x0, y0 := a.toAgent(r.Min)
	x1, y1 := a.toAgent(r.Max)
	w, h := max(1, x1-x0), max(1, y1-y0)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.ApproxBiLinear.Scale(dst, dst.Rect, src, r, xdraw.Src, nil)
	a.mu.Unlock()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 70}); err != nil {
		return AgentResult{}, err
	}
	text := fmt.Sprintf("%s's window, %dx%d. Its top left is (%d, %d) on a full screenshot: add that to a point here to click it.", oneLine(app.Name), w, h, x0, y0)
	if len(app.CoveredBy) > 0 {
		text += " Part of it is under " + strings.Join(app.CoveredBy, ", ") + ", which this picture shows instead; app_state reads it whole."
	}
	return AgentResult{Image: out.Bytes(), Width: w, Height: h, Text: text}, nil
}

// scaleNow is the screenshot scale.
func (a *agentSession) scaleNow() float64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.scale
}

// agentSize is the screenshot size; callers hold a.mu.
func (a *agentSession) agentSize() (int, int) {
	b := a.latest.Rect
	return int(float64(b.Dx())/a.scale + 0.5), int(float64(b.Dy())/a.scale + 0.5)
}

// toAgent converts a framebuffer point to screenshot pixels; callers hold a.mu.
func (a *agentSession) toAgent(p image.Point) (int, int) {
	return int(float64(p.X)/a.scale + 0.5), int(float64(p.Y)/a.scale + 0.5)
}

// runeKeysym is the X11 keysym of a typed character. The input layer types
// anything that is not a key on the keyboard as text, so every script works.
func runeKeysym(r rune) uint32 {
	switch r {
	case '\n', '\r':
		return 0xff0d
	case '\t':
		return 0xff09
	}
	if r >= 0x20 && r <= 0x7e {
		return uint32(r)
	}
	return 0x01000000 + uint32(r)
}

var comboKeys = map[string]uint32{
	"cmd": 0xffeb, "command": 0xffeb, "super": 0xffeb, "meta": 0xffeb, "win": 0xffeb,
	"shift": 0xffe1, "ctrl": 0xffe3, "control": 0xffe3, "alt": 0xffe9, "option": 0xffe9, "opt": 0xffe9,
	"return": 0xff0d, "enter": 0xff0d, "tab": 0xff09, "escape": 0xff1b, "esc": 0xff1b,
	"backspace": 0xff08, "delete": 0xffff, "space": 0x20, "home": 0xff50, "end": 0xff57,
	"left": 0xff51, "up": 0xff52, "right": 0xff53, "down": 0xff54,
	"page_up": 0xff55, "pageup": 0xff55, "page_down": 0xff56, "pagedown": 0xff56,
	"f1": 0xffbe, "f2": 0xffbf, "f3": 0xffc0, "f4": 0xffc1, "f5": 0xffc2, "f6": 0xffc3,
	"f7": 0xffc4, "f8": 0xffc5, "f9": 0xffc6, "f10": 0xffc7, "f11": 0xffc8, "f12": 0xffc9,
	"plus": '+', "minus": '-',
}

// parseCombo reads xdotool-style combos such as "cmd+shift+4" or "Return".
func parseCombo(combo string) ([]uint32, error) {
	combo = strings.TrimSpace(combo)
	if combo == "" {
		return nil, errors.New("key needs text, such as \"cmd+c\" or \"Return\"")
	}
	var keys []uint32
	for _, part := range strings.Split(combo, "+") {
		name := strings.ToLower(strings.TrimSpace(part))
		if k, ok := comboKeys[strings.ReplaceAll(name, " ", "_")]; ok {
			keys = append(keys, k)
			continue
		}
		runes := []rune(strings.TrimSpace(part))
		if len(runes) == 1 {
			r := runes[0]
			if r >= 'A' && r <= 'Z' {
				r += 'a' - 'A' // a combo names the key; shift is its own part
			}
			keys = append(keys, runeKeysym(r))
			continue
		}
		return nil, fmt.Errorf("unknown key %q in %q", part, combo)
	}
	return keys, nil
}

type auditLine struct {
	Time       time.Time `json:"time"`
	Worker     string    `json:"worker"`
	Action     string    `json:"action"`
	Coordinate []int     `json:"coordinate,omitempty"`
	Start      []int     `json:"start_coordinate,omitempty"`
	App        string    `json:"app,omitempty"`
	Element    int       `json:"element,omitempty"`
	Does       string    `json:"element_action,omitempty"`
	Keys       string    `json:"keys,omitempty"`
	TextLength int       `json:"text_length,omitempty"`
	TextHash   string    `json:"text_sha256,omitempty"`
	Error      string    `json:"error,omitempty"`
	// How fast and how big, to measure reading: Ms is the action's whole
	// time, waiting for a person included; Rows and Truncated are for a read
	// of an app; Bytes is the answer's text and picture. Counts, never content.
	Ms        int64 `json:"ms"`
	Rows      int   `json:"rows,omitempty"`
	Truncated bool  `json:"truncated,omitempty"`
	Bytes     int   `json:"bytes"`
	// Diff marks an element action answered with only what changed.
	Diff bool `json:"diff,omitempty"`
	// Dropped marks an action not sent because the screen changed where it
	// aimed since the picture it was decided on.
	Dropped bool `json:"dropped,omitempty"`
}

// audit records what an agent did, never what it typed or saw. started is
// when the action began, for its duration.
func (s *Service) audit(worker string, action AgentAction, result AgentResult, started time.Time, actErr error) {
	line := auditLine{Time: time.Now().UTC(), Worker: worker, Action: action.Action, Coordinate: action.Coordinate, Start: action.StartCoordinate, App: action.App,
		Element: action.Element, Does: action.ElementAction, Ms: time.Since(started).Milliseconds(),
		Rows: result.rows, Truncated: result.truncated, Bytes: len(result.Text) + len(result.Image), Diff: result.diff, Dropped: result.dropped}
	switch {
	case action.Action == "type", action.Action == "element" && action.Text != "":
		sum := sha256.Sum256([]byte(action.Text))
		line.TextLength, line.TextHash = len([]rune(action.Text)), hex.EncodeToString(sum[:8])
	case action.Action == "key", action.Action == "hold_key":
		line.Keys = action.Text
	}
	if actErr != nil {
		line.Error = actErr.Error()
	}
	raw, err := json.Marshal(line)
	if err != nil {
		return
	}
	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	path := filepath.Join(s.stateDir, "screen-agent-audit.jsonl")
	if !s.auditPruned {
		s.auditPruned = true
		pruneAudit(path, time.Now().Add(-agentAuditMaxAge))
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(raw, '\n'))
}

func pruneAudit(path string, before time.Time) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var kept []byte
	for _, line := range bytes.Split(raw, []byte("\n")) {
		var entry auditLine
		if len(line) == 0 || json.Unmarshal(line, &entry) != nil || entry.Time.Before(before) {
			continue
		}
		kept = append(append(kept, line...), '\n')
	}
	_ = os.WriteFile(path, kept, 0o600)
}

// witnessBefore reads an app's focus before an action sent to it, when the
// backend can.
func (a *agentSession) witnessBefore(ctx context.Context, pid int) (Witness, bool) {
	w, ok := a.apps.(appWitness)
	if !ok {
		return Witness{}, false
	}
	before, err := w.Witness(ctx, pid)
	return before, err == nil
}

// effectWait is how long an action to an app is given to show an effect.
var effectWait = 700 * time.Millisecond

// effect words what the app shows of an action sent to it (see Witness).
func (a *agentSession) effect(ctx context.Context, app App, sent string, before Witness, haveBefore bool) string {
	w, ok := a.apps.(appWitness)
	if !ok || !haveBefore {
		return effectLine(oneLine(app.Name), sent, before, Witness{}, false)
	}
	after, err := witnessAfter(ctx, w, app.PID, before, effectWait)
	if err != nil {
		after = Witness{}
	}
	return effectLine(oneLine(app.Name), sent, before, after, true)
}

// parkedShot is the window of an app on the agent display, from that
// display's own picture, at the scale of a full screenshot. Its points are
// counted from the window's corner.
func (a *agentSession) parkedShot(ctx context.Context, parker appParker, app App) (AgentResult, error) {
	img, err := parker.ParkedImage(ctx, app.Window)
	if err != nil {
		return AgentResult{}, fmt.Errorf("%s is on the agent display and its picture isn't available: %w; app_state reads it", oneLine(app.Name), err)
	}
	scale := a.scaleNow()
	w, h := max(1, int(float64(img.Bounds().Dx())/scale+0.5)), max(1, int(float64(img.Bounds().Dy())/scale+0.5))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.ApproxBiLinear.Scale(dst, dst.Rect, img, img.Bounds(), xdraw.Src, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 70}); err != nil {
		return AgentResult{}, err
	}
	return AgentResult{Image: out.Bytes(), Width: w, Height: h, Text: fmt.Sprintf("%s's window on the agent display, %dx%d. Click points for %s are on this picture, from its top left (0, 0).", oneLine(app.Name), w, h, oneLine(app.Name))}, nil
}

// sharedPosts is when any agent last posted input of each kind. An agent
// reads input it did not post as a person's; another agent's posts are not
// that. A nil *sharedPosts (an agent made apart from a Service) knows none.
type sharedPosts struct {
	mu       sync.Mutex
	post     time.Time
	appKey   time.Time
	appClick time.Time
	// person is when the person was seen using each part of the computer, by
	// any agent: one Worker's own events that follow must not hide it from
	// another that has not heard yet.
	person [inputKinds]time.Time
	// The agents' own events, kept for a while, so that a person's input is told
	// from one of theirs by when it came and not by whether an agent acted later:
	// an agent's own keys after the person's last one must not hide it.
	keyPosts, pointerPosts, appKeys, appClicks []time.Time
	// wakes are the spans in which a display wake-up may read as input.
	wakes [][2]time.Time
}

const ownHistory = 90 * time.Second

func keepRecent(ring []time.Time, at time.Time) []time.Time {
	ring = append(ring, at)
	cut := 0
	for cut < len(ring)-1 && time.Since(ring[cut]) > ownHistory {
		cut++
	}
	if over := len(ring) - cut - 2048; over > 0 {
		cut += over
	}
	return ring[cut:]
}

// noteWake records a span in which waking the display reads as input.
func (p *sharedPosts) noteWake(from, until time.Time) {
	if p != nil {
		p.mu.Lock()
		p.wakes = append(p.wakes, [2]time.Time{from, until})
		if len(p.wakes) > 16 {
			p.wakes = p.wakes[len(p.wakes)-16:]
		}
		p.mu.Unlock()
	}
}

// ownAt says whether an input of this kind at that time was an agent's own: the
// system counts an event a moment after it is posted, so an input that came
// within personMargin after one of theirs is theirs.
func (p *sharedPosts) ownAt(kind InputKind, at time.Time) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	near := func(ring []time.Time) bool {
		for i := len(ring) - 1; i >= 0; i-- {
			e := ring[i]
			if e.After(at.Add(50 * time.Millisecond)) {
				continue // later than this input
			}
			return at.Sub(e) <= personMargin // the nearest one before it
		}
		return false
	}
	// A key the agent posted can only explain a key, and a pointer event of
	// its own a click, move or scroll: a person's click just after the
	// agent's typing is the person's.
	switch kind {
	case InputKey:
		if near(p.keyPosts) || near(p.appKeys) {
			return true
		}
	case InputClick:
		if near(p.pointerPosts) || near(p.appClicks) {
			return true
		}
	default:
		if near(p.pointerPosts) {
			return true
		}
	}
	for _, w := range p.wakes {
		if !at.Before(w[0].Add(-50*time.Millisecond)) && !at.After(w[1].Add(personMargin)) {
			return true
		}
	}
	return false
}

// notePerson records what an agent saw of the person and returns what is known.
func (p *sharedPosts) notePerson(seen [inputKinds]time.Time) [inputKinds]time.Time {
	if p == nil {
		return seen
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for kind, at := range seen {
		if at.After(p.person[kind]) {
			p.person[kind] = at
		}
	}
	return p.person
}

type postTimes struct{ post, appKey, appClick time.Time }

func (p *sharedPosts) last() postTimes {
	if p == nil {
		return postTimes{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return postTimes{p.post, p.appKey, p.appClick}
}

func (p *sharedPosts) notePointerPost(at time.Time) {
	if p != nil {
		p.mu.Lock()
		p.post = later(p.post, at)
		p.pointerPosts = keepRecent(p.pointerPosts, at)
		p.mu.Unlock()
	}
}

func (p *sharedPosts) noteKeyPost(at time.Time) {
	if p != nil {
		p.mu.Lock()
		p.post = later(p.post, at)
		p.keyPosts = keepRecent(p.keyPosts, at)
		p.mu.Unlock()
	}
}

func (p *sharedPosts) noteAppKey(at time.Time) {
	if p != nil {
		p.mu.Lock()
		p.appKey = later(p.appKey, at)
		p.appKeys = keepRecent(p.appKeys, at)
		p.mu.Unlock()
	}
}

func (p *sharedPosts) noteAppClick(at time.Time) {
	if p != nil {
		p.mu.Lock()
		p.appClick = later(p.appClick, at)
		p.appClicks = keepRecent(p.appClicks, at)
		p.mu.Unlock()
	}
}

// claimApp records that a Worker works in an app; a second Worker asking for
// the same app is told. The apps are the ones an agent moved to the agent
// display, which is where two agents would otherwise meet.
func (s *Service) claimApp(pid int, worker string) error {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	if s.appOwners == nil {
		s.appOwners = map[int]string{}
	}
	if s.appSince == nil {
		s.appSince = map[int]time.Time{}
	}
	if owner, ok := s.appOwners[pid]; ok && owner != worker {
		held := false
		if hold := s.parkHolds[owner]; hold != nil {
			held = slices.Contains(hold.pids, pid)
		}
		if other := s.agents[owner]; held || (other != nil && other.ctx.Err() == nil) {
			name := owner
			if s.workerName != nil {
				if n := s.workerName(owner); n != "" {
					name = n
				}
			}
			return fmt.Errorf("Another agent (%s) is working in that app, since %s. Work in another app, or wait until it is done.", name, s.appSince[pid].Local().Format("15:04"))
		}
	}
	if s.appOwners[pid] != worker {
		s.appSince[pid] = time.Now()
	}
	s.appOwners[pid] = worker
	return nil
}

func (s *Service) freeApp(pid int, worker string) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	if s.appOwners[pid] == worker {
		delete(s.appOwners, pid)
		delete(s.appSince, pid)
	}
}

// screenSlot is the right to act on the screen itself (see screenSem). A
// worker that waited too long is told who held it and since when.
func (s *Service) screenSlot(ctx context.Context, worker string) (release func(), err error) {
	s.agentMu.Lock()
	if s.screenSem == nil {
		s.screenSem = make(chan struct{}, 1)
	}
	sem := s.screenSem
	s.agentMu.Unlock()
	select {
	case sem <- struct{}{}:
		s.agentMu.Lock()
		s.slotHolder, s.slotSince = worker, time.Now()
		s.agentMu.Unlock()
		return func() {
			s.agentMu.Lock()
			s.slotHolder, s.slotSince = "", time.Time{}
			s.agentMu.Unlock()
			<-sem
		}, nil
	case <-ctx.Done():
		s.agentMu.Lock()
		holder, since := s.slotHolder, s.slotSince
		s.agentMu.Unlock()
		who := "another agent"
		if holder != "" {
			name := holder
			if s.workerName != nil {
				if n := s.workerName(holder); n != "" {
					name = n
				}
			}
			who = fmt.Sprintf("another agent (%s, since %s)", name, since.Local().Format("15:04:05"))
		}
		return nil, fmt.Errorf("%s was acting on the screen itself and did not finish in time: %w", who, context.Cause(ctx))
	}
}
