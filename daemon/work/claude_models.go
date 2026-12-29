package work

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/agentmodels"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/lazyre"
	"github.com/daoleno/mewla/daemon/procspawn"
	"github.com/daoleno/mewla/daemon/shellquote"
)

// ClaudeModel is one entry of Claude Code's own model list, as its model
// picker offers it with the person's sign-in.
type ClaudeModel struct {
	// Value is what Claude takes as --model ("default", "opus", "sonnet").
	Value string
	// DisplayName is the picker's label ("Default (recommended)", "Opus").
	DisplayName string
	// Resolved is the model id the value runs on ("claude-opus-5-6").
	Resolved string
	// Name is the model's name as Claude's own lines say it ("Opus 5.6"),
	// from the head of its picker description; "" for "default".
	Name string
	// Efforts are the effort levels the model takes, in Claude's order.
	Efforts []string
}

// ModelProgram follows the launcher's link and version-manager shim. An
// executor with its own PATH must not silently fall through to the daemon's.
func ModelProgram(command string) (string, string, error) {
	program := LaunchProgram(command)
	if fields, ok := shellquote.Fields(command); ok {
		if len(fields) > 0 && fields[0] == "env" {
			fields = fields[1:]
		}
		for len(fields) > 0 && strings.Contains(fields[0], "=") {
			fields = fields[1:]
		}
		if len(fields) > 0 {
			program = fields[0]
		}
	}
	if program == "" {
		return "", "", errors.New("no agent program in the Session's command")
	}
	if !strings.ContainsAny(program, "/\\") {
		for _, item := range withLaunchEnv(nil, command) {
			if path, ok := strings.CutPrefix(item, "PATH="); ok {
				for _, dir := range filepath.SplitList(path) {
					if !filepath.IsAbs(dir) {
						continue
					}
					if found, err := exec.LookPath(filepath.Join(dir, program)); err == nil {
						return agentmodels.Resolve(found)
					}
				}
				return "", "", exec.ErrNotFound
			}
		}
	}
	return agentmodels.Resolve(program)
}

