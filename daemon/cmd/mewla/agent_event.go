package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/daoleno/mewla/daemon/answered"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/agentevents/claude"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/genui"
	"github.com/daoleno/mewla/daemon/server"
	"github.com/daoleno/mewla/daemon/shellquote"
	"github.com/daoleno/mewla/daemon/work"
)

// agentApprovalWait is how long a hook waits for a person to decide before it
// leaves the decision to the agent's own prompt. It matches the timeout the
// hook file gives PermissionRequest.
const agentApprovalWait = 590 * time.Second

// agentEventService is the daemon side of an agent's hooks: it turns each
// payload into normalized events on the Hub, and carries approval answers back.
type agentEventService struct {
	hub     *agentevents.Hub
	workers func() []*classifier.Worker
	// approvalWait bounds one wait on a person; tests shorten it.
	approvalWait time.Duration
	// brainWait is how long Brain holds a delegated Worker's blocked action
	// before it goes to the user.
	brainWait time.Duration
	now       func() time.Time
	pruneMu   sync.Mutex
	prunedAt  time.Time

	// stateDir holds the computer's settings; its Labs switch for UI cards
	// decides whether each prompt a Worker is sent says cards exist.
	stateDir string

	// brainNote is what Brain is told of asks and emoji beside a message
	// (brain_told.go); after until (zero: no limit) nobody waits for it.
	brainNote func(until time.Time) string
	// passing is what came near for the person, asked once per message of theirs
	// and by its key.
	passing func(message string) string

	// gate connects the permission path to Brain; see permission_gate.go.
	gate permissionGate
	// stop is closed when the daemon starts shutting down, so a question
	// waiting on an answer does not hold the shutdown (or a hot reload) up.
	stop <-chan struct{}
	// mu guards the maps below.
	mu     sync.Mutex
	routes map[string]string        // approval id -> brain or user
	raised map[string]bool          // approval id -> Brain was told
	told   map[string]chan struct{} // approval id -> closed once Brain was told or could not be
	notes  map[string]string        // approval id -> what the answer relied on

	// answered keeps the record of every approval answered here.
	answered *answered.Ledger
	// askedAt is when a screen prompt was shown (the server's prompt watch),
	// so an answer from here names the same showing as the app's would.
	askedAt func(sessionID, promptID string) *time.Time

	// home, stateRoot (~/.mewla), scratchRoot (where every delegated Worker's
	// scratch is made) and worktreeRoot (where Workers keep git worktrees) are
	// what an unasked delete is checked against; main sets them.
	home         string
	stateRoot    string
	scratchRoot  string
	worktreeRoot string
	// ownedWorktrees are the worktrees each Session made, seen in its own
	// `git worktree add` commands, and worktreesFile where they are kept
	// across restarts.
	ownedWorktrees map[string][]string // guarded by mu
	worktreesFile  string              // guarded by mu
	// hooked is what each Session's last hooks reported (unasked.go).
	hooked map[string]hookState // guarded by mu
}

func (s *agentEventService) promptAskedAt(sessionID, promptID string) *time.Time {
	if s == nil || s.askedAt == nil {
		return nil
	}
	return s.askedAt(sessionID, promptID)
}

func newAgentEventService(hub *agentevents.Hub, workers func() []*classifier.Worker) *agentEventService {
	return &agentEventService{
		hub: hub, workers: workers, approvalWait: agentApprovalWait, brainWait: agentBrainWait, now: time.Now,
		routes: map[string]string{}, raised: map[string]bool{}, told: map[string]chan struct{}{}, notes: map[string]string{},
		ownedWorktrees: map[string][]string{}, hooked: map[string]hookState{},
	}
}

// Handle processes one hook call and returns what the hook should print.
func (s *agentEventService) Handle(ctx context.Context, req control.AgentEventRequest) control.Response {
	s.prune()
	switch req.Source {
	case claude.Provider:
		return s.handleClaude(ctx, req)
	case brainPromptSource:
		return s.handleBrain(req)
	}
	return control.ErrorResponse("unknown_agent_source", fmt.Sprintf("no adapter for %q", req.Source))
}

