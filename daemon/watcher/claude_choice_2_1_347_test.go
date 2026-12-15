package watcher

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/classifier"
)

// capture2347 draws the prompt as Claude Code 2.1.347 does
// (testdata/claude_choice_2_1_347 holds the real screens).
func (t *fakeClaudeChoiceTUI) capture2347() string {
	var b strings.Builder
	b.WriteString("● earlier output\n")
	if t.done {
		b.WriteString("● Answered Claude's questions:\n" + strings.Repeat("─", 60) + "\n❯ \n" + strings.Repeat("─", 60) + "\n  ⏵⏵ auto mode on (shift+tab to cycle)\n")
		return b.String()
	}
	b.WriteString(strings.Repeat("─", 60) + "\n")
	if len(t.questions) == 1 {
		b.WriteString("  Ask · " + fakeHeader(t.questions[0]) + "\n")
	} else {
		var tabs []string
		for index, q := range t.questions {
			tab := fakeHeader(q)
			if t.answers[index] != "" {
				tab += " ✔"
			}
			tabs = append(tabs, tab)
		}
		b.WriteString("  Ask  " + strings.Join(tabs, "   ") + "   Submit\n")
	}
	if t.tab == len(t.questions) {
		b.WriteString("\n")
		for index, q := range t.questions {
			b.WriteString("  " + fakeHeader(q) + ":  " + t.answers[index] + "\n")
		}
		b.WriteString("\n  " + cursorPrefix(t.cursor == 1) + "1. Submit answers\n  " + cursorPrefix(t.cursor == 2) + "2. Cancel\n\n")
		b.WriteString("  ↑/↓ to navigate · ←/→ to switch · enter to select · esc to cancel\n")
		return b.String()
	}
	q := t.questions[t.tab]
	b.WriteString("\n  " + q.Question + "\n")
	for number := 1; number <= t.rows(q); number++ {
		label := "Type something else"
		if number <= len(q.Options) {
			label = q.Options[number-1]
		} else if t.other[t.tab] != "" {
			label = t.other[t.tab]
		}
		if q.MultiSelect {
			box := "[ ] "
			if t.checked[t.tab][number] {
				box = "[✔] "
			}
			label = box + label
		}
		fmt.Fprintf(&b, "  %s%d. %s\n", cursorPrefix(t.cursor == number), number, label)
		if number <= len(q.Options) {
			b.WriteString("         description\n")
		}
	}
	if q.MultiSelect {
		submit := "Next"
		if len(t.questions) == 1 {
			submit = "Submit"
		}
		b.WriteString("  " + cursorPrefix(t.cursor == t.rows(q)+1) + "   " + submit + "\n")
	}
	b.WriteString("\n  ↑/↓ to navigate · space to toggle · esc to cancel\n")
	return b.String()
}

func fakeHeader(q ClaudeChoiceQuestion) string {
	if q.Header != "" {
		return q.Header
	}
	return q.Question[:min(6, len(q.Question))]
}

