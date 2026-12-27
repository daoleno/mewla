package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/remote"
)

const computersUsage = `Usage: mewla computers <list|read|ls|run|login|prefer|rules|allow|invite|add|remove> [flags]

Your other Mewla computers are this Brain's hands: start Workers there with
mewla worker spawn -computer <computer>, read their files and run commands
there. Their Work stays here.

  list [-all]                  Computers this one can reach, online or not, with
                               their executors, sign-ins and rules (-all: also
                               identities a computer has replaced)
  invite                       A one-time invite for another computer (15 minutes)
  add <invite> [-name NAME]    Pair with the computer that made the invite
  remove <computer>            Stop working with a computer
  allow <computer> [-no]       The yes on this computer: that computer
                               may use this one (start Workers, read files, run
                               commands here, as you); -no takes it back. It
                               gives this computer nothing there: that is its
                               own yes, said on that computer
  read <computer>:<path>       Print a file on that computer (-o FILE saves it)
  ls <computer>:<path>         List a folder on that computer, or describe a file
  run <computer> [-dir D] [-timeout 2m] -- <command> [args...]
                               Run a command there and print what it printed;
                               what is piped in is its input (a token with no
                               argument: ... | mewla computers run X -- gh auth
                               login --with-token). It ends with its timeout:
                               start longer work as a Worker there
  login <computer> [-name W]   Sign that computer in to this computer's Mewla
                               account and turn its remote access on, with no
                               browser: this computer approves it with its own
                               sign-in. Only a paired computer that allows this
                               one; your phone is told (-name: the word for its
                               address)
  prefer <computer> <address> | -clear
                               Dial that computer at this address first (one it
                               has: mewla computers list -json shows them), the
                               others only when it fails; -clear goes back to
                               the address whose link held best
  rules [<computer>]           Show a computer's own rules (this one when none
                               is named); every Worker started there gets them
  rules -set TEXT | -file F | -clear
                               Write this computer's rules, from a terminal, a
                               Session or the app (never another computer); the
                               app shows which Session wrote them

With your phone paired to both, the app asks you once whether one may use
the other ("Let Desk use Studio?"); nothing crosses before that yes, and the
other way round is a yes of its own.
`

func runComputersCommand(args []string, stderr io.Writer) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Fprint(stderr, computersUsage)
		return flag.ErrHelp
	}
	action := args[0]
	rest := args[1:]
	req := computers.Request{Action: action}
	// The computer (or invite) comes first so flags can follow it.
	if (action == "add" || action == "remove" || action == "allow" || action == "read" || action == "ls" || action == "run" || action == "login" || action == "prefer" || action == "rules") && len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		if action == "add" {
			req.Invite = rest[0]
		} else if action == "read" || action == "ls" {
			req.Path = rest[0]
		} else {
			req.Computer = rest[0]
		}
		rest = rest[1:]
	}
	fs := flag.NewFlagSet("mewla computers "+action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var stateDir string
	var outputJSON bool
	var outputFile string
	var runTimeout time.Duration
	var rulesText, rulesFile string
	var rulesClear bool
	fs.StringVar(&stateDir, "state-dir", "", "state directory (default: ~/.mewla)")
	fs.BoolVar(&outputJSON, "json", false, "print JSON")
	switch action {
	case "list":
		fs.BoolVar(&req.All, "all", false, "also list identities a computer has replaced")
	case "invite", "remove":
	case "allow":
		fs.BoolVar(&req.Deny, "no", false, "take the yes back")
	case "rules":
		fs.StringVar(&rulesText, "set", "", "replace the rules with this text")
		fs.StringVar(&rulesFile, "file", "", "replace the rules with this file's text")
		fs.BoolVar(&rulesClear, "clear", false, "remove the rules")
	case "add":
		fs.StringVar(&req.Name, "name", "", "name for the computer")
		fs.Func("url", "an address of the other computer to try first (repeatable)", func(value string) error {
			req.URLs = append(req.URLs, value)
			return nil
		})
	case "read", "ls":
		fs.StringVar(&outputFile, "o", "", "save the file here instead of printing it")
	case "login":
		fs.StringVar(&req.Name, "name", "", "word for its address (default: random words)")
	case "prefer":
		fs.BoolVar(&req.Deny, "clear", false, "go back to choosing by how the link holds")
	case "run":
		fs.StringVar(&req.Dir, "dir", "", "folder to run in on that computer (default: home)")
		fs.DurationVar(&runTimeout, "timeout", 2*time.Minute, "stop the command after this long (at most 30m)")
	default:
		return fmt.Errorf("unknown computers command %q; see mewla computers --help", action)
	}
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if action == "run" {
		req.Argv = fs.Args()
		req.TimeoutSeconds = int(runTimeout / time.Second)
		if req.Computer == "" || len(req.Argv) == 0 {
			return errors.New("usage: mewla computers run <computer> [-dir D] [-timeout 2m] -- <command> [args...] (flags go after the computer)")
		}
		stdin, err := pipedInput(os.Stdin, computers.MaxRunStdin)
		if err != nil {
			return err
		}
		req.Stdin = stdin
	} else if action == "prefer" {
		if req.Computer == "" || (fs.NArg() != 1) == !req.Deny {
			return errors.New("usage: mewla computers prefer <computer> <address> | mewla computers prefer <computer> -clear")
		}
		req.URLs = fs.Args()
	} else if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if action == "rules" {
		set := 0
		for _, given := range []bool{rulesText != "", rulesFile != "", rulesClear} {
			if given {
				set++
			}
		}
		if set > 1 {
			return errors.New("give one of -set, -file or -clear")
		}
		switch {
		case rulesFile != "":
			raw, err := os.ReadFile(rulesFile)
			if err != nil {
				return err
			}
			text := string(raw)
			req.Rules = &text
		case rulesText != "":
			req.Rules = &rulesText
		case rulesClear:
			empty := ""
			req.Rules = &empty
		}
	}
	cfg := cliConfig{stateDir: resolveCLIStateDir(stateDir)}
	resp, err := callControlWithin(cfg, control.Request{Type: "computers", ComputersRequest: &req}, computersControlTimeout(action, runTimeout))
	if err != nil {
		return err
	}
	if action == "run" && resp.OK && resp.Computers != nil && resp.Computers.Run != nil && !outputJSON {
		out := resp.Computers.Run
		os.Stdout.Write(out.Stdout)
		os.Stderr.Write(out.Stderr)
		if out.Truncated {
			fmt.Fprintln(stderr, "(output cut short)")
		}
		if out.TimedOut {
			return fmt.Errorf("stopped on %s after %s", req.Computer, out.Ran.Round(time.Second))
		}
		if out.ExitCode != 0 {
			// The command's own exit code, as ssh would give it.
			os.Exit(out.ExitCode)
		}
		return nil
	}
	if (action == "read" || action == "ls") && resp.OK && resp.Computers != nil && !outputJSON {
		return writeComputerFile(os.Stdout, stderr, *resp.Computers, outputFile)
	}
	if outputJSON || !resp.OK || resp.Computers == nil {
		return writeControlResponse(os.Stdout, resp, outputJSON)
	}
	if action == "list" {
		own, _ := remote.LoadStatus(resolveCLIStateDir(stateDir))
		printComputersList(os.Stdout, *resp.Computers, own)
		return nil
	}
	printComputersResult(os.Stdout, action, *resp.Computers)
	return nil
}

