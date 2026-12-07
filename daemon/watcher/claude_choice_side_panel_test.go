package watcher

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/rivo/uniseg"
)

// The question of narrow_side_panel_q1.txt as its transcript holds it. The
// capture is a real Claude Code screen (12-07) with a side panel beside the
// question; its names are replaced by neutral words of the same width.
var sidePanelQuestion = ClaudeChoiceQuestion{
	Question: "Acmeplay has no change-password feature, and registration refuses an account that already has a password. So the only way to set a new password on the prod account demo-user is a direct write to the production database, which I stopped short of. How should I get Play's reviewers a working sign-in?",
	Options: []string{
		"Dedicated reviewer account via invitation (Recommended)",
		"Direct database password update on demo-user",
		"Add Change password to the product first",
	},
	AllowsOther: true,
}

const sidePanelFixture = "narrow_side_panel_q1.txt"

// borderColumns lists the display columns a line draws "│" at.
func borderColumns(line string) []int {
	var columns []int
	column := 0
	graphemes := uniseg.NewGraphemes(line)
	for graphemes.Next() {
		if graphemes.Str() == "│" {
			columns = append(columns, column)
		}
		column += graphemes.Width()
	}
	return columns
}

// withSidePanel draws a side panel beside every line of a screen, its border
// at the display column.
func withSidePanel(screen string, column int) string {
	lines := strings.Split(screen, "\n")
	for index, line := range lines {
		lines[index] = line + strings.Repeat(" ", column-uniseg.StringWidth(line)) + "│  Only tests and generated files changed"
	}
	return strings.Join(lines, "\n")
}

func screenWidth(screen string) int {
	width := 0
	for _, line := range strings.Split(screen, "\n") {
		width = max(width, uniseg.StringWidth(line))
	}
	return width
}

// The capture keeps what made it unreadable: the panel's border at column 110
// on every line of the prompt, touching the question ("So│"), one space after
// a description ("must │"), and ending the separator above "Chat about this".
func TestSidePanelFixtureKeepsItsGeometry(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "claude_choice", sidePanelFixture))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	for index, line := range lines[1:] {
		if columns := borderColumns(line); len(columns) == 0 || columns[len(columns)-1] != 110 {
			t.Fatalf("line %d has its border at %v: %q", index+2, columns, line)
		}
	}
	for _, want := range []string{"password. So│", "admin must │", "─│"} {
		if !strings.Contains(text, want) {
			t.Fatalf("capture lost %q", want)
		}
	}
}

// 12-07: a Worker's question beside a side panel read as a question with the
// panel's border in its text and "Chat about this" as a fifth option, so no
// answer could prove it was the transcript's question and every answer was
// refused while the Worker waited.
func TestParseClaudeChoiceScreen_SidePanelBesideTheQuestion(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "claude_choice", sidePanelFixture))
	if err != nil {
		t.Fatal(err)
	}
	screen := parseClaudeChoiceScreen(string(data))
	if !isClaudeChoiceQuestion(screen, sidePanelQuestion) {
		t.Fatalf("screen does not show the question: question %q, %d rows %+v", screen.Question, len(screen.Rows), screen.Rows)
	}
	if screen.QuestionText != sidePanelQuestion.Question || screen.cursorRow() != 1 {
		t.Fatalf("question text %q, cursor %d", screen.QuestionText, screen.cursorRow())
	}
	signal := classifier.NewClaudeActivityAdapter().Infer(classifier.ActivityInput{Worker: classifier.Worker{Command: "claude"}, PaneContent: string(data)})
	signal = withChoicePrompt(signal, string(data))
	if signal.Prompt == nil || len(signal.Prompt.Questions) != 1 || signal.Prompt.Questions[0].Question != sidePanelQuestion.Question || len(signal.Prompt.Questions[0].Options) != 4 {
		t.Fatalf("prompt = %+v", signal.Prompt)
	}
}

// sidePanelPane is the captured screen until the answer's Enter, then the
// conversation after it.
type sidePanelPane struct {
	screen string
	keys   []string
}

