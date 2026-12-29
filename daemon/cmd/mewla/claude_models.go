package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/server"
	"github.com/daoleno/mewla/daemon/shellquote"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/daoleno/mewla/daemon/workerproc"
)

// Claude Code's own model menu for a Session: the models of its picker with
// the person's sign-in (read from Claude itself), the model the Session runs
// on, and a switch made in Claude's own picker with its "use this session
// only" key, so the conversation goes on and the person's default for new
// sessions stays as it is. (A typed `/model <name>` would save it as the
// default.)

type claudeScreen interface {
	CapturePaneContent(sessionID string) (string, error)
	SendKey(sessionID, key string) error
	SendInput(sessionID, text string) error
}

type claudeModels struct {
	screen claudeScreen
	hub    *agentevents.Hub
	// read lists a launch command's models in an environment (tests replace it).
	read func(ctx context.Context, command, cwd string, env []string) ([]work.ClaudeModel, error)
	// environ is the environment a process was started with (nil when it
	// cannot be read).
	environ func(pid int) []string
	// launchArgs is the command line the Session's Claude was started with
	// (its process's own), which keeps the --model and --effort the
	// Worker's recorded command drops.
	launchArgs func(worker *classifier.Worker) string
	// later holds a choice made while Claude is in a turn.
	later *turnPending
	// transcriptOf is the Session's Claude transcript ("" while it has none):
	// what Claude answered to a switch is read there.
	transcriptOf func(worker *classifier.Worker) string
	// startedAt is when the Session's Claude process started (zero when
	// unknown). A Claude started again on the same conversation runs its
	// launch flags, not what the transcript says the one before it ran.
	startedAt    func(worker *classifier.Worker) time.Time
	processToken func(int) (string, bool)
	// onApplied hears each switch Claude took, with the model and the
	// effort it runs on after it (Brain keeps its own for its next start).
	onApplied func(worker *classifier.Worker, model, effort string)

	mu           sync.Mutex
	lists        map[string]claudeModelList
	processMenus map[string]processMenu
	applied      map[string]claudeChoice
}

type claudeModelList struct {
	models []work.ClaudeModel
	at     time.Time
}

// claudeChoice is a switch Mewla made in a Session, and when.
type claudeChoice struct {
	value, effort string
	at            time.Time
}

// claudeListFresh is how long a Claude's model list is reused.
const claudeListFresh = 10 * time.Minute

func newClaudeModels(screen claudeScreen, hub *agentevents.Hub) *claudeModels {
	return &claudeModels{screen: screen, hub: hub, lists: map[string]claudeModelList{}, applied: map[string]claudeChoice{},
		read: work.ReadClaudeModels, environ: workerproc.Environ,
		launchArgs:   workerProcessArgs,
		later:        newTurnPending(hub),
		transcriptOf: func(worker *classifier.Worker) string { return claudeTranscriptOf(hub, worker) },
		startedAt:    claudeStartedAt, processToken: workerproc.StartToken}
}

// claudeStartedAt is when the Session's process started, a second early
// (Linux counts from a boot time in whole seconds); zero when unknown.
func claudeStartedAt(worker *classifier.Worker) time.Time {
	if worker == nil {
		return time.Time{}
	}
	started, ok := workerproc.StartTime(worker.ProcessID)
	if !ok {
		return time.Time{}
	}
	return started.Add(-time.Second)
}

// claudeTranscriptOf is the transcript the Session's Chat reads: the hub's
// binding, else the one Claude's launch names.
func claudeTranscriptOf(hub *agentevents.Hub, worker *classifier.Worker) string {
	if hub != nil {
		if state, ok := hub.State(worker.ID); ok && state.Binding.Ref != "" {
			return state.Binding.Ref
		}
	}
	return work.ClaudeTranscriptFor(*worker)
}

// claudeCommand is the command line of the Claude the Session runs: its
// recorded command when that starts Claude, else the program's own (a
// Session starts as `zsh -i -l -c '<command>'`, and its recorded command
// stays the shell's a while after the shell became Claude). "" while no Claude
// runs yet.
func (c *claudeModels) claudeCommand(worker *classifier.Worker) string {
	if work.LaunchProgramProvider(worker.Command) == work.WorkerProviderClaude {
		return worker.Command
	}
	if c.launchArgs != nil {
		if args := c.launchArgs(worker); work.LaunchProgramProvider(args) == work.WorkerProviderClaude {
			return args
		}
	}
	return ""
}

