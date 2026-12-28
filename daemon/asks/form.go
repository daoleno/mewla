// Package asks is what Brain needs from the person: written by Brain in its
// reply as a ```mewla-ask block, kept here until it is settled, drawn by the
// apps as a card in Chat and as a row in Needs you.
//
//	```mewla-ask
//	Post the Little Nemo clip to X?
//	+ Post it
//	- Not yet
//	```
//
// The question, then its answers, + before the one Brain recommends. A block
// without answers is something only the person can do; its button is Done. The
// words after the language are options in any order: work=<id> (the Work it
// belongs to), the id of an open ask (asked again: that one is updated), and
// settled (that ask is over; the block's text is the answer or the reason).
//
// A reply without an ask ends with Nothing, Brain's word that it needs
// nothing. Mewla takes that line out and only checks that one of the two is
// there (Stated): it never reads the prose. Progress ends one that needs
// nothing and only says where a Worker stands.
package asks

import (
	"regexp"
	"slices"
	"strings"
)

// Language is the fence's language.
const Language = "mewla-ask"

// Nothing is how a reply without an ask ends.
const Nothing = "<!--needs nothing-->"

// Progress ends a message that needs nothing and only says where a Worker or a
// check stands: Chat leaves it out and the Work's page has it
// (brain/aside.go). Everyone else reads the message as one that ends with
// Nothing.
const Progress = "<!--progress-->"

// maxChoices is how many answers a card has; more are dropped.
const maxChoices = 4

// SendBack is the one line a reply that states neither gets back.
const SendBack = "Mewla: your reply is delivered. It does not end by saying what you need from the person. " +
	"Without repeating it, write only that: a ```" + Language + " block for each thing it asks of them (one matter per block; its form is in AGENTS.md, \"What you need from the person\"), or " + Nothing + "."

// CodexLine goes to a Codex Brain beside every message. With the guidance alone
// Codex closed about one reply in four with Nothing while its prose left
// something waiting for the person (real chats replayed); with this line, two
// asks of 54. Claude does it from the guidance.
const CodexLine = "Whatever your reply leaves waiting for the person gets its own ```" + Language + " block in it, not only prose: " +
	"their word to send, post, buy or merge something (a draft you show them too), a choice, something only they can run, sign, pass on or settle with someone. " +
	"A question has answers; something to do has none. When nothing waits for them, end with " + Nothing + "."

// Block is one ask as Brain wrote it.
type Block struct {
	// ID names an ask Mewla already holds; empty for a new one.
	ID string
	// Settled ends the ask ID names; Answer is what settled it.
	Settled bool
	Answer  string
	// Todo is something only the person can do: an ask without answers.
	Todo bool
	// Connect is a kind of phone data the person is asked to connect: its button opens that kind on their phone.
	Connect     string
	WorkID      string
	Question    string
	Choices     []string
	Recommended string
}

var (
	fenceLine   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})[ \\t]*([^`]*)$")
	answerLine  = regexp.MustCompile(`^\s*([-+*•])\s+(.+)$`)
	nothingLine = regexp.MustCompile(`(?i)^\s*<!--\s*(?:needs nothing|progress)\s*-->\s*$`)
	nothingTail = regexp.MustCompile(`(?i)(?:[ \t]*<!--\s*(?:needs nothing|progress)\s*-->\s*)+$`)
	// The two may stand together, in either order.
	progressTail = regexp.MustCompile(`(?i)<!--\s*progress\s*-->\s*(?:<!--\s*needs nothing\s*-->\s*)?$`)
	// Codex closes a block that ends its reply with two backticks about one
	// time in seven: that line is no part of the ask.
	strayFence = regexp.MustCompile("^\\s*`{1,2}\\s*$")
	idWord     = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z:_.-]*$`)
)

// segment is a run of a reply's lines: one ask block, or everything between.
type segment struct {
	lines []string
	ask   bool
	info  string
}

// segments splits text at its ask blocks. A block inside another fence is that
// fence's text. A block whose fence never closes runs to the end.
func segments(text string) []segment {
	var out []segment
	var plain []string
	mark, ask, info := "", false, ""
	var body []string
	flush := func() {
		if len(plain) > 0 {
			out = append(out, segment{lines: plain})
			plain = nil
		}
	}
	for _, line := range strings.Split(text, "\n") {
		fence := fenceLine.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if mark == "" {
			if fence == nil {
				plain = append(plain, line)
				continue
			}
			mark = fence[1]
			language, rest, _ := strings.Cut(strings.TrimSpace(fence[2]), " ")
			if ask = strings.EqualFold(language, Language); ask {
				flush()
				info, body = rest, nil
				continue
			}
			plain = append(plain, line)
			continue
		}
		closes := fence != nil && strings.TrimSpace(fence[2]) == "" && fence[1][0] == mark[0] && len(fence[1]) >= len(mark)
		switch {
		case ask && closes:
			out = append(out, segment{lines: body, ask: true, info: info})
		case ask:
			body = append(body, line)
		default:
			plain = append(plain, line)
		}
		if closes {
			mark, ask = "", false
		}
	}
	if ask {
		out = append(out, segment{lines: body, ask: true, info: info})
	}
	flush()
	return out
}

// Blocks are text's asks in order. A block that says nothing (no question, or
// settled without an id) is a zero Block: it keeps its place, so an app and
// the computer count a reply's blocks alike.
func Blocks(text string) []Block {
	if !strings.Contains(text, Language) {
		return nil
	}
	var out []Block
	for _, part := range segments(text) {
		if part.ask {
			out = append(out, parse(part.info, part.lines))
		}
	}
	return out
}

func parse(info string, lines []string) Block {
	var block Block
	for _, word := range strings.Fields(info) {
		value, isWork := strings.CutPrefix(word, "work=")
		connect, isConnect := strings.CutPrefix(word, "connect=")
		switch {
		case isConnect:
			block.Connect = strings.Trim(connect, `"'`)
		case isWork:
			block.WorkID = strings.Trim(value, `"'`)
		case strings.EqualFold(word, "settled"):
			block.Settled = true
		case block.ID == "" && idWord.MatchString(strings.TrimPrefix(word, "id=")):
			block.ID = strings.TrimPrefix(word, "id=")
		}
	}
	var said []string
	for _, line := range lines {
		if strayFence.MatchString(line) {
			continue
		}
		if answer := answerLine.FindStringSubmatch(line); answer != nil && !block.Settled && len(said) > 0 {
			choice := strings.Join(strings.Fields(answer[2]), " ")
			if slices.Contains(block.Choices, choice) || len(block.Choices) == maxChoices {
				continue
			}
			block.Choices = append(block.Choices, choice)
			if answer[1] == "+" && block.Recommended == "" {
				block.Recommended = choice
			}
			continue
		}
		if line = strings.TrimSpace(line); line != "" {
			said = append(said, line)
		}
	}
	text := strings.Join(said, "\n")
	if block.Settled {
		if block.ID == "" {
			return Block{}
		}
		block.Answer = text
		return block
	}
	if text == "" {
		return Block{}
	}
	block.Question, block.Todo = text, len(block.Choices) == 0
	return block
}