func (p *sidePanelPane) capture() (string, error) {
	if len(p.keys) > 0 && p.keys[len(p.keys)-1] == "Enter" {
		return "● User answered Claude's questions:\n❯ \n", nil
	}
	return p.screen, nil
}

func (p *sidePanelPane) sendKey(key string) error {
	p.keys = append(p.keys, key)
	return nil
}

func (p *sidePanelPane) sendText(text string) error {
	p.keys = append(p.keys, "text:"+text)
	return nil
}

func TestDriveClaudeChoice_SidePanelBesideTheQuestion(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "claude_choice", sidePanelFixture))
	if err != nil {
		t.Fatal(err)
	}
	pane := &sidePanelPane{screen: string(data)}
	questions := []ClaudeChoiceQuestion{sidePanelQuestion}
	answers := []ClaudeChoiceAnswer{{Selected: []int{0}}}
	expected, _ := ExpectedClaudeChoiceAnswers(questions, answers)
	if err := driveClaudeChoice(pane, questions, answers, expected, 200*time.Millisecond); err != nil {
		t.Fatalf("err=%v keys=%#v", err, pane.keys)
	}
	if !reflect.DeepEqual(pane.keys, []string{"Enter"}) {
		t.Fatalf("keys = %#v", pane.keys)
	}
}

// panelTUI is the modeled prompt with a side panel beside it.
type panelTUI struct {
	*fakeClaudeChoiceTUI
	column int
}

func (p *panelTUI) capture() (string, error) {
	screen, err := p.fakeClaudeChoiceTUI.capture()
	return withSidePanel(screen, p.column), err
}

// Whatever the width, a side panel beside the prompt changes nothing about how
// it is answered: two questions, multi-select, Other and the review step.
func TestDriveClaudeChoice_SidePanelAtAnyWidth(t *testing.T) {
	for _, column := range []int{70, 71, 110} {
		pane := &panelTUI{fakeClaudeChoiceTUI: newFakeClaudeChoiceTUI(fruitQuestion, colorsQuestion), column: column}
		answers := []ClaudeChoiceAnswer{{Selected: []int{1}}, {Selected: []int{0, 2}, Other: "teal"}}
		expected, _ := ExpectedClaudeChoiceAnswers(pane.questions, answers)
		if err := driveClaudeChoice(pane, pane.questions, answers, expected, 200*time.Millisecond); err != nil {
			t.Fatalf("column %d: err=%v keys=%#v", column, err, pane.keys)
		}
		if !pane.done || pane.answers[0] != "Banana" || pane.answers[1] != "Red, Blue, teal" || len(pane.stray) != 0 {
			t.Fatalf("column %d: answers=%#v stray=%#v", column, pane.answers, pane.stray)
		}
	}
}

// Every real capture reads the same with a side panel beside it: question,
// review, multi-select, CJK, preview boxes, gutters and clipped cards.
func TestParseClaudeChoiceScreen_EveryFixtureBesideASidePanel(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("testdata", "claude_choice", "*.txt"))
	if err != nil || len(paths) < 10 {
		t.Fatalf("fixtures: %v %v", paths, err)
	}
	adapter := classifier.NewClaudeActivityAdapter()
	for _, path := range paths {
		if filepath.Base(path) == sidePanelFixture {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		plain := string(data)
		for _, gap := range []int{0, 1, 8} {
			beside := withSidePanel(plain, screenWidth(plain)+gap)
			if got, want := parseClaudeChoiceScreen(beside), parseClaudeChoiceScreen(plain); !reflect.DeepEqual(got, want) {
				t.Fatalf("%s gap %d:\n got %+v\nwant %+v", path, gap, got, want)
			}
			worker := classifier.ActivityInput{Worker: classifier.Worker{Command: "claude"}}
			worker.PaneContent = plain
			want := adapter.Infer(worker)
			worker.PaneContent = beside
			if want.Source != "claude_pane_choice" {
				continue // a plan or permission dialog beside a panel is not this fix
			}
			if got := adapter.Infer(worker); got.State != want.State || got.Source != want.Source {
				t.Fatalf("%s gap %d: signal %s/%s, want %s/%s", path, gap, got.State, got.Source, want.State, want.Source)
			}
		}
	}
}