var errClaudeNotRunning = errors.New("Claude has not started in this Session yet")

// processMenu belongs to one run of Claude. The same Worker can be
// relaunched, and the OS can reuse the pid.
type processMenu struct {
	pid     int
	start   string
	command string
	models  []work.ClaudeModel
}

func claudeImage(pid int) string {
	if pid <= 0 || runtime.GOOS == "windows" {
		return ""
	}
	image := platform.ProcessImagePath
	if runtime.GOOS == "darwin" {
		image = processPath
	}
	path, err := image(pid)
	if err != nil || !filepath.IsAbs(path) || strings.HasSuffix(path, " (deleted)") {
		return ""
	}
	return path
}

func isClaudeImage(path string) bool {
	base := filepath.Base(path)
	return base == "claude" || base == "claude.exe" || strings.HasSuffix(filepath.Dir(path), "/claude/versions")
}

func claudeImageCommand(command, path string) string {
	if !isClaudeImage(path) {
		return command
	}
	fields, ok := shellquote.Fields(command)
	if !ok {
		return command
	}
	for i, word := range fields {
		if i == 0 && word == "env" || strings.Contains(word, "=") {
			continue
		}
		if filepath.Base(word) == "claude" {
			if updated, ok := shellquote.ReplaceFields(command, map[int]string{i: path}); ok {
				return updated
			}
		}
		break
	}
	return command
}

// claudeModelEnv is the part of an environment Claude's model list depends
// on: Sessions that share it share a list.
func claudeModelEnv(env []string) string {
	var own []string
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if name == "HOME" || name == "CLOUD_ML_REGION" || strings.HasPrefix(name, "ANTHROPIC_") || strings.HasPrefix(name, "CLAUDE_") || strings.HasPrefix(name, "AWS_") {
			own = append(own, entry)
		}
	}
	sort.Strings(own)
	sum := sha256.Sum256([]byte(strings.Join(own, "\x00")))
	return hex.EncodeToString(sum[:])
}

func (c *claudeModels) list(ctx context.Context, worker *classifier.Worker) ([]work.ClaudeModel, error) {
	command := c.claudeCommand(worker)
	if command == "" {
		return nil, errClaudeNotRunning
	}
	pid := worker.ProcessID
	live := pid > 0 && c.processToken != nil && runtime.GOOS != "windows"
	var start string
	original := command
	if live {
		var known bool
		start, known = c.processToken(pid)
		if !known {
			return nil, errClaudeNotRunning
		}
		image := claudeImage(pid)
		if !isClaudeImage(image) {
			// A cask upgrade may remove the file without ending the process.
			// The new link says nothing about what that process offers.
			c.mu.Lock()
			previous := c.processMenus[worker.ID]
			c.mu.Unlock()
			if previous.pid == pid && previous.start == start && previous.command == original {
				return previous.models, nil
			}
			return nil, errors.New("the running Claude executable is no longer available")
		}
		command = claudeImageCommand(command, image)
	}
	_, identity, _ := work.ModelProgram(command)
	// The Session's Claude has what the person's shell profile exports (a
	// provider, a pinned model); the daemon may not, and Claude names its
	// models by it. The list is read as that Claude reads its own.
	env := os.Environ()
	if live && c.environ != nil {
		if own := c.environ(pid); len(own) > 0 {
			env = own
		}
	}
	key := command + "\x00" + worker.Cwd + "\x00" + identity + "\x00" + claudeModelEnv(env)
	c.mu.Lock()
	cached, ok := c.lists[key]
	c.mu.Unlock()
	if !ok || identity == "" || time.Since(cached.at) >= claudeListFresh {
		models, err := c.read(ctx, command, worker.Cwd, env)
		if err != nil {
			return nil, err
		}
		cached = claudeModelList{models: models, at: time.Now()}
		c.mu.Lock()
		c.lists[key] = cached
		c.mu.Unlock()
	}
	if live {
		if current, ok := c.processToken(pid); !ok || current != start {
			return nil, errClaudeNotRunning
		}
		c.mu.Lock()
		if c.processMenus == nil {
			c.processMenus = make(map[string]processMenu)
		}
		c.processMenus[worker.ID] = processMenu{pid: pid, start: start, command: original, models: cached.models}
		c.mu.Unlock()
	}
	return cached.models, nil
}