// ReadClaudeModels asks the Claude Code of a launch command for its model
// list: the `initialize` control request of its stream-json mode answers
// with the models of its picker, without a model call. The run saves no
// session, runs no hooks and loads no MCP server.
func ReadClaudeModels(ctx context.Context, command, cwd string, env []string) ([]ClaudeModel, error) {
	program, _, err := ModelProgram(command)
	if err != nil {
		return nil, err
	}
	cmd := procspawn.CommandContext(ctx, "claude models", program, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--no-session-persistence", "--setting-sources", "user", "--settings", `{"disableAllHooks":true}`, "--strict-mcp-config")
	cmd.Dir = cwd
	cmd.Env = append(withLaunchEnv(env, command), "DISABLE_AUTOUPDATER=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second // a child that keeps stderr must not hold the answer
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// Wait also ends the copy of stderr: it is read only after this.
	end := sync.OnceFunc(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	defer end()
	// One that exits at once breaks this pipe; what it said on the way out is
	// the reason, not the pipe.
	_, unsent := io.WriteString(stdin, `{"type":"control_request","request_id":"mewla-models","request":{"subtype":"initialize"}}`+"\n")
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for scanner.Scan() {
		if models, ok, err := ParseClaudeInitialize(scanner.Bytes()); ok || err != nil {
			return models, err
		}
	}
	end()
	if reason := strings.TrimSpace(stderr.String()); reason != "" {
		return nil, fmt.Errorf("Claude Code: %s", reason)
	}
	if unsent != nil {
		return nil, fmt.Errorf("Claude Code could not be asked for its models: %w", unsent)
	}
	return nil, errors.New("Claude Code did not answer with its models")
}

// withLaunchEnv applies the leading assignments of a launch command
// ("env CLAUDE_CONFIG_DIR=/dir claude", the way an executor with its own
// sign-in starts) to env, so the list is that sign-in's.
func withLaunchEnv(env []string, command string) []string {
	fields, ok := shellquote.Fields(command)
	if !ok {
		fields = strings.Fields(command)
	}
	if len(fields) > 0 && fields[0] == "env" {
		fields = fields[1:]
	}
	out := append([]string(nil), env...)
	for _, field := range fields {
		key, value, found := strings.Cut(field, "=")
		if !found || key == "" || strings.HasPrefix(key, "-") || strings.ContainsAny(key, "/ ") {
			break
		}
		kept := out[:0]
		for _, entry := range out {
			if !strings.HasPrefix(entry, key+"=") {
				kept = append(kept, entry)
			}
		}
		out = append(kept, key+"="+value)
	}
	return out
}

// ParseClaudeInitialize reads one stream-json line; ok is true when it is the
// answer to Mewla's initialize request.
func ParseClaudeInitialize(line []byte) (models []ClaudeModel, ok bool, err error) {
	var frame struct {
		Type     string `json:"type"`
		Response struct {
			Subtype   string `json:"subtype"`
			RequestID string `json:"request_id"`
			Error     string `json:"error"`
			Response  struct {
				Models []struct {
					Value                 string   `json:"value"`
					DisplayName           string   `json:"displayName"`
					ResolvedModel         string   `json:"resolvedModel"`
					Description           string   `json:"description"`
					SupportsEffort        bool     `json:"supportsEffort"`
					SupportedEffortLevels []string `json:"supportedEffortLevels"`
				} `json:"models"`
			} `json:"response"`
		} `json:"response"`
	}
	if json.Unmarshal(line, &frame) != nil || frame.Type != "control_response" || frame.Response.RequestID != "mewla-models" {
		return nil, false, nil
	}
	if frame.Response.Subtype != "success" {
		return nil, true, fmt.Errorf("Claude Code: %s", strings.TrimSpace(frame.Response.Error))
	}
	for _, entry := range frame.Response.Response.Models {
		value := strings.TrimSpace(entry.Value)
		if value == "" {
			continue
		}
		model := ClaudeModel{Value: value, DisplayName: strings.TrimSpace(entry.DisplayName), Resolved: strings.TrimSpace(entry.ResolvedModel)}
		if name, _, found := strings.Cut(entry.Description, " · "); found && value != "default" {
			model.Name = strings.TrimSpace(name)
		}
		if entry.SupportsEffort {
			model.Efforts = entry.SupportedEffortLevels
		}
		models = append(models, model)
	}
	if len(models) == 0 {
		return nil, true, errors.New("Claude Code listed no models")
	}
	return models, true, nil
}

// ClaudeLaunchModel reads --model and --effort off a Claude launch command.
func ClaudeLaunchModel(command string) (model, effort string) {
	fields, ok := shellquote.Fields(command)
	if !ok {
		fields = strings.Fields(command)
	}
	for i := 0; i < len(fields); i++ {
		key, value, inline := strings.Cut(fields[i], "=")
		if key != "--model" && key != "--effort" {
			continue
		}
		if !inline {
			if i+1 >= len(fields) {
				break
			}
			i++
			value = fields[i]
		}
		if key == "--model" {
			model = value
		} else {
			effort = value
		}
	}
	return model, effort
}

// WithClaudeModelEffort is a Claude launch command started on model and
// effort: its own --model and --effort give way to them ("" keeps the
// command's own). A command Mewla cannot read is returned as it is.
func WithClaudeModelEffort(command, model, effort string) string {
	model, effort = strings.TrimSpace(model), strings.TrimSpace(effort)
	if model == "" && effort == "" {
		return command
	}
	fields, ok := shellquote.Fields(command)
	if !ok {
		return command
	}
	drop := map[int]bool{}
	for i := 0; i < len(fields); i++ {
		if fields[i] == "--" {
			// Past it nothing is an option: the new flags would be arguments.
			return command
		}
		key, _, inline := strings.Cut(fields[i], "=")
		if !(key == "--model" && model != "") && !(key == "--effort" && effort != "") {
			continue
		}
		drop[i] = true
		if !inline && i+1 < len(fields) {
			i++
			drop[i] = true
		}
	}
	out, ok := shellquote.DropFields(command, drop)
	if !ok {
		return command
	}
	if model != "" {
		out += " --model " + shellquote.Word(model)
	}
	if effort != "" {
		out += " --effort " + shellquote.Word(effort)
	}
	return out
}

// ClaudeTranscriptChoice is what a Claude transcript says the Session runs
// on: the model of its latest answer, or the model and effort of a later
// switch line ("Set model to `Sonnet 5.6` for this session only with `low`
// effort"), and when.
type ClaudeTranscriptChoice struct {
	// Resolved is the model id of the latest answer when no switch followed it.
	Resolved string
	// Named is the model name of a switch after the latest answer.
	Named string
	// Effort is the effort Claude runs, from the latest record that says it:
	// the request of its latest turn, a later switch that names one (Claude
	// names the effort only when the switch changed it) or /effort.
	Effort string
	// EffortKnown: a record said the effort ("" from a request is a model
	// that takes none).
	EffortKnown bool
	// EffortAt is when the record that said Effort was written.
	EffortAt time.Time
	At       time.Time
}

var claudeSwitchLine = lazyre.New("^Set model to `?([^`<]+?)`?( for this session only| and saved as your default for new sessions)?(?: with `?([a-z]+)`? effort)?$")

var claudeANSI = lazyre.New("\x1b\\[[0-9;]*[A-Za-z]")

// claudeEffortLine is Claude's answer to /effort: "Set effort level to high
// (saved as your default for new sessions): …".
var claudeEffortLine = lazyre.New("^Set effort level to `?([a-z]+)`?")

// ClaudeSwitch is what Claude's /model answered, in its own words: "Set
// model to `Sonnet 5.6` for this session only with `low` effort", "Kept
// model as Sonnet 5.6".
type ClaudeSwitch struct {
	// Line is Claude's answer as plain text.
	Line string
	// Named is the model a switch named; "" when the answer is no switch.
	Named string
	// Effort is the effort the switch named, if any.
	Effort string
	// SessionOnly: the switch is for this session only (Mewla's), not saved
	// as the default for new sessions.
	SessionOnly bool
	At          time.Time
}

// ParseClaudeSwitch reads Claude's answer to a /model (its command output,
// with or without the <local-command-stdout> wrapper).
func ParseClaudeSwitch(text string) ClaudeSwitch {
	text = strings.TrimSpace(claudeANSI.ReplaceAllString(text, ""))
	for _, tag := range []string{"local-command-stderr", "local-command-stdout"} {
		text = strings.TrimSuffix(strings.TrimPrefix(text, "<"+tag+">"), "</"+tag+">")
	}
	text = strings.TrimSpace(text)
	out := ClaudeSwitch{Line: strings.ReplaceAll(text, "`", "")}
	if match := claudeSwitchLine.FindStringSubmatch(text); match != nil {
		out.Named, out.SessionOnly, out.Effort = strings.TrimSpace(match[1]), match[2] == " for this session only", match[3]
	}
	return out
}

// claudeEffortAnswer is the level of Claude's answer to /effort ("" when the
// text is not one).
func claudeEffortAnswer(text string) string {
	text = strings.TrimSpace(claudeANSI.ReplaceAllString(text, ""))
	text = strings.TrimSpace(strings.TrimPrefix(text, "<local-command-stdout>"))
	if match := claudeEffortLine.FindStringSubmatch(text); match != nil {
		return match[1]
	}
	return ""
}

// claudeModelRecords walks a transcript tail's /model answers in order: each
// <local-command-stdout> that follows a <command-name>/model</command-name>
// record, each answer to /effort (kind "effort", its level as Effort), each
// request Claude sent for a turn (kind "request", with the effort it sent:
// Claude 2.1.332 records them) and each answer Claude gave (assistant) as
// itself. Claude writes a command's answer as a user record, or as a system
// "local_command" one.
func claudeModelRecords(tail []byte, visit func(kind string, at time.Time, model string, answer ClaudeSwitch)) {
	afterModel := false
	for _, line := range bytes.Split(tail, []byte("\n")) {
		isAnswer := bytes.Contains(line, []byte(`"assistant"`))
		isRequest := bytes.Contains(line, []byte(`"api-request"`))
		if !isAnswer && !isRequest && !bytes.Contains(line, []byte("local-command-stdout")) && !bytes.Contains(line, []byte("command-name")) {
			continue
		}
		var entry struct {
			Type        string    `json:"type"`
			Subtype     string    `json:"subtype"`
			Content     string    `json:"content"`
			Timestamp   time.Time `json:"timestamp"`
			QuerySource string    `json:"querySource"`
			Params      struct {
				Model        string `json:"model"`
				OutputConfig struct {
					Effort string `json:"effort"`
				} `json:"output_config"`
			} `json:"params"`
			Message struct {
				Model   string          `json:"model"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		var text string
		switch {
		case entry.Type == "api-request":
			// What Claude sent for a turn of the conversation: the effort
			// it runs, in its own request (side queries have their own).
			if entry.QuerySource == "repl_main_thread" && strings.TrimSpace(entry.Params.Model) != "" {
				visit("request", entry.Timestamp, strings.TrimSpace(entry.Params.Model), ClaudeSwitch{Effort: strings.TrimSpace(entry.Params.OutputConfig.Effort), At: entry.Timestamp})
			}
			continue
		case entry.Type == "assistant":
			if m := strings.TrimSpace(entry.Message.Model); m != "" && m != "<synthetic>" {
				visit("answer", entry.Timestamp, m, ClaudeSwitch{})
			}
			continue
		case entry.Type == "user":
			if json.Unmarshal(entry.Message.Content, &text) != nil {
				continue
			}
		case entry.Type == "system" && entry.Subtype == "local_command":
			text = entry.Content
		default:
			continue
		}
		text = strings.TrimSpace(text)
		switch {
		case strings.HasPrefix(text, "<command-name>"):
			afterModel = strings.HasPrefix(text, "<command-name>/model</command-name>")
		case strings.HasPrefix(text, "<local-command-stdout>"):
			if effort := claudeEffortAnswer(text); effort != "" {
				visit("effort", entry.Timestamp, "", ClaudeSwitch{Effort: effort, At: entry.Timestamp})
				afterModel = false
				continue
			}
			answer := ParseClaudeSwitch(text)
			// A switch line names itself; Claude's other answers to
			// /model ("Kept model as …") only follow its command record.
			if afterModel || answer.Named != "" {
				answer.At = entry.Timestamp
				visit("model", entry.Timestamp, "", answer)
			}
			afterModel = false
		}
	}
}

// ClaudeTranscriptState reads a Claude transcript tail for the model the
// Session runs on.
func ClaudeTranscriptState(tail []byte) ClaudeTranscriptChoice {
	return ClaudeTranscriptStateSince(tail, time.Time{})
}

// ClaudeTranscriptStateSince reads only the records written at or after
// since: the ones of the Claude running now. A Claude started again on the
// same conversation (--resume) starts on its launch flags and its saved
// defaults, not on a session-only switch the earlier Claude made (11-29: a
// resumed Brain was read as Low while it ran High).
func ClaudeTranscriptStateSince(tail []byte, since time.Time) ClaudeTranscriptChoice {
	var choice ClaudeTranscriptChoice
	claudeModelRecords(tail, func(kind string, at time.Time, model string, answer ClaudeSwitch) {
		if !since.IsZero() && at.Before(since) {
			return
		}
		switch {
		case kind == "request":
			choice.Effort, choice.EffortKnown, choice.EffortAt = answer.Effort, true, at
		case kind == "answer":
			choice.Resolved, choice.Named, choice.At = model, "", at
		case kind == "effort":
			choice.Effort, choice.EffortKnown, choice.EffortAt = answer.Effort, true, at
		case answer.Named != "":
			choice.Resolved, choice.Named, choice.At = "", answer.Named, at
			if answer.Effort != "" {
				choice.Effort, choice.EffortKnown, choice.EffortAt = answer.Effort, true, at
			}
		}
	})
	return choice
}

// ClaudeModelAnswerSince is Claude's latest answer to a /model written at or
// after since: how a switch Mewla made in Claude's picker turned out. ok is
// false while Claude has written none. The transcript, not the screen, is
// read: the screen keeps only its last lines, and after a few switches the
// earlier answers have scrolled away (0.4.29 held-pick loop).
func ClaudeModelAnswerSince(tail []byte, since time.Time) (answer ClaudeSwitch, ok bool) {
	claudeModelRecords(tail, func(kind string, at time.Time, _ string, got ClaudeSwitch) {
		if kind == "model" && !at.Before(since) {
			answer, ok = got, true
		}
	})
	return answer, ok
}

// ReadClaudeModelAnswerSince is ClaudeModelAnswerSince over the end of a
// transcript file.
func ReadClaudeModelAnswerSince(path string, since time.Time) (ClaudeSwitch, bool) {
	return ClaudeModelAnswerSince(readClaudeTail(path), since)
}

// ReadClaudeTranscriptStateSince is ClaudeTranscriptStateSince over the end
// of a transcript file.
func ReadClaudeTranscriptStateSince(path string, since time.Time) ClaudeTranscriptChoice {
	return ClaudeTranscriptStateSince(readClaudeTail(path), since)
}

// readClaudeTail is the last 512 KiB of a transcript file (nil when it
// cannot be read).
func readClaudeTail(path string) []byte {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	const window = 512 << 10
	if info, err := file.Stat(); err == nil && info.Size() > window {
		_, _ = file.Seek(info.Size()-window, io.SeekStart)
	}
	tail, _ := io.ReadAll(io.LimitReader(file, window))
	return tail
}

// ClaudePicker is Claude Code's model picker as its screen shows it: a window
// on its list. Claude draws the rows that fit the terminal (ten at most, two
// on a small one) and counts the others ("↑ 6 more", "↓ 10 more"); the window
// follows the selection.
type ClaudePicker struct {
	// Rows are the rows on screen, in order.
	Rows []ClaudePickerRow
	// Selected is the index in Rows of the highlighted row.
	Selected int
	// Above and Below are how many rows of the list are not on screen.
	Above, Below int
	// Effort is the effort level the picker shows ("" when the model has none).
	Effort string
	// SessionOnly is true when the picker offers its session-only key.
	SessionOnly bool
	// Keys is true when the line that names the picker's keys is on screen
	// whole (a list taller than the terminal pushes its end off).
	Keys bool
}

// ClaudePickerRow is one row of the picker.
type ClaudePickerRow struct {
	// Number is the row's number in the whole list, from 1; the fold's row
	// (ClaudePickerMore) has none and is 0.
	Number int
	// Label is the model's label, put together again when the terminal is too
	// narrow for it on one line.
	Label string
}

// ClaudePickerMore is the row that folds the rest of the list away, with a
// small triangle where the others have their number ("▸ More models"). Enter
// on it opens the fold; it picks and saves nothing. (Read in the source of
// Claude Code 2.1.332; no sign-in we had drew one.)
const ClaudePickerMore = "More models"

// Total is how many rows the whole list has.
func (p ClaudePicker) Total() int { return p.Above + len(p.Rows) + p.Below }

// Current is the highlighted row.
func (p ClaudePicker) Current() ClaudePickerRow { return p.Rows[p.Selected] }

// Find is the index in Rows of the row with this label, -1 when none on
// screen has it.
func (p ClaudePicker) Find(label string) int {
	for i, row := range p.Rows {
		if row.Is(label) {
			return i
		}
	}
	return -1
}

// Is reports whether the row carries the label. White space does not count: a
// label over several lines is broken at a space or inside a word.
func (r ClaudePickerRow) Is(label string) bool {
	return strings.Join(strings.Fields(r.Label), "") == strings.Join(strings.Fields(label), "")
}

var (
	claudePickerRow    = lazyre.New(`^(\s*(❯)?\s*(\d+)\.\s+)(\S.*)$`)
	claudePickerFold   = lazyre.New(`^\s*(❯)?\s*[▸▾]\s+More models\b`)
	claudePickerHidden = lazyre.New(`^\s*(↑|↓) (\d+) more$`)
	claudePickerGap    = lazyre.New(`\s{2,}`)
	claudePickerEffort = lazyre.New(`(?i)\b([a-z]+) effort\b(?: \(default\))?.*(?:←|to adjust)`)
)

// ParseClaudePicker reads the last model picker on a Claude Code screen.
func ParseClaudePicker(screen string) (ClaudePicker, bool) {
	lines := strings.Split(screen, "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == "Select model" {
			start = i
		}
	}
	if start < 0 {
		return ClaudePicker{}, false
	}
	picker := ClaudePicker{Selected: -1}
	// column is where the labels start; a line that starts there, right under
	// a row, goes on with that row's label (its description starts further in).
	column, inRow, last := 0, false, 0
	var rest []string
	for _, line := range lines[start+1:] {
		if match := claudePickerRow.FindStringSubmatch(line); match != nil {
			number, _ := strconv.Atoi(match[3])
			if last == 0 || number == last+1 {
				if match[2] != "" {
					picker.Selected = len(picker.Rows)
				}
				picker.Rows = append(picker.Rows, ClaudePickerRow{Number: number, Label: claudePickerLabel(match[4])})
				column, inRow, last = len([]rune(match[1])), true, number
				continue
			}
		}
		if match := claudePickerFold.FindStringSubmatch(line); match != nil {
			if match[1] != "" {
				picker.Selected = len(picker.Rows)
			}
			picker.Rows = append(picker.Rows, ClaudePickerRow{Label: ClaudePickerMore})
			inRow = false
			continue
		}
		if match := claudePickerHidden.FindStringSubmatch(strings.TrimRight(line, " ")); match != nil {
			count, _ := strconv.Atoi(match[2])
			if match[1] == "↑" {
				picker.Above = count
			} else {
				picker.Below = count
			}
			inRow = false
			continue
		}
		text := []rune(line)
		indent := len(text) - len([]rune(strings.TrimLeft(line, " ")))
		if inRow && strings.TrimSpace(line) != "" && indent >= column {
			if indent == column {
				row := &picker.Rows[len(picker.Rows)-1]
				row.Label = strings.TrimSpace(row.Label + " " + claudePickerLabel(string(text[column:])))
			}
			continue
		}
		inRow = false
		if match := claudePickerEffort.FindStringSubmatch(line); match != nil {
			picker.Effort = strings.ToLower(match[1])
			continue
		}
		rest = append(rest, strings.Fields(line)...)
	}
	if len(picker.Rows) == 0 || picker.Selected < 0 {
		return ClaudePicker{}, false
	}
	// The line of the keys wraps on a narrow terminal.
	keys := strings.ToLower(strings.Join(rest, " "))
	picker.SessionOnly = strings.Contains(keys, "use this session only")
	picker.Keys = strings.Contains(keys, "esc to cancel")
	return picker, true
}

// claudePickerLabel is the label at the head of a row's text: what stands
// before the description's column, without the mark of the model in use.
func claudePickerLabel(text string) string {
	if gap := claudePickerGap.FindStringIndex(text); gap != nil {
		text = text[:gap[0]]
	}
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "✔"))
}

// ClaudePromptInput reads Claude Code's prompt on a screen: the text after
// "❯" on the line under a rule, through the rule under it (a long text wraps
// over several lines; its dimmed placeholder reads as ""). prompt is false when the screen shows no prompt (a
// picker or a question in its place, or Claude not started yet).
func ClaudePromptInput(screen string) (input string, prompt bool) {
	lines := strings.Split(screen, "\n")
	rule := func(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "──") }
	for i := len(lines) - 1; i > 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "❯") || !rule(lines[i-1]) {
			continue
		}
		parts := []string{strings.TrimSpace(strings.TrimPrefix(line, "❯"))}
		closed := false
		for _, next := range lines[i+1:] {
			if rule(next) {
				closed = true
				break
			}
			parts = append(parts, strings.TrimSpace(next))
		}
		if !closed {
			// The first row of Claude's command menu, which hangs under the
			// prompt while a command is typed: the prompt is above it.
			continue
		}
		input := strings.TrimSpace(strings.Join(parts, " "))
		if claudePromptPlaceholder.MatchString(input) {
			input = ""
		}
		return input, true
	}
	return "", false
}

// claudePromptPlaceholder is the dimmed text Claude shows in an empty prompt
// (a suggestion on a new conversation, a hint after a provider error), the
// shapes watcher's claudeComposerRe accepts as an empty composer.
var claudePromptPlaceholder = lazyre.New(`^(?:Try[\t ]+(?:"[^"\n]+"|“[^”\n]+”|'[^'\n]+')|Resend your message to try again|Once fixed, resend your message)$`)

// ClaudeTranscriptFor is the transcript of a Claude Worker the way its Chat
// finds it ("" when it has none yet).
func ClaudeTranscriptFor(worker classifier.Worker) string {
	candidate, ok, err := findClaudeTranscript(worker, time.Now())
	if err != nil || !ok {
		return ""
	}
	return candidate.Path
}
