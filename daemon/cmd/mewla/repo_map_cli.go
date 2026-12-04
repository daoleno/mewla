package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/repomap"
	"github.com/daoleno/mewla/daemon/shellquote"
)

const repoMapUsage = `Usage: mewla repo-map <command>

Map a repository into one page: what it is, its architecture, key flows,
where change happens and where to start. The repo-map Skill drives this.

Commands:
  scan <folder|URL> [--out DIR] [--force]
        observe the repository (files, code lines, modules, imports, git
        history) into its map folder: facts.json and digest.md. A URL is
        cloned into the map folder. Prints the map folder.
  render <map folder>
        check map.json against the code and write index.html
  dir <folder|URL>
        print the map folder of a repository

Map folders live in <state dir>/repo-maps unless --out names one. A map never
writes into the repository it maps.
`

func runRepoMapCommand(args []string, stderr io.Writer) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Fprint(stderr, repoMapUsage)
		return flag.ErrHelp
	}
	switch args[0] {
	case "scan":
		return runRepoMapScan(args[1:], os.Stdout, stderr)
	case "render":
		return runRepoMapRender(args[1:], os.Stdout, stderr)
	case "dir":
		return runRepoMapDir(args[1:], os.Stdout, stderr)
	default:
		fmt.Fprint(stderr, repoMapUsage)
		return fmt.Errorf("unknown repo-map command %q", args[0])
	}
}

// repoMapsRoot is where map folders live: beside this Mewla's other state.
func repoMapsRoot(stateDir string) (string, error) {
	if stateDir == "" {
		// A Worker's Mewla: maps live beside that daemon's state.
		stateDir = os.Getenv("MEWLA_STATE_DIR")
	}
	resolved, err := auth.ResolveStorageDir(stateDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, "repo-maps"), nil
}

func repoMapFlags(name string, stderr io.Writer) (*flag.FlagSet, *string, *string) {
	fs := flag.NewFlagSet("mewla repo-map "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "map folder (default: <state dir>/repo-maps/<repo>)")
	stateDir := fs.String("state-dir", "", "Mewla state directory")
	return fs, out, stateDir
}

// flagsFirst moves flags ahead of the one positional argument, so both
// "scan PATH --out DIR" and "scan --out DIR PATH" parse.
func repoMapFlagsFirst(args []string) []string {
	var flags, rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			if !strings.Contains(arg, "=") && arg != "--force" && arg != "-force" && i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		rest = append(rest, arg)
	}
	return append(flags, rest...)
}

func resolveRepoMapTarget(fs *flag.FlagSet, out, stateDir string) (repomap.Target, error) {
	if fs.NArg() != 1 {
		return repomap.Target{}, fmt.Errorf("usage: %s <folder|URL> [--out DIR]", fs.Name())
	}
	root, err := repoMapsRoot(stateDir)
	if err != nil {
		return repomap.Target{}, err
	}
	return repomap.Resolve(fs.Arg(0), root, out)
}

func runRepoMapDir(args []string, stdout, stderr io.Writer) error {
	fs, out, stateDir := repoMapFlags("dir", stderr)
	if err := fs.Parse(repoMapFlagsFirst(args)); err != nil {
		return err
	}
	target, err := resolveRepoMapTarget(fs, *out, *stateDir)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, target.Dir)
	return nil
}

func runRepoMapScan(args []string, stdout, stderr io.Writer) error {
	fs, out, stateDir := repoMapFlags("scan", stderr)
	force := fs.Bool("force", false, "scan again even when the commit is the one already mapped")
	if err := fs.Parse(repoMapFlagsFirst(args)); err != nil {
		return err
	}
	target, err := resolveRepoMapTarget(fs, *out, *stateDir)
	if err != nil {
		return err
	}
	repomap.LowerPriority()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	result, err := repomap.Run(ctx, target, *force)
	if err != nil {
		return err
	}
	f := result.Facts
	fmt.Fprintf(stdout, "Map folder: %s\n", target.Dir)
	fmt.Fprintf(stdout, "Repository: %s", f.Repo.Root)
	if f.Repo.Commit != "" {
		fmt.Fprintf(stdout, " @ %.9s", f.Repo.Commit)
	}
	fmt.Fprintf(stdout, "\nFacts: %d source files, %d code lines, %d modules, %d import arrows (%.1fs)\n",
		f.Totals.Files, f.Totals.Code, len(f.Modules), len(f.Edges), result.Took.Seconds())
	hasJudgment := fileExists(filepath.Join(target.Dir, repomap.JudgmentFile))
	switch {
	case result.Unchanged:
		fmt.Fprintln(stdout, "Unchanged since the last map: same commit.")
	case f.Changes != nil && f.Changes.Full:
		fmt.Fprintln(stdout, "Changed since the last map, and the two cannot be compared: review all of map.json.")
	case f.Changes != nil:
		fmt.Fprintf(stdout, "Changed since the last map: %d files in %d modules", len(f.Changes.Files), len(f.Changes.Modules))
		if n := len(f.Changes.NewModules) + len(f.Changes.GoneModules); n > 0 {
			fmt.Fprintf(stdout, "; the module cut moved (%d new, %d gone)", len(f.Changes.NewModules), len(f.Changes.GoneModules))
		}
		fmt.Fprintln(stdout, " (listed in digest.md).")
	}
	fmt.Fprintf(stdout, "Read: %s\n", filepath.Join(target.Dir, repomap.DigestFile))
	if hasJudgment {
		fmt.Fprintf(stdout, "Update: %s (only the parts digest.md lists), then run mewla repo-map render %s\n", filepath.Join(target.Dir, repomap.JudgmentFile), shellquote.Word(target.Dir))
	} else {
		fmt.Fprintf(stdout, "Write: %s, then run mewla repo-map render %s\n", filepath.Join(target.Dir, repomap.JudgmentFile), shellquote.Word(target.Dir))
	}
	return nil
}

func runRepoMapRender(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla repo-map render", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: mewla repo-map render <map folder>")
	}
	dir, err := filepath.Abs(fs.Arg(0))
	if err != nil {
		return err
	}
	result, err := repomap.Render(dir, time.Now())
	if err != nil {
		return err
	}
	c := result.Checks
	fmt.Fprintf(stdout, "Page: %s\n", result.Page)
	fmt.Fprintf(stdout, "Citations: %d exact, %d corrected, %d without a symbol, %d broken\n", c["ok"], c["moved"], c["unchecked"], c["broken"])
	if len(result.Problems) > 0 {
		fmt.Fprintln(stdout, "To fix in map.json:")
		for _, p := range result.Problems {
			mark := "warn"
			if p.Fatal {
				mark = "FIX "
			}
			fmt.Fprintf(stdout, "  %s %s: %s\n", mark, p.Where, p.Message)
		}
	}
	if n := result.Fatal(); n > 0 {
		return fmt.Errorf("%d problems make claims on the page wrong; fix them in map.json and render again", n)
	}
	return nil
}
