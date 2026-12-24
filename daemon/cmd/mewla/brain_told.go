package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/agentevents/claude"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/comics"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/google/uuid"
)

// Brain is told a few things beside every message, on Mewla's word and not as
// the person's: how it asks and what is still open (package asks), and comics
// while the Labs switch is on. A Claude host asks with a hook (WithTurnHooks),
// a Codex host gets it beside the message (codexEvents.send). Another agent as
// Brain is not told.
//
// At the end of a turn the same two ways check that the reply says what Brain
// needs from the person (asks.Stated: the statement is there, the prose is not
// read). One without it goes back once.

// brainPromptSource is `mewla agent-event brain`: what Brain's Claude runs with
// every message, at the end of every turn and at a permission prompt. It answers
// while the daemon restarts too, and it never fails the message.
const brainPromptSource = "brain"

// brainNoteTimeout is how long a message waits for the daemon's own note
// before the asks' file is read instead.
const brainNoteTimeout = 2 * time.Second

// runBrainHook reads one hook payload and prints what Claude is told.
func runBrainHook(stateDir string, in io.Reader, out io.Writer) {
	payload, _ := io.ReadAll(io.LimitReader(in, 4<<20))
	if asked, err := claude.Parse(payload); err == nil && asked.HookEvent == "PermissionRequest" {
		// Without a daemon the prompt stays on the screen, where the watcher
		// finds it once one is back.
		if resp, err := brainAgentEvent(stateDir, payload, hookEnv(os.Getenv)); err == nil && resp.OK {
			_, _ = io.WriteString(out, resp.HookOutput)
		}
		return
	}
	end, ended := claude.ParseTurnEnd(payload)
	if !ended {
		_, _ = io.WriteString(out, brainPromptContext(stateDir, askBrainNote(stateDir)))
		return
	}
	switch {
	case end.AgentID != "" || asks.Stated(end.LastMessage):
	case end.SentBack:
		// It went back once and still does not say: it stands as it is.
		_, _ = brainAgentEvent(stateDir, []byte(`{"unstated":true}`), nil)
	default:
		_, _ = io.WriteString(out, claude.SendTurnBack(asks.SendBack))
	}
}

// brainPromptContext is what a message's hook prints.
func brainPromptContext(stateDir, askNote string) string {
	notes := brainTurnContext(stateDir, askNote)
	var said []string
	for _, name := range slices.Sorted(maps.Keys(notes)) {
		said = append(said, notes[name])
	}
	if len(said) == 0 {
		return ""
	}
	return claude.PromptContext(strings.Join(said, "\n"))
}

// brainTurnContext is the whole set of notes that go with a message, by name:
// for Codex one that is missing takes back the note of the message before.
func brainTurnContext(stateDir, askNote string) map[string]string {
	notes := map[string]string{}
	if askNote != "" {
		notes["mewla.asks"] = askNote
	}
	if comics.Enabled(stateDir) {
		notes["mewla.comics"] = comics.BrainLine
	}
	return notes
}

// codexTurnContext is what a Codex host is sent: the same, with how it asks
// said again beside every message (asks.CodexLine).
func codexTurnContext(stateDir, askNote string) map[string]string {
	return brainTurnContext(stateDir, strings.TrimSpace(asks.CodexLine+"\n"+askNote))
}

// askBrainNote is the daemon's note about asks, else what the asks' file says.
func askBrainNote(stateDir string) string {
	if resp, err := brainAgentEvent(stateDir, []byte(`{}`), nil); err == nil && resp.OK {
		return resp.HookOutput
	}
	root, err := brain.DefaultRoot()
	if err != nil {
		return ""
	}
	return asks.NoteFromFile(brain.AsksPath(root), time.Now().UTC())
}

func brainAgentEvent(stateDir string, payload json.RawMessage, env map[string]string) (control.Response, error) {
	socketPath, err := control.DefaultSocketPath(stateDir)
	if err != nil {
		return control.Response{}, err
	}
	return control.CallWithTimeout(socketPath, control.Request{
		Type:       "agent_event",
		AgentEvent: &control.AgentEventRequest{Source: brainPromptSource, WorkerID: strings.TrimSpace(os.Getenv("MEWLA_WORKER_ID")), Payload: payload, Env: env},
	}, brainNoteTimeout)
}

// handleBrain answers Brain's hook: its note, that a reply did not say what it
// needs a second time, or the permission prompt of a host that runs without
// them. A host in a mode that asks keeps its prompt.
func (s *agentEventService) handleBrain(req control.AgentEventRequest) control.Response {
	if payload, err := claude.Parse(req.Payload); err == nil && payload.HookEvent == "PermissionRequest" {
		s.noteHook(req.WorkerID, payload.PermissionMode, req.Env)
		a := claude.Approval(uuid.NewString(), payload)
		if req.WorkerID != "" && payload.PermissionMode == bypassMode && !needsThePerson(a.Tool) {
			if resp, ok := s.answerUnasked(req.WorkerID, payload, a, req.Env); ok {
				return resp
			}
		}
		// The host's prompt stays on its screen.
		return control.Response{OK: true}
	}
	var said struct {
		Unstated bool `json:"unstated"`
	}
	if json.Unmarshal(req.Payload, &said) == nil && said.Unstated {
		logUnstatedReply(work.WorkerProviderClaude)
		return control.Response{OK: true}
	}
	if s.brainNote == nil {
		return control.ErrorResponse("brain_unavailable", "Brain is not configured")
	}
	return control.Response{OK: true, HookOutput: s.brainNote()}
}

func logUnstatedReply(provider string) {
	eventsLogger.Warn("a reply of Brain went back once and still does not say what it needs from the person", slog.String("provider", provider))
}

// hostLacksHook says whether the running host is a Claude that a Mewla of
// before started without today's hooks: it is told and checked once it has
// started again. Its process says so, not its recorded command, which leaves
// the hooks out; a process that cannot be read, or one with settings that are
// not Mewla's (those keep our hooks out), is left alone.
func hostLacksHook(host *classifier.Worker) bool {
	if host == nil || work.InferWorkerProvider(host.Command) != work.WorkerProviderClaude {
		return false
	}
	args := workerProcessArgs(host)
	eventsLogger.Debug("looked for the turn hooks of Brain's Claude", applog.Session(host.ID), slog.Int("pid", host.ProcessID), slog.Bool("read", args != ""), slog.Bool("lacks", argsLackHook(args)))
	return argsLackHook(args)
}

// argsLackHook reads the process's arguments. Of several --settings Claude
// takes the last, so that one says whether WithTurnHooks could add to it.
func argsLackHook(args string) bool {
	if args == "" || strings.Contains(args, "Stop") {
		return false
	}
	if at := strings.LastIndex(args, "--settings"); at >= 0 {
		if !strings.HasPrefix(strings.TrimLeft(args[at+len("--settings"):], `= "'`), "{") {
			return false
		}
	}
	return strings.Contains(args, "agent-event") || !strings.Contains(strings.ToLower(args), "hooks")
}