func (s *agentEventService) handleClaude(ctx context.Context, req control.AgentEventRequest) control.Response {
	payload, err := claude.Parse(req.Payload)
	if err != nil {
		return control.ErrorResponse("invalid_agent_event", err.Error())
	}
	workerID := s.claudeWorker(req.WorkerID, payload)
	if workerID == "" {
		// A Claude Mewla did not launch (or already closed). Say nothing and
		// let Claude proceed.
		return control.Response{OK: true}
	}
	s.noteHook(workerID, payload.PermissionMode, req.Env)
	if payload.HookEvent == "PermissionRequest" {
		return s.askPrompt(ctx, workerID, payload, req)
	}
	if payload.HookEvent == "PreToolUse" {
		s.noteWorktreeAdds(workerID, payload, req.Env)
	}
	now := s.now().UTC()
	if event, ok := s.rebind(workerID, payload, now); ok {
		s.hub.Publish(event)
	}
	for _, event := range claude.Map(workerID, payload, now) {
		s.hub.Publish(event)
	}
	if payload.HookEvent == "UserPromptSubmit" {
		return control.Response{OK: true, HookOutput: s.cardsContext(workerID)}
	}
	return control.Response{OK: true}
}

// cardsContext is what a Worker's prompt carries of UI cards: the protocol
// line on every turn while the computer's Labs switch is on, so a follow-up
// turn knows of cards as the first one does; nothing while it is off, and
// nothing for a hidden Worker (Brain's host), which never drew a card.
func (s *agentEventService) cardsContext(workerID string) string {
	if s.stateDir == "" || !genui.Enabled(s.stateDir) {
		return ""
	}
	for _, w := range s.workers() {
		if w != nil && w.ID == workerID && w.Hidden {
			return ""
		}
	}
	return claude.PromptContext(genui.ProtocolLine)
}

// rebind restores a Worker's binding from any hook that names its transcript.
// The Hub lives in the daemon, so after a restart the SessionStart that bound a
// running Claude is gone; the next hook it fires carries the same session and
// transcript path and puts the binding back. speaksFor has already shown that
// the session is the Worker's.
func (s *agentEventService) rebind(workerID string, p claude.Payload, now time.Time) (agentevents.Event, bool) {
	if p.HookEvent == "SessionStart" || p.SessionID == "" || p.TranscriptPath == "" {
		return agentevents.Event{}, false
	}
	state, _ := s.hub.State(workerID)
	if state.Bound && state.Binding.ConversationID == p.SessionID && state.Binding.Ref == p.TranscriptPath {
		return agentevents.Event{}, false
	}
	if state.Bound && state.Binding.ConversationID != p.SessionID {
		return agentevents.Event{}, false
	}
	return agentevents.Event{
		WorkerID: workerID, Kind: agentevents.KindBound, At: now,
		Binding: &agentevents.Binding{ConversationID: p.SessionID, Ref: p.TranscriptPath, By: "agent"},
	}, true
}

// hubBoundTranscript answers, for a Worker, the transcript its agent reported.
func hubBoundTranscript(hub *agentevents.Hub) func(string) string {
	return func(workerID string) string {
		if state, ok := hub.State(workerID); ok && state.Bound && !state.Exited {
			return state.Binding.Ref
		}
		return ""
	}
}

// hubConversation returns the conversation id the Worker's agent announced, or
// "" before it has (or once it exited).
func hubConversation(hub *agentevents.Hub) func(string) string {
	return func(workerID string) string {
		if state, ok := hub.State(workerID); ok && state.Bound && !state.Exited {
			return state.Binding.ConversationID
		}
		return ""
	}
}

// agentEventPruneEvery bounds how often Handle looks for vanished Workers.
const agentEventPruneEvery = time.Minute

