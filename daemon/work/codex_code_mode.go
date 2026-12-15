package work

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/lazyre"
)

// Codex code mode (the `exec` tool) runs a JavaScript cell that calls Codex's
// own tools. A cell often calls a helper it stored earlier
// (`await eval(load("sh"))(`cat README.md`, 500)`), which names no tool, so
// the cell's source cannot say what it did, and the reader never runs or
// guesses it. Codex itself records each command and patch a cell runs as an
// item_completed record (CommandExecution: the argv, exit code and output;
// FileChange: the paths and diffs). Those records are what a cell's rows are
// read from:
//
//   - a cell's first record becomes the cell's own row (same event, same id),
//     so a running cell turns into what it ran without a row jumping;
//   - each further record is a row of its own, at its own line;
//   - a cell that ran nothing Codex records is one "Run code" row, its source
//     never shown; one that only stores or prints values has no row;
//   - a cell that yields stays running until a wait on it ends it, and a turn
//     that ends with it still running leaves it stopped, never done;
//   - a script error after its commands is one failed row of its own.
//
// A record belongs to a cell when it started inside that cell's window (its
// call to its output, or a wait on it), or when its process is a background
// command the cell started (`session_id` in its output). Anything else stands
// alone; after the turn has ended it is dropped, so no row lands after the
// reply. A record a direct exec_command made carries that call's id: its row
// exists already.

// codexCell is one code-mode cell the reader saw called.
type codexCell struct {
	callID     string
	lineNumber int
	timestamp  string
	startMS    int64
	// bound: the cell's own event already shows one of Codex's records.
	bound bool
	// quiet: the cell only stores or prints values; it has no row unless it fails.
	quiet bool
	// running: the cell yielded and no wait has ended it yet.
	running bool
	// lastLine and lastTimestamp: the cell's latest record, after which a
	// cell still at work shows a running row (codeRunningRows).
	lastLine      int
	lastTimestamp string
}

// codexCellWindow is a span in which a cell's records are written: from the
// cell's call (or a wait on it) to its output.
type codexCellWindow struct {
	callID  string // the call whose output closes the window
	cell    string // the cell's call id
	startMS int64
}

type codexCodeMode struct {
	cells     map[string]*codexCell
	windows   []codexCellWindow
	byCellID  map[string]string // Codex's cell id ("9") → the cell's call id
	bySession map[string]string // a background command's session id → the cell that started it
	waits     map[string]string // a wait's call id → the cell it waits on
	// ended are the turns this read saw end; a record of one of them that no
	// cell claims is written after the reply and has no row. The read can
	// start in the middle of a turn (the bounded tail), so a turn is open
	// unless its end was seen.
	ended map[string]bool
}

func (b *codexConversationBuilder) codeMode() *codexCodeMode {
	if b.code == nil {
		b.code = &codexCodeMode{
			cells:     map[string]*codexCell{},
			byCellID:  map[string]string{},
			bySession: map[string]string{},
			waits:     map[string]string{},
			ended:     map[string]bool{},
		}
	}
	return b.code
}

// codexCodeCellName is the tool name of a cell whose calls the reader cannot
// name: Codex's own name for the tool, never the "tool" a result with no seen
// call gets.
const codexCodeCellName = "exec"

// addCodeCell records a code-mode cell's call. The cell runs until its output.
func (b *codexConversationBuilder) addCodeCell(lineNumber int, timestamp, callID, input string) {
	callID = strings.TrimSpace(callID)
	calls := parseCodexExecWrapper(input)
	cell := &codexCell{callID: callID, lineNumber: lineNumber, timestamp: timestamp, startMS: timestampMS(timestamp)}
	code := b.codeMode()
	if callID != "" {
		code.cells[callID] = cell
		code.windows = append(code.windows, codexCellWindow{callID: callID, cell: callID, startMS: cell.startMS})
	}
	switch {
	case len(calls) == 0 && codexQuietCell(input):
		cell.quiet = true
	case len(calls) == 0:
		// What the cell runs is named only by Codex's records, if any come: its
		// source stays off the row.
		b.addToolStart(lineNumber, timestamp, callID, codexCodeCellName, "", "running", "")
	default:
		b.addExecWrapperCall(lineNumber, timestamp, callID, input, "running")
	}
}