func readChoiceFixture2347(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/claude_choice_2_1_347/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Every AskUserQuestion screen Claude Code 2.1.347 drew in a real run, wide
// (100 columns) and narrow (48), reads as the prompt it is. Before, each read
// as no prompt (the review as a pane too short), so an answer from Chat said
// "The Terminal doesn't show this question" (12-15 report).
func TestParseClaudeChoiceScreen2347(t *testing.T) {
	type row struct {
		cursor, checked bool
	}
	cases := []struct {
		file     string
		kind     claudeChoiceScreenKind
		tabs     []string
		answered []bool
		question string
		rows     int
		cursor   int
		submit   bool
		atSubmit bool
		checked  []int
		review   []claudeChoiceReviewItem
	}{
		{file: "wide_q1_multi.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"核心功能", "怎么做"}, answered: []bool{false, false}, question: "这个指标你最想要的核心功能是哪几个？（可多选）", rows: 5, cursor: 1, submit: true},
		{file: "wide_q1_multi_row1_checked.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"核心功能", "怎么做"}, answered: []bool{true, false}, rows: 5, cursor: 1, submit: true, checked: []int{1}},
		{file: "wide_q1_multi_other_typed.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"核心功能", "怎么做"}, answered: []bool{true, false}, rows: 5, cursor: 5, submit: true, checked: []int{1, 2, 5}},
		{file: "wide_q1_next_cursor.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"核心功能", "怎么做"}, answered: []bool{true, false}, rows: 5, submit: true, atSubmit: true, checked: []int{1, 2, 5}},
		{file: "wide_q2_single.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"核心功能", "怎么做"}, answered: []bool{true, false}, question: "你想怎么推进？", rows: 3, cursor: 1},
		{file: "wide_q2_single_other_typed.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"核心功能", "怎么做"}, answered: []bool{true, false}, rows: 3, cursor: 3},
		{file: "wide_review.txt", kind: claudeChoiceScreenReview, tabs: []string{"核心功能", "怎么做"}, answered: []bool{true, true}, review: []claudeChoiceReviewItem{{"核心功能", "两周期两点划线, 订单块 Order Blocks, 你先写一个最小可用版尝试"}, {"怎么做", `Mauve "紫", x`}}},
		{file: "wide_lone_single.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"Size"}, answered: []bool{false}, question: "Pick a size?", rows: 3, cursor: 1},
		{file: "wide_lone_multi.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"Colors"}, answered: []bool{false}, question: "Which colors?", rows: 4, cursor: 1, submit: true},
		{file: "wide_lone_multi_submit_cursor.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"Colors"}, answered: []bool{false}, rows: 4, submit: true, atSubmit: true, checked: []int{2, 4}},
		{file: "wide_last_multi_q2.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"Size", "Colors"}, answered: []bool{true, false}, rows: 3, cursor: 1, submit: true},
		{file: "wide_last_multi_review.txt", kind: claudeChoiceScreenReview, tabs: []string{"Size", "Colors"}, answered: []bool{true, true}, review: []claudeChoiceReviewItem{{"Size", "Small"}, {"Colors", "Teal"}}},
		{file: "narrow_q1_gutter.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"核心功能", "怎么做", "Ship"}, answered: []bool{false, false, false}, question: "TradingView 上这个 ICT/SMC 指标，你最想要的核心功能是哪几个？我会先做最小可用版，再逐步补齐其余部分（可多选）", rows: 5, cursor: 1, submit: true},
		{file: "narrow_q1_other_wrapped.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"核心功能", "怎么做", "Ship"}, answered: []bool{true, false, false}, rows: 5, cursor: 5, submit: true, checked: []int{1, 5}},
		{file: "narrow_q2_answered_single.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"核心功能", "怎么做", "Ship"}, answered: []bool{true, true, true}, rows: 3, cursor: 2, checked: []int{2}},
		{file: "narrow_q3_answered_other.txt", kind: claudeChoiceScreenQuestion, tabs: []string{"核心功能", "怎么做", "Ship"}, answered: []bool{true, true, true}, question: "Ship it?", rows: 3, cursor: 1, checked: []int{3}},
		{file: "narrow_review_tabs_wrapped.txt", kind: claudeChoiceScreenReview, tabs: []string{"核心功能", "怎么做", "Ship"}, answered: []bool{true, true, true}, review: []claudeChoiceReviewItem{
			{"核心功能", "两周期两点划线,你先写一个最小可用版尝试，然后我们再一起看看要不要补齐 Bias面板和其他的部分"},
			{"怎么做", "先调研现有开源实现"},
			{"Ship", "Ship it on Friday, after thereview"},
		}},
		{file: "permission_wide.txt", kind: claudeChoiceScreenNone},
		{file: "permission_narrow.txt", kind: claudeChoiceScreenNone},
	}
	for _, tc := range cases {
		screen := parseClaudeChoiceScreen(readChoiceFixture2347(t, tc.file))
		if screen.Kind != tc.kind {
			t.Errorf("%s: kind %d, want %d", tc.file, screen.Kind, tc.kind)
			continue
		}
		if tc.kind == claudeChoiceScreenNone {
			continue
		}
		if !reflect.DeepEqual(screen.Tabs, tc.tabs) || !reflect.DeepEqual(screen.TabsAnswered, tc.answered) {
			t.Errorf("%s: tabs %q %v, want %q %v", tc.file, screen.Tabs, screen.TabsAnswered, tc.tabs, tc.answered)
		}
		if tc.kind == claudeChoiceScreenReview {
			if !reflect.DeepEqual(screen.Review, tc.review) {
				t.Errorf("%s: review %q, want %q", tc.file, screen.Review, tc.review)
			}
			if len(screen.ReviewRows) != 2 || screen.ReviewRows[0].Text != "Submit answers" || !screen.ReviewRows[0].Cursor {
				t.Errorf("%s: review rows %+v", tc.file, screen.ReviewRows)
			}
			continue
		}
		if tc.question != "" && screen.Question != claudeChoiceCompact(tc.question) {
			t.Errorf("%s: question %q", tc.file, screen.Question)
		}
		if len(screen.Rows) != tc.rows || screen.cursorRow() != tc.cursor || screen.SubmitRow != tc.submit || screen.SubmitCursor != tc.atSubmit {
			t.Errorf("%s: rows %d cursor %d submit %v/%v", tc.file, len(screen.Rows), screen.cursorRow(), screen.SubmitRow, screen.SubmitCursor)
		}
		var checked []int
		for _, r := range screen.Rows {
			if r.Checked {
				checked = append(checked, r.Number)
			}
			if strings.HasSuffix(r.Full, "✔") {
				t.Errorf("%s: row %d keeps its check mark: %q", tc.file, r.Number, r.Full)
			}
		}
		if !reflect.DeepEqual(checked, tc.checked) {
			t.Errorf("%s: checked %v, want %v", tc.file, checked, tc.checked)
		}
	}
}

// The questions read from the 2.1.347 screens prove the prompt from the
// transcript's questions, and a picked answer keeps the prompt's id.
func TestClaudeChoice2347ScreensMatchTheirQuestions(t *testing.T) {
	q1 := ClaudeChoiceQuestion{Question: "这个指标你最想要的核心功能是哪几个？（可多选）", Header: "核心功能", MultiSelect: true, Options: []string{"两周期两点划线", "订单块 Order Blocks", "结构 BOS/CHoCH", "多周期 Bias 面板"}, AllowsOther: true}
	q2 := ClaudeChoiceQuestion{Question: "你想怎么推进？", Header: "怎么做", Options: []string{"先做一个完整版", "先调研现有开源实现"}, AllowsOther: true}
	first := parseClaudeChoiceScreen(readChoiceFixture2347(t, "wide_q1_multi.txt"))
	if !isClaudeChoiceQuestion(first, q1) || verifyPristineClaudeChoice(first, []ClaudeChoiceQuestion{q1, q2}) != nil {
		t.Fatalf("the first question is not proven pristine: %+v", first)
	}
	if !isClaudeChoiceQuestion(parseClaudeChoiceScreen(readChoiceFixture2347(t, "wide_q2_single.txt")), q2) {
		t.Fatal("the second question is not proven")
	}
	review := parseClaudeChoiceScreen(readChoiceFixture2347(t, "wide_review.txt"))
	if !screenShowsChoice(review, []ClaudeChoiceQuestion{q1, q2}) {
		t.Fatal("the review is not proven to be this prompt")
	}
	partly := parseClaudeChoiceScreen(readChoiceFixture2347(t, "wide_q1_multi_row1_checked.txt"))
	if err := verifyPristineClaudeChoice(partly, []ClaudeChoiceQuestion{q1, q2}); err == nil || errors.Is(err, ErrClaudeChoiceGone) {
		t.Fatalf("a partly answered prompt: %v", err)
	}
	signal := classifier.ActivitySignal{State: classifier.StateBlocked, Source: "claude_pane_choice", Provider: "claude"}
	before := withChoicePrompt(signal, readChoiceFixture2347(t, "wide_q1_multi.txt")).Prompt
	after := withChoicePrompt(signal, readChoiceFixture2347(t, "wide_q2_single.txt")).Prompt
	if before == nil || after == nil || before.ID != after.ID || len(before.Questions) != 2 {
		t.Fatalf("prompt ids %+v / %+v", before, after)
	}
}

// Teddy's 12-15 prompt as Claude Code 2.1.347 draws it: a multi-select
// question answered with two options plus CJK free text, then a single-select
// one answered with free text. Chat's answer reaches Claude exactly.
func TestDriveClaudeChoice2347_MultiWithOtherThenSingleOther(t *testing.T) {
	q1 := ClaudeChoiceQuestion{Question: "这个指标你最想要的核心功能是哪几个？（可多选）", Header: "核心功能", MultiSelect: true, Options: []string{"两周期两点划线", "订单块 Order Blocks", "结构 BOS/CHoCH", "多周期 Bias 面板"}, AllowsOther: true}
	q2 := ClaudeChoiceQuestion{Question: "你想怎么推进？", Header: "怎么做", Options: []string{"先做一个完整版", "先调研现有开源实现"}, AllowsOther: true}
	tui := newFakeClaudeChoiceTUI(q1, q2)
	tui.layout2347 = true
	err := driveFake(t, tui, ClaudeChoiceAnswer{Selected: []int{0, 1}, Other: "你先写一个最小可用版尝试"}, ClaudeChoiceAnswer{Other: `Mauve "紫", x`})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"两周期两点划线, 订单块 Order Blocks, 你先写一个最小可用版尝试", `Mauve "紫", x`}
	if !tui.done || len(tui.stray) != 0 || !reflect.DeepEqual(tui.answers, want) {
		t.Fatalf("done=%v stray=%#v answers=%#v keys=%#v", tui.done, tui.stray, tui.answers, tui.keys)
	}
}

// A lone multi-select question submits from its own Submit row in 2.1.347:
// there is no review step to wait for.
func TestDriveClaudeChoice2347_LoneMultiSelectSubmitsWithoutReview(t *testing.T) {
	tui := newFakeClaudeChoiceTUI(ClaudeChoiceQuestion{Question: "Which colors?", Header: "Colors", MultiSelect: true, Options: []string{"Red", "Green", "Blue"}, AllowsOther: true})
	tui.layout2347 = true
	if err := driveFake(t, tui, ClaudeChoiceAnswer{Selected: []int{1}, Other: `Mauve, "x"`}); err != nil {
		t.Fatal(err)
	}
	if !tui.done || len(tui.stray) != 0 || tui.answers[0] != `Green, Mauve, "x"` {
		t.Fatalf("done=%v stray=%#v answers=%#v", tui.done, tui.stray, tui.answers)
	}
}

func TestDriveClaudeChoice2347_LoneSingleAndOther(t *testing.T) {
	for _, answer := range []ClaudeChoiceAnswer{{Selected: []int{1}}, {Other: "Medium 中"}} {
		tui := newFakeClaudeChoiceTUI(ClaudeChoiceQuestion{Question: "Pick a size?", Header: "Size", Options: []string{"Small", "Large"}, AllowsOther: true})
		tui.layout2347 = true
		if err := driveFake(t, tui, answer); err != nil {
			t.Fatal(err)
		}
		want := "Large"
		if answer.Other != "" {
			want = answer.Other
		}
		if !tui.done || len(tui.stray) != 0 || tui.answers[0] != want {
			t.Fatalf("done=%v stray=%#v answers=%#v", tui.done, tui.stray, tui.answers)
		}
	}
}

// staticPane shows one screen and records keys.
type staticPane struct {
	screen string
	keys   []string
}

func (p *staticPane) capture() (string, error) { return p.screen, nil }
func (p *staticPane) sendKey(key string) error { p.keys = append(p.keys, key); return nil }
func (p *staticPane) sendText(text string) error {
	p.keys = append(p.keys, "text:"+text)
	return nil
}

// 12-15: with a 2.1.347 question open, the person's chat messages were typed
// into it (its free-text row takes any typing) instead of being refused. Every
// question screen, a permission dialog, and a menu in a layout Mewla does not
// know refuse a chat send; an idle Claude takes it.
func TestChatInputIsRefusedUnderA2347Prompt(t *testing.T) {
	w, sessionID := watcherWithClaude(t)
	for _, file := range []string{"wide_q1_multi.txt", "wide_q1_next_cursor.txt", "wide_review.txt", "wide_lone_single.txt", "narrow_q1_other_wrapped.txt", "narrow_review_tabs_wrapped.txt", "permission_wide.txt", "permission_narrow.txt"} {
		pane := &staticPane{screen: readChoiceFixture2347(t, file)}
		err := w.refuseInputUnderPrompt(pane, sessionID, "receipt-1")
		if !errors.Is(err, ErrPromptOpen) || InputOutcomeFromError(err) != InputNotSubmitted || len(pane.keys) != 0 {
			t.Errorf("%s: send under the prompt: %v (keys %v)", file, err, pane.keys)
		}
	}
	unknown := "● earlier\n" + strings.Repeat("─", 40) + "\n  Pick one\n  ❯ 1. Alpha\n    2. Beta\n\n  ↑/↓ to choose · esc to cancel\n"
	if err := w.refuseInputUnderPrompt(&staticPane{screen: unknown}, sessionID, "receipt-1"); !errors.Is(err, ErrPromptOpen) {
		t.Errorf("a menu in an unknown layout: %v", err)
	}
	idle := "● done\n" + strings.Repeat("─", 40) + "\n❯ \n" + strings.Repeat("─", 40) + "\n  ⏵⏵ auto mode on (shift+tab to cycle)\n"
	if err := w.refuseInputUnderPrompt(&staticPane{screen: idle}, sessionID, "receipt-1"); err != nil {
		t.Errorf("an idle Claude: %v", err)
	}
	working := "● working\n" + strings.Repeat("─", 40) + "\n❯ \n" + strings.Repeat("─", 40) + "\n  ⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt\n"
	if err := w.refuseInputUnderPrompt(&staticPane{screen: working}, sessionID, "receipt-1"); err != nil {
		t.Errorf("a working Claude: %v", err)
	}
}

// A 2.1.347 question taller than the pane (its rule and tab bar scrolled off)
// reads as clipped: open, so a chat send is refused and an answer says the
// Terminal is too short, never "passed". A menu that only shares the footer is
// no question.
func TestClaudeChoice2347Clipped(t *testing.T) {
	full := readChoiceFixture2347(t, "narrow_q1_gutter.txt")
	clipped := full[strings.Index(full, "  │ 指标"):]
	if screen := parseClaudeChoiceScreen(clipped); screen.Kind != claudeChoiceScreenClipped {
		t.Fatalf("clipped question read as %d", screen.Kind)
	}
	if !classifier.ClaudeAskPromptOpen(clipped) {
		t.Fatal("the classifier does not see the clipped question")
	}
	w, sessionID := watcherWithClaude(t)
	if err := w.refuseInputUnderPrompt(&staticPane{screen: clipped}, sessionID, "receipt-1"); !errors.Is(err, ErrPromptOpen) {
		t.Fatalf("send under a clipped question: %v", err)
	}
	trust := " Quick safety check: Is this a project you created or one you trust?\n\n ❯ 1. Yes, I trust this folder\n   2. No, exit\n\n enter to confirm · esc to cancel\n"
	if screen := parseClaudeChoiceScreen(trust); screen.Kind != claudeChoiceScreenNone || classifier.ClaudeAskPromptOpen(trust) {
		t.Fatalf("a trust menu read as a question: %d", screen.Kind)
	}
}
