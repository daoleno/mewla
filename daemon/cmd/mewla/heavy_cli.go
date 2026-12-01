package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/control"
)

// The heavy lock lets one heavy job at a time run on this computer: a VM, an
// emulator, a Gradle or release build. It is the lock the scripts and briefs
// already take (flock on ~/.mewla/t/0g-heavy.lock, watched by Brain's
// heavy-lock Trigger); mewla heavy takes the same lock, and while another job
// holds it, says who: the Worker, the computer whose Brain started it, and
// since when. A Worker another computer started here takes it like any other.

const heavyUsage = `Usage: mewla heavy <run|status> [flags]

  run [-wait 60m] [-lock PATH] -- <command> [args...]
          Run a heavy job (a VM, an emulator, a Gradle or release build) once
          no other heavy job runs here; while one does, say who runs it and
          since when, and wait up to -wait (0: do not wait)
  status [-lock PATH]
          Who holds the heavy lock now, and since when
`

// heavyBusyExit is run's exit code when it gave up waiting (EX_TEMPFAIL).
const heavyBusyExit = 75

func defaultHeavyLock() string {
	if path := strings.TrimSpace(os.Getenv("MEWLA_HEAVY_LOCK")); path != "" {
		return path
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".mewla", "t", "0g-heavy.lock")
}

func runHeavyCommand(args []string, stderr io.Writer) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Fprint(stderr, heavyUsage)
		return flag.ErrHelp
	}
	fs := flag.NewFlagSet("mewla heavy "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	lockPath := fs.String("lock", defaultHeavyLock(), "the lock file every heavy job here takes")
	wait := time.Duration(0)
	if args[0] == "run" {
		fs.DurationVar(&wait, "wait", 60*time.Minute, "how long to wait for the job before it (0: do not wait)")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	switch args[0] {
	case "status":
		lock, err := openHeavyLock(*lockPath)
		if err != nil {
			return err
		}
		defer lock.Close()
		if ok, err := lock.try(); err != nil {
			return err
		} else if ok {
			lock.unlock()
			fmt.Println("free")
			return nil
		}
		fmt.Println(describeHeavyHolder(*lockPath))
		return nil
	case "run":
		argv := fs.Args()
		if len(argv) == 0 {
			return errors.New("usage: mewla heavy run [-wait 60m] -- <command> [args...]")
		}
		lock, err := openHeavyLock(*lockPath)
		if err != nil {
			return err
		}
		defer lock.Close()
		ok, err := lock.try()
		if err != nil {
			return err
		}
		if !ok {
			holder := describeHeavyHolder(*lockPath)
			if wait <= 0 {
				fmt.Fprintf(stderr, "Another heavy job runs here: %s. Try again once it is done.\n", holder)
				os.Exit(heavyBusyExit)
			}
			fmt.Fprintf(stderr, "Another heavy job runs here: %s. Waiting up to %s.\n", holder, wait)
			deadline := time.Now().Add(wait)
			for !ok {
				if time.Now().After(deadline) {
					fmt.Fprintf(stderr, "Gave up after %s: %s.\n", wait, describeHeavyHolder(*lockPath))
					os.Exit(heavyBusyExit)
				}
				time.Sleep(2 * time.Second)
				if ok, err = lock.try(); err != nil {
					return err
				}
			}
		}
		defer lock.unlock()
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		err = cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			lock.unlock()
			os.Exit(exit.ExitCode())
		}
		return err
	}
	return fmt.Errorf("unknown heavy command %q; see mewla heavy --help", args[0])
}

// describeHeavyHolder names the job that holds the lock: its process, the
// Worker it runs for (asked of this daemon, as mewla gc why does), the
// computer whose Brain started that Worker, and since when.
func describeHeavyHolder(lockPath string) string {
	pid, since, ok := heavyLockHolder(lockPath)
	if !ok {
		return "a process this computer cannot name holds " + lockPath
	}
	command := processCommand(pid)
	who := fmt.Sprintf("pid %d", pid)
	if command != "" {
		who += " (" + command + ")"
	}
	if worker := heavyHolderWorker(pid); worker != "" {
		who = worker + ", " + who
	}
	if !since.IsZero() {
		who += ", since " + since.Local().Format("15:04")
	}
	return who
}

// heavyHolderWorker is "Worker NAME" or "Worker NAME, for mac's Brain".
func heavyHolderWorker(pid int) string {
	resp, err := callControl(cliConfig{stateDir: resolveCLIStateDir("")}, control.Request{Type: "gc_why", ProcessID: pid})
	if err != nil || !resp.OK || resp.Why == nil {
		return ""
	}
	for _, link := range resp.Why.Chain {
		if link.Kind != "session" {
			continue
		}
		name := link.Name
		if name == "" {
			name = link.ID
		}
		if link.ID != "" {
			if status, err := callControl(cliConfig{stateDir: resolveCLIStateDir("")}, control.Request{Type: "worker_status", WorkerID: link.ID}); err == nil && status.OK && status.Worker != nil && status.Worker.LentTo != "" {
				return "Worker " + name + ", for " + status.Worker.LentTo + "'s Brain"
			}
		}
		if resp.Why.Brain {
			return "Brain (" + name + ")"
		}
		return "Worker " + name
	}
	return ""
}

func processCommand(pid int) string {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return ""
	}
	return clipCommand(strings.TrimSpace(strings.ReplaceAll(string(raw), "\x00", " ")))
}

func clipCommand(command string) string {
	if len(command) > 80 {
		return command[:77] + "..."
	}
	return command
}
