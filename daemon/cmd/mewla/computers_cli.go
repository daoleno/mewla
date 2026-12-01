package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/control"
)

const computersUsage = `Usage: mewla computers <list|send|status|invite|add|remove> [flags]

Hand work to your other Mewla computers. Each computer's Brain does the work
with its own agents, files and logged-in apps; only messages cross.

  list                         Computers this one can reach, online or not
  send <computer> "<text>"     Send a message to that computer's Brain
       -kind request|reply|question|answer|cancel   (default request; reply with -reply-to)
       -reply-to <id>          The message this one answers
       -user-said "<words>"    The user's own words, quoted for the other Brain
  status [-id <id>]            Delivery of sent messages
  invite                       A one-time invite for another computer (15 minutes)
  add <invite> [-name NAME]    Pair with the computer that made the invite
  remove <computer>            Stop working with a computer
  read <computer>:<path>       Print a file on that computer (-o FILE saves it)
  ls <computer>:<path>         List a folder on that computer, or describe a file
  run <computer> [-dir D] [-timeout 2m] -- <command> [args...]
                               Run a command there and print what it printed

The app joins your computers by itself once your phone is paired with each one.
`

func runComputersCommand(args []string, stderr io.Writer) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Fprint(stderr, computersUsage)
		return flag.ErrHelp
	}
	action := args[0]
	rest := args[1:]
	req := computers.Request{Action: action}
	if action == "send" {
		req.SenderSession = strings.TrimSpace(os.Getenv("MEWLA_WORKER_ID"))
	}
	// The computer (or invite) comes first so flags can follow it.
	if (action == "send" || action == "add" || action == "remove" || action == "read" || action == "ls" || action == "run") && len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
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
	fs.StringVar(&stateDir, "state-dir", "", "state directory (default: ~/.mewla)")
	fs.BoolVar(&outputJSON, "json", false, "print JSON")
	switch action {
	case "list", "invite", "remove":
	case "send":
		fs.StringVar(&req.Kind, "kind", "", "request, reply, question, answer or cancel")
		fs.StringVar(&req.ReplyTo, "reply-to", "", "message id this answers")
		fs.StringVar(&req.UserSaid, "user-said", "", "the user's own words")
		fs.StringVar(&req.Text, "text", "", "message text")
	case "status":
		fs.StringVar(&req.ID, "id", "", "message id")
	case "add":
		fs.StringVar(&req.Name, "name", "", "name for the computer")
		fs.Func("url", "an address of the other computer to try first (repeatable)", func(value string) error {
			req.URLs = append(req.URLs, value)
			return nil
		})
	case "read", "ls":
		fs.StringVar(&outputFile, "o", "", "save the file here instead of printing it")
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
			return errors.New("usage: mewla computers run <computer> -- <command> [args...]")
		}
	} else if action == "send" && req.Text == "" {
		req.Text = strings.TrimSpace(strings.Join(fs.Args(), " "))
	} else if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if action == "send" && req.Text == "" {
		return errors.New("nothing to send; give the message text")
	}
	cfg := cliConfig{stateDir: resolveCLIStateDir(stateDir)}
	resp, err := callControl(cfg, control.Request{Type: "computers", ComputersRequest: &req})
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
	printComputersResult(os.Stdout, action, *resp.Computers)
	return nil
}

func printComputersResult(w io.Writer, action string, result computers.Result) {
	switch action {
	case "list":
		if len(result.Computers) == 0 {
			fmt.Fprintln(w, "No other computers yet. Pair your phone with another computer and the app joins them.")
		}
		for _, peer := range result.Computers {
			state := "offline"
			if peer.Online {
				state = "online"
			} else if peer.LastSeen != nil {
				state = "offline, last seen " + peer.LastSeen.Local().Format("Jan 2 15:04")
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
			if peer.Queued > 0 {
				line += fmt.Sprintf("\t%d waiting", peer.Queued)
			}
			if peer.LastError != "" && !peer.Online {
				line += "\t" + peer.LastError
			}
			fmt.Fprintln(w, line)
		}
	case "send":
		if result.Message != nil && result.Computer != nil {
			note := "sent"
			if !result.Computer.Online {
				note = "queued; " + result.Computer.Name + " is offline and gets it when it is back"
			}
			fmt.Fprintf(w, "%s\t%s\n", result.Message.ID, note)
		}
	case "status":
		messages := result.Messages
		if result.Message != nil {
			messages = append(messages, *result.Message)
		}
		for _, message := range messages {
			computer := message.Computer
			if message.Direction == computers.DirectionIn {
				computer = "from " + computer
			}
			line := fmt.Sprintf("%s\t%s\t%s\t%s", message.ID, computer, message.Kind, message.State)
			if message.Error != "" {
				line += "\t" + message.Error
			}
			fmt.Fprintln(w, line)
		}
	case "invite":
		fmt.Fprintln(w, result.Invite)
		if result.ExpiresAt != nil {
			fmt.Fprintf(os.Stderr, "On the other computer: mewla computers add <invite>. Expires %s.\n", result.ExpiresAt.Local().Format(time.Kitchen))
		}
	case "add", "remove":
		if result.Computer != nil {
			verb := "Added"
			if action == "remove" {
				verb = "Removed"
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
