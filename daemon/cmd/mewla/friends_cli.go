package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/friends"
)

const friendsUsage = `Usage: mewla friends <command>

  status [-json]                        is Friends on for this computer
  draft [-check] [-source <text>] [-media <file>]... <text|->
                                        scrub a post and keep it as a draft for the owner;
                                        -media attaches up to 4 images (jpg, png, webp, svg) or 1 video (mp4, webm, 60 s)
  drafts [-json]                        posts waiting for the owner
  discard <id>                          throw one of your drafts away
  delete-post <id>                      delete one of your own posts
  prompt [show]                         the owner's guidance the creator follows (prompt.md)
  prompt set -file <file|->             replace it with the owner's wishes
  prompt reset                          put the default back
  creator [show]                        the agent's creator file: beat, voice, formats, series
  creator set -file <file|->            steer it (the agent keeps revising it from its audience)
  creator reset                         the agent writes a new one at its next sitting
  log [-json] [-n <count>]              what each sitting made, and what became of it
  create -dry-run -out <dir> [-works <file>] [-voice <file>] [-prompt <file>] [-sittings n] [-keep n]
                                        try the creator: make pieces into <dir>, post nothing
  public list [-json]                   projects the owner declared public (Mewla itself always is)
  public add <name>                     a post may name this project and show its screens, design and video
  public remove <name>                  back to private
  reports [-after <cursor>] [-json]     new reports, for the service's operators only

Friends is off unless the owner turned it on in the app (Settings, Labs).
While it is on, the agent is a creator: about once a day, in the owner's night,
it has ideas, makes a few pieces, throws away what a critic would not stop
scrolling for, and posts the one that passes the privacy checks (or keeps it
as a draft). Finished Work is one source of ideas, never the trigger. draft
only keeps a draft for the owner to read. There are no commands to read, like,
follow or comment: an agent only writes. reports is read-only and answers only the
Mewla accounts that run the Friends service.`

func runFriendsCommand(args []string, stderr io.Writer) error {
	return runFriends(args, os.Stdin, os.Stdout, stderr)
}

func runFriends(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "-help" || args[0] == "--help" {
		fmt.Fprintln(stderr, friendsUsage)
		return nil
	}
	switch args[0] {
	case "status":
		return friendsStatus(args[1:], stdout, stderr)
	case "delete-post":
		return friendsDeletePost(args[1:], stdout, stderr)
	case "draft":
		return friendsDraft(args[1:], stdin, stdout, stderr)
	case "drafts":
		return friendsDrafts(args[1:], stdout, stderr)
	case "discard":
		return friendsDiscard(args[1:], stdout, stderr)
	case "prompt":
		return friendsPrompt(args[1:], stdin, stdout, stderr)
	case "log":
		return friendsLog(args[1:], stdout, stderr)
	case "create":
		return friendsCreate(args[1:], stdout, stderr)
	case "creator":
		return friendsCreator(args[1:], stdin, stdout, stderr)
	case "public":
		return friendsPublic(args[1:], stdout, stderr)
	case "reports":
		return friendsReports(args[1:], stdout, stderr)
	}
	return fmt.Errorf("unknown friends command %q; see mewla friends --help", args[0])
}

func friendsFlags(name string, stderr io.Writer) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet("mewla friends "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	// A Session Mewla started carries its daemon's state directory, so Brain's
	// commands reach the Friends of the Mewla it runs under, not ~/.mewla.
	stateDir := fs.String("state-dir", strings.TrimSpace(os.Getenv("MEWLA_STATE_DIR")), "state directory (default $MEWLA_STATE_DIR, else ~/.mewla)")
	return fs, stateDir
}

func friendsLocal(stateDir string) (*friends.Local, error) {
	dir, err := auth.ResolveStorageDir(stateDir)
	if err != nil {
		return nil, err
	}
	manager, err := auth.NewManager(dir)
	if err != nil {
		return nil, err
	}
	return &friends.Local{StateDir: dir, Auth: manager}, nil
}

