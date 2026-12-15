package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/work"
)

// headWatcher sees only the Brain Host: the repair asks nothing else.
type headWatcher struct {
	brain.Watcher
	host *classifier.Worker
}

func (w headWatcher) GetWorker(id string) *classifier.Worker {
	if id == w.host.ID {
		return w.host
	}
	return nil
}

func (w headWatcher) Workers() []*classifier.Worker { return []*classifier.Worker{w.host} }

// `mewla brain backfill-head` through the daemon's control socket, on a
// synthetic chat whose Codex transcript was bound late: the dry run prints
// counts, times and a plan id (no words, no path), an apply of another plan
// is refused, the plan applies once, and the next dry run has nothing.
func TestBrainBackfillHeadThroughTheDaemon(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := t.TempDir()
	store := newControlBrainStore(t)
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	thread := fmt.Sprintf("brain_%d", start.UnixNano())
	if err := store.SetChatState(brain.ChatState{ThreadID: thread}); err != nil {
		t.Fatal(err)
	}
	const hostID = "mh-synthetic-host"
	if err := store.SetHostSession(hostID, "codex"); err != nil {
		t.Fatal(err)
	}
	session := "0e6a9c32-0000-7000-8000-00000000cafe"
	path := filepath.Join(home, ".codex", "sessions", start.Format("2006/01/02"), "rollout-"+start.Format("2006-01-02T15-04-05")+"-"+session+".jsonl")
	writeSyntheticLateRollout(t, path, session, store.WorkspacePath(), start, 60, 128<<10)

	host := &classifier.Worker{ID: hostID, Name: "Brain", Command: "codex", Cwd: store.WorkspacePath(), State: classifier.StateRunning, Hidden: true, StartedAt: start}
	service := brain.NewService(store, headWatcher{host: host}, nil)
	previous := work.CodexBoundRollout
	work.CodexBoundRollout = func(id string) string {
		if id == hostID {
			return path
		}
		return ""
	}
	t.Cleanup(func() { work.CodexBoundRollout = previous })
	service.SetConversationCoverage(func(id string) bool { return id == hostID })

	// The daemon's capture loop binds the transcript and reads its tail.
	capture, stopCapture := context.WithCancel(context.Background())
	captured := make(chan struct{})
	go func() { service.RunHostTranscriptCapture(capture); close(captured) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rows, _ := store.ThreadTimeline(thread, 1<<20)
		if len(rows) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the capture loop wrote no row")
		}
		time.Sleep(50 * time.Millisecond)
	}
	stopCapture()
	<-captured
	before, _ := store.ThreadTimeline(thread, 1<<20)
	if countRowsWith(before, "synthetic answer 000") != 0 {
		t.Fatal("the tail read reached the start: the case does not reproduce")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cs := &control.Server{Path: filepath.Join(root, "run", control.SocketName), Handler: &controlApp{brainStore: store, brainService: service}}
	done := make(chan error, 1)
	go func() { done <- cs.Run(ctx) }()
	defer func() { cancel(); <-done }()
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(cs.Path); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cli := func(args ...string) (brain.HeadRepair, string, error) {
		var out bytes.Buffer
		err := runBrainBackfillHead(append(args, "--state-dir", root), &out, &bytes.Buffer{})
		var resp control.Response
		_ = json.Unmarshal(out.Bytes(), &resp)
		if resp.HeadRepair == nil {
			return brain.HeadRepair{}, out.String(), err
		}
		return *resp.HeadRepair, out.String(), err
	}

	plan, raw, err := cli("-thread", thread)
	if err != nil || plan.Outcome != brain.HeadRepairPlanned || plan.Replies == 0 || plan.Plan == "" || plan.Applied {
		t.Fatalf("dry run: %+v %v\n%s", plan, err, raw)
	}
	for _, private := range []string{"synthetic", home, session, ".jsonl"} {
		if strings.Contains(raw, private) {
			t.Fatalf("the dry run prints %q:\n%s", private, raw)
		}
	}
	t.Logf("dry run: %s", strings.TrimSpace(raw))
	if after, _ := store.ThreadTimeline(thread, 1<<20); len(after) != len(before) {
		t.Fatalf("the dry run wrote %d rows", len(after)-len(before))
	}
	if _, _, err := cli("-thread", thread, "-apply"); err == nil {
		t.Fatal("an apply without -plan ran")
	}
	if _, _, err := cli("-thread", thread, "-apply", "-plan", "head-0000000000000000"); err == nil || !strings.Contains(err.Error(), brain.HeadRepairPlanMismatch) {
		t.Fatalf("apply of another plan: %v", err)
	}
	if _, _, err := cli("-thread", "brain_1", "-apply", "-plan", plan.Plan); err == nil || !strings.Contains(err.Error(), brain.HeadRepairNotCurrent) {
		t.Fatalf("apply on another thread: %v", err)
	}
	applied, raw, err := cli("-thread", thread, "-apply", "-plan", plan.Plan)
	if err != nil || !applied.Applied || applied.Replies != plan.Replies {
		t.Fatalf("apply: %+v %v\n%s", applied, err, raw)
	}
	after, _ := store.ThreadTimeline(thread, 1<<20)
	for i := 0; i < 60; i++ {
		if n := countRowsWith(after, fmt.Sprintf("synthetic answer %03d", i)); n != 1 {
			t.Fatalf("answer %d shown %d times", i, n)
		}
	}
	if again, _, err := cli("-thread", thread); err != nil || again.Outcome != brain.HeadRepairNothing {
		t.Fatalf("dry run after apply: %+v %v", again, err)
	}
	if _, _, err := cli("-thread", thread, "-apply", "-plan", plan.Plan); err == nil {
		t.Fatal("the plan applied twice")
	}
}

func countRowsWith(rows []brain.TimelineItem, body string) int {
	n := 0
	for _, row := range rows {
		if row.Body == body {
			n++
		}
	}
	return n
}

// writeSyntheticLateRollout writes a Codex rollout of turns whose tool output
// is pad bytes: past 4 MiB, its start is outside the tail read.
func writeSyntheticLateRollout(t *testing.T, path, session, cwd string, start time.Time, turns, pad int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	stamp := func(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000Z") }
	var out []byte
	add := func(at time.Time, kind string, payload map[string]any) {
		raw, err := json.Marshal(map[string]any{"timestamp": stamp(at), "type": kind, "payload": payload})
		if err != nil {
			t.Fatal(err)
		}
		out = append(append(out, raw...), '\n')
	}
	add(start, "session_meta", map[string]any{"id": session, "cwd": cwd, "originator": "codex_cli_rs", "timestamp": stamp(start)})
	for i := 0; i < turns; i++ {
		at := start.Add(time.Minute + time.Duration(i)*time.Second)
		answer := fmt.Sprintf("synthetic answer %03d", i)
		add(at, "event_msg", map[string]any{"type": "user_message", "message": fmt.Sprintf("synthetic question %03d", i)})
		add(at.Add(100*time.Millisecond), "response_item", map[string]any{"type": "function_call_output", "call_id": fmt.Sprintf("call_%03d", i), "output": strings.Repeat("x", pad)})
		add(at.Add(200*time.Millisecond), "event_msg", map[string]any{"type": "agent_message", "message": answer, "phase": "final_answer"})
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
}
