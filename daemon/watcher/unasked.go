package watcher

import (
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/classifier"
)

// A Session that runs without permission prompts is answered by the hook of the
// few Claude still shows, in a fraction of a second. The dialog is drawn
// meanwhile, so a poll can read it: it is not the person's or Brain's to hear
// of. A dialog that stays was not answered by a hook (the daemon restarted
// while it asked, or the Claude was started without Mewla's hooks), and Mewla
// answers it on the screen. One it cannot answer is shown after all, so no
// Session waits at a prompt nobody can see.

// UnaskedPrompts says what Mewla does with a permission dialog in a Session's
// pane: nil for a Session that is asked, else its answer.
type UnaskedPrompts func(sessionID string, prompt classifier.Prompt) *UnaskedAnswer

// UnaskedAnswer is Mewla's answer to a dialog nobody is asked about.
type UnaskedAnswer struct {
	// Refuse: the dialog's command is one Mewla says no to.
	Refuse bool
	// Leave: the hook may answer this dialog and Mewla may not on the screen:
	// after the hook's wait it is shown.
	Leave bool
	// Answered records the answer once its key is in the pane.
	Answered func()
}

const (
	// unaskedHookWait is how long the hook has to answer before a key is pressed.
	unaskedHookWait = 3 * time.Second
	// unaskedShowAfter is when a dialog still standing is shown as any other.
	unaskedShowAfter = 20 * time.Second
)

type unaskedDialogs struct {
	mu      sync.Mutex
	decide  UnaskedPrompts
	seen    map[string]unaskedDialog // session -> the dialog standing there
	pressed func()                   // tests: a key press has ended
}

type unaskedDialog struct {
	promptID string
	since    time.Time
	answered bool
}

// SetUnaskedPrompts installs what tells a permission dialog Mewla answers
// itself from one somebody is asked.
func (w *Watcher) SetUnaskedPrompts(decide UnaskedPrompts) {
	if w == nil {
		return
	}
	w.unasked.mu.Lock()
	w.unasked.decide = decide
	w.unasked.mu.Unlock()
}

// claudePermissionSignal reports the activity of a Claude permission dialog,
// identified or not.
func claudePermissionSignal(activity classifier.ActivitySignal) bool {
	if activity.State != classifier.StateBlocked || activity.Source != "claude_pane_blocked" {
		return false
	}
	if activity.Prompt != nil {
		return activity.Prompt.Kind == classifier.PromptPermission
	}
	return activity.Summary == "Waiting for Claude permission"
}

// standDownUnasked is the activity of a poll with a permission dialog Mewla
// answers itself taken for work going on: nothing is filed, shown or pushed for
// it.
func (w *Watcher) standDownUnasked(sessionID string, activity classifier.ActivitySignal, now time.Time) classifier.ActivitySignal {
	state := &w.unasked
	state.mu.Lock()
	decide := state.decide
	if !claudePermissionSignal(activity) {
		delete(state.seen, sessionID)
		state.mu.Unlock()
		return activity
	}
	state.mu.Unlock()
	if decide == nil {
		return activity
	}
	var prompt classifier.Prompt
	if activity.Prompt != nil {
		prompt = *activity.Prompt
	}
	answer := decide(sessionID, prompt)
	if answer == nil {
		return activity
	}
	showAfter := unaskedShowAfter
	if answer.Leave {
		showAfter = unaskedHookWait
	}
	refuse := answer.Refuse
	state.mu.Lock()
	if state.seen == nil {
		state.seen = map[string]unaskedDialog{}
	}
	dialog, known := state.seen[sessionID]
	if !known || dialog.promptID != prompt.ID {
		dialog = unaskedDialog{promptID: prompt.ID, since: now}
	}
	age := now.Sub(dialog.since)
	option := unaskedOption(prompt, refuse)
	press := !answer.Leave && !dialog.answered && option > 0 && age >= unaskedHookWait && age < unaskedShowAfter
	dialog.answered = dialog.answered || press
	state.seen[sessionID] = dialog
	done := state.pressed
	state.mu.Unlock()
	if press {
		go func() {
			if err := w.AnswerPrompt(sessionID, prompt.ID, option); err != nil {
				logger.Warn("a permission dialog nobody is asked about could not be answered", applog.Err(err), applog.Session(sessionID))
			} else {
				logger.Info("answered a permission dialog no hook had answered", applog.Session(sessionID), slog.Bool("refused", refuse))
				if answer.Answered != nil {
					answer.Answered()
				}
			}
			if done != nil {
				done()
			}
		}()
	}
	if age >= showAfter {
		return activity
	}
	return classifier.ActivitySignal{State: classifier.StateRunning, Summary: "Claude working", Source: "claude_pane_working", Provider: activity.Provider}
}

// unaskedOption is the number of the dialog's plain "Yes", or of its "No" for
// a refusal; 0 when it shows neither.
func unaskedOption(prompt classifier.Prompt, refuse bool) int {
	if prompt.ID == "" {
		return 0
	}
	for _, option := range prompt.Options {
		label := strings.TrimSpace(option.Label)
		if (!refuse && label == "Yes") || (refuse && (label == "No" || strings.HasPrefix(label, "No,"))) {
			return option.Number
		}
	}
	return 0
}
