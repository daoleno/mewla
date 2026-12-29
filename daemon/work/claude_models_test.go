package work

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseClaudeInitializeReadsThePickersModels(t *testing.T) {
	line := []byte(`{"type":"control_response","response":{"subtype":"success","request_id":"mewla-models","response":{"commands":[],"models":[` +
		`{"value":"default","resolvedModel":"claude-opus-5-6","displayName":"Default (recommended)","supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"]},` +
		`{"value":"sonnet","resolvedModel":"claude-sonnet-5-6","displayName":"Sonnet","description":"Sonnet 5.6 · Efficient for routine tasks","supportsEffort":true,"supportedEffortLevels":["low","medium","high"]},` +
		`{"value":"old","resolvedModel":"claude-old","displayName":"Old","supportsEffort":false,"supportedEffortLevels":["low"]}]}}}`)
	models, ok, err := ParseClaudeInitialize(line)
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	want := []ClaudeModel{
		{Value: "default", DisplayName: "Default (recommended)", Resolved: "claude-opus-5-6", Efforts: []string{"low", "medium", "high", "xhigh", "max"}},
		{Value: "sonnet", DisplayName: "Sonnet", Resolved: "claude-sonnet-5-6", Name: "Sonnet 5.6", Efforts: []string{"low", "medium", "high"}},
		{Value: "old", DisplayName: "Old", Resolved: "claude-old"},
	}
	if !reflect.DeepEqual(models, want) {
		t.Fatalf("models = %#v", models)
	}
	if _, ok, _ := ParseClaudeInitialize([]byte(`{"type":"system","subtype":"init"}`)); ok {
		t.Fatal("a line that is not the answer was taken")
	}
	if _, ok, err := ParseClaudeInitialize([]byte(`{"type":"control_response","response":{"subtype":"error","request_id":"mewla-models","error":"Not logged in"}}`)); !ok || err == nil || err.Error() != "Claude Code: Not logged in" {
		t.Fatalf("refusal: ok=%v err=%v", ok, err)
	}
}

func TestClaudeTranscriptStateFollowsSwitchLinesAndAnswers(t *testing.T) {
	switched := `{"type":"user","timestamp":"2026-01-01T00:00:01Z","message":{"role":"user","content":"<local-command-stdout>Set model to ` + "`Sonnet 5.6`" + ` for this session only with ` + "`low`" + ` effort</local-command-stdout>"}}`
	answered := `{"type":"assistant","timestamp":"2026-01-01T00:00:02Z","message":{"model":"claude-sonnet-5-6","role":"assistant"}}`
	typed := `{"type":"user","timestamp":"2026-01-01T00:00:03Z","message":{"role":"user","content":"<local-command-stdout>Set model to ` + "`Opus 5.6`" + ` and saved as your default for new sessions</local-command-stdout>"}}`
	synthetic := `{"type":"assistant","timestamp":"2026-01-01T00:00:04Z","message":{"model":"<synthetic>","role":"assistant"}}`

	got := ClaudeTranscriptState([]byte(switched))
	if got.Named != "Sonnet 5.6" || got.Effort != "low" || got.Resolved != "" || got.At.Second() != 1 {
		t.Fatalf("after the switch: %#v", got)
	}
	got = ClaudeTranscriptState([]byte(switched + "\n" + answered))
	if got.Resolved != "claude-sonnet-5-6" || got.Named != "" || got.Effort != "low" || got.At.Second() != 2 {
		t.Fatalf("after the answer: %#v", got)
	}
	got = ClaudeTranscriptState([]byte(switched + "\n" + answered + "\n" + typed + "\n" + synthetic + "\n{\"type\":\"assist"))
	if got.Named != "Opus 5.6" || got.Effort != "low" || got.At.Second() != 3 {
		t.Fatalf("after a typed /model: %#v", got)
	}
	if got := ClaudeTranscriptState(nil); got.Named != "" || got.Resolved != "" {
		t.Fatalf("empty transcript: %#v", got)
	}
}

func TestClaudeLaunchModelReadsModelAndEffortFlags(t *testing.T) {
	for command, want := range map[string][2]string{
		"claude --permission-mode default":            {"", ""},
		"claude --model opus --effort high":           {"opus", "high"},
		"env A=1 claude --model=sonnet --effort=low":  {"sonnet", "low"},
		"claude --model 'claude-sonnet-5-6' --resume": {"claude-sonnet-5-6", ""},
	} {
		model, effort := ClaudeLaunchModel(command)
		if model != want[0] || effort != want[1] {
			t.Errorf("%q: model %q effort %q", command, model, effort)
		}
	}
}