// prune drops what the Hub holds for Workers the daemon no longer lists.
func (s *agentEventService) prune() {
	now := s.now()
	s.pruneMu.Lock()
	due := now.Sub(s.prunedAt) >= agentEventPruneEvery
	if due {
		s.prunedAt = now
	}
	s.pruneMu.Unlock()
	if !due {
		return
	}
	live := map[string]bool{}
	for _, w := range s.workers() {
		if w != nil {
			live[w.ID] = true
		}
	}
	for _, id := range s.hub.Workers() {
		if !live[id] {
			s.hub.Forget(id)
		}
	}
	s.mu.Lock()
	// A worktree record goes when the worktree has gone, never only because
	// its Session is not listed: right after a start the list lacks running
	// Sessions. Ids are never reused, so an ended Session's record lets no one
	// else delete anything. A listed Session's `git worktree add` may not have
	// run yet.
	forgot := false
	for id, paths := range s.ownedWorktrees {
		if live[id] {
			continue
		}
		there := slices.DeleteFunc(slices.Clone(paths), func(path string) bool {
			_, err := os.Lstat(path)
			return errors.Is(err, os.ErrNotExist)
		})
		if len(there) == len(paths) {
			continue
		}
		forgot = true
		if len(there) == 0 {
			delete(s.ownedWorktrees, id)
		} else {
			s.ownedWorktrees[id] = there
		}
	}
	if forgot {
		s.saveWorktrees()
	}
	for id := range s.hooked {
		if !live[id] {
			delete(s.hooked, id)
		}
	}
	s.mu.Unlock()
}

// claudeWorker resolves the Worker a Claude hook belongs to and whether the
// hook may speak for it. The Worker is the one its environment named, or else
// the one launched with the hook's session id. Either way the session id must
// be the one Mewla launched the Worker with, or the conversation the Worker is
// already bound to; otherwise another Claude that merely inherited the
// Worker's id could move its turns or answer its approvals.
func (s *agentEventService) claudeWorker(envID string, p claude.Payload) string {
	workers := s.workers()
	var worker *classifier.Worker
	if envID = strings.TrimSpace(envID); envID != "" {
		for _, w := range workers {
			if w != nil && w.ID == envID {
				worker = w
			}
		}
	} else {
		for _, w := range workers {
			if w != nil && launchSessionID(w) == p.SessionID && p.SessionID != "" {
				worker = w
			}
		}
	}
	if worker == nil || !s.speaksFor(worker, p) {
		return ""
	}
	return worker.ID
}

// launchSessionID is the conversation id Mewla launched the Worker with.
func launchSessionID(w *classifier.Worker) string {
	id, present, err := work.ProviderResumeToken(work.WorkerProviderClaude, w.Command)
	if err != nil || !present {
		return ""
	}
	return id
}

// speaksFor reports whether the payload's session belongs to the Worker. A
// conversation the Worker moves to later (/clear, /compact, a resume) is
// accepted only when its SessionStart says so and its transcript sits beside
// the one the Worker is already bound to.
func (s *agentEventService) speaksFor(w *classifier.Worker, p claude.Payload) bool {
	if p.SessionID == "" {
		return false
	}
	state, _ := s.hub.State(w.ID)
	if p.SessionID == launchSessionID(w) || (state.Bound && p.SessionID == state.Binding.ConversationID) {
		return true
	}
	if p.HookEvent != "SessionStart" || !state.Bound || state.Binding.Ref == "" || p.TranscriptPath == "" {
		return false
	}
	switch p.Source {
	case "clear", "compact", "resume":
		return filepath.Dir(p.TranscriptPath) == filepath.Dir(state.Binding.Ref)
	}
	return false
}

// runAgentEvent is the command an agent's hook runs: `mewla agent-event
// <source>`. It forwards the hook payload from stdin to the daemon and prints
// whatever the daemon answers. It never fails the agent: any trouble reaching
// the daemon leaves the agent to proceed as if no hook were installed.
func runAgentEvent(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla agent-event", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{stateDir: strings.TrimSpace(os.Getenv("MEWLA_STATE_DIR"))}
	fs.StringVar(&cfg.stateDir, "state-dir", cfg.stateDir, "state directory for the daemon control socket")
	if err := fs.Parse(args); err != nil {
		return nil
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "Usage: mewla agent-event [-state-dir dir] <source> < payload.json")
		return nil
	}
	if fs.Arg(0) == brainPromptSource {
		runBrainHook(cfg.stateDir, os.Stdin, os.Stdout)
		return nil
	}
	payload, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	if err != nil || !json.Valid(payload) {
		return nil
	}
	socketPath, err := control.DefaultSocketPath(cfg.stateDir)
	if err != nil {
		return nil
	}
	resp, err := forwardAgentEvent(socketPath, fs.Arg(0), payload, unaskedAnswerWait)
	if err != nil || !resp.OK {
		return nil
	}
	if resp.HookOutput != "" {
		fmt.Fprint(os.Stdout, resp.HookOutput)
	}
	return nil
}

