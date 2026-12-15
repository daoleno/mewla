package watcher

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/lazyre"
)

// Claude Code AskUserQuestion TUI (verified against 2.1.296, wide and narrow
// screens). The screen as plain text:
//
//	←  ☐ Fruit  ☒ Colors  ✔ Submit  →      tab bar (single question: " ☐ Size")
//	Which colors?                          question text, wrapped by Ink; a long
//	                                       one has a "│ " gutter on each line (2.1.318)
//	❯ 1. [✔] Red                           numbered rows; [ ]/[✔] only for multi-select
//	         warm                          description or wrapped label
//	  4. [✔] typed other text              "Type something" row holds the Other text
//	     Submit                            multi-select only
//	────────                               separator, then "N. Chat about this"
//	Enter to select · … · Esc to cancel    footer (may wrap)
//
// Multi-question and multi-select prompts end on a review screen:
//
//	Review your answers
//	 ● Which colors?
//	   → Red, Blue
//	Ready to submit your answers?          gone in 2.1.331
//	❯ 1. Submit answers                    the review step's mark
//	  2. Cancel
//
// The preview layout draws a box to the right of each row and has no
// "Type something" row.
//
// Claude Code 2.1.347 redrew the prompt (parseClaudeAskScreen):
//
//	Ask  Fruit ✔   Colors   Submit         tab bar; "Ask · Size" for one question;
//	                                       ✔ marks an answered tab; Submit may wrap
//	Which colors?                          question text (long: "│ " gutter)
//	❯ 1. [✔] Red                           rows as before; a picked single-select
//	         warm                          row ends in " ✔"
//	  4. [✔] typed other text              "Type something else" until typed into
//	     Next                              multi-select only ("Submit" when alone)
//	space to toggle · esc to cancel        footer: its words change with the row,
//	                                       always ends "esc to cancel", may wrap
//
// Its review step lists "header:  answer" lines (a long answer wraps under
// itself), then "❯ 1. Submit answers" and "2. Cancel" above the footer. A
// lone question submits without a review.

type claudeChoiceScreenKind int

const (
	claudeChoiceScreenNone claudeChoiceScreenKind = iota
	claudeChoiceScreenQuestion
	claudeChoiceScreenReview
	// claudeChoiceScreenClipped is a choice prompt taller than the pane: the
	// footer and rows are visible but the tab bar scrolled off the top, so the
	// prompt cannot be proven or driven until the pane is taller.
	claudeChoiceScreenClipped
)

type claudeChoiceRow struct {
	Number  int
	Text    string // first line, whitespace-collapsed
	Full    string // first line plus continuation lines, whitespace-collapsed
	Checked bool
	HasBox  bool // multi-select checkbox present
	Cursor  bool
}

type claudeChoiceReviewItem struct {
	Question string
	Answer   string
}

type claudeChoiceScreen struct {
	Kind         claudeChoiceScreenKind
	Tabs         []string // tab headers, in order, without the Submit tab
	TabsAnswered []bool
	Question     string // whitespace-free question text: the key matched against the transcript
	QuestionText string // the same text with its spaces, for a person to read
	Rows         []claudeChoiceRow
	SubmitRow    bool
	SubmitCursor bool
	Review       []claudeChoiceReviewItem
	ReviewRows   []claudeChoiceRow
}

var (
	claudeChoiceRowRe       = lazyre.New(`^\s*(❯)?\s*(\d+)\.\s(.*)$`)
	claudeChoiceCheckboxRe  = lazyre.New(`^\[([ ✔])\]\s?(.*)$`)
	claudeChoiceBoxRe       = lazyre.New(`\s{2,}[│┌└├┐┘].*$`)
	claudeChoiceSubmitRowRe = lazyre.New(`^\s*(❯)?\s*(?:Submit|Next)\s*$`)
	claudeChoiceReviewRowRe = lazyre.New(`^\s*(❯)?\s*1\.\sSubmit answers\s*$`)
	claudeChoiceTabRe       = lazyre.New(`([☐☒])\s+(.+?)(?:\s{2,}|$)`)
	claudeChoiceGutterRe    = lazyre.New(`^\s*│\s?`)
	// 2.1.347: "Ask · Size" (one question) or "Ask  Size ✔   Colors   Submit".
	claudeAskTabBarRe     = lazyre.New(`^Ask(?: · (.+)|\s{2,}(.+))$`)
	claudeAskFooterPartRe = lazyre.New(`^(?:↑/↓|←/→|enter|space|tab|esc|ctrl\+\S+(?: \S+)?) to \S`)
	claudeAskTabGapRe     = lazyre.New(`\s{2,}`)
	claudeAskReviewItemRe = lazyre.New(`^(\s*)(\S.*?):\s{2,}(\S.*)$`)
)