// codeWait reads a wait call on a cell: true when the wait is on a cell the
// reader knows, whose output it then carries; such a wait has no row.
func (b *codexConversationBuilder) codeWait(timestamp, callID, arguments string) bool {
	if b.code == nil {
		return false
	}
	var payload struct {
		CellID json.RawMessage `json:"cell_id"`
	}
	if json.Unmarshal([]byte(arguments), &payload) != nil {
		return false
	}
	cellID := strings.Trim(strings.TrimSpace(string(payload.CellID)), `"`)
	cell := b.code.byCellID[cellID]
	callID = strings.TrimSpace(callID)
	if cellID == "" || cell == "" || callID == "" {
		return false
	}
	b.code.waits[callID] = cell
	b.code.windows = append(b.code.windows, codexCellWindow{callID: callID, cell: cell, startMS: b.code.cells[cell].startMS})
	return true
}

// codeOutput reads the output of a cell, or of a wait on one; false for any
// other call's output.
func (b *codexConversationBuilder) codeOutput(lineNumber int, timestamp, callID, output string) bool {
	callID = strings.TrimSpace(callID)
	if b.code == nil {
		return b.orphanCodeOutput(lineNumber, timestamp, callID, output)
	}
	cellCall, isWait := b.code.waits[callID]
	if !isWait {
		cellCall = callID
	}
	cell := b.code.cells[cellCall]
	if cell == nil {
		return b.orphanCodeOutput(lineNumber, timestamp, callID, output)
	}
	b.closeCodeWindow(callID)
	if isWait {
		delete(b.code.waits, callID)
	}
	header, body := codexCellOutputParts(output)
	for _, session := range codexSessionIDs(body) {
		b.code.bySession[session] = cellCall
	}
	if cellID, ok := strings.CutPrefix(header, "Script running with cell ID "); ok {
		cell.running = true
		if fields := strings.Fields(cellID); len(fields) > 0 {
			b.code.byCellID[fields[0]] = cellCall
		}
		return true
	}
	cell.running = false
	failed := header == "Script failed"
	index, hasEvent := b.eventByCall[cellCall]
	switch {
	case cell.bound:
		// The cell's rows are the records it ran; a script that then failed is
		// a row of its own, so no command reads as failed that did not.
		if failed {
			b.addEvent(CodexConversationEvent{
				ID: b.eventID(lineNumber), Timestamp: timestamp, Kind: "tool", Title: "Tool", ToolName: codexCodeCellName,
				Output: truncateConversationBody(body), CallID: cellCall + ":error", Status: "failed", Source: "codex_rollout",
			})
		}
	case !hasEvent:
		if failed {
			if b.addEvent(CodexConversationEvent{
				ID: b.eventID(cell.lineNumber), Timestamp: cell.timestamp, Kind: "tool", Title: "Tool", ToolName: codexCodeCellName,
				Output: truncateConversationBody(body), CallID: cellCall, Status: "failed", Source: "codex_rollout",
			}) {
				b.events[len(b.events)-1].settleTool(timestamp)
			}
		}
	default:
		event := &b.events[index]
		switch event.Kind {
		case "command":
			// A cell that called tools.exec_command, with no record of it (an
			// older Codex): the command's output is the cell's.
			b.updateCommandOutput(lineNumber, timestamp, cellCall, body)
			if failed {
				event.Status = "failed"
			}
		case "tool":
			event.Output = codexToolPayloadText(body)
			event.Status = "done"
			if failed {
				event.Status = "failed"
			} else if codexToolOutputStatus(body) == "failed" && event.ToolName != codexCodeCellName {
				event.Status = "failed"
			}
			event.settleTool(timestamp)
		default:
			if failed {
				event.Status = "failed"
			}
			event.settleTool(timestamp)
		}
	}
	return true
}

