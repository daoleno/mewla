package watcher

import (
	"strconv"
	"strings"
	"unicode"
)

// claudePromptSuggestionEnv is Claude Code's switch for the next-prompt
// suggestion: after each turn it sends the whole context again to guess what
// the person types next, and draws it dimmed in its empty input box. "false"
// also drops the dimmed `Try "…"` of a new conversation. It outranks the
// promptSuggestionEnabled setting of every settings source; only the "env"
// block of the person's own settings outranks it. `claude -p` never suggests.
const claudePromptSuggestionEnv = "CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION"

// withClaudePromptSuggestion returns env with Claude Code's suggestions on for
// a Session the person talks to in Chat, which shows them, and off for every
// other. It is for every agent Session, not only a command named claude: a
// configured executor may be a wrapper around it, an agent may run claude
// itself, and no other program reads the variable.
func withClaudePromptSuggestion(env map[string]string, on bool) map[string]string {
	out := cloneEnvironment(env)
	out[claudePromptSuggestionEnv] = strconv.FormatBool(on)
	return out
}

// PromptSuggestion is the next prompt Claude Code suggests in a Session's
// input box, "" when it shows none. A delegated Worker has none: nobody types
// to it, and its suggestions are off.
func (w *Watcher) PromptSuggestion(sessionID string) string {
	if w == nil {
		return ""
	}
	if _, remote := w.remoteFor(sessionID); remote {
		return ""
	}
	worker := w.GetWorker(sessionID)
	if worker == nil || worker.Delegated {
		return ""
	}
	screen, err := w.sessions().captureVisible(sessionID, true)
	if err != nil {
		return ""
	}
	text := claudeGhostText(screen)
	// A narrow terminal cuts the suggestion short with "…": half a prompt is
	// not one to send.
	if strings.HasSuffix(text, "…") {
		return ""
	}
	return text
}

// claudePlaceholders start the other dimmed lines Claude Code draws in an
// empty input box. None of them is a prompt to send.
var claudePlaceholders = []string{
	`Try "`,
	"Resend your message to try again",
	"Once fixed, resend your message",
	"Press up to edit queued messages",
	"Message @",
}

// claudeGhostText reads the suggestion off a styled screen: the dimmed text
// after "❯" between the input box's two rules. "" for typed text, for one of
// Claude's fixed placeholders, and when there is no input box (a turn's
// permission dialog or a question takes its place).
func claudeGhostText(styled string) string {
	lines := strings.Split(styled, "\n")
	cells := make([][]styledRune, len(lines))
	plain := make([]string, len(lines))
	for i, line := range lines {
		cells[i] = styledRunes(strings.TrimSuffix(line, "\r"))
		var text strings.Builder
		for _, cell := range cells[i] {
			text.WriteRune(cell.r)
		}
		plain[i] = text.String()
	}
	index := claudeInputLine(plain)
	if index < 0 {
		return ""
	}
	rest := cells[index]
	for len(rest) > 0 && unicode.IsSpace(rest[0].r) {
		rest = rest[1:]
	}
	rest = rest[1:] // the "❯"
	for len(rest) > 0 && unicode.IsSpace(rest[0].r) {
		rest = rest[1:]
	}
	for len(rest) > 0 && unicode.IsSpace(rest[len(rest)-1].r) {
		rest = rest[:len(rest)-1]
	}
	dimmed := 0
	var text strings.Builder
	for i, cell := range rest {
		switch {
		case cell.faint:
			dimmed++
		case i == 0 && cell.reverse: // the cursor, on the first character
		default:
			return ""
		}
		text.WriteRune(cell.r)
	}
	if dimmed == 0 {
		return ""
	}
	for _, placeholder := range claudePlaceholders {
		if strings.HasPrefix(text.String(), placeholder) {
			return ""
		}
	}
	return text.String()
}

// claudeInputLine is the index of the line of Claude's input box, the last
// "❯" line with a rule right above and below it, -1 when there is none.
func claudeInputLine(lines []string) int {
	rule := func(i int) bool { return strings.HasPrefix(strings.TrimSpace(lines[i]), "──") }
	for i := len(lines) - 2; i > 0; i-- {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "❯") && rule(i-1) && rule(i+1) {
			return i
		}
	}
	return -1
}

// claudeInputHoldsText reports that a plain screen's Claude input box is not
// blank, so it is worth reading with styles.
func claudeInputHoldsText(plain string) bool {
	lines := strings.Split(plain, "\n")
	index := claudeInputLine(lines)
	return index >= 0 && strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[index]), "❯")) != ""
}

// withoutClaudeGhost returns a plain screen with the suggestion of the same
// screen's styled form taken out of the input box. Nobody typed it: whatever
// reads the screen (ready for input, a turn's end, /model, a rewind) reads an
// empty box.
func withoutClaudeGhost(plain, styled string) string {
	ghost := claudeGhostText(styled)
	if ghost == "" {
		return plain
	}
	lines := strings.Split(plain, "\n")
	index := claudeInputLine(lines)
	if index < 0 || strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[index]), "❯")) != ghost {
		return plain
	}
	lines[index] = "❯\u00a0"
	return strings.Join(lines, "\n")
}

type styledRune struct {
	r              rune
	faint, reverse bool
}

// styledRunes reads one row of a styled capture: its characters with the two
// styles the input box is told apart by.
func styledRunes(line string) []styledRune {
	var out []styledRune
	var faint, reverse bool
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		if runes[i] != '\x1b' {
			out = append(out, styledRune{r: runes[i], faint: faint, reverse: reverse})
			continue
		}
		if i+1 >= len(runes) || runes[i+1] != '[' {
			continue
		}
		end := i + 2
		for end < len(runes) && !unicode.IsLetter(runes[end]) {
			end++
		}
		if end >= len(runes) {
			break
		}
		if runes[end] == 'm' {
			params := strings.Split(string(runes[i+2:end]), ";")
			for p := 0; p < len(params); p++ {
				switch params[p] {
				case "", "0":
					faint, reverse = false, false
				case "2":
					faint = true
				case "22":
					faint = false
				case "7":
					reverse = true
				case "27":
					reverse = false
				case "38", "48", "58":
					// A colour's own numbers ("38;2;r;g;b", "38;5;n") are not styles.
					if p+1 < len(params) && params[p+1] == "2" {
						p += 4
					} else {
						p += 2
					}
				}
			}
		}
		i = end
	}
	return out
}