const (
	// hookWait is how long a hook waits for an answer a person may have to give.
	hookWait = 595 * time.Second
	// unaskedAnswerWait is how long the hook of a Session that runs without
	// prompts waits for one: it is worked out at once, so a daemon that takes
	// longer is stuck, and the prompt is better left on the screen.
	unaskedAnswerWait = 5 * time.Second
)

// forwardAgentEvent hands one hook payload to the daemon and returns its answer.
func forwardAgentEvent(socketPath, source string, payload []byte, quickWait time.Duration) (control.Response, error) {
	event := &control.AgentEventRequest{
		Source:   source,
		WorkerID: strings.TrimSpace(os.Getenv("MEWLA_WORKER_ID")),
		Env:      hookEnv(os.Getenv),
		Payload:  payload,
	}
	request := control.Request{Type: "agent_event", AgentEvent: event}
	if asked, err := claude.Parse(payload); err == nil && source == claude.Provider && asked.HookEvent == "PermissionRequest" && asked.PermissionMode == bypassMode {
		event.Quick = true
		resp, err := control.CallWithTimeout(socketPath, request, quickWait)
		if err != nil || !resp.Hold {
			return resp, err
		}
		event.Quick = false
	}
	return control.CallWithTimeout(socketPath, request, hookWait)
}

// claudeHookCommand is the command line the hook file runs for Claude.
func claudeHookCommand(executable, stateDir, source string) string {
	return shellquote.Word(executable) + " agent-event -state-dir " + shellquote.Word(stateDir) + " " + source
}

// claudeHook is what the hook file runs for Claude: the command line, or on
// Windows the same program and arguments in Claude's exec form (see
// claude.Hook).
func claudeHook(goos, executable, stateDir, source string) claude.Hook {
	if goos == "windows" {
		return claude.Hook{Command: executable, Args: []string{"agent-event", "-state-dir", stateDir, source}}
	}
	return claude.Hook{Command: claudeHookCommand(executable, stateDir, source)}
}

// claudeSettingsPath is where the daemon keeps Claude's hook file.
func claudeSettingsPath(stateDir string) string {
	return filepath.Join(stateDir, "agent-events", "claude-settings.json")
}

// approvals lists the decisions agents are waiting on, for one Worker or all.
// The app sees only what is its to answer: a blocked action Brain still holds
// is not shown until Brain hands it over.
func (s *agentEventService) approvals(workerID string, forApp bool) []control.Approval {
	out := []control.Approval{}
	for _, id := range s.hub.Workers() {
		if workerID != "" && id != workerID {
			continue
		}
		state, _ := s.hub.State(id)
		for _, a := range state.Approvals {
			route := s.routeOf(a.ID)
			if forApp && route == routeBrain {
				continue
			}
			item := control.Approval{ID: a.ID, WorkerID: id, Kind: a.Kind, Tool: a.Tool, Summary: a.Summary, Does: a.Does, Route: route, Options: []control.ApprovalOption{}}
			for _, o := range a.Options {
				item.Options = append(item.Options, control.ApprovalOption{ID: o.ID, Label: o.Label, Scope: o.Scope})
			}
			out = append(out, item)
		}
	}
	return out
}

