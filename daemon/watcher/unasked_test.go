package watcher

import (
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

func permissionDialog(id string) classifier.ActivitySignal {
	return classifier.ActivitySignal{
		State: classifier.StateBlocked, Source: "claude_pane_blocked", Summary: "Waiting for Claude permission", Provider: "claude",
		Prompt: &classifier.Prompt{ID: id, Kind: classifier.PromptPermission, Options: []classifier.PromptOption{{Number: 1, Label: "Yes"}, {Number: 2, Label: "No"}}},
	}
}

// A dialog of a Session that runs without prompts is not reported while the
// hook answers it; one that stands is shown after all. Other dialogs and other
// Sessions are untouched.
func TestAnUnaskedDialogStandsDown(t *testing.T) {
	w := &Watcher{}
	w.SetUnaskedPrompts(func(session string, _ classifier.Prompt) *UnaskedAnswer {
		if session != "free" {
			return nil
		}
		return &UnaskedAnswer{}
	})
	start := time.Now()
	for _, age := range []time.Duration{0, time.Second} {
		got := w.standDownUnasked("free", permissionDialog("p1"), start.Add(age))
		if got.State != classifier.StateRunning || got.Prompt != nil {
			t.Fatalf("after %v: %+v", age, got)
		}
	}
	unidentified := permissionDialog("p1")
	unidentified.Prompt = nil
	if got := w.standDownUnasked("free", unidentified, start); got.State != classifier.StateRunning {
		t.Fatalf("an unidentified dialog: %+v", got)
	}
	// A new dialog starts its own wait.
	w.standDownUnasked("free", permissionDialog("p2"), start)
	if got := w.standDownUnasked("free", permissionDialog("p3"), start.Add(unaskedShowAfter)); got.State != classifier.StateRunning {
		t.Fatalf("a new dialog: %+v", got)
	}
	asking := permissionDialog("p1")
	if got := w.standDownUnasked("asks", asking, start); got.State != classifier.StateBlocked || got.Prompt == nil {
		t.Fatalf("a Session that asks: %+v", got)
	}
	plan := permissionDialog("p1")
	plan.Summary, plan.Prompt.Kind = "Waiting for plan approval", classifier.PromptPlan
	if got := w.standDownUnasked("free", plan, start); got.State != classifier.StateBlocked {
		t.Fatalf("a plan: %+v", got)
	}
	// A dialog nothing answered is shown in the end.
	w.standDownUnasked("free", unidentified, start)
	if got := w.standDownUnasked("free", unidentified, start.Add(unaskedShowAfter)); got.State != classifier.StateBlocked {
		t.Fatalf("a dialog left standing: %+v", got)
	}
}

func TestAnUnaskedDialogIsAnsweredWithYesOrNo(t *testing.T) {
	prompt := classifier.Prompt{ID: "p", Options: []classifier.PromptOption{{Number: 1, Label: "Yes"}, {Number: 2, Label: "Yes, and don't ask again"}, {Number: 3, Label: "No, and tell Claude what to do"}}}
	if yes, no := unaskedOption(prompt, false), unaskedOption(prompt, true); yes != 1 || no != 3 {
		t.Fatalf("yes=%d no=%d", yes, no)
	}
	if got := unaskedOption(classifier.Prompt{ID: "p", Options: []classifier.PromptOption{{Number: 1, Label: "Allow"}}}, false); got != 0 {
		t.Fatalf("option = %d", got)
	}
}

// Of a dialog the screen may not answer, the hook has its moment, and then the dialog is shown: no key
// is pressed on it.
func TestADialogTheScreenMayNotAnswerIsShownAfterTheHooksWait(t *testing.T) {
	w := &Watcher{}
	w.SetUnaskedPrompts(func(string, classifier.Prompt) *UnaskedAnswer { return &UnaskedAnswer{Leave: true} })
	start := time.Now()
	if got := w.standDownUnasked("s", permissionDialog("p1"), start); got.State != classifier.StateRunning {
		t.Fatalf("at once: %+v", got)
	}
	if got := w.standDownUnasked("s", permissionDialog("p1"), start.Add(unaskedHookWait)); got.State != classifier.StateBlocked || got.Prompt == nil {
		t.Fatalf("after the hook's wait: %+v", got)
	}
	if w.unasked.seen["s"].answered {
		t.Fatal("a key was pressed")
	}
}