// orphanCodeOutput reads a cell's output whose call this read never saw (the
// bounded tail began after it): what the cell ran has its rows already, so a
// cell that ended well has none, and one that failed is a failed "Run code".
func (b *codexConversationBuilder) orphanCodeOutput(lineNumber int, timestamp, callID, output string) bool {
	if _, seen := b.eventByCall[callID]; seen || callID == "" {
		return false
	}
	header, body := codexCellOutputParts(output)
	switch {
	case header == "Script failed":
		b.addEvent(CodexConversationEvent{
			ID: b.eventID(lineNumber), Timestamp: timestamp, Kind: "tool", Title: "Tool", ToolName: codexCodeCellName,
			Output: truncateConversationBody(body), CallID: callID, Status: "failed", Source: "codex_rollout",
		})
		return true
	case strings.HasPrefix(header, "Script "):
		return true
	}
	return false
}

func (b *codexConversationBuilder) closeCodeWindow(callID string) {
	windows := b.code.windows[:0]
	for _, window := range b.code.windows {
		if window.callID != callID {
			windows = append(windows, window)
		}
	}
	b.code.windows = windows
}

// codeTurnEnded is told a turn ended. It leaves every cell still running
// stopped: nothing will say it finished.
func (b *codexConversationBuilder) codeTurnEnded(turnID string) {
	if turnID = strings.TrimSpace(turnID); turnID != "" {
		b.codeMode().ended[turnID] = true
	}
	if b.code == nil {
		return
	}
	for callID, cell := range b.code.cells {
		index, ok := b.eventByCall[callID]
		if !ok || index < 0 || index >= len(b.events) {
			continue
		}
		if b.events[index].Status == "running" {
			b.events[index].Status = "interrupted"
		}
		cell.running = false
	}
	b.code.cells = map[string]*codexCell{}
	b.code.windows = nil
	b.code.byCellID = map[string]string{}
	b.code.bySession = map[string]string{}
	b.code.waits = map[string]string{}
}

// codeRunningRows are the rows of cells still at work after what Codex has
// recorded of them: a cell whose row already shows its first command may be
// running its next. Each goes when the cell's output comes.
func (b *codexConversationBuilder) codeRunningRows() []CodexConversationEvent {
	if b.code == nil {
		return nil
	}
	var rows []CodexConversationEvent
	seen := map[string]bool{}
	for _, window := range b.code.windows {
		cell := b.code.cells[window.cell]
		if cell == nil || !cell.bound || seen[window.cell] {
			continue
		}
		seen[window.cell] = true
		timestamp := cell.lastTimestamp
		if parsed, err := time.Parse(time.RFC3339Nano, timestamp); err == nil {
			timestamp = parsed.Add(time.Millisecond).UTC().Format(time.RFC3339Nano)
		}
		rows = append(rows, CodexConversationEvent{
			ID: fmt.Sprintf("%s:%d", b.eventID(cell.lineNumber), cell.lastLine), Seq: cell.lastLine, Timestamp: timestamp,
			Kind: "tool", Title: "Tool", ToolName: codexCodeCellName, CallID: window.cell + ":running", Status: "running", Source: "codex_rollout",
		})
	}
	return rows
}

// codexItemRecord is the part of an item_completed record the reader uses.
type codexItemRecord struct {
	Type             string                     `json:"type"`
	ID               string                     `json:"id"`
	ProcessID        string                     `json:"process_id"`
	Path             string                     `json:"path"`
	Server           string                     `json:"server"`
	Tool             string                     `json:"tool"`
	Arguments        json.RawMessage            `json:"arguments"`
	Result           json.RawMessage            `json:"result"`
	Error            json.RawMessage            `json:"error"`
	Command          []string                   `json:"command"`
	Status           string                     `json:"status"`
	AggregatedOutput string                     `json:"aggregated_output"`
	ExitCode         *int                       `json:"exit_code"`
	Changes          map[string]codexItemChange `json:"changes"`
	Duration         *struct {
		Secs  int64 `json:"secs"`
		Nanos int64 `json:"nanos"`
	} `json:"duration"`
}

