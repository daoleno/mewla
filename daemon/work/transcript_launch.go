package work

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
)

// A program can hand an agent its prompt as well as a person can: a script's
// `claude -p` or `codex exec`, a program on the Agent SDK. Both CLIs record
// which it was with what they were handed, so a session a script began and the
// person resumed is the person's from there on, and the other way round. A
// record that says neither reads as the person's.

// claudeProgramEntrypoints are the values of a Claude record's "entrypoint"
// for a Claude started by a program: print mode and the two Agent SDKs. A
// terminal session is "cli"; the IDE and desktop apps have their own names.
var claudeProgramEntrypoints = map[string]bool{"sdk-cli": true, "sdk-py": true, "sdk-ts": true}

const (
	// codexExecTrigger is turn_attribution.turn_trigger of a `codex exec` turn.
	codexExecTrigger = "exec"
	// codexExecOriginator is session_meta.originator of a rollout `codex exec`
	// began: all an older Codex records, which has no turn_attribution.
	codexExecOriginator = "codex_exec"
)

// Who handed Codex the turn now being read, as its task_started says.
const (
	codexTurnUnattributed = ""
	codexTurnProgram      = "program"
	codexTurnPerson       = "person"
)

type codexTurnAttribution struct {
	Trigger string `json:"turn_trigger"`
}

func codexTurnLaunchOf(attribution *codexTurnAttribution) string {
	switch {
	case attribution == nil:
		return codexTurnUnattributed
	case attribution.Trigger == codexExecTrigger:
		return codexTurnProgram
	default:
		return codexTurnPerson
	}
}

// scripted reports whether a program handed Codex the turn being read.
func (b *codexConversationBuilder) scripted() bool {
	if b.turnLaunch != codexTurnUnattributed {
		return b.turnLaunch == codexTurnProgram
	}
	return b.originator == codexExecOriginator
}

// TranscriptMayHoldScripted reports whether source can hold a prompt a program
// handed its agent, by looking for the provider's marks without parsing the
// file: false means ScanTranscript would mark no message Scripted.
func TranscriptMayHoldScripted(source TranscriptSource) (bool, error) {
	var marks [][]byte
	switch source.Provider {
	case WorkerProviderClaude:
		marks = [][]byte{[]byte(`"entrypoint":"sdk-`)}
	case WorkerProviderCodex:
		if meta, err := readCodexMeta(source.Path); err == nil && meta.Originator == codexExecOriginator {
			return true, nil
		}
		marks = [][]byte{[]byte(`"turn_trigger":"` + codexExecTrigger + `"`)}
	default:
		return false, nil
	}
	file, err := os.Open(source.Path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 1<<20)
	for {
		// A line longer than the buffer comes in pieces; a mark cut in two by
		// that is carried over to the next piece.
		var tail []byte
		for {
			piece, readErr := reader.ReadSlice('\n')
			chunk := piece
			if len(tail) > 0 {
				chunk = append(tail, piece...)
			}
			for _, mark := range marks {
				if bytes.Contains(chunk, mark) {
					return true, nil
				}
			}
			if errors.Is(readErr, bufio.ErrBufferFull) {
				tail = append([]byte(nil), chunk[max(0, len(chunk)-64):]...)
				continue
			}
			if errors.Is(readErr, io.EOF) {
				return false, nil
			}
			if readErr != nil {
				return false, readErr
			}
			break
		}
	}
}