// pipedInput is what was piped or redirected into the command, nil for a
// terminal or /dev/null: a terminal would wait for typing that never comes.
func pipedInput(in *os.File, limit int) ([]byte, error) {
	info, err := in.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 && !info.Mode().IsRegular() {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(in, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("input is over %d KiB: copy a file with a Worker's context (-context) instead", limit>>10)
	}
	return data, nil
}

// printComputersList is the list after what this computer knows of its own
// side: own is its remote access connection. A computer reached only through
// Mewla Relay looks the same from here when it is off and when this computer
// has lost the relay.
func printComputersList(w io.Writer, result computers.Result, own remote.Status) {
	outOfReach := slices.ContainsFunc(result.Computers, func(peer computers.PeerView) bool {
		return !peer.Online && peer.ReplacedBy == ""
	})
	lost := own.LastFailureAt
	if own.Phase != "" && own.Phase != "connected" && outOfReach && lost != nil &&
		(own.ConnectedAt == nil || own.ConnectedAt.Before(*lost)) {
		fmt.Fprintf(w, "This computer has not reached Mewla Relay since %s: a computer below that is out of reach may be running.\n", lost.Local().Format("Jan 2 15:04"))
	}
	printComputersResult(w, "list", result)
}

func printComputersResult(w io.Writer, action string, result computers.Result) {
	switch action {
	case "list":
		if len(result.Computers) == 0 {
			fmt.Fprintln(w, "No other computers yet. Pair your phone with another computer and the app asks whether one may use the other.")
		}
		for _, peer := range result.Computers {
			// Not "offline": a dial that fails does not say which side is out.
			state := "offline or out of reach from here"
			if peer.Online {
				state = "online"
			} else if peer.NotAnswering {
				state = "connected, but not answering"
			} else if peer.Drops >= 2 {
				state = "reconnecting"
			} else if peer.LastSeen != nil {
				state += ", last seen " + peer.LastSeen.Local().Format("Jan 2 15:04")
			}
			if peer.Online && peer.Direct != "" {
				state += ", directly on the local network"
			}
			if peer.Drops >= 2 {
				state += fmt.Sprintf(", link unstable: dropped %d times in 10 min", peer.Drops)
			}
			line := fmt.Sprintf("%s\t%s", peer.Name, state)
			if peer.Caps != nil {
				line += "\t" + peer.Caps.OS
				if len(peer.Caps.Agents) > 0 {
					line += "\tagents: " + strings.Join(peer.Caps.Agents, ", ")
				}
				if peer.Caps.BrowserUse {
					line += "\tagents can use its Chrome"
				}
				if peer.Caps.ComputerUse {
					line += "\tagents can use its screen"
				}
				if peer.Caps.PhoneUse {
					line += "\tagents can use its owner's phone"
				}
			}
			if peer.LastError != "" && !peer.Online {
				reason := peer.LastError
				if reason == io.EOF.Error() {
					reason = "the connection was closed without an answer (EOF)"
				}
				line += "\t" + reason
			}
			if peer.ReplacedBy != "" {
				line += "\treplaced by " + peer.ReplacedBy
			}
			if peer.ReplacedBy == "" && peer.AllowedThere != nil && !*peer.AllowedThere {
				line += "\tthis computer may not use it (the person's yes, on the app's page of " + peer.Name + ")"
			}
			if peer.ReplacedBy == "" && peer.Allowed {
				line += "\tmay use this computer"
			}
			fmt.Fprintln(w, line)
			if peer.Caps != nil {
				if executors := executorLine(peer.Caps.Executors); executors != "" {
					fmt.Fprintln(w, "\texecutors: "+executors)
				}
				if peer.Caps.Rules != "" {
					fmt.Fprintln(w, "\trules: "+indentRules(peer.Caps.Rules))
				}
			}
		}
		if result.Rules != nil && *result.Rules != "" {
			fmt.Fprintln(w, "This computer's rules: "+indentRules(*result.Rules))
		}
	case "prefer":
		if result.Computer != nil {
			if result.Computer.URL == "" {
				fmt.Fprintf(w, "%s: reconnecting at the chosen address\n", result.Computer.Name)
			} else {
				fmt.Fprintf(w, "%s: dialed at %s\n", result.Computer.Name, result.Computer.URL)
			}
		}
	case "login":
		if in := result.SignIn; in != nil {
			switch {
			case in.Already:
				fmt.Fprintf(w, "%s was already signed in to %s with remote access on: %s\n", in.Computer, in.Account, in.Address)
			case in.Finished:
				fmt.Fprintf(w, "%s is signed in to %s with remote access on: %s\n", in.Computer, in.Account, in.Address)
			default:
				fmt.Fprintf(w, "Approved %s's sign-in to %s (%s); it finishes by itself once it hears the service.\n", in.Computer, in.Account, in.Address)
			}
		}
	case "rules":
		if result.Rules == nil || *result.Rules == "" {
			fmt.Fprintln(w, "No rules.")
		} else {
			fmt.Fprintln(w, *result.Rules)
		}
	case "invite":
		fmt.Fprintln(w, result.Invite)
		if result.ExpiresAt != nil {
			fmt.Fprintf(os.Stderr, "On the other computer: mewla computers add <invite>. Expires %s.\n", result.ExpiresAt.Local().Format(time.Kitchen))
		}
	case "add", "remove", "allow":
		if result.Computer != nil {
			verb := "Added"
			if action == "remove" {
				verb = "Removed"
			} else if action == "allow" {
				verb = "May now use this computer:"
				if !result.Computer.Allowed {
					verb = "May no longer use this computer:"
				}
			}
			fmt.Fprintf(w, "%s %s\n", verb, result.Computer.Name)
		}
	default:
		_ = json.NewEncoder(w).Encode(result)
	}
}

// writeComputerFile prints what read or ls answered.
func writeComputerFile(stdout, stderr io.Writer, result computers.Result, outputFile string) error {
	if result.File != nil && result.File.Dir {
		for _, entry := range result.File.Entries {
			fmt.Fprintln(stdout, entry)
		}
		return nil
	}
	if result.Data == nil && result.File != nil {
		fmt.Fprintf(stdout, "%s\t%d bytes\t%s\t%s\n", result.File.Path, result.File.Size, result.File.Mode, result.File.ModTime.Local().Format(time.RFC3339))
		return nil
	}
	if outputFile != "" {
		if err := os.WriteFile(outputFile, result.Data, 0o600); err != nil {
			return err
		}
	} else if _, err := stdout.Write(result.Data); err != nil {
		return err
	}
	if result.Truncated && result.File != nil {
		fmt.Fprintf(stderr, "only the first %d of %d bytes\n", len(result.Data), result.File.Size)
	}
	return nil
}

// executorLine is "claude, codex (sign-in work), grok (not installed)".
func executorLine(executors []computers.ExecutorCap) string {
	parts := make([]string, 0, len(executors))
	for _, executor := range executors {
		part := executor.ID
		var notes []string
		if executor.SignIn != "" {
			notes = append(notes, "sign-in "+executor.SignIn)
		}
		if executor.Missing {
			notes = append(notes, "not installed")
		}
		if len(notes) > 0 {
			part += " (" + strings.Join(notes, ", ") + ")"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

func indentRules(rules string) string {
	return strings.ReplaceAll(strings.TrimSpace(rules), "\n", "\n\t       ")
}

// computersControlTimeout is how long a computers command waits for the
// daemon: a run waits as long as the command may run there, plus the way.
func computersControlTimeout(action string, run time.Duration) time.Duration {
	if action == "run" && run > 0 {
		return run + remoteControlMargin
	}
	if action == "login" {
		// Asking a computer whose link drops, approving, then hearing it finish.
		return 5 * time.Minute
	}
	return 30 * time.Second
}