type codexItemChange struct {
	Type        string `json:"type"`
	UnifiedDiff string `json:"unified_diff"`
	Content     string `json:"content"`
	MovePath    string `json:"move_path"`
}

// addCodeItem reads one of Codex's item_completed records of a command or a
// patch.
func (b *codexConversationBuilder) addCodeItem(lineNumber int, timestamp, turnID string, item codexItemRecord, startedMS, completedMS int64) {
	id := strings.TrimSpace(item.ID)
	if id == "" {
		return
	}
	if _, exists := b.eventByCall[id]; exists {
		// A direct exec_command or apply_patch: its row is the call's own.
		return
	}
	code := b.codeMode()
	cellCall := ""
	if session := strings.TrimSpace(item.ProcessID); session != "" {
		cellCall = code.bySession[session]
	}
	if cellCall == "" && len(code.windows) == 1 {
		window := code.windows[0]
		if startedMS == 0 || window.startMS == 0 || startedMS >= window.startMS {
			cellCall = window.cell
		}
	}
	if cellCall == "" && code.ended[strings.TrimSpace(turnID)] {
		// Written after the turn ended (a background command Codex stopped):
		// no row after the reply.
		return
	}
	event, ok := codexItemEvent(item)
	if !ok {
		return
	}
	event.Source = "codex_rollout"
	cell := code.cells[cellCall]
	if cell != nil {
		cell.lastLine, cell.lastTimestamp = lineNumber, timestamp
	}
	if cell != nil && !cell.bound {
		cell.bound = true
		cell.quiet = false
		if index, exists := b.eventByCall[cellCall]; exists && index >= 0 && index < len(b.events) {
			existing := &b.events[index]
			// The cell's own guess from its source (a nested call it named, or
			// none) gives way to what Codex recorded it ran.
			if existing.Kind == "tool" || existing.Kind == event.Kind {
				event.ID = existing.ID
				event.Seq = existing.Seq
				event.Timestamp = existing.Timestamp
				event.StartedAt = existing.StartedAt
				event.CallID = cellCall
				*existing = event
				existing.settleTool(timestamp)
				return
			}
		} else {
			event.ID = b.eventID(cell.lineNumber)
			event.Timestamp = cell.timestamp
			event.CallID = cellCall
			if b.addEvent(event) {
				b.events[len(b.events)-1].settleTool(timestamp)
			}
			return
		}
	}
	event.ID = b.eventID(lineNumber)
	event.Timestamp = timestamp
	event.CallID = id
	// How long it ran: the longer of its record's span and Codex's own
	// measure (a quick command's record starts when it ends).
	if completedMS > 0 {
		ran := time.Duration(0)
		if startedMS > 0 && completedMS > startedMS {
			ran = time.Duration(completedMS-startedMS) * time.Millisecond
		}
		if item.Duration != nil {
			ran = max(ran, time.Duration(item.Duration.Secs)*time.Second+time.Duration(item.Duration.Nanos))
		}
		end := time.UnixMilli(completedMS).UTC()
		event.StartedAt = end.Add(-ran).Format(time.RFC3339Nano)
		event.EndedAt = end.Format(time.RFC3339Nano)
	}
	b.addEvent(event)
}

