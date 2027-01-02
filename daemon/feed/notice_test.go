package feed

import (
	"errors"
	"fmt"
	"io/fs"
	"testing"

	"github.com/daoleno/mewla/daemon/watch"
)

func TestNoticeUsesStepOnly(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"outer-503", errors.New("HTTP 503: upstream unauthorized")},
		{"body", errors.New("text blocked")},
		{"number", errors.New("item 403 of 700")},
		{"zero-output", fmt.Errorf("%w: incomplete response", watch.ErrRefused)},
		{"typed-permission", fs.ErrPermission},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.find.err = tc.err
			_, err := r.Make(t.Context(), noon.Location())
			if !errors.Is(err, tc.err) {
				t.Fatal("lost original error")
			}
			if inWords(err) != "Web search failed." {
				t.Fatal("expected only the stage")
			}
			if inWords(tc.err) != troubleElse.Error() {
				t.Fatal("unattributed error guessed a cause")
			}
		})
	}
}

func TestNoticeUnreadableAnswers(t *testing.T) {
	for step, want := range map[string]string{
		"reading": "Feed reading failed.", "privacy": "Privacy check failed.",
		"finding": "Web search failed.", "sourcing": "Source search failed.",
		"checking": "Source check failed.", "writing": "Card writing failed.",
		"unknown": troubleElse.Error(),
	} {
		a := &agent{answer: "!"}
		_, err := ask[reading](t.Context(), &unfinished{}, step, a.ask, "", "", "")
		if inWords(err) != want {
			t.Errorf("%s: unexpected reason", step)
		}
	}
}

// A prerequisite can change between the readiness check and a later step.
func TestNoticeKeepsPlainAdvice(t *testing.T) {
	r := newRig(t)
	const advice = Plain("The feed needs Claude Code or Codex as Brain’s agent.")
	r.hold.err = fmt.Errorf("setup: %w", advice)
	_, err := r.Make(t.Context(), noon.Location())
	if !errors.Is(err, advice) || inWords(err) != advice.Error() {
		t.Fatal("the stage hid the existing setup advice")
	}
}