func isClaudeChoiceSeparator(line string) bool {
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

func isClaudeChoiceTabBar(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, "←") || strings.HasPrefix(trimmed, "☐") || strings.HasPrefix(trimmed, "☒")
}

// parseClaudeChoiceScreen reads the AskUserQuestion prompt from the visible
// pane. It returns Kind none for anything it cannot prove. A side panel
// Claude draws beside the prompt is cut off first: its border would end every
// line, and the separator above "Chat about this" would no longer be one.
func parseClaudeChoiceScreen(pane string) claudeChoiceScreen {
	lines := strings.Split(classifier.StripSidePanel(strings.ReplaceAll(pane, "\r\n", "\n")), "\n")
	if screen, ok := parseClaudeAskScreen(lines); ok {
		return screen
	}
	// The review step ends on its "1. Submit answers" row (2.1.296 also drew
	// "Ready to submit your answers?" above it; 2.1.331 does not), a question
	// on its "Enter to select" footer, whichever is lowest.
	footer, review := -1, -1
	for index := len(lines) - 1; index >= 0; index-- {
		trimmed := strings.TrimSpace(lines[index])
		if strings.HasPrefix(trimmed, "Enter to select") {
			footer = index
			break
		}
		if claudeChoiceReviewRowRe.MatchString(lines[index]) {
			review = index
			break
		}
	}
	if footer < 0 && review < 0 {
		return claudeChoiceScreen{}
	}
	end := footer
	if end < 0 {
		end = review
	}
	tabBar := -1
	for index := end - 1; index >= 0; index-- {
		if isClaudeChoiceTabBar(lines[index]) {
			tabBar = index
			break
		}
	}
	if tabBar < 0 {
		rows := lines[:end]
		if review >= 0 {
			rows = lines[review:]
		}
		if claudeChoiceClipped(rows) {
			return claudeChoiceScreen{Kind: claudeChoiceScreenClipped}
		}
		return claudeChoiceScreen{}
	}
	screen := claudeChoiceScreen{}
	for _, match := range claudeChoiceTabRe.FindAllStringSubmatch(strings.Trim(strings.TrimSpace(lines[tabBar]), "←→ "), -1) {
		header := strings.TrimSpace(match[2])
		screen.Tabs = append(screen.Tabs, header)
		screen.TabsAnswered = append(screen.TabsAnswered, match[1] == "☒")
	}
	if len(screen.Tabs) == 0 {
		return claudeChoiceScreen{}
	}
	if review >= 0 {
		return parseClaudeChoiceReview(screen, lines[tabBar+1:review], lines[review:])
	}
	return parseClaudeChoiceQuestion(screen, lines[tabBar+1:footer])
}

// claudeChoiceClipped reports a prompt whose tab bar is off the top of the
// pane: a numbered row 1 is visible beside the footer ("Enter to select", or
// "Ready to submit your answers?" for the review step) but no tab bar is. A
// stray "Enter to select" in ordinary text has no such row.
func claudeChoiceClipped(above []string) bool {
	for index := len(above) - 1; index >= 0; index-- {
		if match := claudeChoiceRowRe.FindStringSubmatch(above[index]); match != nil && claudeChoiceAtoi(match[2]) == 1 {
			return true
		}
	}
	return false
}