// ModelsAvailable: Claude runs in the Session. A Session Mewla just made
// runs its shell before Claude starts, and Claude's list is read with
// Claude's own command line.
func (c *claudeModels) ModelsAvailable(worker *classifier.Worker) bool {
	return c.claudeCommand(worker) != ""
}

// Models reads the Session's menu.
func (c *claudeModels) Models(ctx context.Context, worker *classifier.Worker) (server.AgentModels, error) {
	models, err := c.list(ctx, worker)
	if err != nil {
		return server.AgentModels{}, err
	}
	var started time.Time
	if c.startedAt != nil {
		started = c.startedAt(worker)
	}
	// Only what the Claude running now wrote: one started again on the
	// conversation (--resume) runs its launch flags again.
	transcript := work.ReadClaudeTranscriptStateSince(c.transcriptOf(worker), started)
	c.mu.Lock()
	choice, chosen := c.applied[worker.ID]
	c.mu.Unlock()
	if chosen && !started.IsZero() && choice.at.Before(started) {
		chosen = false
	}
	launchModel, launchEffort := work.ClaudeLaunchModel(worker.Command)
	if launchModel == "" && c.launchArgs != nil {
		launchModel, launchEffort = work.ClaudeLaunchModel(c.launchArgs(worker))
	}
	current, effort := claudeCurrent(models, transcript, launchModel), launchEffort
	// The effort Claude itself says it runs: the request of its latest turn,
	// or a later switch or /effort. A reply names no effort, and does not
	// make the effort a switch set unknown (11-29: Brain on High read as
	// Default after its next reply, and after each daemon restart).
	if transcript.EffortKnown {
		effort = transcript.Effort
	}
	// Mewla's own switch, unless Claude's transcript says something newer
	// (an answer, or a switch the person made in the terminal).
	if chosen && !transcript.At.After(choice.at) {
		current = choice.value
	}
	if chosen && !transcript.EffortAt.After(choice.at) {
		effort = choice.effort
	}
	out := claudeAgentModels(models, current, effort)
	out.Pending, out.Failed = c.later.of(worker.ID), c.later.failure(worker.ID)
	return out, nil
}

// claudeCurrent is the picker value the Session runs on: the one its latest
// answer came from (the launch's own value when it resolves there), else the
// launch's --model, else Claude's default.
func claudeCurrent(models []work.ClaudeModel, transcript work.ClaudeTranscriptChoice, launch string) string {
	if transcript.Named != "" {
		for _, model := range models {
			if model.Value == launch && model.Name == transcript.Named {
				return launch
			}
		}
		for _, model := range models {
			if model.Name == transcript.Named {
				return model.Value
			}
		}
		return transcript.Named
	}
	if resolved := transcript.Resolved; resolved != "" {
		for _, model := range models {
			if model.Value == launch && model.Resolved == resolved {
				return launch
			}
		}
		for _, model := range models {
			if model.Value != "default" && model.Resolved == resolved {
				return model.Value
			}
		}
		for _, model := range models {
			if model.Resolved == resolved {
				return model.Value
			}
		}
		return resolved
	}
	if launch != "" {
		return launch
	}
	return "default"
}

func claudeAgentModels(models []work.ClaudeModel, current, effort string) server.AgentModels {
	out := server.AgentModels{Label: "Claude Code", Current: current, Effort: effort}
	for _, model := range models {
		out.Models = append(out.Models, server.AgentModel{ID: model.Value, Name: claudeModelLabel(models, model), Efforts: model.Efforts})
	}
	return out
}

