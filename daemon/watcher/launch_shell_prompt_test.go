package watcher

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
)

// ohMyZshUpdateScreen is what a Mac's `zsh -i -l -c claude …` drew on 12-12
// while Oh My Zsh's update check waited for a key (Mac signals.jsonl, both
// failed Claude Worker spawns).
const ohMyZshUpdateScreen = "\n[oh-my-zsh] Would you like to update? [Y/n] \n\n\n"

func TestLaunchShellPromptKnowsTheStartupQuestionsAndOnlyThem(t *testing.T) {
	for _, tc := range []struct{ screen, name, key string }{
		{ohMyZshUpdateScreen, "oh-my-zsh update", "q"},
		{"Last login: Sat Dec 12 21:28:05 on ttys004\n[oh-my-zsh] Would you like to update? [Y/n]", "oh-my-zsh update", "q"},
		{"This is the Z Shell configuration function for new users,\nzsh-newuser-install.\nYou can:\n(q)  Quit and do nothing.  The function will be run again next time.\n--- Type one of the keys in parentheses ---\n", "zsh-newuser-install", "q"},
	} {
		name, key := launchShellPrompt(tc.screen)
		if name != tc.name || key != tc.key {
			t.Fatalf("%q: got %q/%q, want %q/%q", tc.screen, name, key, tc.name, tc.key)
		}
	}
	// y, Y and Enter run the update; n and N write the person's update stamp.
	// The answer must be neither.
	if strings.ContainsAny(ohMyZshUpdateSkipKey, "yYnN\n\r ") || ohMyZshUpdateSkipKey == "Enter" {
		t.Fatalf("skip key %q updates or postpones Oh My Zsh", ohMyZshUpdateSkipKey)
	}
	for _, screen := range []string{
		"",
		"user@mac ~ % ",
		// Answered: the shell went on.
		"[oh-my-zsh] Would you like to update? [Y/n] q\n[oh-my-zsh] You can update manually by running `omz update`\n",
		// Reminder mode waits for nobody.
		"[oh-my-zsh] It's time to update! You can do that by running `omz update`\n",
		// The question quoted in an agent's transcript is not the shell's.
		"⏺ The Session showed [oh-my-zsh] Would you like to update? [Y/n]\n\n❯ \n  ⏵⏵ bypass permissions on (shift+tab to cycle)\n",
	} {
		if name, _ := launchShellPrompt(screen); name != "" {
			t.Fatalf("%q recognised as %s", screen, name)
		}
	}
}

// The 12-12 Mac failure, end to end in the watcher: the launch shell holds the
// pane at Oh My Zsh's question. The question is answered once, with the key
// that changes nothing, and when the shell still has not started the agent
// the not-ready error quotes what the shell shows.
func TestResolveLaunchIdentityAnswersOhMyZshAndNamesWhatTheShellShows(t *testing.T) {
	shell := targetProcessIdentity{
		Command: "zsh", PanePID: 10, PaneStart: 100,
		ForegroundID: 10, ForegroundStart: 100, ProcessID: 10, ProcessStart: 100,
	}
	w := New(time.Second)
	backend := useFakeSessionBackend(w, newFakeSessionBackend())
	w.workers["session:@1"] = &classifier.Worker{ID: "session:@1", Delegated: true}
	w.workerOrder = append(w.workerOrder, "session:@1")
	w.targetOwnershipResolver = func(string) (bool, error) { return true, nil }
	w.targetProcessResolver = func(string) (targetProcessIdentity, bool) { return shell, true }
	var mu sync.Mutex
	screen := ohMyZshUpdateScreen
	w.mu.Lock()
	w.capturePane = func(string) (string, bool, int) {
		mu.Lock()
		defer mu.Unlock()
		return screen, true, 0
	}
	w.mu.Unlock()

	_, err := w.resolveLaunchIdentity("session:@1", "claude --model claude-sonnet-5-5 --session-id x", "r1", 900*time.Millisecond)
	if !errors.Is(err, ErrWorkerInputNotReady) || InputOutcomeFromError(err) != InputNotSubmitted {
		t.Fatalf("err=%v, want retryable not-ready, not submitted", err)
	}
	backend.mu.Lock()
	keys := slices.Clone(backend.keys)
	backend.mu.Unlock()
	if !slices.Equal(keys, []string{ohMyZshUpdateSkipKey}) {
		t.Fatalf("keys sent = %q, want the skip key once", keys)
	}
	if !strings.Contains(err.Error(), `its login shell had not started claude; the shell's screen ends with "[oh-my-zsh] Would you like to update? [Y/n]"`) {
		t.Fatalf("error does not name what the shell waits on: %v", err)
	}

	// A question Mewla does not know is not answered, and is named.
	backend.mu.Lock()
	backend.keys = nil
	backend.mu.Unlock()
	mu.Lock()
	screen = "Loading conda...\nProceed with conda init for this shell? (yes/no) "
	mu.Unlock()
	_, err = w.resolveLaunchIdentity("session:@1", "claude --session-id x", "r2", 400*time.Millisecond)
	backend.mu.Lock()
	keys = slices.Clone(backend.keys)
	backend.mu.Unlock()
	if len(keys) != 0 || !errors.Is(err, ErrWorkerInputNotReady) ||
		!strings.Contains(err.Error(), `"Proceed with conda init for this shell? (yes/no)"`) {
		t.Fatalf("unknown question: keys=%q err=%v", keys, err)
	}
}

func TestAgentLaunchShellsRunWithoutOhMyZshUpdateCheck(t *testing.T) {
	env := withLaunchShellQuiet([]string{"HOME=/Users/x", "PATH=/bin"}, true)
	if !slices.Contains(env, "DISABLE_AUTO_UPDATE=true") || !slices.IsSorted(env) {
		t.Fatalf("agent launch env = %q", env)
	}
	// The person's own value stays; a plain shell Session is the person's.
	if env := withLaunchShellQuiet([]string{"DISABLE_AUTO_UPDATE=false", "HOME=/Users/x"}, true); slices.Contains(env, "DISABLE_AUTO_UPDATE=true") {
		t.Fatalf("person's value replaced: %q", env)
	}
	if env := withLaunchShellQuiet([]string{"HOME=/Users/x"}, false); slices.Contains(env, "DISABLE_AUTO_UPDATE=true") {
		t.Fatalf("a shell Session got the agent env: %q", env)
	}
	// Whatever the daemon's own environment says, an agent launch has a value.
	if env := workerLaunchEnvironment(CreateSessionOptions{Command: "claude"}); !slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, "DISABLE_AUTO_UPDATE=") }) {
		t.Fatalf("workerLaunchEnvironment has no DISABLE_AUTO_UPDATE: %q", env)
	}
}
