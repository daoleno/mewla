//go:build ghosttyvt && cgo && linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/sessionhost"
)

// lentComputer is one isolated daemon with its own home, state and session
// host, all of them this test's.
type lentComputer struct {
	t      *testing.T
	home   string
	state  string
	env    []string
	binary string
	daemon *parityDaemon
	host   *sessionhost.Client
}

func startLentComputer(t *testing.T, root, name, binary string, env ...string) *lentComputer {
	t.Helper()
	c := &lentComputer{t: t, home: filepath.Join(root, name), binary: binary}
	c.state = filepath.Join(c.home, "s")
	for _, dir := range []string{c.state, filepath.Join(c.home, "run")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(c.home, "run"))
	socket, err := sessionhost.SocketPath(c.state)
	if err != nil {
		t.Fatal(err)
	}
	if err := sessionhost.EnsureSocketDir(socket); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	server := sessionhost.NewServer(sessionhost.ServerOptions{SocketPath: socket, HostVersion: "test"})
	go func() { _ = server.Run(ctx); close(done) }()
	t.Cleanup(func() { stop(); <-done })
	waitAgyOutage(t, 10*time.Second, name+"'s session host", func() bool {
		c.host, err = sessionhost.Dial(context.Background(), socket, "test")
		return err == nil
	})
	t.Cleanup(func() { _ = c.host.Close() })
	c.env = append(append(parityEnv(c.home), "PATH="+root+":/usr/local/sbin:/usr/local/bin:/usr/bin:/bin", "MEWLA_BRAIN_HOST_EXECUTOR=none"), env...)
	c.daemon = &parityDaemon{exited: make(chan struct{}), output: &parityOutput{}, port: parityFreePort(t)}
	c.daemon.cmd = exec.Command(binary, "-state-dir", c.state, "-addr", c.address(), "-loopback-only")
	c.daemon.cmd.Dir, c.daemon.cmd.Env = c.home, c.env
	c.daemon.cmd.Stdout, c.daemon.cmd.Stderr = c.daemon.output, c.daemon.output
	if err := c.daemon.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { c.daemon.exitErr = c.daemon.cmd.Wait(); close(c.daemon.exited) }()
	t.Cleanup(func() { parityStop(t, c.daemon) })
	if _, err := parityHealth(c.daemon, 30*time.Second); err != nil {
		t.Fatalf("%s: %v\n%s", name, err, c.daemon.output.String())
	}
	return c
}

func (c *lentComputer) address() string { return fmt.Sprintf("127.0.0.1:%d", c.daemon.port) }