// claudeModelLabel is what the person reads for a model: its name with its
// version, as Claude's own lines say it ("Opus 5.6"; the picker's label is
// only "Opus"). Default names the model it runs on now ("Default · Opus
// 5.5"), the one of Claude's list that resolves the same. A model Claude
// gives no name keeps its picker label.
func claudeModelLabel(models []work.ClaudeModel, model work.ClaudeModel) string {
	if model.Name != "" {
		return model.Name
	}
	if model.Value == "default" && model.Resolved != "" {
		for _, other := range models {
			if other.Value != model.Value && other.Name != "" && other.Resolved == model.Resolved {
				return "Default · " + other.Name
			}
		}
	}
	return model.DisplayName
}

// SetModel switches the Session in Claude's own picker, for this session only.
func (c *claudeModels) SetModel(ctx context.Context, worker *classifier.Worker, model, effort string) (server.AgentModels, error) {
	models, err := c.list(ctx, worker)
	if err != nil {
		return server.AgentModels{}, err
	}
	var target *work.ClaudeModel
	for i := range models {
		if models[i].Value == model {
			target = &models[i]
		}
	}
	if target == nil {
		return server.AgentModels{}, fmt.Errorf("Claude Code has no model %q", model)
	}
	if effort != "" && !containsString(target.Efforts, effort) {
		return server.AgentModels{}, noClaudeEffort(target, effort)
	}
	chosen := *target
	apply := func(ctx context.Context) error {
		// runs: the effort Claude's picker took the switch with (a pick of
		// the model alone keeps the effort Claude ran).
		runs, err := c.pick(ctx, worker, chosen, effort)
		if err != nil {
			return err
		}
		c.mu.Lock()
		c.applied[worker.ID] = claudeChoice{value: chosen.Value, effort: runs, at: time.Now()}
		c.mu.Unlock()
		if c.onApplied != nil {
			c.onApplied(worker, chosen.Value, runs)
		}
		return nil
	}
	// Claude's picker opens only between turns (typed during one, /model is
	// queued as a message): a choice made while it works or waits for an
	// answer is held and made when the turn ends.
	if c.later.busy(worker.ID) {
		c.later.hold(worker.ID, server.AgentChoice{Model: chosen.Value, Effort: effort}, apply)
		return c.Models(ctx, worker)
	}
	c.later.drop(worker.ID)
	if err := apply(ctx); err != nil {
		return server.AgentModels{}, err
	}
	return c.Models(ctx, worker)
}

// pick opens Claude's picker, moves to the model and effort, reading the
// screen after each key, and takes it for this session only. It answers the
// effort the picker took it with ("" for a model that takes none).
func (c *claudeModels) pick(ctx context.Context, worker *classifier.Worker, target work.ClaudeModel, effort string) (runs string, err error) {
	sessionID := worker.ID
	// Claude's answer to this switch is the first one it writes from now on
	// (its transcript stamps milliseconds).
	since := time.Now().Truncate(time.Millisecond)
	open := true
	defer func() {
		if err != nil && open {
			_ = c.screen.SendKey(sessionID, "Escape")
		}
	}()
	picker, err := c.openPicker(ctx, sessionID)
	if err != nil {
		// Nothing is open to close (a second Escape opens Claude's rewind).
		open = false
		return "", err
	}
	if picker, err = c.selectRow(ctx, sessionID, picker, target); err != nil {
		return "", err
	}
	if effort != "" {
		for steps := 0; picker.Effort != effort; steps++ {
			from, to := indexOf(target.Efforts, picker.Effort), indexOf(target.Efforts, effort)
			if from < 0 && !picker.Keys {
				return "", errors.New("the terminal is too small for Claude's model list to show the effort. Make it larger, then try again")
			}
			if from < 0 || steps > len(target.Efforts) {
				return "", fmt.Errorf("Claude's model list does not offer %s effort for %s here. Choose another effort", effort, claudeModelName(target))
			}
			key := "Right"
			if to < from {
				key = "Left"
			}
			if err := c.screen.SendKey(sessionID, key); err != nil {
				return "", err
			}
			before := picker.Effort
			if picker, err = c.waitPicker(ctx, sessionID, func(p work.ClaudePicker) bool { return p.Effort != before }); err != nil {
				return "", err
			}
		}
	}
	if picker.Keys && !picker.SessionOnly {
		return "", fmt.Errorf("Claude cannot switch to %s for this Session only. To switch here and for new sessions, type /model in its terminal", claudeModelName(target))
	}
	if err := c.screen.SendKey(sessionID, "s"); err != nil {
		return "", err
	}
	if err := c.waitApplied(ctx, worker, since); err != nil {
		return "", err
	}
	open = false
	return picker.Effort, nil
}

