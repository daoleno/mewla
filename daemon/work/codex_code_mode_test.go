package work

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testdata/codexhelper/helper.jsonl is an invented Codex code-mode turn shaped
// like codex 0.177.4's rollouts (a mock provider driving a real codex,
// 12-15): cells that call a stored helper, a cd prefix, a cell of two CI
// checks, a search, an edit recorded as a FileChange, a failing test, a cell
// that yields and a wait on it, a background command polled with
// write_stdin, a browser (MCP) call through a helper, a string that looks
// like a call, a script error after a
// command, two cells Codex records nothing for, a wait on a missing cell, a
// direct exec_command and a secret in a command line.
const codexHelperRollout = "testdata/codexhelper/helper.jsonl"

type codeRow struct {
	kind, label, status, result string
}

func (row codeRow) String() string {
	return fmt.Sprintf("%s %q %s %s", row.kind, row.label, row.status, row.result)
}

func readCodeRows(t *testing.T, path string) ([]codeRow, CodexConversation) {
	t.Helper()
	conversation, err := parseCodexConversation(path)
	if err != nil {
		t.Fatal(err)
	}
	conversation = SanitizeConversationProjection(conversation)
	var rows []codeRow
	for _, event := range conversation.Events {
		switch event.Kind {
		case "user_message", "assistant_message", "status", "commentary", "reasoning":
			continue
		}
		if event.Tool == nil {
			// The apps draw a call with no tool record as a bare "Use Tool".
			rows = append(rows, codeRow{kind: "unread", label: event.ToolName, status: event.Status})
			continue
		}
		label := firstNonEmpty(event.Tool.Target, event.Tool.Name)
		rows = append(rows, codeRow{kind: event.Tool.Kind, label: label, status: event.Tool.Status, result: event.Tool.Result})
	}
	return rows, conversation
}

func TestCodexCodeModeCellsReadWhatCodexRan(t *testing.T) {
	rows, conversation := readCodeRows(t, codexHelperRollout)
	want := []codeRow{
		{"read", "README.md", "done", ""},
		{"command", "git status --short && git log --oneline -3", "done", ""},
		{"command", "gh run view 4576 --json status,conclusion", "done", ""},
		{"command", "gh pr checks 812", "done", ""},
		{"search", "retryPayment", "done", "2 results"},
		{"edit", "/home/me/work/shop-web/src/cart.ts", "done", ""},
		{"command", "npm test -- cart", "failed", "exit 1"},
		{"command", "npm run build", "done", ""},
		{"command", "npm run preview", "done", ""},
		{"wait", "", "done", ""},
		{"browser", "http://localhost:4173/cart", "done", ""},
		{"command", "git diff --stat", "done", ""},
		{"other", "Run code", "failed", ""},
		{"other", "Run code", "done", ""},
		{"other", "Run code", "done", ""},
		{"wait", "", "failed", ""},
		{"read", "package.json", "done", ""},
		{"command", `gh api -H "Authorization: Bearer •••" repos/acme/shop/actions/runs`, "done", ""},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows:\n%s\nwant:\n%s", joinRows(rows), joinRows(want))
	}
	for index := range want {
		if rows[index] != want[index] {
			t.Errorf("row %d = %s, want %s", index, rows[index], want[index])
		}
	}
	for _, event := range conversation.Events {
		// No cell's JavaScript reaches a row: what a row shows is what Codex ran.
		for _, field := range []string{event.Input, event.Output, event.Body, event.Command} {
			if strings.Contains(field, "eval(load(") || strings.Contains(field, "store(") {
				t.Errorf("%s carries a cell's source: %q", event.ID, field)
			}
		}
		if event.Tool != nil && strings.Contains(event.Tool.Target, "abcdefghijklmnopqrstu") {
			t.Errorf("a secret reached a row's target: %q", event.Tool.Target)
		}
	}
	edit := conversation.Events[indexOfTool(conversation, ToolKindEdit)].Tool
	if edit.Added == nil || *edit.Added != 2 || edit.Removed == nil || *edit.Removed != 1 {
		t.Errorf("edit counts = %v/%v, want +2 −1", edit.Added, edit.Removed)
	}
	build := conversation.Events[indexOfTarget(conversation, "npm run build")].Tool
	if build.DurationMS < 20_000 {
		t.Errorf("the yielded build took %d ms, want its whole run", build.DurationMS)
	}
}

