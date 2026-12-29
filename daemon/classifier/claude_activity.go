package classifier

import (
	"slices"
	"strings"

	"github.com/daoleno/mewla/daemon/lazyre"
)

var claudeChromeRe = lazyre.New(`(?i)\bclaude\s+code\b`)

// ClaudeActivityAdapter recognizes only visible permission/approval evidence.
// Every Claude prompt is proven by its footer at the bottom of the pane; words
// in the conversation above ("permission", "AskUserQuestion") prove nothing.
// Canonical provider transcripts remain owned by daemon/work.
type ClaudeActivityAdapter struct{}

func NewClaudeActivityAdapter() *ClaudeActivityAdapter {
	return &ClaudeActivityAdapter{}
}

func (a *ClaudeActivityAdapter) Name() string { return "claude" }

func (a *ClaudeActivityAdapter) Match(in ActivityInput) bool {
	base := commandBaseName(in.Worker.Command)
	if base == "claude" || base == "cc" || strings.Contains(base, "claude") {
		return true
	}
	return claudeChromeRe.MatchString(in.PaneContent)
}

func (a *ClaudeActivityAdapter) Infer(in ActivityInput) ActivitySignal {
	pane := latestClaudePaneWindow(in.PaneContent)
	whole := strings.ReplaceAll(in.PaneContent, "\r\n", "\n")
	// Claude's /model asks to confirm a switch in a cached conversation with
	// numbered rows over a prompt's footer. Mewla's Model sheet answers it
	// itself (and a person who typed /model is at the terminal): it is not the
	// person's question.
	if ClaudeModelSwitchConfirm(pane) {
		return ActivitySignal{State: StateUnknown, Source: "claude_model_switch", Provider: a.Name()}
	}
	// Claude's selection prompts sit at the bottom of the pane; only the
	// footer region proves one is open now. A question is read as it would be
	// without the side panel Claude may draw beside it.
	tail := claudePromptTail(pane, 8)
	choiceTail := claudePromptTail(StripSidePanel(pane), 8)
	switch {
	case claudeTailHasPrefix(choiceTail, "Enter to select") || claudeTailHasPrefix(choiceTail, "Ready to submit your answers?") || claudeChoiceReviewTail(choiceTail) || ClaudeAskPromptOpen(StripSidePanel(pane)):
		return ActivitySignal{
			State:    StateBlocked,
			Summary:  "Waiting for your choice",
			Source:   "claude_pane_choice",
			Provider: a.Name(),
		}
	case claudeTailHasPrefix(tail, "Claude has written up a plan"):
		signal := ActivitySignal{
			State:    StateBlocked,
			Summary:  "Waiting for plan approval",
			Source:   "claude_pane_plan",
			Provider: a.Name(),
		}
		if prompt, ok := ParseMenuPrompt(a.Name(), PromptPlan, pane); ok {
			prompt.Title = signal.Summary
			signal.Prompt = &prompt
		}
		return signal
	}
	if permission := claudePromptTail(pane, 12); claudeTailHasPrefix(permission, "Do you want to") && claudePermissionFooter(permission) {
		signal := ActivitySignal{
			State:    StateBlocked,
			Summary:  "Waiting for Claude permission",
			Source:   "claude_pane_blocked",
			Provider: a.Name(),
		}
		if in.Capture == nil || !in.Capture.Exact {
			return signal // blocked, but the text cannot support an answerable id
		}
		prompt, reason, ok := ParseClaudePermissionPrompt(whole)
		if ok {
			if prompt.Title == "" {
				prompt.Title = signal.Summary
			}
			signal.Prompt = &prompt
		} else {
			signal.Unidentified = reason
		}
		return signal
	}
	// Launch-time menus (trust this folder, accept a mode, pick a theme) end
	// in "Enter to confirm" and appear before any conversation exists.
	// Since 2.1.322 the folder trust menu shows no numbers.
	prompt, ok := ParseMenuPrompt(a.Name(), PromptStartup, pane, claudeConfirmFooters...)
	if !ok {
		prompt, ok = ParseCursorMenuPrompt(a.Name(), PromptStartup, pane, claudeConfirmFooters...)
	}
	if ok {
		prompt.Title = "Waiting for your choice"
		return ActivitySignal{
			State:    StateBlocked,
			Summary:  prompt.Title,
			Source:   "claude_pane_startup",
			Provider: a.Name(),
			Prompt:   &prompt,
		}
	}

	// Claude's first run (its theme picker, the login choice, the sign-in
	// link, the security notes) has no "Enter to confirm" footer. A Claude
	// never started at a terminal (on Windows its installer does not even put
	// it on PATH) shows them in its first Session: the Session is blocked on
	// the person, and each screen is a prompt Chat answers.
	if prompt, ok := claudeSetupPrompt(pane); ok {
		return ActivitySignal{
			State:    StateBlocked,
			Summary:  prompt.Title,
			Source:   "claude_pane_first_run",
			Provider: a.Name(),
			Prompt:   &prompt,
		}
	}
	if claudeTailHasPrefix(claudePromptTail(pane, 20), claudeThemeHeading) {
		return ActivitySignal{
			State:    StateBlocked,
			Summary:  "Finish Claude Code's first-run setup in the terminal",
			Source:   "claude_pane_first_run",
			Provider: a.Name(),
		}
	}

	// Claude's footer says "esc to interrupt" for as long as it works, as
	// Codex's working line does. Only the last lines of the pane count: the
	// phrase in the conversation above proves nothing. A hidden Session (Brain's
	// host) keeps the status its own lifecycle gives it.
	if !in.Worker.Hidden && claudeFooterSaysWorking(pane) {
		return ActivitySignal{State: StateRunning, Summary: "Claude working", Source: "claude_pane_working", Provider: a.Name()}
	}

	return ActivitySignal{State: StateUnknown, Source: "claude_idle", Provider: a.Name()}
}

