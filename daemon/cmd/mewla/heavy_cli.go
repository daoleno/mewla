package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/daoleno/mewla/daemon/control"
)

// Heavy jobs (a VM, an emulator, a Gradle or release build, a full
// multi-service gate) are admitted by what the machine has left: several run at
// once, and a job waits only while memory or CPU/IO pressure leave no room for
// it (heavy_pool.go has the numbers). Unit tests, typecheck and lint never take
// it. -lock PATH keeps a true mutex for one device a job needs alone (a shared
// emulator lane): jobs that name the same path run one at a time, as before, and
// do not enter the pool. MEWLA_HEAVY_LOCK sets -lock's default.

const heavyUsage = `Usage: mewla heavy <run|status> [flags]

Heavy is for VMs, emulators, Gradle/Xcode/release builds and full
multi-service gates. Unit tests, typecheck and lint never take it.

  run [-wait 60m] [-mem 6] -- <command> [args...]
          Run a heavy job. Several run at once; a job starts when the machine
          has room: memory available (the job's -mem GiB plus a 2 GiB
          reserve; the phone lane's 8) and CPU/IO pressure under the daemon's
          elevated lines. A waiting job says why and who uses the room, then
          waits up to -wait (0: do not wait). A start leaves 20 s before the
          next one, so a job's footprint shows first.
  run -lock PATH [-wait 60m] -- <command> [args...]
          The same, but a mutex on PATH: one job at a time per device (a
          shared emulator lane), no admission by resources.
  status [-lock PATH]
          Every running job (who, since when, its CPU and memory now), every
          waiting one and why it waits, and the room left. With -lock, who
          holds that mutex.
`

// heavyBusyExit is run's exit code when it gave up waiting (EX_TEMPFAIL).
const heavyBusyExit = 75