// decide answers a pending approval with one of its options. A late or
// unknown answer is refused; it is never turned into a keystroke. by is who
// answers (answeredByOperator or answeredByApp) and basis what the answer
// relies on. A blocked action Brain holds can be answered only through the
// control socket, where allowing it requires a basis, and escalate hands it to
// the user.
func (s *agentEventService) decide(workerID, approvalID, optionID, by, basis string) control.Response {
	state, ok := s.hub.State(workerID)
	if !ok {
		return control.ErrorResponse("approval_not_pending", "That approval is not pending.")
	}
	var chosen *agentevents.Approval
	for i := range state.Approvals {
		if state.Approvals[i].ID == approvalID {
			chosen = &state.Approvals[i]
		}
	}
	// An answer resolves only a request the Worker's current conversation made.
	if chosen != nil && state.Bound && chosen.ConversationID != state.Binding.ConversationID {
		chosen = nil
	}
	if chosen == nil {
		return control.ErrorResponse("approval_not_pending", "That approval is not pending.")
	}
	basis = strings.TrimSpace(basis)
	route := s.routeOf(approvalID)
	if route == routeBrain && by == answeredByApp {
		return control.ErrorResponse("approval_with_brain", "Brain is handling this and will ask you if it needs you.")
	}
	if optionID == "escalate" {
		if by != answeredByOperator || route != routeBrain {
			return control.ErrorResponse("invalid_approval_option", "Only Brain can hand a blocked action to the user, and only while it holds it.")
		}
		s.escalate(workerID, *chosen, firstNonEmptyString(basis, "Brain escalated it"), basis)
		s.brainAnswered(workerID)
		return control.Response{OK: true}
	}
	offered := false
	for _, o := range chosen.Options {
		offered = offered || o.ID == optionID
	}
	if !offered {
		return control.ErrorResponse("invalid_approval_option", "The agent did not offer that option.")
	}
	if optionID == "allow" && route == routeBrain && basis == "" {
		return control.ErrorResponse("approval_basis_required", "Allowing a delegated Worker's blocked action needs -basis: the sentence of the brief that authorizes it. If the brief does not cover it, escalate it (worker answer -escalate).")
	}
	if basis != "" {
		s.mu.Lock()
		s.notes[approvalID] = basis
		s.mu.Unlock()
	}
	if err := s.hub.Decide(workerID, approvalID, optionID, s.now().UTC()); err != nil {
		return control.ErrorResponse("approval_not_pending", "That approval is not pending.")
	}
	outcome, verb := "denied", "refused"
	if optionID == "allow" {
		outcome, verb = "approved", "approved"
	}
	who := "the user"
	if by == answeredByOperator && route == routeBrain {
		who = "Brain"
	} else if by == answeredByOperator {
		who = "an operator"
	}
	summary := fmt.Sprintf("%s %s: %s", firstNonEmptyString(who, "someone"), verb, describeAction(*chosen))
	if basis != "" {
		summary += " — basis: " + truncateRunes(basis, 300)
	}
	s.finishQuestion(workerID, *chosen, outcome, summary, who, basis)
	if by == answeredByOperator {
		// The app's answers are recorded by the server, which knows the device.
		answerer := answered.Answerer{Kind: answered.ByOperator, Basis: basis}
		if route == routeBrain {
			answerer.Kind = answered.ByBrain
		}
		recordAnswered(s.answered, server.ApprovalAnswerRecord(workerID, approvalWire(*chosen), optionID, answerer, s.now()))
	}
	if by == answeredByOperator && route == routeBrain {
		s.brainAnswered(workerID)
	}
	return control.Response{OK: true}
}

