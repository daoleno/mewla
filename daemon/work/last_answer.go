package work

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// lastAnswerTailMax bounds how far back from a transcript's end an answer is
// looked for: a transcript can be hundreds of megabytes, and what was written
// before its last few is not recent.
const lastAnswerTailMax = 4 << 20

// LastAnswer is when the worker's agent last got an answer from its model, by
// its own record: text, a thought or a tool call, also in a turn that still
// runs. What was sent to the agent, a tool's output and the record of a refused
// request are no answer. Claude's and Codex's transcripts are read from their
// end; the others through their reader.
func (r *ProviderConversationReader) LastAnswer(worker classifier.Worker, provider string, now time.Time) time.Time {
	provider = strings.ToLower(strings.TrimSpace(provider))
	switch provider {
	case WorkerProviderClaude:
		candidate, ok, err := findClaudeTranscript(worker, now)
		if err != nil || !ok {
			return time.Time{}
		}
		return lastAnswerInTail(candidate.Path, claudeAnswerAt)
	case WorkerProviderCodex:
		r.bind(worker, provider)
		candidate, ok, err := r.selectCodexTranscript(worker, now)
		if err != nil || !ok {
			return time.Time{}
		}
		return lastAnswerInTail(candidate.Path, codexAnswerAt)
	}
	conversation, err := r.Load(worker, provider, now)
	if err != nil || !conversation.Available {
		return time.Time{}
	}
	for index := len(conversation.Events) - 1; index >= 0; index-- {
		event := conversation.Events[index]
		if event.ProviderError == nil && (event.Kind == "assistant_message" || event.Kind == "commentary") {
			return parseAnswerTime(event.Timestamp)
		}
	}
	return time.Time{}
}

// lastAnswerInTail is the time of the newest line of the file that answerAt
// takes for an answer.
func lastAnswerInTail(path string, answerAt func(line []byte) time.Time) time.Time {
	file, err := os.Open(path)
	if err != nil {
		return time.Time{}
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return time.Time{}
	}
	size := info.Size()
	for tail := int64(64 << 10); ; tail *= 4 {
		from := max(size-min(tail, lastAnswerTailMax), 0)
		data := make([]byte, size-from)
		if _, err := file.ReadAt(data, from); err != nil && err != io.EOF {
			return time.Time{}
		}
		lines := bytes.Split(data, []byte("\n"))
		if from > 0 {
			lines = lines[1:] // it may have begun before the tail
		}
		for index := len(lines) - 1; index >= 0; index-- {
			if at := answerAt(lines[index]); !at.IsZero() {
				return at
			}
		}
		if from == 0 || tail >= lastAnswerTailMax {
			return time.Time{}
		}
	}
}

func claudeAnswerAt(line []byte) time.Time {
	if !bytes.Contains(line, []byte(`"assistant"`)) {
		return time.Time{}
	}
	var record struct {
		Type              string `json:"type"`
		Timestamp         string `json:"timestamp"`
		IsAPIErrorMessage bool   `json:"isApiErrorMessage"`
		Message           struct {
			Model string `json:"model"`
		} `json:"message"`
	}
	// Claude writes some lines of its own as the assistant's ("<synthetic>").
	if json.Unmarshal(line, &record) != nil || record.Type != "assistant" || record.IsAPIErrorMessage || record.Message.Model == "<synthetic>" {
		return time.Time{}
	}
	return parseAnswerTime(record.Timestamp)
}

func codexAnswerAt(line []byte) time.Time {
	if !bytes.Contains(line, []byte(`"response_item"`)) {
		return time.Time{}
	}
	var record struct {
		Type      string `json:"type"`
		Timestamp string `json:"timestamp"`
		Payload   struct {
			Type string `json:"type"`
			Role string `json:"role"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &record) != nil || record.Type != "response_item" {
		return time.Time{}
	}
	switch kind := record.Payload.Type; {
	case kind == "message" && record.Payload.Role == "assistant", kind == "reasoning", strings.HasSuffix(kind, "_call"):
		return parseAnswerTime(record.Timestamp)
	}
	return time.Time{}
}

func parseAnswerTime(value string) time.Time {
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(value))
	if err != nil {
		return time.Time{}
	}
	return at.UTC()
}