func runHeavyCommand(args []string, stderr io.Writer) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Fprint(stderr, heavyUsage)
		return flag.ErrHelp
	}
	fs := flag.NewFlagSet("mewla heavy "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	lockPath := fs.String("lock", strings.TrimSpace(os.Getenv("MEWLA_HEAVY_LOCK")), "a mutex file: one job at a time on this device, no admission by resources")
	wait := time.Duration(0)
	mem := heavyDefaultMemGiB
	if args[0] == "run" {
		fs.DurationVar(&wait, "wait", 60*time.Minute, "how long to wait for room (0: do not wait)")
		fs.Float64Var(&mem, "mem", heavyDefaultMemGiB, "GiB of memory the job is expected to use")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	pool := heavyPool{dir: defaultHeavyPoolDir()}
	switch args[0] {
	case "status":
		if *lockPath != "" {
			return heavyMutexStatus(*lockPath, os.Stdout)
		}
		return heavyStatus(pool, os.Stdout)
	case "run":
		argv := fs.Args()
		if len(argv) == 0 {
			return errors.New("usage: mewla heavy run [-wait 60m] [-mem 6] -- <command> [args...]")
		}
		var code int
		var err error
		if *lockPath != "" {
			code, err = heavyRunMutex(*lockPath, wait, argv, stderr)
		} else {
			code, err = heavyRunPool(pool, mem+heavyReserveGiB, wait, argv, stderr)
		}
		if code != 0 {
			os.Exit(code)
		}
		return err
	}
	return fmt.Errorf("unknown heavy command %q; see mewla heavy --help", args[0])
}

func heavyMutexStatus(lockPath string, out io.Writer) error {
	lock, err := openHeavyLock(lockPath)
	if err != nil {
		return err
	}
	defer lock.Close()
	if ok, err := lock.try(); err != nil {
		return err
	} else if ok {
		lock.unlock()
		fmt.Fprintln(out, "free")
		return nil
	}
	fmt.Fprintln(out, describeHeavyHolder(lockPath))
	return nil
}

// runChild runs argv with this process's streams, passing the signals this
// process gets on to it, and reports its exit code. The caller's pool entry
// is told the child's pid first.
func runChild(argv []string, started func(pid int)) (int, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	if started != nil {
		started(cmd.Process.Pid)
	}
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	go func() {
		for sig := range signals {
			_ = cmd.Process.Signal(sig)
		}
	}()
	err := cmd.Wait()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return 0, err
}

// heavyRunMutex is the old behaviour for -lock: one holder of PATH at a time.
func heavyRunMutex(lockPath string, wait time.Duration, argv []string, stderr io.Writer) (int, error) {
	lock, err := openHeavyLock(lockPath)
	if err != nil {
		return 0, err
	}
	defer lock.Close()
	ok, err := lock.try()
	if err != nil {
		return 0, err
	}
	if !ok {
		holder := describeHeavyHolder(lockPath)
		if wait <= 0 {
			fmt.Fprintf(stderr, "Another heavy job runs here: %s. Try again once it is done.\n", holder)
			return heavyBusyExit, nil
		}
		fmt.Fprintf(stderr, "Another heavy job runs here: %s. Waiting up to %s.\n", holder, wait)
		deadline := time.Now().Add(wait)
		for !ok {
			if time.Now().After(deadline) {
				fmt.Fprintf(stderr, "Gave up after %s: %s.\n", wait, describeHeavyHolder(lockPath))
				return heavyBusyExit, nil
			}
			time.Sleep(2 * time.Second)
			if ok, err = lock.try(); err != nil {
				return 0, err
			}
		}
	}
	defer lock.unlock()
	return runChild(argv, nil)
}

// heavyRunPool registers the job, waits for room, runs it, and leaves.
func heavyRunPool(pool heavyPool, needGiB float64, wait time.Duration, argv []string, stderr io.Writer) (int, error) {
	now := time.Now()
	job, err := pool.enqueue(heavyEntry{PID: os.Getpid(), State: "waiting", Command: clipCommand(strings.Join(argv, " ")), NeedGiB: needGiB, EnqueuedAt: now})
	if err != nil {
		return 0, err
	}
	defer job.leave()
	why, err := pool.admit(job, now)
	if err != nil {
		return 0, err
	}
	if why != "" {
		job.entry.Reason = why
		_ = job.save()
		room := strings.Join(heavyRoomLines(pool), "\n  ")
		if room != "" {
			room = "\nIn the room now:\n  " + room
		}
		if wait <= 0 {
			fmt.Fprintf(stderr, "No room for a heavy job here: %s.%s\nTry again once it clears.\n", why, room)
			return heavyBusyExit, nil
		}
		fmt.Fprintf(stderr, "Waiting up to %s for room: %s.%s\n", wait, why, room)
		deadline := now.Add(wait)
		for why != "" {
			if time.Now().After(deadline) {
				fmt.Fprintf(stderr, "Gave up after %s: %s.\n", wait, why)
				return heavyBusyExit, nil
			}
			time.Sleep(heavyPoll)
			if why, err = pool.admit(job, time.Now()); err != nil {
				return 0, err
			}
			if why != "" && why != job.entry.Reason {
				job.entry.Reason = why
				_ = job.save()
			}
		}
		fmt.Fprintf(stderr, "Room found after %s; starting.\n", time.Since(now).Round(time.Second))
	}
	return runChild(argv, func(pid int) {
		job.entry.ChildPID = pid
		_ = job.save()
	})
}

// heavyStatus lists every running and waiting job and the room left.
func heavyStatus(pool heavyPool, out io.Writer) error {
	var running, waiting []heavyJob
	for _, job := range pool.list() {
		if job.entry.State == "running" {
			running = append(running, job)
		} else {
			waiting = append(waiting, job)
		}
	}
	if len(running)+len(waiting) == 0 {
		fmt.Fprintln(out, "free: no heavy job runs or waits")
	} else {
		fmt.Fprintf(out, "%d running, %d waiting\n", len(running), len(waiting))
	}
	m := heavyProbe()
	var room []string
	if m.Known {
		room = append(room, fmt.Sprintf("memory %.1f of %.1f GiB available", gib(m.AvailBytes), gib(m.TotalBytes)))
	}
	if m.Load != "" {
		room = append(room, m.Load)
	}
	if len(room) > 0 {
		fmt.Fprintln(out, strings.Join(room, "; "))
	}
	if len(running) > 0 {
		roots := make([]int, 0, len(running))
		for _, job := range running {
			roots = append(roots, heavyRoot(job.entry))
		}
		usage := heavyTreeUsage(roots)
		fmt.Fprintln(out, "running:")
		for _, job := range running {
			fmt.Fprintf(out, "  %s, since %s (%s): %s\n", describeHeavyEntry(job.entry), job.entry.StartedAt.Local().Format("15:04"), time.Since(job.entry.StartedAt).Round(time.Second), describeHeavyUsage(usage[heavyRoot(job.entry)]))
		}
	}
	if len(waiting) > 0 {
		fmt.Fprintln(out, "waiting:")
		for _, job := range waiting {
			why := job.entry.Reason
			if why == "" {
				why = "just arrived"
			}
			fmt.Fprintf(out, "  %s, for %s: %s\n", describeHeavyEntry(job.entry), time.Since(job.entry.EnqueuedAt).Round(time.Second), why)
		}
	}
	if line := legacyHeavyHolder(); line != "" {
		fmt.Fprintln(out, line)
	}
	return nil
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