// brainAnswered counts Brain's answer to a blocked action as its disposition
// of the review that raised it.
func (s *agentEventService) brainAnswered(workerID string) {
	if s.gate.answered != nil {
		s.gate.answered(workerID)
	}
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// agentLevelsFor says, for one Worker, how Mewla performs each capability: by
// the adapter of the Worker's executor once that adapter's events are flowing
// for it, and by screen and keystrokes until then.
func agentLevelsFor(execs *work.ExecutorConfig, adapters *agentevents.Registry, hub *agentevents.Hub) func(*classifier.Worker) map[string]string {
	return func(worker *classifier.Worker) map[string]string {
		if worker == nil {
			return nil
		}
		provider := providerOf(execs, worker.ExecutorID, worker.Command)
		state, known := hub.State(worker.ID)
		return adapters.Levels(provider, known && !state.Exited)
	}
}

// hubActivity says, for one Worker, what its agent reported it started last.
func hubActivity(hub *agentevents.Hub) func(string) server.AgentActivity {
	return func(workerID string) server.AgentActivity {
		if state, ok := hub.State(workerID); ok && !state.Exited {
			return server.AgentActivity{Line: state.Activity, Tool: state.ActivityTool, Summary: state.ActivitySummary}
		}
		return server.AgentActivity{}
	}
}

// providerOf is the provider of an executor, or of the program in a command no
// executor claims.
func providerOf(execs *work.ExecutorConfig, executorID, command string) string {
	if execs != nil {
		if executor, ok := execs.WorkerExecutor(executorID); ok && executor.Provider != "" {
			return executor.Provider
		}
	}
	return work.InferWorkerProvider(command)
}

// launchAdapterFor lets the adapter of a session's agent add what lets Mewla
// follow it from its first moment (a session id, a hook file).
func launchAdapterFor(execs *work.ExecutorConfig, adapters *agentevents.Registry) func(executorID, command string) (agentevents.Launch, error) {
	return func(executorID, command string) (agentevents.Launch, error) {
		if adapter, ok := adapters.For(providerOf(execs, executorID, command)); ok {
			return adapter.PrepareLaunch(command)
		}
		return agentevents.Launch{Command: command}, nil
	}
}

// everyTurnTellerFor says whether the adapter of a launch's agent tells it of
// UI cards on every turn (agentevents.EveryTurnTeller), so its first message
// need not.
func everyTurnTellerFor(execs *work.ExecutorConfig, adapters *agentevents.Registry) func(executorID, command string) bool {
	return func(executorID, command string) bool {
		adapter, ok := adapters.For(providerOf(execs, executorID, command))
		if !ok {
			return false
		}
		teller, ok := adapter.(agentevents.EveryTurnTeller)
		return ok && teller.TellsEveryTurn(command)
	}
}

// relaunchAdapterFor is how an ended agent starts again: through its
// adapter's relaunch (Codex: attached to the app-server still running, or a
// new one on the same thread), else like a fresh launch.
func relaunchAdapterFor(execs *work.ExecutorConfig, adapters *agentevents.Registry) func(executorID, command, control string) (agentevents.Launch, error) {
	fresh := launchAdapterFor(execs, adapters)
	return func(executorID, command, control string) (agentevents.Launch, error) {
		if adapter, ok := adapters.For(providerOf(execs, executorID, command)); ok {
			if relauncher, ok := adapter.(agentevents.Relauncher); ok {
				return relauncher.PrepareRelaunch(command, control)
			}
		}
		return fresh(executorID, command)
	}
}

// appApprovals is what the app sees of an agent's pending decisions, and how
// its answer gets back.
type appApprovals struct{ service *agentEventService }

func (a appApprovals) Pending(workerID string) []server.ApprovalWire {
	pending := a.service.approvals(workerID, true)
	if len(pending) == 0 {
		return nil
	}
	out := make([]server.ApprovalWire, 0, len(pending))
	for _, item := range pending {
		wire := server.ApprovalWire{ID: item.ID, Kind: item.Kind, Tool: item.Tool, Summary: item.Summary, Does: item.Does, Options: []server.ApprovalOptionWire{}}
		for _, o := range item.Options {
			wire.Options = append(wire.Options, server.ApprovalOptionWire{ID: o.ID, Label: o.Label, Scope: o.Scope})
		}
		out = append(out, wire)
	}
	return out
}

// AnsweredInTerminal settles the hook-held permission whose dialog was
// answered in the Worker's terminal: the one asking about this tool call, or
// the only one pending when the prompt could not name its call.
func (a appApprovals) AnsweredInTerminal(workerID, tool, summary string) {
	state, ok := a.service.hub.State(workerID)
	if !ok {
		return
	}
	var permissions []agentevents.Approval
	for _, pending := range state.Approvals {
		if pending.Kind == "permission" {
			permissions = append(permissions, pending)
		}
	}
	if tool != "" {
		for _, pending := range permissions {
			if pending.Tool == tool && pending.Summary == summary {
				a.service.hub.AnsweredInTerminal(workerID, pending.ID, a.service.now().UTC())
				return
			}
		}
		return
	}
	if len(permissions) == 1 {
		a.service.hub.AnsweredInTerminal(workerID, permissions[0].ID, a.service.now().UTC())
	}
}

func (a appApprovals) Decide(workerID, approvalID, optionID string) error {
	response := a.service.decide(workerID, approvalID, optionID, answeredByApp, "")
	if response.OK {
		return nil
	}
	if response.Error == nil {
		return &server.ApprovalDecisionError{Code: "approval_failed", Message: "The answer was not taken."}
	}
	return &server.ApprovalDecisionError{Code: response.Error.Code, Message: response.Error.Message}
}
