//go:build linux || darwin

package agentupkeep

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// checkWord is what a turn's command prints; the stand-in model ends the turn
// as passed only when it comes back.
const checkWord = "mewla-check-ok"

// checkCommand prints checkWord. The shell puts it together, so that only a
// command that ran has it in its output.
const checkCommand = "printf '%s-%s-%s\\n' mewla check ok"

// standInTools are the agents' tools that run a command, with the name of the
// argument that takes it.
var standInTools = map[string]string{"exec_command": "cmd", "run_terminal_command": "command", "bash": "command", "shell": "command", "Bash": "command"}

// standInModel is a model on this computer that has an agent run one command
// and then ends the turn. It speaks the Responses and the Messages API.
type standInModel struct {
	URL    string
	server *http.Server

	// command is what a turn runs.
	command string

	mu       sync.Mutex
	requests int
	turns    int
	answered bool
	ran      bool
}

func newStandInModel() (*standInModel, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	m := &standInModel{URL: "http://" + listener.Addr().String(), command: checkCommand}
	m.server = &http.Server{Handler: http.HandlerFunc(m.serve), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = m.server.Serve(listener) }()
	return m, nil
}

func (m *standInModel) Close() { _ = m.server.Close() }

// begin readies the model for the next turn and returns the word that ends it.
func (m *standInModel) begin() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turns++
	m.answered, m.ran = false, false
	return m.word()
}

func (m *standInModel) word() string { return fmt.Sprintf("mewla-check-end-%d", m.turns) }

// state reports whether the turn has been answered to its end, and whether its
// command ran.
func (m *standInModel) state() (answered, ran bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.answered, m.ran
}

// answer is what the model says to a request: a command, or the turn's last
// words. A request without a tool that runs commands is a side one (a title).
func (m *standInModel) answer(last string, result bool, tools []string) (id int, text, tool string, arguments map[string]string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests++
	if result {
		m.ran, m.answered = strings.Contains(last, checkWord), true
		return m.requests, m.word(), "", nil
	}
	for _, name := range tools {
		if argument := standInTools[name]; argument != "" {
			arguments = map[string]string{argument: m.command}
			if name != "exec_command" {
				arguments["description"] = "check"
			}
			return m.requests, "", name, arguments
		}
	}
	return m.requests, "ok", "", nil
}

