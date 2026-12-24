package server

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/classifier"
)

// What a person reads about a stopped Session: one plain sentence of what it
// wants to do and why it stopped. Never the command, which is on the prompt
// itself: the agent's own description of the call when it gave one, else what
// kind of thing it is and on which computer.

const (
	doesRunes  = 140
	basisRunes = 140
)

// promptOf is the prompt a Session is stopped at: the one on its terminal, or
// the one its report carries (a permission hook's is not always drawn).
func promptOf(worker *classifier.Worker) *classifier.Prompt {
	if worker == nil {
		return nil
	}
	if worker.Prompt != nil {
		return worker.Prompt
	}
	var details struct {
		Prompt *classifier.Prompt `json:"prompt"`
	}
	if worker.DetailsJSON == "" || json.Unmarshal([]byte(worker.DetailsJSON), &details) != nil {
		return nil
	}
	return details.Prompt
}

func (s *Server) promptComputer() string {
	if name := strings.TrimSpace(s.computerName); name != "" {
		return name
	}
	if name, err := os.Hostname(); err == nil && name != "" {
		return name
	}
	return "your computer"
}

// permissionAsk reports whether the Session is stopped for a yes or no to one
// action, and that action.
func (s *Server) permissionAsk(worker *classifier.Worker, noted PromptAsk) (PromptAsk, bool) {
	prompt, approvals := promptOf(worker), s.pendingApprovals(worker.ID)
	ask := noted
	switch {
	case prompt != nil && (prompt.Kind == classifier.PromptPermission || prompt.Kind == classifier.PromptApproval):
		if ask.Tool == "" {
			ask.Tool, ask.Target = prompt.Tool, prompt.Summary
		}
		if ask.Tool == "" {
			ask.Tool = toolOfTitle(prompt.Title)
		}
	case prompt == nil && len(approvals) > 0 && !isQuestionApprovalWire(approvals[0]):
		if ask.Tool == "" {
			ask.Tool, ask.Target, ask.Does = approvals[0].Tool, approvals[0].Summary, approvals[0].Does
		}
	default:
		return PromptAsk{}, false
	}
	return ask, true
}

// toolOfTitle reads the kind of action off a dialog's own heading.
func toolOfTitle(title string) string {
	title = strings.ToLower(title)
	switch {
	case strings.Contains(title, "command"), strings.Contains(title, "bash"):
		return "Bash"
	case strings.Contains(title, "edit"), strings.Contains(title, "write"), strings.Contains(title, "create file"):
		return "Edit"
	}
	return ""
}

// permissionSentence words a permission ask. basis is why Brain handed it to
// the person, when it did.
func permissionSentence(ask PromptAsk, computer, basis string) string {
	command := false
	var rest string
	switch tool := strings.TrimSpace(ask.Tool); {
	case tool == "Bash" || tool == "shell":
		command, rest = true, "to run a command on "+computer
	case tool == "Edit" || tool == "MultiEdit" || tool == "Write" || tool == "NotebookEdit" || tool == "apply_patch":
		rest = "to change " + fileNamed(ask.Target, "files") + " on " + computer
	case tool == "Read":
		rest = "to read " + fileNamed(ask.Target, "a file") + " on " + computer
	case tool == "WebFetch":
		if parsed, err := url.Parse(strings.TrimSpace(ask.Target)); err == nil && parsed.Host != "" {
			rest = "to open " + parsed.Host
		} else {
			rest = "to open a web page"
		}
	case tool == "WebSearch":
		rest = "to search the web"
	case strings.HasPrefix(tool, "mcp__"):
		server, _, _ := strings.Cut(strings.TrimPrefix(tool, "mcp__"), "__")
		rest = "to use " + server + " on " + computer
	case tool != "":
		rest = "to use " + tool + " on " + computer
	default:
		rest = "to go on with its work on " + computer
	}
	sentence := "Asks permission " + rest
	if does := clipWords(ask.Does, doesRunes); does != "" {
		sentence = "Asks permission: " + does
		if command {
			sentence = "Asks permission to run a command: " + does
		}
	}
	sentence = stop(sentence)
	if why := clipWords(basis, basisRunes); why != "" {
		sentence += " Brain: " + stop(why)
	}
	return sentence
}

// fileNamed is a path's file name, or otherwise when the path does not name
// one plainly.
func fileNamed(path, otherwise string) string {
	path = strings.TrimSpace(path)
	if path == "" || strings.ContainsAny(path, "\n ") {
		return otherwise
	}
	return filepath.Base(path)
}

// clipWords cuts text to limit runes at a word.
func clipWords(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	cut := string(runes[:limit])
	if at := strings.LastIndexByte(cut, ' '); at > len(cut)/2 {
		cut = cut[:at]
	}
	return strings.TrimRight(cut, " .,;:") + "…"
}

// stop ends a sentence that does not end itself.
func stop(text string) string {
	for _, end := range []string{".", "?", "!", "…", "。", "？", "！"} {
		if strings.HasSuffix(text, end) {
			return text
		}
	}
	return text + "."
}

// promptWords is the notification of a Session stopped at a prompt: what
// follows its name in the title, and the body.
func (s *Server) promptWords(worker *classifier.Worker) (heading, sentence string) {
	hold := s.promptHoldOf(worker.ID)
	computer := s.promptComputer()
	if ask, ok := s.permissionAsk(worker, hold.Ask); ok {
		return "needs your OK", permissionSentence(ask, computer, hold.Basis)
	}
	why := ""
	if basis := clipWords(hold.Basis, basisRunes); basis != "" {
		why = " Brain: " + stop(basis)
	}
	prompt := promptOf(worker)
	if prompt == nil {
		return "needs your answer", "Is waiting at a prompt on " + computer + "." + why
	}
	switch prompt.Kind {
	case classifier.PromptChoice:
		question := prompt.Title
		for _, item := range prompt.Questions {
			if !item.Answered && item.Question != "" {
				question = item.Question
				break
			}
		}
		if question = clipWords(question, doesRunes); question != "" {
			return "has a question", stop("Asks: "+question) + why
		}
		return "has a question", "Is waiting for your choice on " + computer + "." + why
	case classifier.PromptPlan:
		return "needs your OK", "Has a plan ready for you to approve." + why
	case classifier.PromptSignIn:
		return "needs you to sign in", "Cannot go on until you sign in on " + computer + "." + why
	}
	return "needs your answer", "Stopped before going on, at a question on " + computer + "." + why
}

// askingLine is the sentence an app's card shows for a Session's permission
// prompt or approval, "" for a Session that waits at neither.
func (s *Server) askingLine(worker *classifier.Worker) string {
	if worker == nil || (worker.State != classifier.StateBlocked && len(s.pendingApprovals(worker.ID)) == 0) {
		return ""
	}
	hold := s.promptHoldOf(worker.ID)
	ask, ok := s.permissionAsk(worker, hold.Ask)
	if !ok {
		return ""
	}
	return permissionSentence(ask, s.promptComputer(), hold.Basis)
}