// claudeModelName is the name the Model sheet shows for a model.
func claudeModelName(model work.ClaudeModel) string {
	if model.Name != "" {
		return model.Name
	}
	return model.DisplayName
}

// selectRow moves the picker's selection to the model's row. The
// picker shows a window of its list, so a row that is not on screen is looked
// for: down, past the end to the top again, until every row was the selected
// one (12-29: "Claude's picker does not offer Opus 5.6" while it stood under
// "↓ 10 more").
func (c *claudeModels) selectRow(ctx context.Context, sessionID string, picker work.ClaudePicker, target work.ClaudeModel) (work.ClaudePicker, error) {
	label := target.DisplayName
	unfolded := false
	for looked := 0; !picker.Current().Is(label); {
		before := picker
		moved := func(p work.ClaudePicker) bool { return p.Current().Number != before.Current().Number }
		key, index := "Down", picker.Find(label)
		switch {
		case index >= 0 && index < picker.Selected:
			key = "Up"
		case index >= 0:
		case !unfolded && picker.Current().Is(work.ClaudePickerMore):
			// The rest of the list is folded under this row: open it.
			unfolded, looked, key = true, 0, "Enter"
			moved = func(p work.ClaudePicker) bool { return p.Total() != before.Total() }
		case looked >= picker.Total()-1:
			return picker, fmt.Errorf("Claude's model list in this Session has no %s. Type /model in its terminal to see the models it has", claudeModelName(target))
		default:
			looked++
		}
		if err := c.screen.SendKey(sessionID, key); err != nil {
			return picker, err
		}
		var err error
		if picker, err = c.waitPicker(ctx, sessionID, moved); err != nil {
			return picker, err
		}
	}
	return picker, nil
}

const claudeScreenWait = 4 * time.Second

// claudeOpenWait bounds how long Mewla waits for Claude's picker to open: a
// Claude just started (a new folder, its MCP servers) shows its prompt and
// takes text some seconds before its commands. It fits the switch's budget
// (server.sessionModelSetBudget) with the steps after it.
const claudeOpenWait = 10 * time.Second