// codexItemEvent is the row of one command or patch record.
func codexItemEvent(item codexItemRecord) (CodexConversationEvent, bool) {
	switch item.Type {
	case "CommandExecution":
		command := cleanConversationText(shellCommandLabel(item.Command))
		if command == "" {
			return CodexConversationEvent{}, false
		}
		exitCode := 0
		if item.ExitCode != nil {
			exitCode = *item.ExitCode
		}
		status, title := "done", "Command finished"
		if exitCode != 0 || strings.EqualFold(strings.TrimSpace(item.Status), "failed") {
			status, title = "failed", "Command failed"
		}
		return CodexConversationEvent{
			// The command line as Codex ran it, its secrets masked: it shows when the step is opened.
			Kind: "command", Title: title, ToolName: "exec_command", Command: maskSecrets(command), ExitCode: &exitCode,
			Status: status, Body: truncateConversationBody(cleanConversationText(item.AggregatedOutput)),
		}, true
	case "McpToolCall":
		server, tool := strings.TrimSpace(item.Server), strings.TrimSpace(item.Tool)
		if tool == "" {
			return CodexConversationEvent{}, false
		}
		name := tool
		if server != "" {
			name = "mcp__" + server + "__" + tool
		}
		status := "done"
		if !strings.EqualFold(strings.TrimSpace(item.Status), "completed") || codexMcpResultFailed(item.Result) ||
			(len(item.Error) > 0 && string(item.Error) != "null") {
			status = "failed"
		}
		output := codexMcpResultText(item.Result)
		if status == "failed" && output == "" {
			output = codexJSONPayloadText(item.Error)
		}
		return CodexConversationEvent{
			Kind: "tool", Title: "Tool", ToolName: name, Input: string(item.Arguments),
			Output: truncateConversationBody(output), Status: status,
		}, true
	case "ImageView":
		path := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(item.Path), "file://"))
		if path == "" {
			return CodexConversationEvent{}, false
		}
		input, _ := json.Marshal(map[string]string{"path": path})
		return CodexConversationEvent{Kind: "tool", Title: "Tool", ToolName: "view_image", Input: string(input), Status: "done"}, true
	case "FileChange":
		changes := codexItemFileChanges(item.Changes)
		if len(changes) == 0 {
			return CodexConversationEvent{}, false
		}
		files := patchSurfacesFromChanges(changes)
		title := fmt.Sprintf("Patch %d file", len(files))
		if len(files) != 1 {
			title += "s"
		}
		status := "done"
		if strings.EqualFold(strings.TrimSpace(item.Status), "failed") {
			status = "failed"
		}
		return CodexConversationEvent{Kind: "patch", Title: title, Files: files, FileChanges: changes, Status: status}, true
	}
	return CodexConversationEvent{}, false
}

// codexMcpResultText is an MCP result's text content.
func codexMcpResultText(raw json.RawMessage) string {
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return ""
	}
	var parts []string
	for _, part := range result.Content {
		if part.Type == "text" && strings.TrimSpace(part.Text) != "" {
			parts = append(parts, part.Text)
		}
	}
	return cleanConversationText(strings.Join(parts, "\n"))
}

func codexMcpResultFailed(raw json.RawMessage) bool {
	var result struct {
		IsError bool `json:"isError"`
	}
	return json.Unmarshal(raw, &result) == nil && result.IsError
}