// Read as Codex writes it, line by line: no prefix has an unread call or a
// cell that reads done before its output, and a row, once there, keeps its id
// to the end (the app keeps it mounted and its place).
func TestCodexCodeModeCellsStreamInPlace(t *testing.T) {
	data, err := os.ReadFile(codexHelperRollout)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(strings.TrimSpace(string(data)), "\n")
	_, full := readCodeRows(t, codexHelperRollout)
	final := map[string]bool{}
	for _, event := range full.Events {
		final[event.ID] = true
	}
	dir := t.TempDir()
	for count := 1; count <= len(lines); count++ {
		path := filepath.Join(dir, fmt.Sprintf("prefix-%02d.jsonl", count))
		if err := os.WriteFile(path, []byte(strings.Join(lines[:count], "")), 0o644); err != nil {
			t.Fatal(err)
		}
		rows, conversation := readCodeRows(t, path)
		for _, row := range rows {
			if row.kind == "unread" {
				t.Fatalf("prefix %d has an unread call %s", count, row)
			}
		}
		running := false
		for _, event := range conversation.Events {
			if event.Tool != nil && event.Tool.Status == ToolStatusRunning {
				running = true
			}
			// Only a cell's running row goes, when its output comes.
			if !final[event.ID] && (event.Tool == nil || event.Tool.Status != ToolStatusRunning || event.ToolName != codexCodeCellName) {
				t.Errorf("prefix %d row %s (%s %s) is gone from the full read", count, event.ID, event.Kind, event.ToolName)
			}
		}
		// A cell between its call and its output (or a wait on it) always has a running row, whatever it has
		// recorded so far.
		if open := openCodeCalls(lines[:count]); open > 0 && !running {
			t.Errorf("prefix %d: %d cell(s) at work but no running row", count, open)
		}
		last := lines[count-1]
		if strings.Contains(last, `"type": "custom_tool_call"`) {
			event := conversation.Events[len(conversation.Events)-1]
			if strings.Contains(last, `store(`) || strings.Contains(last, `text(\"tools.`) {
				continue
			}
			if event.Tool == nil || event.Tool.Status != ToolStatusRunning {
				t.Errorf("prefix %d: a cell just called reads %+v, want running", count, event.Tool)
			}
		}
	}
}

// The reader reads a rollout's last 4 MiB, so a long turn is often read from its middle: from any line on, no
// call is unread (a cell's output whose call is out of the read has no row, or a failed one), and every command
// Codex recorded in the turn has its row.
func TestCodexCodeModeCellsReadFromTheMiddle(t *testing.T) {
	data, err := os.ReadFile(codexHelperRollout)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(strings.TrimSpace(string(data)), "\n")
	dir := t.TempDir()
	for start := 2; start < len(lines); start++ {
		suffix := append([]string{lines[0]}, lines[start:]...)
		path := filepath.Join(dir, fmt.Sprintf("suffix-%02d.jsonl", start))
		if err := os.WriteFile(path, []byte(strings.Join(suffix, "")), 0o644); err != nil {
			t.Fatal(err)
		}
		rows, conversation := readCodeRows(t, path)
		for _, row := range rows {
			if row.kind == "unread" {
				t.Errorf("read from line %d: unread call %s", start+1, row)
			}
		}
		shown := map[string]bool{}
		for _, event := range conversation.Events {
			shown[event.Command] = true
		}
		for _, line := range suffix {
			if strings.Contains(line, `"task_complete"`) {
				break
			}
			var record struct {
				Payload struct {
					Type string          `json:"type"`
					Item codexItemRecord `json:"item"`
				} `json:"payload"`
			}
			if json.Unmarshal([]byte(line), &record) != nil || record.Payload.Item.Type != "CommandExecution" {
				continue
			}
			command := maskSecrets(shellCommandLabel(record.Payload.Item.Command))
			if !shown[command] {
				t.Errorf("read from line %d: the recorded command %q has no row", start+1, command)
			}
		}
	}
}