// Stated says whether a reply says what it needs from the person: it asks, or
// it ends with Nothing. An empty reply says nothing and needs no statement.
func Stated(text string) bool {
	if strings.TrimSpace(text) == "" || nothingTail.MatchString(text) {
		return true
	}
	return slices.ContainsFunc(Blocks(text), func(block Block) bool { return block.Question != "" })
}

// IsProgress says whether Brain ended the message as only progress.
func IsProgress(text string) bool { return progressTail.MatchString(text) }

// Shown is a reply without the line it ends with (Nothing or Progress). While it streams, a line that so
// far could become it is held back too.
func Shown(text string, streaming bool) string {
	if !strings.Contains(text, "<") {
		return text
	}
	if nothingTail.MatchString(text) {
		text = strings.TrimRight(nothingTail.ReplaceAllString(text, ""), " \t\r\n")
	}
	if strings.Contains(text, "<!--") {
		// One in the middle (the reply went on after it) goes too, but never a
		// line of someone's code.
		var kept []string
		changed, mark := false, ""
		for _, line := range strings.Split(text, "\n") {
			if fence := fenceLine.FindStringSubmatch(line); fence != nil {
				if mark == "" {
					mark = fence[1]
				} else if fence[1][0] == mark[0] && len(fence[1]) >= len(mark) && strings.TrimSpace(fence[2]) == "" {
					mark = ""
				}
			}
			if mark == "" && nothingLine.MatchString(line) {
				changed = true
				continue
			}
			kept = append(kept, line)
		}
		if changed {
			text = strings.TrimSpace(strings.Join(kept, "\n"))
		}
	}
	if streaming {
		if at := strings.LastIndex(text, "<"); at >= 0 && (strings.HasPrefix(Nothing, strings.ToLower(text[at:])) || strings.HasPrefix(Progress, strings.ToLower(text[at:]))) {
			text = strings.TrimRight(text[:at], " \t\r\n")
		}
	}
	return text
}

// Split is a reply's prose, without its ask blocks and the Nothing line, and
// the blocks.
func Split(text string) (string, []Block) {
	if !strings.Contains(text, Language) {
		return Shown(text, false), nil
	}
	var prose []string
	for _, part := range segments(text) {
		if !part.ask {
			prose = append(prose, part.lines...)
		}
	}
	return Shown(strings.TrimSpace(strings.Join(prose, "\n")), false), Blocks(text)
}

// Readable is a reply as plain text, for a place that draws no cards: an older
// app, a notification, a search hit.
func Readable(text string) string {
	if !strings.Contains(text, Language) {
		return Shown(text, false)
	}
	var out []string
	for _, part := range segments(text) {
		if !part.ask {
			out = append(out, part.lines...)
			continue
		}
		block := parse(part.info, part.lines)
		switch {
		case block.Settled && block.Answer != "":
			out = append(out, "✓ "+block.Answer)
		case block.Question != "":
			out = append(out, block.Question)
			for _, choice := range block.Choices {
				out = append(out, "- "+choice)
			}
		}
	}
	return Shown(strings.TrimSpace(strings.Join(out, "\n")), false)
}
