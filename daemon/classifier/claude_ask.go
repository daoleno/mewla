package classifier

import (
	"strings"

	"github.com/daoleno/mewla/daemon/lazyre"
)

// claudeAskTabBarRe is the first line of the AskUserQuestion box as Claude
// Code 2.1.347 draws it: "Ask · Size" for one question, "Ask  Size ✔   Colors
// Submit" for several.
var (
	claudeAskTabBarRe = lazyre.New(`^Ask(?: · .+|\s{2,}.+)$`)
	claudeAskRowOneRe = lazyre.New(`^\s*(?:❯\s*)?1\.\s`)
	// claudeAskOwnRowRe is a row only a question has: a checkbox, or the
	// free-text row before anything is typed into it.
	claudeAskOwnRowRe = lazyre.New(`^\s*(?:❯\s*)?\d+\.\s(?:\[[ ✔]\]\s|Type something)`)
	// claudeMenuCursorRowRe is a menu row behind Claude's cursor ("❯ 2. No", "❯    Next").
	claudeMenuCursorRowRe = lazyre.New(`^\s*❯\s*\S`)
)

// ClaudeAskPromptOpen reports Claude Code 2.1.347's AskUserQuestion at the
// bottom of the pane: its footer ends "esc to cancel" and the first line of
// the box above it, right below its rule, is the "Ask" tab bar. A box taller
// than the pane counts too (claudeAskClipped).
func ClaudeAskPromptOpen(pane string) bool {
	lines := strings.Split(strings.ReplaceAll(pane, "\r\n", "\n"), "\n")
	last := len(lines) - 1
	for last >= 0 && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	if last < 0 || !strings.HasSuffix(strings.TrimSpace(lines[last]), "esc to cancel") {
		return false
	}
	top := -1
	for index := last - 1; index >= 0; index-- {
		if isRuleLine(lines[index]) {
			top = index + 1
			break
		}
	}
	if top < 0 {
		return claudeAskClipped(lines[:last])
	}
	for _, line := range lines[top:last] {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return claudeAskTabBarRe.MatchString(trimmed)
		}
	}
	return false
}

// isRuleLine is a horizontal rule of "─".
func isRuleLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	for _, r := range trimmed {
		if r != '─' {
			return false
		}
	}
	return true
}

// ClaudeMenuOpen reports any Claude menu at the bottom of the pane: the last
// line is a footer ending "esc to cancel" and a row is behind the
// cursor above it, inside the menu's box. It knows no layout, so it still holds when Claude redraws
// its prompts: whatever the menu is, typed text and Enter would answer it.
// An idle or working Claude ends in its status line ("esc to interrupt").
func ClaudeMenuOpen(pane string) bool {
	lines := strings.Split(strings.ReplaceAll(StripSidePanel(pane), "\r\n", "\n"), "\n")
	last := len(lines) - 1
	for last >= 0 && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	if last < 0 || !strings.HasSuffix(strings.ToLower(strings.TrimSpace(lines[last])), "esc to cancel") {
		return false
	}
	for index := last - 1; index >= 0 && index >= last-40; index-- {
		if claudeMenuCursorRowRe.MatchString(lines[index]) {
			return true
		}
		if isRuleLine(lines[index]) {
			// The menu's box starts at its rule; a cursor row above it is the
			// conversation, not the menu.
			return false
		}
	}
	return false
}

// claudeAskClipped is a 2.1.347 question taller than the pane: its rule and
// tab bar scrolled off the top, but its first row and a row only a question
// has (a checkbox, the free-text row) are visible above the footer. A startup
// or permission menu has neither.
func claudeAskClipped(above []string) bool {
	rowOne, own := false, false
	for _, line := range above {
		rowOne = rowOne || claudeAskRowOneRe.MatchString(line)
		own = own || claudeAskOwnRowRe.MatchString(line)
	}
	return rowOne && own
}