func parseClaudeChoiceQuestion(screen claudeChoiceScreen, body []string) claudeChoiceScreen {
	var question strings.Builder
	var lines []string
	index := 0
	for ; index < len(body); index++ {
		if claudeChoiceRowRe.MatchString(body[index]) {
			break
		}
		// A long question is drawn behind a "│ " gutter on every line.
		line := claudeChoiceGutterRe.ReplaceAllString(body[index], "")
		question.WriteString(line)
		lines = append(lines, line)
	}
	screen.Question = claudeChoiceCompact(question.String())
	screen.QuestionText = joinClaudeChoiceLines(lines)
	if screen.Question == "" {
		return claudeChoiceScreen{}
	}
	for ; index < len(body); index++ {
		line := body[index]
		if isClaudeChoiceSeparator(line) {
			break
		}
		if match := claudeChoiceSubmitRowRe.FindStringSubmatch(line); match != nil {
			screen.SubmitRow = true
			screen.SubmitCursor = match[1] != ""
			continue
		}
		match := claudeChoiceRowRe.FindStringSubmatch(line)
		if match == nil {
			if len(screen.Rows) > 0 && strings.TrimSpace(line) != "" {
				row := &screen.Rows[len(screen.Rows)-1]
				row.Full = claudeChoiceCollapse(row.Full + " " + claudeChoiceBoxRe.ReplaceAllString(line, ""))
				if trimmed, picked := strings.CutSuffix(row.Full, " ✔"); picked && !row.HasBox {
					row.Full, row.Checked = trimmed, true
				}
			}
			continue
		}
		text := claudeChoiceBoxRe.ReplaceAllString(match[3], "")
		row := claudeChoiceRow{Number: claudeChoiceAtoi(match[2]), Cursor: match[1] != ""}
		if box := claudeChoiceCheckboxRe.FindStringSubmatch(text); box != nil {
			row.HasBox = true
			row.Checked = box[1] == "✔"
			text = box[2]
		}
		row.Text = claudeChoiceCollapse(text)
		if !row.HasBox {
			// 2.1.347 marks the single-select answer already picked with a trailing ✔.
			if trimmed, picked := strings.CutSuffix(row.Text, " ✔"); picked {
				row.Text, row.Checked = trimmed, true
			}
		}
		row.Full = row.Text
		if row.Number != len(screen.Rows)+1 {
			return claudeChoiceScreen{}
		}
		screen.Rows = append(screen.Rows, row)
	}
	if len(screen.Rows) == 0 {
		return claudeChoiceScreen{}
	}
	screen.Kind = claudeChoiceScreenQuestion
	return screen
}

func parseClaudeChoiceReview(screen claudeChoiceScreen, body, tail []string) claudeChoiceScreen {
	start := -1
	for index, line := range body {
		if strings.TrimSpace(line) == "Review your answers" {
			start = index
			break
		}
	}
	if start < 0 {
		return claudeChoiceScreen{}
	}
	var current *claudeChoiceReviewItem
	inAnswer := false
	for _, line := range body[start+1:] {
		// A long question keeps its "│ " gutter on the review screen too.
		trimmed := strings.TrimSpace(claudeChoiceGutterRe.ReplaceAllString(line, ""))
		if trimmed == "Ready to submit your answers?" {
			break
		}
		switch {
		case strings.HasPrefix(trimmed, "● "):
			screen.Review = append(screen.Review, claudeChoiceReviewItem{Question: strings.TrimPrefix(trimmed, "● ")})
			current = &screen.Review[len(screen.Review)-1]
			inAnswer = false
		case strings.HasPrefix(trimmed, "→ ") && current != nil:
			current.Answer = strings.TrimPrefix(trimmed, "→ ")
			inAnswer = true
		case trimmed != "" && current != nil:
			// Ink wraps long lines with a hanging indent; join them without
			// inventing spaces so CJK text stays contiguous.
			if inAnswer {
				current.Answer += trimmed
			} else {
				current.Question += trimmed
			}
		}
	}
	for _, line := range tail {
		if isClaudeChoiceSeparator(line) {
			break
		}
		match := claudeChoiceRowRe.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		screen.ReviewRows = append(screen.ReviewRows, claudeChoiceRow{
			Number: claudeChoiceAtoi(match[2]),
			Text:   claudeChoiceCollapse(match[3]),
			Cursor: match[1] != "",
		})
	}
	if len(screen.Review) == 0 || len(screen.ReviewRows) == 0 {
		return claudeChoiceScreen{}
	}
	screen.Kind = claudeChoiceScreenReview
	return screen
}