// The picker as Claude Code 2.1.330 draws it (scratch config, 160 columns).
const claudePickerScreen = `❯ /model
  ⎿  Set model to Sonnet 5.6 and saved as your default for new sessions
▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔
  Select model
  Your pick is the default for new sessions. For other models, use --model.
    1. Default (recommended)    Use the default model (currently Opus 5.6) · $4/$20 per Mtok
    2. Opus                     Opus 5.6 · Best for everyday, complex tasks · $4/$20 per Mtok
  ❯ 3. Fable                    Fable 5.2 · Most capable for your hardest and longest-running tasks · $8/$40 per Mtok
    4. Sonnet ✔                 Sonnet 5.6 · Efficient for routine tasks · $2/$10 per Mtok
    5. Haiku                    Haiku 5.5 · Fastest for quick answers · $0.10/$0.50 per Mtok ($0.50/$2.50 for prompts over 100k)
  ● High effort ←/→ to adjust
  s to use this session only · Enter to save · Esc to cancel
`

func TestParseClaudePickerReadsOptionsSelectionAndEffort(t *testing.T) {
	picker, ok := ParseClaudePicker(claudePickerScreen)
	if !ok {
		t.Fatal("picker not read")
	}
	want := ClaudePicker{Rows: []ClaudePickerRow{{1, "Default (recommended)"}, {2, "Opus"}, {3, "Fable"}, {4, "Sonnet"}, {5, "Haiku"}}, Selected: 2, Effort: "high", SessionOnly: true, Keys: true}
	if !reflect.DeepEqual(picker, want) {
		t.Fatalf("picker = %#v", picker)
	}
	first, ok := ParseClaudePicker("  Select model\n  ❯ 1. Default (recommended) ✔  Use the default model\n    2. Opus   Opus 5.6\n  ◐ Medium effort (default) ←/→ to adjust\n")
	if !ok || first.Selected != 0 || first.Current().Label != "Default (recommended)" || first.Effort != "medium" || first.SessionOnly {
		t.Fatalf("first = %#v", first)
	}
	if _, ok := ParseClaudePicker("❯ \n  ⏵⏵ auto mode on\n"); ok {
		t.Fatal("a screen without the picker was read as one")
	}
}

func TestClaudeModelsListRunsOnTheSessionsSignIn(t *testing.T) {
	env := []string{"HOME=/home/p", "CLAUDE_CONFIG_DIR=/home/p/.claude"}
	got := withLaunchEnv(env, "env CLAUDE_CONFIG_DIR='/home/p/.claude work' claude --model opus")
	want := []string{"HOME=/home/p", "CLAUDE_CONFIG_DIR=/home/p/.claude work"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %q, want %q", got, want)
	}
	if got := withLaunchEnv(env, "claude --settings a=b"); !reflect.DeepEqual(got, env) {
		t.Fatalf("plain launch env = %q, want the daemon's", got)
	}
}

// Claude Code 2.1.331's prompt: the text after ❯ between two rules, wrapped
// over lines; a picker or a question in its place is no prompt.
func TestClaudePromptInputReadsThePromptBetweenItsRules(t *testing.T) {
	rule := strings.Repeat("─", 40)
	for _, tc := range []struct {
		screen string
		input  string
		prompt bool
	}{
		{screen: "✻ Baked for 2s\n\n" + rule + "\n❯ \n" + rule + "\n  ⏵⏵ auto mode on (shift+tab to cycle)\n", prompt: true},
		{screen: rule + "\n❯ /model\n" + rule + "\n  ◐ medium · /effort\n", input: "/model", prompt: true},
		{screen: rule + "\n❯ Try \"refactor <filepath>\"\n" + rule + "\n", prompt: true},
		{screen: rule + "\n❯ Resend your message to try again\n" + rule + "\n", prompt: true},
		{screen: rule + "\n❯ fix the login bug and then\n  run the tests\n" + rule + "\n", input: "fix the login bug and then run the tests", prompt: true},
		// Claude Code 2.1.358 with its command menu under the prompt (12-29:
		// /model stayed typed there, never entered).
		{screen: rule + "\n❯ /model\n" + rule + "\n  ❯ /model            Switch model\n                      (currently Sonnet 5.…\n    /effort           Set the model's effo…\n", input: "/model", prompt: true},
		{screen: "  Select model\n  ❯ 4. Sonnet    Sonnet 5.6 · text\n    5. Haiku ✔\n"},
		{screen: "  Switch model?\n  ❯ 1. Yes, switch to Sonnet 5.6\n    2. No, go back\n"},
		{screen: "mewla-origin 59b03a01\n"},
	} {
		input, prompt := ClaudePromptInput(tc.screen)
		if input != tc.input || prompt != tc.prompt {
			t.Errorf("%q: input %q prompt %v, want %q %v", tc.screen, input, prompt, tc.input, tc.prompt)
		}
	}
}

