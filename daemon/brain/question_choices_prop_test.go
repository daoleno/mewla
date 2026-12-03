package brain

import (
	"fmt"
	"slices"
	"testing"

	"pgregory.net/rapid"
)

// Bug 86f41bbad: a new question Brain asked without choices kept the previous
// question's choices, so the person was offered answers to another question.
// Property: for any sequence of questions, each with or without choices, the
// Work offers exactly the choices given with its latest question.
func TestPropNewQuestionNeverInheritsChoices(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	serial := 0
	rapid.Check(t, func(t *rapid.T) {
		serial++
		item, err := store.CreateWork(Work{Title: fmt.Sprintf("ask %d", serial), Objective: "ask the person"})
		if err != nil {
			t.Fatal(err)
		}
		for step, steps := 0, rapid.IntRange(1, 6).Draw(t, "questions"); step < steps; step++ {
			question := fmt.Sprintf("Question %d: which way?", step)
			update := WorkUpdate{Question: &question}
			var want []string
			if rapid.Bool().Draw(t, "with choices") {
				want = rapid.SliceOfNDistinct(rapid.SampledFrom([]string{"Ship", "Wait", "A", "B", "Retry", "Stop"}), 1, 4, func(choice string) string { return choice }).Draw(t, "choices")
				choices := slices.Clone(want)
				update.Choices = &choices
			}
			updated, err := store.UpdateWork(item.ID, update)
			if err != nil {
				t.Fatalf("ask %q: %v", question, err)
			}
			if updated.Question != question || !slices.Equal(updated.Choices, want) {
				t.Fatalf("after asking %q with choices %q the Work offers %q", question, want, updated.Choices)
			}
		}
	})
}