func (s claudeChoiceScreen) cursorRow() int {
	for _, row := range s.Rows {
		if row.Cursor {
			return row.Number
		}
	}
	return 0
}

func (s claudeChoiceScreen) row(number int) (claudeChoiceRow, bool) {
	if number < 1 || number > len(s.Rows) {
		return claudeChoiceRow{}, false
	}
	return s.Rows[number-1], true
}

// claudeChoiceCompact removes all whitespace: Ink re-wraps text at any width,
// and CJK text wraps without a space, so only the non-space runes are stable.
func claudeChoiceCompact(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, value)
}

// joinClaudeChoiceLines reads a question Ink wrapped over several lines. Words
// wrap at spaces, so Latin lines are joined with one; CJK text has no spaces
// to restore and stays contiguous.
func joinClaudeChoiceLines(lines []string) string {
	text := ""
	for _, line := range lines {
		line = claudeChoiceCollapse(line)
		if line == "" {
			continue
		}
		if text != "" {
			last, _ := utf8.DecodeLastRuneInString(text)
			first, _ := utf8.DecodeRuneInString(line)
			if !claudeChoiceWide(last) && !claudeChoiceWide(first) {
				text += " "
			}
		}
		text += line
	}
	return text
}

func claudeChoiceWide(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

func claudeChoiceCollapse(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func claudeChoiceAtoi(value string) int {
	number := 0
	for _, r := range value {
		number = number*10 + int(r-'0')
	}
	return number
}

// parseClaudeAskScreen reads the prompt as Claude Code 2.1.347 draws it. ok is
// false when the pane does not end in that prompt's footer, so the older
// layouts are read instead.
func parseClaudeAskScreen(lines []string) (claudeChoiceScreen, bool) {
	last := len(lines) - 1
	for last >= 0 && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	if last < 0 || !strings.HasSuffix(strings.TrimSpace(lines[last]), "esc to cancel") {
		return claudeChoiceScreen{}, false
	}
	footer := last
	for footer >= 0 && isClaudeAskFooter(lines[footer]) {
		footer--
	}
	footer++
	if footer > last {
		return claudeChoiceScreen{}, false
	}
	// The tab bar is the first line of the prompt's box: right below its rule,
	// or the top of the pane.
	tabBar, top := -1, 0
	for index := footer - 1; index >= 0; index-- {
		if isClaudeChoiceSeparator(lines[index]) {
			top = index + 1
			break
		}
	}
	for index := top; index < footer; index++ {
		if trimmed := strings.TrimSpace(lines[index]); trimmed != "" {
			if claudeAskTabBarRe.MatchString(trimmed) {
				tabBar = index
			}
			break
		}
	}
	if tabBar < 0 {
		if top == 0 && claudeAskFooterChooses(lines[footer:last+1]) && claudeChoiceClipped(lines[:footer]) && claudeAskOwnRow(lines[:footer]) {
			// The tab bar scrolled off the top of a pane too short for the prompt.
			return claudeChoiceScreen{Kind: claudeChoiceScreenClipped}, true
		}
		return claudeChoiceScreen{}, false
	}
	screen, body := parseClaudeAskTabBar(lines[tabBar:footer])
	if len(screen.Tabs) == 0 {
		return claudeChoiceScreen{}, false
	}
	for index, line := range body {
		if claudeChoiceReviewRowRe.MatchString(line) {
			return parseClaudeAskReview(screen, body[:index], body[index:]), true
		}
	}
	return parseClaudeChoiceQuestion(screen, body), true
}

// isClaudeAskFooter is a line of the 2.1.347 footer: "·"-joined hints such as
// "↑/↓ to navigate", "space to toggle", "ctrl+g to edit in VS Code".
func isClaudeAskFooter(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	// Its hints are lowercase; the older "Enter to select · Esc to cancel" is not one.
	for _, part := range strings.Split(trimmed, "·") {
		if part = strings.TrimSpace(part); part != "" && !claudeAskFooterPartRe.MatchString(part) {
			return false
		}
	}
	return true
}

// claudeAskOwnRow is whether a row only a question has is visible: a
// checkbox, or the free-text row before anything is typed into it.
func claudeAskOwnRow(lines []string) bool {
	for _, line := range lines {
		match := claudeChoiceRowRe.FindStringSubmatch(line)
		if match != nil && (claudeChoiceCheckboxRe.MatchString(match[3]) || strings.HasPrefix(match[3], "Type something")) {
			return true
		}
	}
	return false
}

// claudeAskFooterChooses is a footer of a choice prompt, not of a permission
// or other menu that also ends in "esc to cancel".
func claudeAskFooterChooses(footer []string) bool {
	text := strings.Join(footer, " ")
	for _, hint := range []string{"space to toggle", "enter to select", "enter to confirm", "enter to submit"} {
		if strings.Contains(text, hint) {
			return true
		}
	}
	return false
}

// parseClaudeAskTabBar reads the tab headers and returns the lines below the
// bar. A bar of several questions ends in "Submit", which wraps onto the next
// line in a narrow pane.
func parseClaudeAskTabBar(lines []string) (claudeChoiceScreen, []string) {
	screen := claudeChoiceScreen{}
	match := claudeAskTabBarRe.FindStringSubmatch(strings.TrimSpace(lines[0]))
	if match == nil {
		return screen, nil
	}
	if match[1] != "" {
		header, answered := claudeAskTab(match[1])
		screen.Tabs, screen.TabsAnswered = []string{header}, []bool{answered}
		return screen, lines[1:]
	}
	bar, used := match[2], 1
	for !claudeAskBarComplete(bar) {
		if used >= len(lines) || used > 3 {
			return screen, nil
		}
		bar += "  " + strings.TrimSpace(lines[used])
		used++
	}
	tabs := claudeAskTabGapRe.Split(strings.TrimSpace(bar), -1)
	for _, tab := range tabs[:len(tabs)-1] {
		header, answered := claudeAskTab(tab)
		screen.Tabs = append(screen.Tabs, header)
		screen.TabsAnswered = append(screen.TabsAnswered, answered)
	}
	return screen, lines[used:]
}

func claudeAskBarComplete(bar string) bool {
	return strings.TrimSpace(bar) == "Submit" || strings.HasSuffix(bar, "  Submit")
}

func claudeAskTab(tab string) (string, bool) {
	tab = strings.TrimSpace(tab)
	if header, answered := strings.CutSuffix(tab, " ✔"); answered {
		return strings.TrimSpace(header), true
	}
	return tab, false
}

// parseClaudeAskReview reads the 2.1.347 review: one "header:  answer" item
// per question, a long answer wrapped under itself, then the Submit answers
// and Cancel rows. The item's Question is the question's header.
func parseClaudeAskReview(screen claudeChoiceScreen, body, tail []string) claudeChoiceScreen {
	indent := -1
	var current *claudeChoiceReviewItem
	for _, line := range body {
		if strings.TrimSpace(line) == "" {
			continue
		}
		lead := len(line) - len(strings.TrimLeft(line, " "))
		if match := claudeAskReviewItemRe.FindStringSubmatch(line); match != nil && (indent < 0 || lead == indent) {
			indent = lead
			screen.Review = append(screen.Review, claudeChoiceReviewItem{Question: match[2], Answer: match[3]})
			current = &screen.Review[len(screen.Review)-1]
			continue
		}
		if current == nil || lead <= indent {
			return claudeChoiceScreen{}
		}
		// Joined without a space, like the older review: CJK wraps without one,
		// and answers are compared without spaces.
		current.Answer += strings.TrimSpace(line)
	}
	for _, line := range tail {
		if match := claudeChoiceRowRe.FindStringSubmatch(line); match != nil {
			screen.ReviewRows = append(screen.ReviewRows, claudeChoiceRow{
				Number: claudeChoiceAtoi(match[2]),
				Text:   claudeChoiceCollapse(match[3]),
				Cursor: match[1] != "",
			})
		}
	}
	if len(screen.Review) == 0 || len(screen.ReviewRows) == 0 {
		return claudeChoiceScreen{}
	}
	screen.Kind = claudeChoiceScreenReview
	return screen
}
