package asks

import (
	"reflect"
	"strings"
	"testing"
)

const nemo = "The clip is ready.\n\n```mewla-ask\nPost the train clip to X?\n+ Post it\n- Not yet\n```"

func TestBlocks(t *testing.T) {
	for name, c := range map[string]struct {
		text string
		want []Block
	}{
		"plain":        {"All done.", nil},
		"question":     {nemo, []Block{{Question: "Post the train clip to X?", Choices: []string{"Post it", "Not yet"}, Recommended: "Post it"}}},
		"todo":         {"```mewla-ask work=w-1\nPlug the cable into the study Mac\n```", []Block{{Todo: true, WorkID: "w-1", Question: "Plug the cable into the study Mac"}}},
		"asked again":  {"```mewla-ask a7\nPost it now?\n```", []Block{{ID: "a7", Todo: true, Question: "Post it now?"}}},
		"settled":      {"```mewla-ask a7 settled\n- Post it\n```", []Block{{ID: "a7", Settled: true, Answer: "- Post it"}}},
		"no id":        {"```mewla-ask settled\nPost it\n```", []Block{{}}},
		"empty":        {"```mewla-ask\n\n```", []Block{{}}},
		"two":          {nemo + "\nand\n~~~mewla-ask\nWhich day?\n~~~", []Block{{Question: "Post the train clip to X?", Choices: []string{"Post it", "Not yet"}, Recommended: "Post it"}, {Todo: true, Question: "Which day?"}}},
		"in a fence":   {"````md\n" + nemo + "\n````", nil},
		"cut off":      {"```mewla-ask\nPost it?\n- Yes", []Block{{Question: "Post it?", Choices: []string{"Yes"}}}},
		"five answers": {"```mewla-ask\nWhich?\n- a\n- b\n- b\n- c\n* d\n- e\n```", []Block{{Question: "Which?", Choices: []string{"a", "b", "c", "d"}}}},
		"other card":   {"```mewla-ui\n<Button/>\n```", nil},
	} {
		if got := Blocks(c.text); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

func TestABlockClosedWithTwoBackticksIsWhole(t *testing.T) {
	for text, want := range map[string]Block{
		"```mewla-ask\nPost it?\n+ Post it\n``":  {Question: "Post it?", Choices: []string{"Post it"}, Recommended: "Post it"},
		"```mewla-ask\nSign in to the store\n``": {Question: "Sign in to the store", Todo: true},
		"```mewla-ask a7 settled\nPost it\n``":   {ID: "a7", Settled: true, Answer: "Post it"},
	} {
		if got := Blocks(text); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
			t.Errorf("%q: %+v", text, got)
		}
	}
}

func TestStated(t *testing.T) {
	for text, want := range map[string]bool{
		"":                                       true,
		"Done.":                                  false,
		"Done.\n\n" + Nothing:                    true,
		"Done. " + Nothing + "\n":                true,
		"Done.\n<!-- Needs nothing -->":          true,
		nemo:                                     true,
		nemo + "\nMore below.":                   true,
		"```mewla-ask a7 settled\nPost it\n```":  false,
		"```mewla-ask\n```":                      false,
		Nothing + "\nOne more thing.":            false,
		"Running.\n\n" + Progress:                true,
		"Running.\n" + Progress + "\n" + Nothing: true,
	} {
		if got := Stated(text); got != want {
			t.Errorf("Stated(%q) = %v", text, got)
		}
	}
}

func TestShownTakesTheStatementOutWhileItStreams(t *testing.T) {
	whole := "All quiet.\n\n" + Nothing
	for end := len("All quiet."); end <= len(whole); end++ {
		if got := strings.TrimSpace(Shown(whole[:end], true)); got != "All quiet." {
			t.Fatalf("at %d bytes the person sees %q", end, got)
		}
	}
	if got := Shown(Nothing, false); got != "" {
		t.Errorf("a reply that is only the statement shows %q", got)
	}
	if got := Shown("One.\n"+Nothing+"\nTwo.", false); got != "One.\nTwo." {
		t.Errorf("in the middle: %q", got)
	}
	for _, kept := range []string{"a < b", "```html\n" + Nothing + "\n```\nis a comment", "Use <!-- a comment -->"} {
		if got := Shown(kept, false); got != kept {
			t.Errorf("%q became %q", kept, got)
		}
	}
}

// What ends with the progress line is, for every reader, the message that ends
// with the other one: only IsProgress tells them apart.
func TestProgressReadsAsAMessageThatNeedsNothing(t *testing.T) {
	for _, text := range []string{"Handed to the reviewer.", "One.\n\nTwo: `a < b`.", nemo, "```html\n" + Progress + "\n```\nis a comment", ""} {
		for _, end := range []string{"\n\n", "\n"} {
			as, was := text+end+Progress, text+end+Nothing
			if Stated(as) != Stated(was) || Shown(as, false) != Shown(was, false) || Shown(as, true) != Shown(was, true) || Readable(as) != Readable(was) || !reflect.DeepEqual(Blocks(as), Blocks(was)) {
				t.Errorf("%q reads otherwise than with %s", as, Nothing)
			}
			if !IsProgress(as) || IsProgress(was) || IsProgress(text) {
				t.Errorf("IsProgress(%q) = %v", as, IsProgress(as))
			}
		}
	}
	if IsProgress("End it with `"+Progress+"`") || IsProgress(Progress+"\nOne more thing.") {
		t.Error("a line that does not end the message says nothing of it")
	}
	whole := "Running.\n\n" + Progress
	for end := len("Running."); end <= len(whole); end++ {
		if got := strings.TrimSpace(Shown(whole[:end], true)); got != "Running." {
			t.Fatalf("at %d bytes the person sees %q", end, got)
		}
	}
}

func TestReadable(t *testing.T) {
	if got, want := Readable(nemo+"\n\n```mewla-ask a3 settled\nTomorrow\n```"), "The clip is ready.\n\nPost the train clip to X?\n- Post it\n- Not yet\n\n✓ Tomorrow"; got != want {
		t.Errorf("got %q", got)
	}
}