func (c *lentComputer) try(env []string, args ...string) (map[string]json.RawMessage, string, error) {
	cmd := exec.Command(c.binary, append(args, "-state-dir", c.state, "--json")...)
	cmd.Dir, cmd.Env = c.home, append(append([]string{}, c.env...), env...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	var response map[string]json.RawMessage
	_ = json.Unmarshal(raw, &response)
	if err != nil {
		err = fmt.Errorf("%w: %s", err, stderr.String())
	}
	return response, string(raw), err
}

func (c *lentComputer) cli(args ...string) map[string]json.RawMessage {
	c.t.Helper()
	response, raw, err := c.try(nil, args...)
	if err != nil {
		c.t.Fatalf("mewla %s: %v\n%s\n%s", strings.Join(args, " "), err, raw, c.daemon.output.String())
	}
	return response
}

// computers runs a computers command and returns its result.
func (c *lentComputer) computers(args ...string) computers.Result {
	c.t.Helper()
	var result computers.Result
	if err := json.Unmarshal(c.cli(append([]string{"computers"}, args...)...)["computers"], &result); err != nil {
		c.t.Fatal(err)
	}
	return result
}

type lentWorkEvent struct {
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
	Details string `json:"details_json"`
}

func (c *lentComputer) events(workID string) []lentWorkEvent {
	c.t.Helper()
	var events []lentWorkEvent
	if err := json.Unmarshal(c.cli("brain", "work", "list", "-id", workID, "-full")["brain_work_events"], &events); err != nil {
		c.t.Fatal(err)
	}
	return events
}

type lentWorker struct {
	id, workID, session, dir string
	back                     time.Time
	relaunch                 struct {
		Conversation string    `json:"conversation"`
		Outcome      string    `json:"outcome"`
		FromTurnID   string    `json:"from_turn_id"`
		TurnID       string    `json:"turn_id"`
		EndedAt      time.Time `json:"ended_at"`
	}
}

// Agents of Workers that this computer runs for another one are all killed at
// once. Each is started again in its own conversation, one after another,
// with the environment it was first started with; the owner keeps the same
// Worker, can read it and send to it, and its cut-off turn is carried on.
// (12-25: nine were killed on a Mac and none came back.)
//
// MEWLA_TEST_LENT_WORKERS sets how many (3).
func TestHostLentAgentsKilledAtOnceComeBackInTheirConversations(t *testing.T) {
	count := 3
	if set, err := strconv.Atoi(os.Getenv("MEWLA_TEST_LENT_WORKERS")); err == nil {
		count = set
	}
	root, err := os.MkdirTemp("", "lr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	module := parityModuleRoot(t)
	binary, fake, starts := filepath.Join(root, "mewla"), filepath.Join(root, "fake-agy"), filepath.Join(root, "starts")
	parityBuild(t, module, "./cmd/mewla", binary, nil, nil)
	build := exec.Command("go", "test", "-c", "-o", fake, "./work")
	build.Dir = module
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the fake agent: %v\n%s", err, output)
	}
	// One conversation per folder, the same at every start in it. Each start
	// records what it was given to report with.
	wrapper := fmt.Sprintf(`#!/bin/sh
case "$1" in
  acp)
    export MEWLA_FAKE_AGY_CONVERSATION=$(printf '22222222-2222-4222-8222-%%012d' "$(pwd | cksum | cut -d' ' -f1)")
    export MEWLA_FAKE_AGY_RECORD=%[1]s.$(basename "$PWD")
    echo "$(basename "$PWD")|$MEWLA_FAKE_AGY_CONVERSATION|$MEWLA_STATE_DIR|$MEWLA_WORKER_PROGRESS_CMD|$MEWLA_WORKTREE_ROOT|$MEWLA_CALLER|$MEWLA_WORKER_ID" >> %[1]s
    echo "$(basename "$PWD") $(date +%%s%%3N)" >> %[1]s.at
    exec %[2]s "$@" ;;
  models) printf '%%s\n' 'gemini-4-neon-low' ;;
  *) exit 1 ;;
esac
`, starts, fake)
	if err := os.WriteFile(filepath.Join(root, "agy"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	owner := startLentComputer(t, root, "o", binary, "MEWLA_FAKE_AGY_ACP=1")
	runner := startLentComputer(t, root, "r", binary, "MEWLA_FAKE_AGY_ACP=1")

	owner.computers("add", runner.computers("invite").Invite, "-name", "runner", "-url", "http://"+runner.address())
	known := runner.computers("list").Computers
	if len(known) != 1 {
		t.Fatalf("the runner knows %+v", known)
	}
	runner.computers("allow", known[0].Name)
	waitAgyOutage(t, 20*time.Second, "the runner's yes to reach the owner", func() bool {
		list := owner.computers("list").Computers
		return len(list) == 1 && list[0].Online && list[0].AllowedThere != nil && *list[0].AllowedThere
	})

	folders := []string{"actor", "agentevents", "auth", "brain", "classifier", "computers", "control", "lifecycle", "watcher"}
	workers := make([]*lentWorker, 0, count)
	for _, folder := range folders[:count] {
		spawn := owner.cli("worker", "spawn", "-computer", "runner", "-new-thing", "Lent "+folder, "-name", "Lent "+folder,
			"-executor", "agy", "-model", "gemini-4-neon-low", "-cwd", filepath.Join(module, folder), "-prompt", "Reply ORIGINAL once")
		var worker struct {
			ID string `json:"id"`
		}
		var item struct {
			WorkID string `json:"work_id"`
		}
		_ = json.Unmarshal(spawn["worker"], &worker)
		_ = json.Unmarshal(spawn["brain_work"], &item)
		if !strings.HasPrefix(worker.ID, "rw-") || item.WorkID == "" {
			t.Fatalf("spawn = %s", spawn)
		}
		workers = append(workers, &lentWorker{id: worker.ID, workID: item.WorkID, dir: folder})
	}
	started := func() map[string][]string {
		out := map[string][]string{}
		for _, line := range strings.Split(strings.TrimSpace(readAgyOutageFile(starts)), "\n") {
			folder, rest, _ := strings.Cut(line, "|")
			out[folder] = append(out[folder], rest)
		}
		return out
	}
	for _, w := range workers {
		waitAgyOutage(t, 30*time.Second, w.dir+"'s first turn", func() bool {
			return strings.Contains(readAgyOutageFile(starts+"."+w.dir), "Reply ORIGINAL once")
		})
		fields := strings.Split(started()[w.dir][0], "|")
		w.session = fields[len(fields)-1]
	}
	time.Sleep(3 * time.Second) // the first turns settle, as they had

	// Only programs this test's own session host names, by their exact ids.
	pids := map[string]int{}
	for _, w := range workers {
		info, err := runner.host.Info(context.Background(), w.session)
		if err != nil || !info.Alive || info.PID <= 1 {
			t.Fatalf("%s's agent: %+v, %v", w.dir, info, err)
		}
		pids[w.dir] = info.PID
	}
	killed := time.Now()
	for _, w := range workers {
		process, err := os.FindProcess(pids[w.dir])
		if err != nil {
			t.Fatal(err)
		}
		if err := process.Kill(); err != nil {
			t.Fatal(err)
		}
	}

	defer func() {
		if t.Failed() {
			t.Logf("runner:\n%s\nowner:\n%s", runner.daemon.output.String(), owner.daemon.output.String())
		}
	}()
	waiting := len(workers)
	waitAgyOutage(t, time.Duration(30+15*count)*time.Second, "every agent to be started again", func() bool {
		if strings.Contains(runner.daemon.output.String(), "agent relaunch cannot plan") {
			t.Fatal("the runner got no plan for a killed agent")
		}
		for _, w := range workers {
			if !w.back.IsZero() {
				continue
			}
			// Read as Brain reads it, also while its agent is down: that must
			// not report the turn as lost.
			owner.cli("worker", "status", "-id", w.id)
			_, _, _ = owner.try(nil, "worker", "capture", "-id", w.id)
			for _, event := range owner.events(w.workID) {
				if event.Kind == "session.relaunched" {
					if err := json.Unmarshal([]byte(event.Details), &w.relaunch); err != nil {
						t.Fatal(err)
					}
					w.back = time.Now()
					waiting--
				}
			}
		}
		return waiting == 0
	})

	for _, w := range workers {
		if got := w.relaunch; got.Outcome != "continued" || got.FromTurnID == "" || got.TurnID == "" || got.TurnID == got.FromTurnID {
			t.Fatalf("%s's relaunch = %+v", w.dir, got)
		}
		runs := started()[w.dir]
		if len(runs) != 2 || runs[0] != runs[1] {
			t.Fatalf("%s was started as\n%s", w.dir, strings.Join(runs, "\n"))
		}
		if !strings.Contains(runs[1], "|"+runner.state+"|") || !strings.Contains(runs[1], "|computer:") || strings.Contains(runs[1], owner.home) {
			t.Fatalf("%s's environment is not the runner's, marked as the owner's: %s", w.dir, runs[1])
		}
		if conversation, _, _ := strings.Cut(runs[0], "|"); w.relaunch.Conversation != conversation {
			t.Fatalf("%s resumed %s, not %s", w.dir, w.relaunch.Conversation, conversation)
		}
		calls := readAgyOutageFile(starts + "." + w.dir)
		if strings.Count(calls, "session/new ") != 1 || strings.Count(calls, "session/resume ") != 1 ||
			strings.Count(calls, "Reply ORIGINAL once") != 1 || strings.Count(calls, "Your agent process was killed") != 1 {
			t.Fatalf("%s's conversation:\n%s", w.dir, calls)
		}
		for _, event := range owner.events(w.workID) {
			if event.Kind == "session.uncertain" || strings.Contains(event.Summary, "outcome is unknown") {
				t.Fatalf("%s's turn was reported lost: %+v", w.dir, event)
			}
		}
	}

	// The owner's Worker is the same one: it is read, reports, and is sent to.
	first := workers[0]
	if _, raw, err := owner.try(nil, "worker", "capture", "-id", first.id); err != nil || !strings.Contains(raw, "Your agent process was killed") {
		t.Fatalf("capture after the relaunch: %v\n%s", err, raw)
	}
	if _, raw, err := runner.try([]string{"MEWLA_WORKER_ID=" + first.session, "MEWLA_SESSION_ID=" + first.session}, "worker", "progress",
		"--turn-id", first.relaunch.TurnID, "--status", "running", "--phase", "working", "--attention", "none", "--summary", "carried on"); err != nil {
		t.Fatalf("a report in the continued turn: %v\n%s", err, raw)
	}
	waitAgyOutage(t, 10*time.Second, "that report on the owner", func() bool {
		return strings.Contains(string(owner.cli("worker", "status", "-id", first.id)["worker"]), "carried on")
	})
	owner.cli("worker", "send", "-id", first.id, "-work-id", first.workID, "-text", "one more thing")
	waitAgyOutage(t, 20*time.Second, "a message after the relaunch", func() bool {
		return strings.Contains(readAgyOutageFile(starts+"."+first.dir), "one more thing")
	})

	sort.Slice(workers, func(i, j int) bool { return workers[i].back.Before(workers[j].back) })
	var spread []string
	for _, w := range workers {
		spread = append(spread, w.back.Sub(killed).Round(time.Second).String())
	}
	// Started 5 seconds apart, as the agents themselves recorded it.
	var again []int64
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(readAgyOutageFile(starts+".at")), "\n") {
		folder, at, _ := strings.Cut(line, " ")
		if ms, err := strconv.ParseInt(at, 10, 64); err == nil && seen[folder] {
			again = append(again, ms)
		}
		seen[folder] = true
	}
	sort.Slice(again, func(i, j int) bool { return again[i] < again[j] })
	if len(again) != count {
		t.Fatalf("%d starts after the kill, not %d", len(again), count)
	}
	for i := 1; i < len(again); i++ {
		if apart := again[i] - again[i-1]; apart < 3000 {
			t.Fatalf("two agents were started again %d ms apart", apart)
		}
	}
	t.Logf("%d agents killed at once were back after %s", count, strings.Join(spread, ", "))
}