// codexItemFileChanges reads a FileChange record's paths and line counts; its
// contents stay out.
func codexItemFileChanges(changes map[string]codexItemChange) []CodexConversationFileChange {
	paths := make([]string, 0, len(changes))
	for path := range changes {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	out := make([]CodexConversationFileChange, 0, len(paths))
	for _, path := range paths {
		change := changes[path]
		added, removed := 0, 0
		switch change.Type {
		case "add":
			if content := strings.TrimSuffix(change.Content, "\n"); content != "" {
				added = strings.Count(content, "\n") + 1
			}
		case "delete":
			if content := strings.TrimSuffix(change.Content, "\n"); content != "" {
				removed = strings.Count(content, "\n") + 1
			}
		default:
			for _, line := range strings.Split(change.UnifiedDiff, "\n") {
				switch {
				case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
				case strings.HasPrefix(line, "+"):
					added++
				case strings.HasPrefix(line, "-"):
					removed++
				}
			}
		}
		operation := strings.TrimSpace(change.Type)
		if operation == "" {
			operation = "update"
		}
		out = append(out, CodexConversationFileChange{
			Path: strings.TrimSpace(path), MovePath: strings.TrimSpace(change.MovePath), Operation: operation,
			Additions: &added, Deletions: &removed,
		})
	}
	return out
}

// codexCellOutputParts splits a cell's (or a wait's) output into its first
// line ("Script completed", "Script failed", "Script running with cell ID 9")
// and what the script printed.
func codexCellOutputParts(output string) (string, string) {
	output = strings.ReplaceAll(output, "\r\n", "\n")
	lines := strings.Split(strings.TrimLeft(output, "\n"), "\n")
	header := strings.TrimSpace(lines[0])
	if !strings.HasPrefix(header, "Script ") {
		return "", cleanConversationText(output)
	}
	rest := lines[1:]
	for len(rest) > 0 {
		trimmed := strings.TrimSpace(rest[0])
		if strings.HasPrefix(trimmed, "Wall time") || trimmed == "Output:" || trimmed == "" {
			rest = rest[1:]
			continue
		}
		break
	}
	return header, cleanConversationText(strings.Join(rest, "\n"))
}

var codexSessionIDPattern = lazyre.New(`"session_id"\s*:\s*"?(\d+)`)

// codexSessionIDs are the background commands a cell's output names: an
// exec_command result left running ({"session_id": 7301, …}) or Codex's
// "Process running with session ID 7301".
func codexSessionIDs(output string) []string {
	var ids []string
	for _, match := range codexSessionIDPattern.FindAllStringSubmatch(output, -1) {
		ids = append(ids, match[1])
	}
	if id := codexProcessSessionID(output); id != "" {
		ids = append(ids, id)
	}
	return ids
}

// codexQuietCell reports a cell whose code, outside its strings and comments,
// calls nothing but store, load, text and JSON helpers: it keeps or prints
// values and works on nothing.
func codexQuietCell(source string) bool {
	quiet := map[string]bool{"store": true, "load": true, "text": true, "stringify": true, "parse": true, "String": true, "exit": true}
	code := codexCodeOutsideStrings(source)
	if strings.Contains(code, "await") || strings.Contains(code, "tools") {
		return false
	}
	called := false
	for index := 0; index < len(code); index++ {
		if code[index] != '(' {
			continue
		}
		end := index
		for end > 0 && (code[end-1] == ' ' || code[end-1] == '\t') {
			end--
		}
		start := end
		for start > 0 && isIdentPart(code[start-1]) {
			start--
		}
		name := code[start:end]
		if name == "" {
			// A grouping or a call of a call's result: (eval(load("x")))(…).
			if end > 0 && code[end-1] == ')' {
				return false
			}
			continue
		}
		if !quiet[name] {
			return false
		}
		called = true
	}
	return called
}

// codexCodeOutsideStrings is a cell's source with its strings, template
// literals and comments blanked.
func codexCodeOutsideStrings(source string) string {
	var b strings.Builder
	for index := 0; index < len(source); {
		ch := source[index]
		next := index + 1
		switch {
		case ch == '"' || ch == '\'':
			next = skipJSQuotedString(source, index)
		case ch == '`':
			next = skipJSTemplateLiteral(source, index)
		case ch == '/' && index+1 < len(source) && source[index+1] == '/':
			next = skipJSLineComment(source, index)
		case ch == '/' && index+1 < len(source) && source[index+1] == '*':
			next = skipJSBlockComment(source, index)
		default:
			b.WriteByte(ch)
			index = next
			continue
		}
		if next <= index {
			next = index + 1
		}
		b.WriteString(` "" `)
		index = next
	}
	return b.String()
}

func timestampMS(timestamp string) int64 {
	parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(timestamp))
	if err != nil {
		return 0
	}
	return parsed.UnixMilli()
}