func (m *standInModel) serve(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimRight(r.URL.Path, "/")
	if r.Method != http.MethodPost {
		if r.Method == http.MethodGet && strings.HasSuffix(path, "/models") {
			sendJSON(w, map[string]any{"object": "list", "data": []any{map[string]any{"id": "stand-in", "object": "model", "created": 1, "owned_by": "standin"}}})
			return
		}
		http.NotFound(w, r)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	var request struct {
		Model    string            `json:"model"`
		Stream   bool              `json:"stream"`
		Input    []json.RawMessage `json:"input"`
		Messages []json.RawMessage `json:"messages"`
		Tools    []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	_ = json.Unmarshal(body, &request)
	last := ""
	if n := len(request.Input); n > 0 {
		last = string(request.Input[n-1])
	} else if n := len(request.Messages); n > 0 {
		last = string(request.Messages[n-1])
	}
	var tools []string
	for _, tool := range request.Tools {
		tools = append(tools, tool.Name)
	}
	switch {
	case strings.HasSuffix(path, "/responses"):
		var kind struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(last), &kind)
		m.responses(w, last, kind.Type == "function_call_output", tools)
	case strings.HasSuffix(path, "/messages"):
		m.messages(w, request.Model, request.Stream, last, strings.Contains(last, `"tool_result"`), tools)
	case strings.HasSuffix(path, "/messages/count_tokens"):
		sendJSON(w, map[string]any{"input_tokens": 1})
	default:
		http.NotFound(w, r)
	}
}

type object = map[string]any

func (m *standInModel) responses(w http.ResponseWriter, last string, result bool, tools []string) {
	k, text, tool, arguments := m.answer(last, result, tools)
	var item, began object
	var parts []event
	if tool != "" {
		raw, _ := json.Marshal(arguments)
		id := fmt.Sprintf("fc_%d", k)
		item = object{"type": "function_call", "id": id, "call_id": fmt.Sprintf("call_%d", k), "status": "completed", "name": tool, "arguments": string(raw)}
		began = object{"type": "function_call", "id": id, "call_id": item["call_id"], "status": "in_progress", "name": tool, "arguments": ""}
		parts = []event{
			{"response.function_call_arguments.delta", object{"item_id": id, "output_index": 0, "delta": string(raw)}},
			{"response.function_call_arguments.done", object{"item_id": id, "output_index": 0, "arguments": string(raw)}},
		}
	} else {
		id := fmt.Sprintf("msg_%d", k)
		said := object{"type": "output_text", "text": text, "annotations": []any{}}
		item = object{"type": "message", "id": id, "role": "assistant", "status": "completed", "content": []any{said}}
		began = object{"type": "message", "id": id, "role": "assistant", "status": "in_progress", "content": []any{}}
		at := func(more object) object {
			more["item_id"], more["output_index"], more["content_index"] = id, 0, 0
			return more
		}
		parts = []event{
			{"response.content_part.added", at(object{"part": object{"type": "output_text", "text": "", "annotations": []any{}}})},
			{"response.output_text.delta", at(object{"delta": text})},
			{"response.output_text.done", at(object{"text": text})},
			{"response.content_part.done", at(object{"part": said})},
		}
	}
	response := func(status string, output []any) object {
		return object{"id": fmt.Sprintf("resp_%d", k), "object": "response", "created_at": 1, "model": "stand-in", "status": status, "output": output,
			"parallel_tool_calls": true, "tools": []any{}, "tool_choice": "auto",
			"usage": object{"input_tokens": 1, "input_tokens_details": object{"cached_tokens": 0}, "output_tokens": 1, "output_tokens_details": object{"reasoning_tokens": 0}, "total_tokens": 2}}
	}
	events := []event{{"response.created", object{"response": response("in_progress", []any{})}}, {"response.output_item.added", object{"output_index": 0, "item": began}}}
	events = append(events, parts...)
	sendEvents(w, append(events,
		event{"response.output_item.done", object{"output_index": 0, "item": item}},
		event{"response.completed", object{"response": response("completed", []any{item})}}))
}

func (m *standInModel) messages(w http.ResponseWriter, model string, stream bool, last string, result bool, tools []string) {
	k, text, tool, arguments := m.answer(last, result, tools)
	content, began, delta, stop := object{"type": "text", "text": text}, object{"type": "text", "text": ""}, object{"type": "text_delta", "text": text}, "end_turn"
	if tool != "" {
		raw, _ := json.Marshal(arguments)
		id := fmt.Sprintf("toolu_%d", k)
		content = object{"type": "tool_use", "id": id, "name": tool, "input": arguments}
		began = object{"type": "tool_use", "id": id, "name": tool, "input": object{}}
		delta, stop = object{"type": "input_json_delta", "partial_json": string(raw)}, "tool_use"
	}
	message := object{"id": fmt.Sprintf("msg_%d", k), "type": "message", "role": "assistant", "model": model, "content": []any{}, "stop_reason": nil, "stop_sequence": nil,
		"usage": object{"input_tokens": 1, "output_tokens": 1}}
	if !stream {
		message["content"], message["stop_reason"] = []any{content}, stop
		sendJSON(w, message)
		return
	}
	sendEvents(w, []event{
		{"message_start", object{"message": message}},
		{"content_block_start", object{"index": 0, "content_block": began}},
		{"content_block_delta", object{"index": 0, "delta": delta}},
		{"content_block_stop", object{"index": 0}},
		{"message_delta", object{"delta": object{"stop_reason": stop, "stop_sequence": nil}, "usage": object{"output_tokens": 1}}},
		{"message_stop", object{}},
	})
}

type event struct {
	name string
	data object
}

func sendEvents(w http.ResponseWriter, events []event) {
	w.Header().Set("Content-Type", "text/event-stream")
	for i, e := range events {
		e.data["type"], e.data["sequence_number"] = e.name, i
		raw, _ := json.Marshal(e.data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.name, raw)
	}
}

func sendJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