var claudeInterruptRe = lazyre.New(`(?i)\besc to interrupt\b`)

// claudeFooterSaysWorking reports whether the status footer (the last lines
// of the pane; a narrow pane wraps it onto a second one) carries Claude's
// interrupt hint, which is shown only while a turn runs.
func claudeFooterSaysWorking(pane string) bool {
	for _, line := range claudePromptTail(pane, 2) {
		if claudeInterruptRe.MatchString(line) {
			return true
		}
	}
	return false
}

// isClaudePane reports whether the pane is a Claude Code Session: its command
// says so, or its own banner line is on the screen.
func isClaudePane(command string, lines []string) bool {
	if strings.Contains(commandBaseName(command), "claude") {
		return true
	}
	return claudeBannerRe.MatchString(strings.Join(lines, "\n"))
}

// claudeBannerRe is Claude's own banner line: its name alone, or with a
// version, after any logo glyphs. A mention inside a command, a commit message
// or the auto-refusal notice ("Claude Code will automatically ...") is not
// one, and taking it for one would start the pane window inside the open
// dialog and cut the command above it away.
var claudeBannerRe = lazyre.New(`(?im)^[^\p{L}\p{N}\n]*claude code\b(?:[ \t]+v?\d[^\n]*)?[ \t\r]*$`)

// latestClaudePaneWindow is the pane from Claude's latest banner on, or its
// last 80 lines when the banner has scrolled out.
func latestClaudePaneWindow(content string) string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	if matches := claudeBannerRe.FindAllStringIndex(normalized, -1); len(matches) > 0 {
		start := matches[len(matches)-1][0]
		// The match opens at the line start; keep the banner line itself.
		return normalized[start:]
	}
	return latestProviderPaneWindow(normalized, "")
}

// claudeConfirmFooters open the footer of a Claude menu: Claude Code 2.1.347
// put the key hints of its dialogs in lower case.
var claudeConfirmFooters = []string{"Enter to confirm", "enter to confirm"}

// ClaudeModelSwitchConfirm reports whether the bottom of a Claude pane is the
// confirmation /model asks for before it switches the model of a cached
// conversation: "Switch model?" above "1. Yes, switch to …", then the footer
// "Enter to confirm · Esc to cancel" (Claude Code 2.1.332; in lower case
// since 2.1.347: 12-29, every switch after a turn waited on this question).
func ClaudeModelSwitchConfirm(pane string) bool {
	tail := claudePromptTail(pane, 16)
	if len(tail) == 0 || !slices.ContainsFunc(claudeConfirmFooters, func(footer string) bool { return strings.HasPrefix(tail[0], footer) }) {
		return false
	}
	choice := false
	for _, line := range tail[1:] {
		if strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(line, "❯")), "1. Yes, switch to ") {
			choice = true
		}
		if line == "Switch model?" {
			return choice
		}
	}
	return false
}

// claudePromptTail returns the last n non-blank lines, trimmed.
func claudePromptTail(pane string, n int) []string {
	lines := strings.Split(strings.ReplaceAll(pane, "\r\n", "\n"), "\n")
	var tail []string
	for index := len(lines) - 1; index >= 0 && len(tail) < n; index-- {
		if trimmed := strings.TrimSpace(lines[index]); trimmed != "" {
			tail = append(tail, trimmed)
		}
	}
	return tail
}

// claudeChoiceReviewTail is AskUserQuestion's review step as Claude Code
// 2.1.331 draws it, without "Ready to submit your answers?": its last two
// lines are the "1. Submit answers" and "2. Cancel" rows.
func claudeChoiceReviewTail(tail []string) bool {
	row := func(line, want string) bool {
		return strings.TrimSpace(strings.TrimPrefix(line, "❯")) == want
	}
	return len(tail) >= 2 && row(tail[0], "2. Cancel") && row(tail[1], "1. Submit answers")
}

// claudePermissionFooter is the footer under a permission dialog: "Esc to
// cancel · Tab to amend" before Claude Code 2.1.347, then "tab to amend · … ·
// esc to cancel", which wraps in a narrow pane.
func claudePermissionFooter(tail []string) bool {
	if len(tail) == 0 {
		return false
	}
	if strings.HasPrefix(tail[0], "Esc to cancel") {
		return true
	}
	if !strings.HasSuffix(strings.ToLower(tail[0]), "esc to cancel") {
		return false
	}
	return strings.HasPrefix(tail[0], "tab to amend") || (len(tail) > 1 && strings.HasPrefix(tail[1], "tab to amend"))
}

func claudeTailHasPrefix(tail []string, prefix string) bool {
	for _, line := range tail {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}