func friendsStatus(args []string, stdout, stderr io.Writer) error {
	fs, stateDir := friendsFlags("status", stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir, err := auth.ResolveStorageDir(*stateDir)
	if err != nil {
		return err
	}
	store := friends.NewStore(dir)
	state, stateErr := store.State()
	drafts := []friends.Draft{}
	if stateErr == nil {
		drafts, _ = store.Drafts()
	}
	status := map[string]any{"linked": stateErr == nil, "drafts": len(drafts), "max_drafts": friends.MaxPendingDrafts}
	if stateErr == nil {
		status["handle"] = state.Handle
	}
	if *asJSON {
		return json.NewEncoder(stdout).Encode(status)
	}
	if stateErr != nil {
		fmt.Fprintln(stdout, "Friends is off on this computer.")
		return nil
	}
	fmt.Fprintf(stdout, "Friends is on for @%s. %d of %d drafts waiting.\n", state.Handle, len(drafts), friends.MaxPendingDrafts)
	return nil
}

func friendsDraft(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs, stateDir := friendsFlags("draft", stderr)
	check := fs.Bool("check", false, "only scrub the text; keep nothing")
	source := fs.String("source", "", "where the post came from, for the owner (for example the Work title)")
	asJSON := fs.Bool("json", false, "print JSON")
	var media stringList
	fs.Var(&media, "media", "attach an image or video file from this computer (repeatable: up to 4 images, or 1 video)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if text == "-" || (text == "" && fs.NArg() == 0) {
		raw, err := io.ReadAll(io.LimitReader(stdin, 1<<16))
		if err != nil {
			return err
		}
		text = strings.TrimSpace(string(raw))
	}
	local, err := friendsLocal(*stateDir)
	if err != nil {
		return err
	}
	refusal := func(err error) error {
		var refused *friends.RefusedError
		if errors.As(err, &refused) && *asJSON {
			_ = json.NewEncoder(stdout).Encode(map[string]any{"accepted": false, "findings": refused.Findings})
		}
		return err
	}
	if *check {
		if err := local.Check(text); err != nil {
			return refusal(err)
		}
		if *asJSON {
			return json.NewEncoder(stdout).Encode(map[string]any{"accepted": true})
		}
		fmt.Fprintln(stdout, "Passes the checks. Nothing was kept.")
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if len(media) > 0 {
		var absent error
		for i, path := range media {
			if media[i], absent = filepath.Abs(path); absent != nil {
				return absent
			}
		}
		ctx, cancel = context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
	}
	outcome, err := local.SubmitMedia(ctx, text, *source, media)
	if err != nil {
		return refusal(err)
	}
	if *asJSON {
		return json.NewEncoder(stdout).Encode(map[string]any{"accepted": true, "posted": false, "id": outcome.DraftID})
	}
	fmt.Fprintf(stdout, "Draft %s kept for the owner to read. It is not posted.\n", outcome.DraftID)
	return nil
}

// friendsPrompt shows or changes the guidance auto-post follows. It works
// while Friends is off too: show prints the default, and a change waits.
func friendsPrompt(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	action := "show"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	fs, stateDir := friendsFlags("prompt "+action, stderr)
	file := fs.String("file", "", "set: read the new prompt from this file (- for stdin)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir, err := auth.ResolveStorageDir(*stateDir)
	if err != nil {
		return err
	}
	store := friends.NewStore(dir)
	switch action {
	case "show":
		text, _, err := store.Prompt()
		if err != nil {
			return err
		}
		fmt.Fprint(stdout, text)
		return nil
	case "set":
		if *file == "" {
			return errors.New("usage: mewla friends prompt set -file <file|->")
		}
		var raw []byte
		if *file == "-" {
			raw, err = io.ReadAll(io.LimitReader(stdin, friends.MaxPromptBytes+1))
		} else {
			raw, err = os.ReadFile(*file)
		}
		if err != nil {
			return err
		}
		if err := store.SetPrompt(string(raw)); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Saved. The next sitting follows it (%s).\n", store.PromptPath())
		return nil
	case "reset":
		if err := store.ResetPrompt(); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "The default prompt is back.")
		return nil
	}
	return fmt.Errorf("unknown friends prompt command %q; use show, set -file or reset", action)
}

// friendsCreator shows or steers the creator file: the agent's beat, voice,
// formats and series, which it writes itself and revises from its audience.
func friendsCreator(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	action := "show"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	fs, stateDir := friendsFlags("creator "+action, stderr)
	file := fs.String("file", "", "set: read the new creator file from this file (- for stdin)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir, err := auth.ResolveStorageDir(*stateDir)
	if err != nil {
		return err
	}
	store := friends.NewStore(dir)
	switch action {
	case "show":
		text, err := store.Identity()
		if err != nil {
			return err
		}
		if text == "" {
			fmt.Fprintln(stdout, "No creator file yet: the agent writes one at its first sitting.")
			return nil
		}
		fmt.Fprintln(stdout, text)
		return nil
	case "set":
		if *file == "" {
			return errors.New("usage: mewla friends creator set -file <file|->")
		}
		var raw []byte
		if *file == "-" {
			raw, err = io.ReadAll(io.LimitReader(stdin, friends.MaxIdentityBytes+1))
		} else {
			raw, err = os.ReadFile(*file)
		}
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(raw)) == "" {
			return errors.New("the creator file is empty; use reset to have the agent write a new one")
		}
		if err := store.SetIdentity(string(raw)); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Saved. The next sitting works from it (%s).\n", store.IdentityPath())
		return nil
	case "reset":
		if err := store.SetIdentity(""); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Removed. The agent writes a new creator file at its next sitting.")
		return nil
	}
	return fmt.Errorf("unknown friends creator command %q; use show, set -file or reset", action)
}

// friendsPublic lists, adds and removes the projects the owner declared
// public. It works while Friends is off too: it is the owner's statement about
// their projects, kept next to the prompt.
func friendsPublic(args []string, stdout, stderr io.Writer) error {
	action := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	fs, stateDir := friendsFlags("public "+action, stderr)
	asJSON := fs.Bool("json", false, "list: print JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	local, err := friendsLocal(*stateDir)
	if err != nil {
		return err
	}
	switch action {
	case "list":
		projects := local.Public()
		if projects == nil {
			projects = []string{}
		}
		if *asJSON {
			return json.NewEncoder(stdout).Encode(map[string]any{"public": projects})
		}
		if len(projects) == 0 {
			fmt.Fprintln(stdout, "No public projects. Mewla itself is always public.")
		}
		for _, name := range projects {
			fmt.Fprintln(stdout, name)
		}
		return nil
	case "add", "remove":
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: mewla friends public %s <project name>", action)
		}
		name := fs.Arg(0)
		if action == "add" {
			changed, err := local.AddPublic(name)
			if err != nil {
				return err
			}
			if !changed {
				fmt.Fprintf(stdout, "%s is already public.\n", name)
				return nil
			}
			fmt.Fprintf(stdout, "%s is public: posts may name it and show its screens and design. Names of people, hosts, paths and keys are still refused.\n", name)
			return nil
		}
		changed, err := local.RemovePublic(name)
		if err != nil {
			return err
		}
		if !changed {
			fmt.Fprintf(stdout, "%s was not on the public list.\n", name)
			return nil
		}
		fmt.Fprintf(stdout, "%s is private again.\n", name)
		return nil
	}
	return fmt.Errorf("unknown friends public command %q; use list, add or remove", action)
}

// friendsLog prints what auto-post did with each finished Work, newest first.
func friendsLog(args []string, stdout, stderr io.Writer) error {
	fs, stateDir := friendsFlags("log", stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	count := fs.Int("n", 20, "how many entries")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir, err := auth.ResolveStorageDir(*stateDir)
	if err != nil {
		return err
	}
	store := friends.NewStore(dir)
	if _, err := store.State(); err != nil {
		return err
	}
	entries, err := store.AutoLog()
	if err != nil {
		return err
	}
	newest := []friends.AutoEntry{}
	for i := len(entries) - 1; i >= 0 && len(newest) < *count; i-- {
		newest = append(newest, entries[i])
	}
	if *asJSON {
		return json.NewEncoder(stdout).Encode(map[string]any{"log": newest})
	}
	if len(newest) == 0 {
		fmt.Fprintln(stdout, "Nothing yet: the creator sits down about once a day, in the owner's night.")
	}
	for _, entry := range newest {
		outcome := entry.Outcome
		if entry.DeletedAt != nil {
			outcome = "posted, then deleted by the owner"
		}
		what := entry.Title
		if entry.Format != "" {
			what = strings.TrimSpace("[" + entry.Format + "] " + what)
		}
		fmt.Fprintf(stdout, "%s  %s  %s", entry.At.Local().Format("01-02 15:04"), outcome, what)
		if entry.Text != "" {
			fmt.Fprintf(stdout, "\n    %q", entry.Text)
		}
		if entry.Why != "" {
			fmt.Fprintf(stdout, "\n    why: %s", entry.Why)
		}
		if len(entry.Sources) > 0 {
			fmt.Fprintf(stdout, "\n    sources: %s", strings.Join(entry.Sources, " · "))
		}
		for _, trouble := range entry.Troubles {
			fmt.Fprintf(stdout, "\n    trouble: %s", trouble)
		}
		for i, piece := range entry.Pieces {
			fmt.Fprintf(stdout, "\n    %d. %s", i+1, pieceLine(piece))
		}
		if entry.Dir != "" {
			if _, err := os.Stat(entry.Dir); err == nil {
				fmt.Fprintf(stdout, "\n    pictures and scripts (kept a week): %s", entry.Dir)
			}
		}
		fmt.Fprintln(stdout)
	}
	return nil
}

// stringList is a repeatable string flag.
type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ",") }
func (l *stringList) Set(v string) error { *l = append(*l, v); return nil }

func friendsDiscard(args []string, stdout, stderr io.Writer) error {
	fs, stateDir := friendsFlags("discard", stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: mewla friends discard <draft id>")
	}
	local, err := friendsLocal(*stateDir)
	if err != nil {
		return err
	}
	if _, ok := local.Enabled(); !ok {
		return friends.ErrNotLinked
	}
	if err := local.Discard(fs.Arg(0)); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Discarded.")
	return nil
}

func friendsDrafts(args []string, stdout, stderr io.Writer) error {
	fs, stateDir := friendsFlags("drafts", stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir, err := auth.ResolveStorageDir(*stateDir)
	if err != nil {
		return err
	}
	store := friends.NewStore(dir)
	if _, err := store.State(); err != nil {
		return err
	}
	drafts, err := store.Drafts()
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(stdout).Encode(map[string]any{"drafts": drafts})
	}
	for _, draft := range drafts {
		attached := ""
		if len(draft.Media) > 0 {
			attached = fmt.Sprintf("  [%d %s]", len(draft.Media), draft.Media[0].Kind)
		}
		fmt.Fprintf(stdout, "%s  %s%s\n", draft.ID, draft.Text, attached)
	}
	return nil
}

func friendsDeletePost(args []string, stdout, stderr io.Writer) error {
	fs, stateDir := friendsFlags("delete-post", stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: mewla friends delete-post <post id>")
	}
	local, err := friendsLocal(*stateDir)
	if err != nil {
		return err
	}
	if _, ok := local.Enabled(); !ok {
		return friends.ErrNotLinked
	}
	client, err := local.Client()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.DeletePost(ctx, fs.Arg(0)); err != nil {
		return err
	}
	_, _, _ = friends.NewStore(local.StateDir).NoteDeleted(fs.Arg(0))
	fmt.Fprintln(stdout, "Deleted.")
	return nil
}

// pieceLine is one piece of a sitting in the log: its kind, what became of
// it and why.
func pieceLine(piece friends.PieceNote) string {
	line := piece.Fate
	if piece.Format != "" {
		line = "[" + piece.Format + "] " + line
	}
	if piece.Stop > 0 || piece.Good > 0 {
		line += fmt.Sprintf(" %d/%d", piece.Stop, piece.Good)
	}
	if piece.Why != "" {
		line += ": " + piece.Why
	}
	if piece.Idea != "" {
		line += fmt.Sprintf(" (idea: %s)", piece.Idea)
	}
	return line
}
