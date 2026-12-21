package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/daoleno/mewla/daemon/genui"
)

func runUICommand(args []string, stderr io.Writer) error {
	return runUI(args, os.Stdout, stderr)
}

// runUI is `mewla ui`: the guide to UI cards (`--help`), `check FILE` (what the app would get: the card's title and
// size, or why it was refused, in words to fix it by) and `build FILE` (the bundle itself, for tests and proofs).
func runUI(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "-help" || args[0] == "--help" || args[0] == "help" {
		// Whether this computer's apps draw cards now (Settings → Labs → Interactive cards), then the guide. Help goes
		// to the writer runCLI hands every command for it (stdout when help is asked for: help_output.go).
		if genui.Enabled(resolveCLIStateDir(os.Getenv("MEWLA_STATE_DIR"))) {
			fmt.Fprintln(stderr, "Cards are on for this computer: the person's Mewla draws them.")
		} else {
			fmt.Fprintln(stderr, "Cards are off for this computer (Settings → Labs → Interactive cards): reply in text; a card would show as code.")
		}
		fmt.Fprintln(stderr)
		fmt.Fprint(stderr, genui.Guide)
		return nil
	}
	if len(args) != 2 || (args[0] != "check" && args[0] != "build") {
		return errors.New("usage: mewla ui check FILE | mewla ui build FILE | mewla ui --help")
	}
	var source []byte
	var err error
	if args[1] == "-" {
		source, err = io.ReadAll(os.Stdin)
	} else {
		source, err = os.ReadFile(args[1])
	}
	if err != nil {
		return err
	}
	card, err := genui.Build(cardSource(string(source)))
	if err != nil {
		var problem *genui.Problem
		var compile *genui.CompileError
		switch {
		case errors.As(err, &problem):
			return fmt.Errorf("refused: %s", problem.Message)
		case errors.As(err, &compile):
			return fmt.Errorf("does not compile:\n%s", strings.TrimRight(compile.Message, "\n"))
		}
		return err
	}
	if args[0] == "build" {
		fmt.Fprint(stdout, card.Bundle)
		return nil
	}
	title := card.Title
	if title == "" {
		title = "(no title: start an answer with a # heading, a module with a // comment)"
	}
	fmt.Fprintf(stdout, "ok: %s, %d KB bundle; put it in your reply in a ```%s block\n", title, (len(card.Bundle)+1023)>>10, genui.Language)
	return nil
}

// cardSource is the module in a file: the file itself, or the inside of the ```mewla-ui block it holds.
func cardSource(text string) string {
	fence := "```" + genui.Language
	start := strings.Index(text, fence)
	if start < 0 {
		return text
	}
	body := text[start+len(fence):]
	if nl := strings.IndexByte(body, '\n'); nl >= 0 {
		body = body[nl+1:]
	}
	if end := strings.Index(body, "\n```"); end >= 0 {
		body = body[:end]
	}
	return body
}
