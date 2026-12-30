package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
)

// compactionTranscript is a Claude Worker's transcript in the record order
// Claude Code 2.1.358 writes one.
type compactionTranscript struct {
	t            *testing.T
	worker       classifier.Worker
	path, parent string
	probe        *workProviderActivityProbe
}

func newCompactionTranscript(t *testing.T) *compactionTranscript {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	cwd := filepath.Join(home, "repo")
	const id = "0ce7c464-54a9-4157-b113-9e788cc8574b"
	dir := filepath.Join(home, ".claude", "projects", strings.NewReplacer("/", "-", ".", "-", "_", "-").Replace(cwd))
	for _, made := range []string{cwd, dir} {
		if err := os.MkdirAll(made, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return &compactionTranscript{t: t, path: filepath.Join(dir, id+".jsonl"), probe: newWorkProviderActivityProbe(),
		worker: classifier.Worker{ID: "worker", Command: "claude --session-id " + id, Cwd: cwd, PaneAlive: true,
			StartedAt: time.Date(2026, 12, 30, 12, 54, 0, 0, time.UTC)}}
}

func (c *compactionTranscript) write(uuid, at string, record map[string]any) {
	c.t.Helper()
	record["uuid"], record["timestamp"], record["cwd"] = uuid, "2026-12-30T"+at+"Z", c.worker.Cwd
	record["sessionId"] = "0ce7c464-54a9-4157-b113-9e788cc8574b"
	if _, root := record["parentUuid"]; !root && c.parent != "" {
		record["parentUuid"] = c.parent
	}
	c.parent = uuid
	raw, err := json.Marshal(record)
	if err != nil {
		c.t.Fatal(err)
	}
	file, err := os.OpenFile(c.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		c.t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Write(append(raw, '\n')); err != nil {
		c.t.Fatal(err)
	}
}

func (c *compactionTranscript) says(uuid, at, stop string, content map[string]any) {
	c.write(uuid, at, map[string]any{"type": "assistant", "message": map[string]any{
		"role": "assistant", "id": "msg_" + uuid, "model": "claude-opus-5-6", "stop_reason": stop, "content": []any{content}}})
}

// compacts writes what a compaction leaves: a boundary that starts a new chain,
// the summary as a user record, what Claude attaches again, and a note.
func (c *compactionTranscript) compacts(at string) {
	c.write("boundary", at, map[string]any{"type": "system", "subtype": "compact_boundary", "parentUuid": nil,
		"logicalParentUuid": c.parent, "compactMetadata": map[string]any{"trigger": "auto"}})
	c.write("summary", at, map[string]any{"type": "user", "isCompactSummary": true, "isVisibleInTranscriptOnly": true,
		"message": map[string]any{"role": "user", "content": "This session is being continued from a previous conversation."}})
	c.write("attached", at, map[string]any{"type": "attachment", "attachment": map[string]any{"type": "environment"}})
	c.write("noted", at, map[string]any{"type": "system", "subtype": "informational"})
}

func (c *compactionTranscript) observe() watcher.ProviderActivityObservation {
	observation := c.probe.ObserveProviderActivity(c.worker, time.Date(2026, 12, 30, 18, 0, 0, 0, time.UTC))
	// When it was compacted is the one thing a compaction does say.
	observation.CompactedAt = time.Time{}
	return observation
}

// Work 092dc7eb: the turn ended at 16:31:55 and Claude compacted the idle
// conversation at 17:26:27. Nothing was sent to the Worker and it said nothing,
// so nothing observed of it may change.
func TestIdleCompactionChangesNothingObservedOfTheWorker(t *testing.T) {
	c := newCompactionTranscript(t)
	c.write("brief", "15:21:47.000", map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "Ship the filings."}})
	c.says("report", "16:31:55.843", "end_turn", map[string]any{"type": "text", "text": "Both ready for train 6."})
	c.write("hooks", "16:31:56.062", map[string]any{"type": "system", "subtype": "stop_hook_summary"})
	before := c.observe()
	if before.Status != "completed" || before.LastMessage.Text != "Both ready for train 6." || before.AdmissionID == "" {
		t.Fatalf("before the compaction = %+v", before)
	}

	c.compacts("17:26:27.688")
	after := c.observe()
	if after.ID != before.ID || after.Status != before.Status || !after.SettledAt.Equal(before.SettledAt) {
		t.Fatalf("the compaction made a turn: %s %s %s, was %s %s %s", after.ID, after.Status, after.SettledAt, before.ID, before.Status, before.SettledAt)
	}
	if after.AdmissionID != before.AdmissionID || after.AdmissionCursor != before.AdmissionCursor || after.InputSHA256 != before.InputSHA256 {
		t.Fatalf("the summary reads as input sent to the Worker: %s@%d, was %s@%d", after.AdmissionID, after.AdmissionCursor, before.AdmissionID, before.AdmissionCursor)
	}
	if after.LastMessage != before.LastMessage {
		t.Fatalf("the Worker's last message = %+v, was %+v", after.LastMessage, before.LastMessage)
	}
}

// A turn compacted on its way stays that turn, its prompt the newest input, and
// its end is seen as any other: without a report Brain is told of it.
func TestCompactionInsideATurnLeavesItsEndToBeSeen(t *testing.T) {
	c := newCompactionTranscript(t)
	c.write("brief", "15:21:47.000", map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "Ship the filings."}})
	c.says("call", "15:30:00.000", "tool_use", map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": map[string]any{"command": "make"}})
	c.write("result", "15:31:00.000", map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "ok"}}}})
	before := c.observe()

	c.compacts("15:32:00.000")
	during := c.observe()
	if during.ID != before.ID || during.Status != "running" || during.AdmissionID != before.AdmissionID {
		t.Fatalf("mid-turn compaction = %+v, was %+v", during, before)
	}

	c.says("end", "15:40:00.000", "end_turn", map[string]any{"type": "text", "text": "Stopping here."})
	ended := c.observe()
	if ended.ID != before.ID || ended.Status != "completed" || ended.AdmissionID != before.AdmissionID || ended.LastMessage.Text != "Stopping here." {
		t.Fatalf("the turn's end after a compaction = %+v", ended)
	}
}