// An older Codex records no items: each cell is still a call the apps can
// read ("Run code", or the nested call it names), never "tool"; a yielded cell
// runs until the wait on it ends.
func TestCodexCodeModeCellsWithoutRecords(t *testing.T) {
	data, err := os.ReadFile(codexHelperRollout)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if !strings.Contains(line, `"item_completed"`) {
			kept = append(kept, line)
		}
	}
	path := filepath.Join(t.TempDir(), "no-items.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(kept, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, _ := readCodeRows(t, path)
	codeRows := 0
	for _, row := range rows {
		if row.kind == "unread" {
			t.Errorf("unread call %s", row)
		}
		if row.label == "Run code" {
			codeRows++
		}
	}
	// Thirteen cells run a helper (the store-only cell and the print-only cell have no row); the write_stdin cell names its call.
	if codeRows != 13 {
		t.Errorf("%d Run code rows, want 13:\n%s", codeRows, joinRows(rows))
	}

	// Cut right after the yielded cell's output: it is still running, not done.
	cut := 0
	for index, line := range kept {
		if strings.Contains(line, "Script running with cell ID 9") {
			cut = index + 1
		}
	}
	path = filepath.Join(t.TempDir(), "yielded.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(kept[:cut], "")), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, _ = readCodeRows(t, path)
	if last := rows[len(rows)-1]; last.status != ToolStatusRunning {
		t.Errorf("a yielded cell reads %s, want running", last)
	}

	// The turn ends with the cell never waited on: it stopped, it did not succeed.
	ended := append(append([]string{}, kept[:cut]...), `{"timestamp":"2026-03-02T09:10:00.000Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t"}}`+"\n")
	path = filepath.Join(t.TempDir(), "ended.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(ended, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, _ = readCodeRows(t, path)
	if last := rows[len(rows)-1]; last.status != ToolStatusInterrupted {
		t.Errorf("a cell the turn left running reads %s, want interrupted", last)
	}
}

func TestCodexQuietCell(t *testing.T) {
	for source, want := range map[string]bool{
		`store("sh", "async (cmd) => tools.exec_command({cmd})"); text("ok");`: true,
		`text("tools.exec_command({cmd: 'rm -rf build'})")`:                    true,
		`const h = load("sh"); text(JSON.stringify(h))`:                        true,
		`await eval(load("sh"))("ls", 10)`:                                     false,
		`text(await eval(load("issues"))("open", 5))`:                          false,
		`(eval(load("sh")))("ls")`:                                             false,
		`const r = run("ls"); text(r)`:                                         false,
		`// tools.exec_command({cmd: "x"})` + "\n" + `text(1)`:                 true,
		``: false,
	} {
		if got := codexQuietCell(source); got != want {
			t.Errorf("codexQuietCell(%q) = %v, want %v", source, got, want)
		}
	}
}

// openCodeCalls counts the exec cells (but quiet ones) and waits whose output has not come, in lines of a rollout.
func openCodeCalls(lines []string) int {
	open := map[string]bool{}
	for _, line := range lines {
		var record struct {
			Payload struct {
				Type   string `json:"type"`
				Name   string `json:"name"`
				CallID string `json:"call_id"`
				Input  string `json:"input"`
			} `json:"payload"`
		}
		if json.Unmarshal([]byte(line), &record) != nil {
			continue
		}
		switch payload := record.Payload; payload.Type {
		case "custom_tool_call", "function_call":
			// A cell that only keeps or prints values has no row at all (codexQuietCell).
			if (payload.Name == "exec" && !codexQuietCell(payload.Input)) || payload.Name == "wait" {
				open[payload.CallID] = true
			}
		case "custom_tool_call_output", "function_call_output":
			delete(open, payload.CallID)
		}
	}
	return len(open)
}

func joinRows(rows []codeRow) string {
	var lines []string
	for _, row := range rows {
		lines = append(lines, "  "+row.String())
	}
	return strings.Join(lines, "\n")
}

func indexOfTool(conversation CodexConversation, kind string) int {
	for index, event := range conversation.Events {
		if event.Tool != nil && event.Tool.Kind == kind {
			return index
		}
	}
	return -1
}

func indexOfTarget(conversation CodexConversation, target string) int {
	for index, event := range conversation.Events {
		if event.Tool != nil && event.Tool.Target == target {
			return index
		}
	}
	return -1
}

var updateCodexHelperEvents = flag.Bool("update-codex-helper-events", false, "rewrite client/ui/fixture/codexHelperEvents.json from testdata/codexhelper/helper.jsonl")

// The app's Ledger tests and shots scene (client/ui/fixture/codexHelperEvents.json) draw exactly what this reader
// sends for the fixture turn: the events as the wire carries them.
func TestCodexCodeModeEventsTheAppsGet(t *testing.T) {
	_, conversation := readCodeRows(t, codexHelperRollout)
	encoded, err := json.MarshalIndent(conversation.Events, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	encoded = append(encoded, '\n')
	golden := filepath.Join("..", "..", "client", "ui", "fixture", "codexHelperEvents.json")
	if *updateCodexHelperEvents {
		if err := os.WriteFile(golden, encoded, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run with -update-codex-helper-events)", err)
	}
	if string(want) != string(encoded) {
		t.Errorf("the events differ from %s (run with -update-codex-helper-events and review the diff):\n%s", golden, firstDifference(string(want), string(encoded)))
	}
}