// openPicker opens Claude's picker with /model, reading Claude's prompt on
// screen before each key: /model is typed only into an empty prompt, Enter
// is pressed once Claude shows the text (text and Enter that arrive together
// are a paste, and Claude takes the Enter as a new line), and a /model that
// did not open the picker is entered again, never typed again (nor after an
// Enter Claude took without opening it). A prompt
// holding the person's own text is left alone. On failure Mewla's /model is
// taken out of the prompt again, so it never joins the person's next message
// (11-25: on a new Session the retry typed /model twice and Claude answered
// "/model/model" as a message).
func (c *claudeModels) openPicker(ctx context.Context, sessionID string) (work.ClaudePicker, error) {
	deadline := time.Now().Add(claudeOpenWait)
	typed, typedAt := false, time.Time{}
	// entered: Enter was pressed on a /model Claude showed. A prompt empty
	// after that means Claude took the text (as a command still opening, or
	// queued or sent as a message): it is never typed again.
	entered := false
	last := ""
	for {
		screen, err := c.screen.CapturePaneContent(sessionID)
		if err != nil {
			return work.ClaudePicker{}, err
		}
		last = screen
		if picker, ok := work.ParseClaudePicker(screen); ok {
			return picker, nil
		}
		input, prompt := work.ClaudePromptInput(screen)
		switch {
		case !prompt:
			// Claude shows no prompt yet (starting, or a question of its own).
		case input == "" && !entered && (!typed || time.Since(typedAt) > 2*time.Second):
			// Typed again only into a prompt that stayed empty: Claude did
			// not take the text.
			if err := c.screen.SendInput(sessionID, "/model"); err != nil {
				return work.ClaudePicker{}, err
			}
			typed, typedAt = true, time.Now()
		case input == "/model":
			if err := c.screen.SendKey(sessionID, "Enter"); err != nil {
				return work.ClaudePicker{}, err
			}
			entered = true
			if picker, err := c.waitPicker(ctx, sessionID, func(work.ClaudePicker) bool { return true }); err == nil {
				return picker, nil
			}
		case input != "" && !typed:
			return work.ClaudePicker{}, fmt.Errorf("Claude's prompt holds text not sent yet: “%s”. Send or clear it, then try again", truncateRunes(input, 60))
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			if input, _ := work.ClaudePromptInput(last); input == "/model" {
				for range input {
					_ = c.screen.SendKey(sessionID, "BSpace")
				}
			}
			return work.ClaudePicker{}, fmt.Errorf("Claude's model list did not open. If Claude asks something in its terminal, answer it, then try again. Its last line: “%s”", truncateRunes(lastLine(last), 60))
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (c *claudeModels) waitPicker(ctx context.Context, sessionID string, ready func(work.ClaudePicker) bool) (work.ClaudePicker, error) {
	deadline := time.Now().Add(claudeScreenWait)
	last := ""
	for {
		screen, err := c.screen.CapturePaneContent(sessionID)
		if err != nil {
			return work.ClaudePicker{}, err
		}
		last = screen
		if picker, ok := work.ParseClaudePicker(screen); ok && ready(picker) {
			return picker, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return work.ClaudePicker{}, fmt.Errorf("Claude's model list stopped answering. Try again, or type /model in its terminal. Its last line: “%s”", truncateRunes(lastLine(last), 60))
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// waitApplied waits for Claude's answer to the switch in its transcript ("Set
// model to … for this session only"; anything else it answered is the
// failure, in its words). The screen is read only for Claude's question in a
// conversation already under way ("Switch model? … the full history gets
// re-read"): the person's pick in the Model sheet is that answer, so its first
// option, "Yes, switch to …", is taken (the classifier knows this confirm and
// never makes it the person's prompt). Lines on the screen do not decide:
// it keeps only its last ones, and after a few switches the earlier answers
// have scrolled away (a counted switch then never "arrived").
func (c *claudeModels) waitApplied(ctx context.Context, worker *classifier.Worker, since time.Time) error {
	sessionID := worker.ID
	deadline := time.Now().Add(claudeScreenWait)
	confirmed := false
	for {
		if answer, ok := work.ReadClaudeModelAnswerSince(c.transcriptOf(worker), since); ok {
			if answer.Named != "" && answer.SessionOnly {
				return nil
			}
			return errors.New(answer.Line)
		}
		screen, err := c.screen.CapturePaneContent(sessionID)
		if err != nil {
			return err
		}
		if _, open := work.ParseClaudePicker(screen); !open && !confirmed && classifier.ClaudeModelSwitchConfirm(screen) {
			if err := c.screen.SendKey(sessionID, "Enter"); err != nil {
				return err
			}
			confirmed = true
			deadline = time.Now().Add(claudeScreenWait)
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("Claude did not confirm the switch. Try again, or type /model in its terminal. Its last line: “%s”", truncateRunes(lastLine(screen), 60))
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func lastLine(screen string) string {
	lines := strings.Split(strings.TrimSpace(screen), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" && !strings.HasPrefix(line, "─") && !strings.HasPrefix(line, "⏵") {
			return line
		}
	}
	return ""
}

func indexOf(values []string, value string) int {
	for i, v := range values {
		if strings.EqualFold(v, value) {
			return i
		}
	}
	return -1
}

func containsString(values []string, value string) bool { return indexOf(values, value) >= 0 }

// Settle makes a pick held during the turn that just ended before the next
// message is sent, so that message runs on it.
func (c *claudeModels) Settle(ctx context.Context, worker *classifier.Worker) error {
	if worker == nil {
		return nil
	}
	return c.later.settle(ctx, worker.ID)
}

func noClaudeEffort(model *work.ClaudeModel, effort string) error {
	if len(model.Efforts) == 0 {
		return fmt.Errorf("%s takes no effort", model.DisplayName)
	}
	return fmt.Errorf("%s takes no %s effort; it has: %s", model.DisplayName, effort, strings.Join(model.Efforts, ", "))
}