// Screens of real Claude Codes on Google Vertex with a pinned Opus (12-29):
// the picker draws the rows that fit and counts the rest, so "Opus 5.6" can
// be a row that is not on screen.
func TestParseClaudePickerReadsAWindowOfTheList(t *testing.T) {
	for _, tc := range []struct {
		name, screen string
		want         ClaudePicker
		total        int
	}{
		{name: "2.1.358, 40 columns: Opus 5.6 is under the window", total: 16, screen: `
  Select model
  Your pick is the default for new
  sessions. For other models, use
  --model.

  ❯ 1.  Default ✔        Use the
                         default model
                         (currently
                         Opus 5.6)
    2.  Fable            Fable 5.2
    3.  Sonnet           Sonnet 5.6
    4.  Sonnet 5.5       Sonnet 5.5
    5.  Sonnet 5         Sonnet 5
    6.  Sonnet 4.6       Sonnet 4.6
    ↓ 10 more


  ◐ Medium effort (default) ←/→ to
  adjust

  Use /fast to turn on fast mode (Opus
  5.6).

  s to use this session only · enter
  to save · esc to cancel
`, want: ClaudePicker{Rows: []ClaudePickerRow{{1, "Default"}, {2, "Fable"}, {3, "Sonnet"}, {4, "Sonnet 5.5"}, {5, "Sonnet 5"}, {6, "Sonnet 4.6"}}, Below: 10, Effort: "medium", SessionOnly: true, Keys: true}},
		{name: "2.1.332, 90x24: two rows fit", total: 9, screen: `
  Select model
  Your pick is the default for new sessions. For other models, use --model.

  ❯ 1. Default ✔                Use the default model (currently Opus 5.6)
    2. Fable                    Fable 5.2 · Most capable for your hardest and
                                longest-running tasks
    ↓ 7 more

  ◐ Medium effort (default) ←/→ to adjust

  Use /fast to turn on fast mode (Fable 5.2).

  s to use this session only · Enter to save · Esc to cancel
`, want: ClaudePicker{Rows: []ClaudePickerRow{{1, "Default"}, {2, "Fable"}}, Below: 7, Effort: "medium", SessionOnly: true, Keys: true}},
		{name: "2.1.358, 44 columns: rows above and below, a label over two lines", total: 17, screen: `
  Select model
  Your pick is the default for new
  sessions. For other models, use --model.

    ↑ 12 more
    13. Opus 4.6            Opus 4.6
    14. Opus 4.6 (1M        Opus 4.6 for
        context)            long sessions
    15. Haiku 5.5           Haiku 5.5
  ❯ 16. Haiku               Haiku 4.5
    ↓ 1 more

  Fastest for quick answers

  ○ Effort not supported for Haiku

  Use /fast to turn on fast mode (Opus
  5.6).

  s to use this session only · enter to
  save · esc to cancel
`, want: ClaudePicker{Rows: []ClaudePickerRow{{13, "Opus 4.6"}, {14, "Opus 4.6 (1M context)"}, {15, "Haiku 5.5"}, {16, "Haiku"}}, Selected: 3, Above: 12, Below: 1, SessionOnly: true, Keys: true}},
		{name: "2.1.358, 44x24: the end of the picker does not fit the terminal", total: 17, screen: `
  Select model
  Your pick is the default for new
  sessions. For other models, use --model.
    ↑ 16 more
  ❯ 17. arn:aws:bedrock:us  Custom model
        -east-2:1234567890  (arn:aws:bedro
        12:application-inf  ck:us-east-2:1
        erence-profile/opu  23456789012:ap
        s-prod              plication-infe
                            rence-profile/
                            opus-prod)

  ○ Effort not supported for
  arn:aws:bedrock:us-east-2:123456789012:a
  pplication-inference-profile/opus-prod

  Use /fast to turn on fast mode (Opus
  5.6).
`, want: ClaudePicker{Rows: []ClaudePickerRow{{17, "arn:aws:bedrock:us -east-2:1234567890 12:application-inf erence-profile/opu s-prod"}}, Above: 16}},
	} {
		got, ok := ParseClaudePicker(tc.screen)
		if !ok || !reflect.DeepEqual(got, tc.want) || got.Total() != tc.total {
			t.Errorf("%s: total %d of %d, picker = %#v", tc.name, got.Total(), tc.total, got)
		}
	}
	fold, ok := ParseClaudePicker("  Select model\n    1. Default ✔    Opus 5.6\n    2. Opus         Opus 5.6\n  ❯ ▾ More models\n    3. Opus 5.5     Opus 5.5\n    ↓ 2 more\n")
	if want := (ClaudePicker{Rows: []ClaudePickerRow{{1, "Default"}, {2, "Opus"}, {0, ClaudePickerMore}, {3, "Opus 5.5"}}, Selected: 2, Below: 2}); !ok || !reflect.DeepEqual(fold, want) {
		t.Errorf("fold: picker = %#v", fold)
	}
	arn := ClaudePickerRow{Label: "arn:aws:bedrock:us -east-2:1234567890 12:application-inf erence-profile/opu s-prod"}
	if !arn.Is("arn:aws:bedrock:us-east-2:123456789012:application-inference-profile/opus-prod") {
		t.Error("an id broken over lines is not its own row")
	}
	if (ClaudePickerRow{Label: "Opus"}).Is("Opus 5.6") || (ClaudePickerRow{Label: "Opus 4.6"}).Is("Opus 4.6 (1M context)") {
		t.Error("one model's row was taken for another's")
	}
}
